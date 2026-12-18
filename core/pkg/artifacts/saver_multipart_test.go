package artifacts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

// partStorage rejects PUTs to /expired with 403 and returns a distinct
// ETag for each successful path.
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
			_, _ = io.Copy(io.Discard, r.Body)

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
	return slices.Clone(s.paths)
}

// uploadTestParts uploads one part per URL. Each synthetic MD5 encodes
// the part number so tests can tell which part the SDK asked to refresh.
func uploadTestParts(
	t *testing.T,
	supportsRefresh bool,
	mockGQL *gqlmock.MockClient,
	initialURLs ...string,
) uploadResult {
	t.Helper()

	// Use a sparse file with a one-byte final part.
	path := filepath.Join(t.TempDir(), "big.bin")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	size := int64(len(initialURLs)-1)*S3DefaultChunkSize + 1
	require.NoError(t, os.Truncate(path, size))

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
		ctx:                               context.Background(),
		logger:                            logger,
		graphqlClient:                     mockGQL,
		fileTransferManager:               transferManager,
		serverSupportsMultipartURLRefresh: supportsRefresh,
	}

	storagePath := "wandb_artifacts/1/2/abc"
	singleUploadURL := "unused"
	fileInfo := serverFileResponse{
		name:              "big.bin",
		birthArtifactID:   "birth-artifact-id",
		pendingArtifactID: "pending-artifact-id",
		uploadUrl:         &singleUploadURL,
		uploadID:          "upload-id",
		storagePath:       &storagePath,
	}
	fileInfo.multipartUploadInfo = make(multipartUploadInfo, len(initialURLs))
	parts := make([]gql.UploadPartsInput, len(initialURLs))
	for i, initialURL := range initialURLs {
		partNumber := int64(i + 1)
		fileInfo.multipartUploadInfo[i].PartNumber = partNumber
		fileInfo.multipartUploadInfo[i].UploadUrl = initialURL
		parts[i] = gql.UploadPartsInput{
			PartNumber: partNumber,
			HexMD5:     fmt.Sprintf("%032d", partNumber),
		}
	}

	return saver.uploadMultipart(path, fileInfo, parts)
}

func TestUploadMultipart_RetriesOnlyTheRejectedPart(t *testing.T) {
	storage := newPartStorage(t)
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("RefreshArtifactMultipartUploadURLs"),
		`{"refreshArtifactMultipartUploadURLs": {"uploadUrlParts": [
			{"partNumber": 2, "uploadUrl": "`+storage.URL+`/new"}
		]}}`,
	)
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("CompleteMultipartUploadArtifact"),
		`{"completeMultipartUploadArtifact": {"digest": "digest"}}`,
	)

	result := uploadTestParts(t, true, mockGQL,
		storage.URL+"/part1", storage.URL+"/expired")

	require.NoError(t, result.err)
	assert.ElementsMatch(t,
		[]string{"/part1", "/expired", "/new"}, storage.uploadedPaths())
	requests := mockGQL.AllRequests()
	require.Len(t, requests, 2)
	gqlmock.AssertVariables(t,
		requests[0],
		gqlmock.GQLVar("artifactID", gomock.Eq("pending-artifact-id")),
		gqlmock.GQLVar("storagePath", gomock.Eq("wandb_artifacts/1/2/abc")),
		gqlmock.GQLVar("uploadID", gomock.Eq("upload-id")),
		gqlmock.GQLVar("uploadParts", gomock.Eq([]any{map[string]any{
			"partNumber": float64(2),
			"hexMD5":     "00000000000000000000000000000002",
		}})))
	gqlmock.AssertVariables(t,
		requests[1],
		gqlmock.GQLVar("artifactID", gomock.Eq("birth-artifact-id")),
		gqlmock.GQLVar("uploadID", gomock.Eq("upload-id")),
		gqlmock.GQLVar("completedParts", gomock.Eq([]any{
			map[string]any{"partNumber": float64(1), "hexMD5": "etag-of-/part1"},
			map[string]any{"partNumber": float64(2), "hexMD5": "etag-of-/new"},
		})))
}

func TestUploadMultipart_NoNewURLWhenServerCannotRefresh(t *testing.T) {
	storage := newPartStorage(t)
	mockGQL := gqlmock.NewMockClient()

	result := uploadTestParts(t, false, mockGQL, storage.URL+"/expired")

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

	result := uploadTestParts(t, true, mockGQL, storage.URL+"/expired")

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

	result := uploadTestParts(t, true, mockGQL, storage.URL+"/expired")

	assert.ErrorContains(t, result.err, "server did not return one upload URL")
	assert.Equal(t, []string{"/expired"}, storage.uploadedPaths())
}
