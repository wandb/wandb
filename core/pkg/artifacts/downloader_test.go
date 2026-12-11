package artifacts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/filetransfertest"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/hashencode"
	"github.com/wandb/wandb/core/internal/observabilitytest"
)

var fakeArtifactID = "fake artifact ID"
var fakeRefPath = "fake/ref/path"

var fakeManifest = Manifest{
	Version:             1,
	StoragePolicyConfig: StoragePolicyConfig{StorageLayout: "V1"},
	Contents: map[string]ManifestEntry{
		"file1": {
			Digest:          hashencode.ComputeB64MD5([]byte("x")),
			Size:            1,
			BirthArtifactID: &fakeArtifactID,
		},
		"file2": {
			Digest:          hashencode.ComputeB64MD5([]byte("x")),
			Size:            1,
			BirthArtifactID: &fakeArtifactID,
		},
		"ref": {
			Digest:          "refDigest",
			Size:            1,
			BirthArtifactID: &fakeArtifactID,
			Ref:             &fakeRefPath,
		},
	},
}

var filesByManifestEntriesResult = `{
	"artifact": {
		"filesByManifestEntries": {
			"pageInfo": {
				"hasNextPage": false,
				"endCursor": "cursor1"
			},
			"edges": [
				{
					"node": {
						"name": "file1",
						"directUrl": "url1"
					}
				},
				{
					"node": {
						"name": "file2",
						"directUrl": "url2"
					}
				}
			]
		}
	}
}`

var noFilesByManifestEntriesResult = `{
	"artifact": {
		"filesByManifestEntries": {
			"pageInfo": {
				"hasNextPage": false,
				"endCursor": "cursor1"
			},
			"edges": []
		}
	}
}`

func getFakeArtifactDownloader(
	t *testing.T,
	gqlClient graphql.Client,
	ftm filetransfer.FileTransferManager,
) *ArtifactDownloader {
	downloader := NewArtifactDownloader(
		context.Background(),
		gqlClient,
		ftm,
		observabilitytest.NewTestLogger(t),
		http.Header{},
		fakeArtifactID,
		"",
		false,
		false,
		"",
	)

	return downloader
}

func TestDownload(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()

	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ArtifactFileURLsByManifestEntries"),
		filesByManifestEntriesResult,
	)

	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ArtifactFileURLsByManifestEntries"),
		noFilesByManifestEntriesResult,
	)

	ftm := filetransfertest.NewFakeFileTransferManager()
	ftm.ShouldCompleteImmediately = true
	downloader := getFakeArtifactDownloader(t, mockGQL, writingFileTransferManager{ftm, "x"})
	downloader.FileCache = NewHashOnlyCache()
	root := t.TempDir()
	downloader.DownloadRoot = root

	err := downloader.downloadFiles(fakeArtifactID, fakeManifest)

	assert.Nil(t, err)

	addedTasks := ftm.Tasks()
	assert.Len(t, addedTasks, 2)

	addedTasksInfo := []string{addedTasks[0].String(), addedTasks[1].String()}
	assert.Contains(
		t,
		addedTasksInfo,
		fmt.Sprintf(
			`DefaultDownloadTask{FileKind: 2, Path: %s, Name: , Url: url1, Size: 1}`,
			filepath.Join(root, "file1"),
		),
	)
	assert.Contains(
		t,
		addedTasksInfo,
		fmt.Sprintf(
			`DefaultDownloadTask{FileKind: 2, Path: %s, Name: , Url: url2, Size: 1}`,
			filepath.Join(root, "file2"),
		),
	)
}

func TestDownload_PathOutsideRoot(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ArtifactFileURLsByManifestEntries"),
		`{"artifact": {"filesByManifestEntries": {"edges": [
			{"node": {"name": "../outside", "directUrl": "url"}}
		]}}}`,
	)
	ftm := filetransfertest.NewFakeFileTransferManager()
	ftm.ShouldCompleteImmediately = true
	downloader := getFakeArtifactDownloader(t, mockGQL, ftm)
	downloader.DownloadRoot = t.TempDir()
	manifest := Manifest{
		Version:             1,
		StoragePolicyConfig: StoragePolicyConfig{StorageLayout: "V1"},
		Contents:            map[string]ManifestEntry{"../outside": {Digest: "digest", Size: 1}},
	}

	err := downloader.downloadFiles(fakeArtifactID, manifest)

	assert.ErrorContains(t, err, "outside the download root")
	assert.Empty(t, ftm.Tasks())
}

func TestDownload_DigestMismatch(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ArtifactFileURLsByManifestEntries"),
		filesByManifestEntriesResult,
	)
	ftm := filetransfertest.NewFakeFileTransferManager()
	ftm.ShouldCompleteImmediately = true
	downloader := getFakeArtifactDownloader(t, mockGQL, ftm)
	downloader.FileCache = NewHashOnlyCache()
	downloader.DownloadRoot = t.TempDir()
	// The fake transfer manager writes nothing, so these are the "downloaded" bytes.
	for _, name := range []string{"file1", "file2"} {
		path := filepath.Join(downloader.DownloadRoot, name)
		require.NoError(t, os.WriteFile(path, []byte("y"), 0o644))
	}

	err := downloader.downloadFiles(fakeArtifactID, fakeManifest)

	assert.ErrorContains(t, err, "file hash mismatch")
}

// writingFileTransferManager completes downloads by writing fixed contents.
type writingFileTransferManager struct {
	*filetransfertest.FakeFileTransferManager
	contents string
}

