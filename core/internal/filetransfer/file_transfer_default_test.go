package filetransfer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/observabilitytest"
)

// newFileTransfer returns a new DefaultFileTransfer for tests that uses
// a non-retrying HTTP client.
func newFileTransfer(t *testing.T) *filetransfer.DefaultFileTransfer {
	t.Helper()

	client := retryablehttp.NewClient()
	client.RetryMax = 0

	return filetransfer.NewDefaultFileTransfer(
		client,
		observabilitytest.NewTestLogger(t),
		filetransfer.NewFileTransferStats(),
	)
}

// runServer starts a server for the duration of the test running the given
// handler function.
//
// Returns the server's URL.
func runServer(
	t *testing.T,
	handler func(w http.ResponseWriter, r *http.Request),
) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(server.Close)

	return server.URL
}

// writeTempFile creates a temporary file with the given contents and returns
// its path.
func writeTempFile(t *testing.T, content []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "test-data.txt")
	err := os.WriteFile(path, content, 0o644)
	require.NoError(t, err)

	return path
}

func TestDefaultFileTransfer_Download(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test-file.txt")
	contentExpected := []byte("test content for download")
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, r.Method, http.MethodGet)

		_, err := w.Write(contentExpected)
		assert.NoError(t, err)
	})

	task := &filetransfer.DefaultDownloadTask{
		Path: path,
		Url:  testURL,
	}
	err := newFileTransfer(t).Download(task)

	require.NoError(t, err)

	content, err := os.ReadFile(path)
	assert.NoError(t, err)
	assert.Equal(t, contentExpected, content)
	assert.Equal(t, task.Response.StatusCode, http.StatusOK)
}

func TestDefaultFileTransfer_DownloadCreatesParentDir(t *testing.T) {
	// The destination's parent directory does not exist yet, so the download
	// must create it. The path is built with filepath.Join so that on Windows
	// it uses backslash separators, which the slash-only path.Dir would fail
	// to handle (returning "." and leaving the directory uncreated).
	path := filepath.Join(t.TempDir(), "subdir", "nested", "test-file.txt")
	contentExpected := []byte("test content for download")
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, err := w.Write(contentExpected)
		assert.NoError(t, err)
	})

	task := &filetransfer.DefaultDownloadTask{
		Path: path,
		Url:  testURL,
	}
	err := newFileTransfer(t).Download(task)

	require.NoError(t, err)
	content, err := os.ReadFile(path)
	assert.NoError(t, err)
	assert.Equal(t, contentExpected, content)
}

func TestDefaultFileTransfer_DownloadHTTPError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test-file.txt")
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte("missing"))
		assert.NoError(t, err)
	})

	task := &filetransfer.DefaultDownloadTask{
		Path: path,
		Url:  testURL,
	}
	err := newFileTransfer(t).Download(task)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to download: status: 404 Not Found")
	assert.Contains(t, err.Error(), "body: missing")
	assert.Equal(t, http.StatusNotFound, task.Response.StatusCode)
	_, statErr := os.Stat(path)
	assert.True(t, os.IsNotExist(statErr))
}

func TestDefaultFileTransfer_DownloadRepairsInvalidURL(t *testing.T) {
	testCases := []struct {
		name string
		path string
		want string
	}{
		{"contains percent", "/100%_chance.txt", "/100%25_chance.txt"},
		{"trailing percent", "/a%", "/a%25"},
		{"one hex digit", "/a%4", "/a%254"},
		{"non-hex digits", "/a%z.txt", "/a%25z.txt"},
		{
			"encodes invalid escapes",
			"/a%2fb%/c",
			"/a%252fb%25/c",
		},
		{
			"contains non-ASCII",
			"/progress50%/filé.mp4",
			"/progress50%25/fil%C3%A9.mp4",
		},
		{
			"Invalid query is escaped",
			"/progress50%?x=50%",
			"/progress50%25?x=50%25",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "test-file.txt")
			var gotRequestURI string
			testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
				gotRequestURI = r.RequestURI
				_, err := w.Write([]byte("content"))
				assert.NoError(t, err)
			})

			task := &filetransfer.DefaultDownloadTask{
				Path: path,
				Url:  testURL + tc.path,
			}
			err := newFileTransfer(t).Download(task)

			require.NoError(t, err)
			assert.Equal(t, tc.want, gotRequestURI)
		})
	}
}

func TestDefaultFileTransfer_DownloadKeepsValidURL(t *testing.T) {
	// A valid URL, such as a pre-signed one, must reach the server byte for
	// byte, or its signature no longer matches.
	path := filepath.Join(t.TempDir(), "test-file.txt")
	requestURI := "/50%25progress?q=a%2f"
	var gotRequestURI string
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotRequestURI = r.RequestURI
		_, err := w.Write([]byte("content"))
		assert.NoError(t, err)
	})

	task := &filetransfer.DefaultDownloadTask{
		Path: path,
		Url:  testURL + requestURI,
	}
	err := newFileTransfer(t).Download(task)

	require.NoError(t, err)
	assert.Equal(t, requestURI, gotRequestURI)
}

