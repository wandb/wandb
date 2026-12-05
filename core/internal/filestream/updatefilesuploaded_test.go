package filestream

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/sparselist"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func startUploadTestStream(
	t *testing.T,
	baseURL string,
	logger *observability.CoreLogger,
	limiter *rate.Limiter,
) FileStream {
	t.Helper()
	parsedURL, err := url.Parse(baseURL)
	require.NoError(t, err)
	factory := FileStreamFactory{
		BaseURL:         parsedURL,
		FeatureProvider: featurechecker.NewPreloaded(nil),
		Logger:          logger,
		Printer:         observability.NewPrinter(0),
		Settings:        settings.From(&spb.Settings{}),
	}
	client := api.NewClient(api.ClientOptions{NonRetryTimeout: 5 * time.Second})
	fs := factory.New(client, t.Context(), 0, limiter)
	fs.Start("e", "p", "r", "", nil)
	return fs
}

func recordUploadRequests(t *testing.T, status int) (string, <-chan []byte) {
	t.Helper()
	requests := make(chan []byte, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		select {
		case requests <- body:
		default:
			t.Error("unexpected extra filestream request")
		}
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server.URL, requests
}

func TestFilesUploadedUpdate_Acknowledgment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		wantAck bool
	}{
		// The server sends no feedback JSON.
		{name: "success without feedback", status: http.StatusOK, wantAck: true},
		{name: "unexpected status", status: http.StatusMultipleChoices},
		{name: "server error", status: http.StatusInternalServerError},
		{name: "transport error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseURL, requests := recordUploadRequests(t, tc.status)
			logger, logs := observabilitytest.NewDebugRecordingTestLogger(t)
			fs := startUploadTestStream(t, baseURL, logger, rate.NewLimiter(rate.Inf, 1))
			acknowledged := make(chan struct{})

			fs.StreamUpdate(&FilesUploadedUpdate{
				RelativePath:   "media/image.png",
				OnAcknowledged: func() { close(acknowledged) },
			})
			fs.FinishWithoutExit()

			require.Len(t, requests, 1)
			assert.JSONEq(t, `{"uploaded":["media/image.png"]}`, string(<-requests))
			select {
			case <-acknowledged:
				assert.True(t, tc.wantAck, "upload unexpectedly acknowledged")
			default:
				assert.False(t, tc.wantAck, "upload not acknowledged")
			}
			assert.Contains(t, logs.String(), `"update":{"RelativePath":"media/image.png"}`)
		})
	}
}

func TestFilesUploadedUpdate_Redirect(t *testing.T) {
	const endpoint = "/files/e/p/r/file_stream"
	for _, tc := range []struct {
		status      int
		method      string
		destination string
	}{
		{http.StatusFound, http.MethodGet, "/login"},
		{http.StatusSeeOther, http.MethodGet, "/login"},
		{http.StatusTemporaryRedirect, http.MethodPost, "/login"},
		{http.StatusTemporaryRedirect, http.MethodPost, endpoint + "/"},
	} {
		t.Run(http.StatusText(tc.status)+" to "+tc.destination, func(t *testing.T) {
			const upload = `{"uploaded":["media/image.png"]}`
			redirected := make(chan string, 1)
			history := make(chan []byte, 1)
			mux := http.NewServeMux()
			mux.HandleFunc(endpoint, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				var request FileStreamRequestJSON
				assert.NoError(t, json.Unmarshal(body, &request))
				if len(request.Uploaded) == 0 {
					history <- body
					_, _ = io.WriteString(w, `{}`)
					return
				}
				assert.JSONEq(t, upload, string(body))
				http.Redirect(w, r, tc.destination, tc.status)
			})
			mux.HandleFunc(tc.destination, func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				if tc.method == http.MethodPost {
					assert.JSONEq(t, upload, string(body))
				} else {
					assert.Empty(t, body)
				}
				redirected <- r.Method
				_, _ = io.WriteString(w, `{"stopped":true}`)
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			fs := startUploadTestStream(t, server.URL,
				observabilitytest.NewTestLogger(t), rate.NewLimiter(rate.Inf, 1))

			fs.StreamUpdate(&FilesUploadedUpdate{
				RelativePath:   "media/image.png",
				OnAcknowledged: func() { t.Error("redirected upload was acknowledged") },
			})
			// Wait until the upload is on the wire so history needs a separate POST.
			select {
			case method := <-redirected:
				assert.Equal(t, tc.method, method)
			case <-time.After(5 * time.Second):
				t.Error("redirected request did not reach the server")
			}
			if tc.method == http.MethodPost {
				row := runhistory.New()
				row.SetInt(pathtree.PathOf("loss"), 1)
				fs.StreamUpdate(&HistoryUpdate{Row: row, Cells: 1})
			}
			fs.FinishWithoutExit()

			if tc.method == http.MethodPost && assert.Len(t, history, 1) {
				assert.JSONEq(t, `{"files":{"wandb-history.jsonl":{"offset":0,"content":["{\"loss\":1}"]}}}`, string(<-history))
			}
			assert.Equal(t, tc.method == http.MethodPost, fs.IsStopped())
		})
	}
}

func TestFilesUploadedUpdate_CallbacksStayWithTheirBatch(t *testing.T) {
	baseURL, requests := recordUploadRequests(t, http.StatusOK)
	// Consume the initial token so updates batch until FinishWithoutExit flushes them.
	limiter := rate.NewLimiter(rate.Every(time.Hour), 1)
	limiter.Allow()
	fs := startUploadTestStream(t, baseURL, observabilitytest.NewTestLogger(t), limiter)
	ackedAfter := make(map[string][]int)

	for _, path := range []string{"media/a.png", "media/b.png"} {
		fs.StreamUpdate(&FilesUploadedUpdate{
			RelativePath: path,
			OnAcknowledged: func() {
				ackedAfter[path] = append(ackedAfter[path], len(requests))
			},
		})
	}
	// Two non-consecutive console lines force a second POST.
	lines := &sparselist.SparseList[string]{}
	lines.Put(0, "first")
	lines.Put(2, "second")
	fs.StreamUpdate(&LogsUpdate{Lines: lines})
	fs.FinishWithoutExit()

	require.Len(t, requests, 2)
	var first FileStreamRequestJSON
	require.NoError(t, json.Unmarshal(<-requests, &first))
	assert.ElementsMatch(t, []string{"media/a.png", "media/b.png"}, first.Uploaded)
	assert.Equal(t, map[string]OffsetAndContent{
		OutputFileName: {Offset: 0, Content: []string{"first"}},
	}, first.Files)
	assert.JSONEq(t, `{"files":{"output.log":{"offset":2,"content":["second"]}}}`, string(<-requests))
	assert.Equal(t, map[string][]int{"media/a.png": {1}, "media/b.png": {1}}, ackedAfter)
}
