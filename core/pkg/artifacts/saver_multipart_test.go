package artifacts

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/observabilitytest"
)

// partStorage is a storage server for the parts of a multipart upload.
//
// It rejects every upload to /expired with status 403 and accepts all
// other uploads.
type partStorage struct {
	*httptest.Server

	mu    sync.Mutex
	paths []string
}

func newPartStorage(t *testing.T) *partStorage {
	t.Helper()

	storage := &partStorage{}
	storage.Server = httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			storage.mu.Lock()
			storage.paths = append(storage.paths, r.URL.Path)
			storage.mu.Unlock()

			if r.URL.Path == "/expired" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("ETag", "etag-of-"+r.URL.Path)
		}))
	t.Cleanup(storage.Close)
	return storage
}

// uploadedPaths returns the paths of the uploads in the order they arrived.
func (s *partStorage) uploadedPaths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// uploadOnePartFile runs ArtifactSaver.uploadMultipart for a file with one
// part, whose first upload URL is firstURL.
func uploadOnePartFile(
	t *testing.T,
	serverRefreshesURLs bool,
	mockGQL *gqlmock.MockClient,
	firstURL string,
) uploadResult {
	t.Helper()

	path := filepath.Join(t.TempDir(), "big.bin")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))

	logger := observabilitytest.NewTestLogger(t)
	httpClient := retryablehttp.NewClient()
	httpClient.RetryMax = 0
	httpClient.Logger = nil
	transferManager := filetransfer.NewFileTransferManager(
		filetransfer.FileTransferManagerOptions{
			Logger: logger,
			FileTransfers: &filetransfer.FileTransfers{
				Default: filetransfer.NewDefaultFileTransfer(
					httpClient, logger, filetransfer.NewFileTransferStats()),
			},
		})
	t.Cleanup(transferManager.Close)

	saver := &ArtifactSaver{
		ctx:                                context.Background(),
		logger:                             logger,
		graphqlClient:                      mockGQL,
		fileTransferManager:                transferManager,
		serverRefreshesMultipartUploadURLs: serverRefreshesURLs,
	}

	storagePath := "wandb_artifacts/1/2/abc"
	singleUploadURL := "unused"
	fileInfo := serverFileResponse{
		name:                "big.bin",
		birthArtifactID:     "birth-artifact-id",
		artifactID:          "artifact-id",
		uploadUrl:           &singleUploadURL,
		uploadID:            "upload-id",
		storagePath:         &storagePath,
		multipartUploadInfo: multipartUploadInfo{{PartNumber: 1, UploadUrl: firstURL}},
	}
	parts := []gql.UploadPartsInput{
		{PartNumber: 1, HexMD5: "0123456789abcdef0123456789abcdef"},
	}

	return saver.uploadMultipart(path, fileInfo, parts)
}

func TestUploadMultipart_RetriesRejectedPartWithNewURL(t *testing.T) {
	storage := newPartStorage(t)
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("RefreshArtifactMultipartUploadURLs"),
		`{"refreshArtifactMultipartUploadURLs": {"uploadUrlParts": [
			{"partNumber": 1, "uploadUrl": "`+storage.URL+`/new"}
		]}}`,
	)
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("CompleteMultipartUploadArtifact"),
		`{"completeMultipartUploadArtifact": {"digest": "digest"}}`,
	)

	result := uploadOnePartFile(t, true, mockGQL, storage.URL+"/expired")

	require.NoError(t, result.err)
	assert.Equal(t, []string{"/expired", "/new"}, storage.uploadedPaths())
	requests := mockGQL.AllRequests()
	require.Len(t, requests, 2)
	gqlmock.AssertVariables(t,
		requests[0],
		gqlmock.GQLVar("artifactID", gomock.Eq("artifact-id")),
		gqlmock.GQLVar("storagePath", gomock.Eq("wandb_artifacts/1/2/abc")),
		gqlmock.GQLVar("uploadID", gomock.Eq("upload-id")),
		gqlmock.GQLVar("uploadParts", gomock.Eq([]any{map[string]any{
			"partNumber": float64(1),
			"hexMD5":     "0123456789abcdef0123456789abcdef",
		}})))
	gqlmock.AssertVariables(t,
		requests[1],
		gqlmock.GQLVar("completedParts", gomock.Eq([]any{map[string]any{
			"partNumber": float64(1),
			"hexMD5":     "etag-of-/new",
		}})))
}

func TestUploadMultipart_NoNewURLWhenServerCannotRefresh(t *testing.T) {
	storage := newPartStorage(t)
	mockGQL := gqlmock.NewMockClient()

	result := uploadOnePartFile(t, false, mockGQL, storage.URL+"/expired")

	assert.ErrorContains(t, result.err, "403 Forbidden")
	assert.Equal(t, []string{"/expired"}, storage.uploadedPaths())
	assert.Empty(t, mockGQL.AllRequests())
}

func TestUploadMultipart_FailsWhenRefreshFails(t *testing.T) {
	storage := newPartStorage(t)
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchWithError(
		gqlmock.WithOpName("RefreshArtifactMultipartUploadURLs"),
		errors.New("refresh failed"),
	)

	result := uploadOnePartFile(t, true, mockGQL, storage.URL+"/expired")

	assert.ErrorContains(t, result.err, "403 Forbidden")
	assert.ErrorContains(t, result.err, "refresh failed")
	assert.Equal(t, []string{"/expired"}, storage.uploadedPaths())
}

func TestUploadMultipart_FailsWhenRefreshReturnsNoURL(t *testing.T) {
	storage := newPartStorage(t)
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("RefreshArtifactMultipartUploadURLs"),
		`{"refreshArtifactMultipartUploadURLs": null}`,
	)

	result := uploadOnePartFile(t, true, mockGQL, storage.URL+"/expired")

	assert.ErrorContains(t, result.err, "server did not return one upload URL")
	assert.Equal(t, []string{"/expired"}, storage.uploadedPaths())
}