func TestDefaultFileTransfer_Upload(t *testing.T) {
	expectedContent := []byte("test content for upload")
	path := writeTempFile(t, expectedContent)
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)

		assert.Equal(t, expectedContent, body)
		assert.Equal(t, r.Method, http.MethodPut)
		assert.Equal(t, r.Header.Get("X-Test-1"), "value-with:colon")
		assert.Equal(t, r.Header.Get("X-Test-2"), "value")
	})

	task := &filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL,
		Headers: http.Header{
			"X-Test-1": {"value-with:colon"},
			"X-Test-2": {"value"},
		},
	}
	err := newFileTransfer(t).Upload(task)

	assert.NoError(t, err)
	assert.Equal(t, task.Response.StatusCode, http.StatusOK)
}

func TestDefaultFileTransfer_UploadOffsetChunk(t *testing.T) {
	path := writeTempFile(t, []byte("test content for upload"))
	expectedContent := []byte("content")
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, expectedContent, body)
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path:   path,
		Url:    testURL,
		Offset: 5,
		Size:   7,
	})

	assert.NoError(t, err)
}

func TestDefaultFileTransfer_UploadOffsetChunkOverlong(t *testing.T) {
	path := writeTempFile(t, []byte("test content for upload"))
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path:   path,
		Url:    testURL,
		Offset: 17,
		Size:   1000,
	})

	assert.ErrorContains(t, err, "offset + size exceeds the file size")
}

func TestDefaultFileTransfer_UploadNotFound(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL,
	})

	assert.ErrorContains(t, err, "404")
}

func TestDefaultFileTransfer_UploadErrorWithBody(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	errorBody := "detailed error message from server"
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(errorBody))
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL,
	})

	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, errorBody)
}

func TestDefaultFileTransfer_UploadErrorWithLargeBody(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	largeErrorBody := strings.Repeat("error message ", 100)
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(largeErrorBody))
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL,
	})

	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "error message")
	// 100 bytes for the prefix in the error
	assert.Less(t, len(err.Error()), 1024+100)
}

func TestDefaultFileTransfer_UploadErrorWithUnreadableBody(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusBadRequest)
		// Close connection without sending body to simulate read error
		hj, ok := w.(http.Hijacker)
		require.True(t, ok, "webserver doesn't support hijacking")

		conn, _, err := hj.Hijack()
		require.NoError(t, err, "hijacking error")

		_ = conn.Close()
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL,
	})

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "400")
	assert.Contains(t, err.Error(), "error reading body")
}

func TestDefaultFileTransfer_UploadConnectionClosed(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		require.True(t, ok, "webserver doesn't support hijacking")

		conn, _, err := hj.Hijack()
		require.NoError(t, err, "hijacking error")

		_ = conn.Close()
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL,
	})

	// Can be "EOF", "use of closed network connection" or others.
	assert.Error(t, err)
}

type recordedUpload struct {
	path          string
	body          string
	contentLength int64
	header        http.Header
}

// refreshTestServer rejects /first with rejectStatus and accepts other paths.
// The returned function snapshots the upload attempts in arrival order.
func refreshTestServer(
	t *testing.T,
	rejectStatus int,
) (string, func() []recordedUpload) {
	t.Helper()

	var mu sync.Mutex
	var uploads []recordedUpload
	url := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		mu.Lock()
		uploads = append(uploads, recordedUpload{
			path:          r.URL.Path,
			body:          string(body),
			contentLength: r.ContentLength,
			header:        r.Header,
		})
		mu.Unlock()

		if r.URL.Path == "/first" {
			w.WriteHeader(rejectStatus)
			_, _ = w.Write([]byte("rejected"))
		}
	})
	return url, func() []recordedUpload {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(uploads)
	}
}

func TestDefaultFileTransfer_UploadRetriesWithFreshURL(t *testing.T) {
	for _, status := range []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			path := writeTempFile(t, []byte("some test data here"))
			testURL, requests := refreshTestServer(t, status)
			refreshes := 0
			task := &filetransfer.DefaultUploadTask{
				Path:    path,
				Url:     testURL + "/first",
				Offset:  5,
				Size:    9,
				Headers: http.Header{"X-Test": {"value"}},
				RefreshURL: func() (string, error) {
					refreshes++
					return testURL + "/second", nil
				},
			}

			err := newFileTransfer(t).Upload(task)

			require.NoError(t, err)
			assert.Equal(t, 1, refreshes)
			assert.Equal(t, http.StatusOK, task.Response.StatusCode)
			attempts := requests()
			require.Len(t, attempts, 2)
			assert.Equal(t, "/first", attempts[0].path)
			assert.Equal(t, "/second", attempts[1].path)
			for _, attempt := range attempts {
				assert.Equal(t, "test data", attempt.body)
				assert.EqualValues(t, 9, attempt.contentLength)
				assert.Equal(t, "value", attempt.header.Get("X-Test"))
			}
		})
	}
}

