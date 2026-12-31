//go:build wandb_no_cloud_references

package filetransfer_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/observabilitytest"
)

func TestCloudReferencesUnavailable(t *testing.T) {
	transfers := filetransfer.NewFileTransfers(
		nil,
		observabilitytest.NewTestLogger(t),
		filetransfer.NewFileTransferStats(),
	)
	for _, ref := range []string{
		"s3://bucket/key",
		"gs://bucket/key",
		"https://account.blob.core.windows.net/container/key",
	} {
		task := filetransfer.ReferenceArtifactDownloadTask{Reference: ref}
		require.ErrorContains(
			t,
			task.Execute(transfers),
			"without cloud artifact reference support",
		)
	}
}

func TestAzureRunFileUploadWithoutCloudReferences(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, "contents", string(body))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(path, []byte("contents"), 0o600))
	task := filetransfer.DefaultUploadTask{
		Path:    path,
		Url:     srv.URL + "/container/key",
		Headers: http.Header{"X-Ms-Blob-Type": {"BlockBlob"}},
	}
	transfers := filetransfer.NewFileTransfers(
		nil,
		observabilitytest.NewTestLogger(t),
		filetransfer.NewFileTransferStats(),
	)
	require.NoError(t, task.Execute(transfers))
	require.NotNil(t, task.Response)
}