func (m writingFileTransferManager) AddTask(task filetransfer.Task) {
	if download, ok := task.(*filetransfer.DefaultDownloadTask); ok {
		_ = os.WriteFile(download.Path, []byte(m.contents), 0o644)
	}
	m.FakeFileTransferManager.AddTask(task)
}

func TestDownload_XXH128(t *testing.T) {
	for _, skipCache := range []bool{false, true} {
		t.Run(fmt.Sprintf("skipCache=%v", skipCache), func(t *testing.T) {
			t.Setenv("WANDB_CACHE_DIR", t.TempDir())
			mockGQL := gqlmock.NewMockClient()
			mockGQL.StubMatchOnce(
				gqlmock.WithOpName("ArtifactFileURLsByManifestEntries"),
				`{"artifact": {"filesByManifestEntries": {"edges": [
					{"node": {"name": "file", "directUrl": "url"}}
				]}}}`,
			)
			ftm := filetransfertest.NewFakeFileTransferManager()
			ftm.ShouldCompleteImmediately = true
			downloader := NewArtifactDownloader(
				context.Background(),
				mockGQL,
				writingFileTransferManager{ftm, "contents"},
				observabilitytest.NewTestLogger(t),
				http.Header{},
				fakeArtifactID,
				t.TempDir(),
				false,
				skipCache,
				"",
			)
			manifest := Manifest{
				Version:             1,
				StoragePolicyConfig: StoragePolicyConfig{StorageLayout: "V1"},
				Contents: map[string]ManifestEntry{"file": {
					Digest: hashencode.ComputeB64XXH128([]byte("contents")),
					Size:   8,
					Extra:  map[string]any{digestAlgorithmExtraKey: "XXH128"},
				}},
			}

			err := downloader.downloadFiles(fakeArtifactID, manifest)

			require.NoError(t, err)
			assert.Len(t, ftm.Tasks(), 1)
		})
	}
}

func TestDownload_CacheWriteFails(t *testing.T) {
	// A file where the cache directory should be makes every cache write fail.
	notADir := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notADir, nil, 0o644))
	t.Setenv("WANDB_CACHE_DIR", notADir)
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ArtifactFileURLsByManifestEntries"),
		`{"artifact": {"filesByManifestEntries": {"edges": [
			{"node": {"name": "file", "directUrl": "url"}}
		]}}}`,
	)
	ftm := filetransfertest.NewFakeFileTransferManager()
	ftm.ShouldCompleteImmediately = true
	downloader := getFakeArtifactDownloader(t, mockGQL, writingFileTransferManager{ftm, "contents"})
	downloader.DownloadRoot = t.TempDir()
	manifest := Manifest{
		Version:             1,
		StoragePolicyConfig: StoragePolicyConfig{StorageLayout: "V1"},
		Contents: map[string]ManifestEntry{"file": {
			Digest: hashencode.ComputeB64MD5([]byte("contents")),
			Size:   8,
		}},
	}

	err := downloader.downloadFiles(fakeArtifactID, manifest)

	require.NoError(t, err)
}

// verifyHeadersInRequest checks that all expected headers are present in the request
func verifyHeadersInRequest(
	t *testing.T,
	r *http.Request,
	expectedHeaders http.Header,
) {
	t.Helper()
	for key, expectedValue := range expectedHeaders {
		assert.Equal(
			t,
			expectedValue,
			r.Header.Values(key),
			"Header %s should have value %s",
			key,
			expectedValue,
		)
	}
}

func TestGetArtifactManifest_WithExtraHeaders(t *testing.T) {
	manifestJSON := `{
		"version": 1,
		"storagePolicy": "wandb-storage-policy-v1",
		"storagePolicyConfig": {"storageLayout": "V2"},
		"contents": {
			"test.txt": {
				"digest": "abc123",
				"size": 42
			}
		}
	}`

	extraHeaders := http.Header{}
	extraHeaders.Set("X-Custom-Header-1", "value1")
	extraHeaders.Set("X-Custom-Header-2", "value2")

	// Create HTTP test server that verifies headers and returns manifest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify that extra headers are present in the request
		verifyHeadersInRequest(t, r, extraHeaders)

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(manifestJSON))
	}))
	defer server.Close()

	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ArtifactManifest"),
		fmt.Sprintf(`{
			"artifact": {
				"currentManifest": {
					"file": {
						"directUrl": "%s"
					}
				}
			}
		}`, server.URL),
	)

	ftm := filetransfertest.NewFakeFileTransferManager()

	// Create downloader with extra headers
	downloader := NewArtifactDownloader(
		context.Background(),
		mockGQL,
		ftm,
		observabilitytest.NewTestLogger(t),
		extraHeaders,
		fakeArtifactID,
		"",
		false,
		false,
		"",
	)

	manifest, err := downloader.getArtifactManifest(fakeArtifactID)

	require.NoError(t, err)
	assert.Equal(t, int32(1), manifest.Version)
	assert.Equal(t, "wandb-storage-policy-v1", manifest.StoragePolicy)
	assert.Equal(t, "V2", manifest.StoragePolicyConfig.StorageLayout)
	assert.Len(t, manifest.Contents, 1)
	assert.Contains(t, manifest.Contents, "test.txt")
	assert.Equal(t, "abc123", manifest.Contents["test.txt"].Digest)
	assert.Equal(t, int64(42), manifest.Contents["test.txt"].Size)
}
