package runsync_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filetransfertest"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/runfilestest"
	"github.com/wandb/wandb/core/internal/runsync"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestSyncUploadsAndKeepsOfflineMedia(t *testing.T) {
	settings := runsync.MakeSyncSettings(&spb.Settings{
		XOffline:               wrapperspb.Bool(true),
		DeleteMediaAfterUpload: wrapperspb.Bool(true),
	}, filepath.Join(t.TempDir(), "run.wandb"))
	const name = "media/image.png"
	path := filepath.Join(settings.GetFilesDir(), name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("image"), 0o600))

	client := gqlmock.NewMockClient()
	client.StubMatchOnce(gqlmock.WithOpName("CreateRunFiles"), `{
		"createRunFiles": {"files": [{"name": "media/image.png", "uploadUrl": "url"}]}
	}`)
	transfers := filetransfertest.NewFakeFileTransferManager()
	transfers.ShouldCompleteImmediately = true
	uploader := runfilestest.WithTestDefaults(t, runfilestest.Params{
		Settings:     settings,
		GraphQL:      client,
		FileTransfer: transfers,
	})
	uploader.Process(&spb.FilesRecord{Files: []*spb.FilesItem{{
		Path:              name,
		Policy:            spb.FilesItem_NOW,
		DeleteAfterUpload: true,
	}}})
	uploader.Finish()

	assert.Len(t, transfers.Tasks(), 1)
	assert.FileExists(t, path)
}