// Storage can reject a part before it has read all of it. The second request
// must not share a reader with the first, which net/http may still be reading.
func TestDefaultFileTransfer_UploadReplaysBodyAfterEarlyRejection(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdef"), 1<<20) // 16 MiB
	path := writeTempFile(t, content)
	received := make(chan []byte, 1)
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		received <- body
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path:       path,
		Url:        testURL + "/first",
		Offset:     16,
		Size:       int64(len(content)) - 32,
		RefreshURL: func() (string, error) { return testURL + "/second", nil },
	})

	require.NoError(t, err)
	assert.True(t, bytes.Equal(content[16:len(content)-16], <-received))
}

// The body of a rejection can arrive long after its status, so the upload
// must not wait for it before it asks for a new URL.
func TestDefaultFileTransfer_UploadRefreshesWithoutWaitingForErrorBody(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	refreshed := make(chan struct{})
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/first" {
			return
		}
		w.Header().Set("Content-Length", "8")
		w.WriteHeader(http.StatusForbidden)
		w.(http.Flusher).Flush()
		select {
		case <-refreshed:
		case <-r.Context().Done():
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	task := &filetransfer.DefaultUploadTask{
		Context: ctx,
		Path:    path,
		Url:     testURL + "/first",
		RefreshURL: func() (string, error) {
			close(refreshed)
			return testURL + "/second", nil
		},
	}

	err := newFileTransfer(t).Upload(task)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, task.Response.StatusCode)
}

func TestDefaultFileTransfer_UploadRefreshesURLOnlyOnce(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	testURL, requests := refreshTestServer(t, http.StatusForbidden)
	refreshes := 0

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path: path,
		Url:  testURL + "/first",
		RefreshURL: func() (string, error) {
			refreshes++
			return testURL + "/first", nil
		},
	})

	assert.EqualError(t, err,
		"file transfer: upload: failed to upload: status: 403 Forbidden: body: rejected")
	assert.Equal(t, 1, refreshes)
	assert.Len(t, requests(), 2)
}

func TestDefaultFileTransfer_UploadFailsWhenRefreshURLFails(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	testURL, requests := refreshTestServer(t, http.StatusForbidden)
	refreshErr := errors.New("refresh failed")

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path:       path,
		Url:        testURL + "/first",
		RefreshURL: func() (string, error) { return "", refreshErr },
	})

	assert.ErrorIs(t, err, refreshErr)
	assert.ErrorContains(t, err, "403 Forbidden")
	assert.Len(t, requests(), 1)
}

func TestDefaultFileTransfer_UploadSkipsRefreshForOtherStatuses(t *testing.T) {
	for _, status := range []int{
		http.StatusNotFound,
		http.StatusRequestEntityTooLarge,
		http.StatusNotImplemented,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			path := writeTempFile(t, []byte("test data"))
			testURL, requests := refreshTestServer(t, status)

			err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
				Path: path,
				Url:  testURL + "/first",
				RefreshURL: func() (string, error) {
					t.Error("RefreshURL was called")
					return "", nil
				},
			})

			assert.ErrorContains(t, err, http.StatusText(status))
			assert.Len(t, requests(), 1)
		})
	}
}

func TestDefaultFileTransfer_UploadContextCancelled(t *testing.T) {
	path := writeTempFile(t, []byte("test data"))
	ctx, cancel := context.WithCancel(context.Background())
	testURL := runServer(t, func(w http.ResponseWriter, r *http.Request) {
		cancel()
	})

	err := newFileTransfer(t).Upload(&filetransfer.DefaultUploadTask{
		Path:    path,
		Url:     testURL,
		Context: ctx,
	})

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "context canceled")
}

func TestProgressReader_TracksProgress(t *testing.T) {
	var lastProcessed, lastTotal int64
	callback := func(processed, total int64) {
		lastProcessed = processed
		lastTotal = total
	}
	data := bytes.NewReader([]byte("some data"))
	progressReader := filetransfer.NewProgressReader(
		data,
		int64(data.Len()),
		callback,
	)

	_, err := progressReader.Read(make([]byte, 2))
	assert.NoError(t, err)
	assert.EqualValues(t, 2, lastProcessed)
	assert.EqualValues(t, 9, lastTotal)

	_, err = progressReader.Seek(2, io.SeekCurrent)
	assert.NoError(t, err)
	assert.EqualValues(t, 4, lastProcessed)
	assert.EqualValues(t, 9, lastTotal)

	_, err = progressReader.Seek(0, io.SeekStart)
	assert.NoError(t, err)
	assert.EqualValues(t, 0, lastProcessed)
	assert.EqualValues(t, 9, lastTotal)
}
