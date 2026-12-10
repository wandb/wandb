package parquet_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/runhistoryreader/parquet"
)

func TestDownloadRunHistoryFile_InterruptedLeavesNoFile(t *testing.T) {
	// The connection closes before the body is complete.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "10")
		_, _ = w.Write([]byte("par"))
	}))
	defer server.Close()
	dir := t.TempDir()
	client := retryablehttp.NewClient()
	client.Logger = nil

	err := parquet.DownloadRunHistoryFile(
		t.Context(), client, server.URL, filepath.Join(dir, "run.runhistory.parquet"))

	require.Error(t, err)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
