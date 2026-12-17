package runsync_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/runsync"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestSyncUploadsAndKeepsOfflineMedia(t *testing.T) {
	settings := runsync.MakeSyncSettings(&spb.Settings{
		XOffline:               wrapperspb.Bool(true),
		DeleteMediaAfterUpload: wrapperspb.Bool(true),
	}, filepath.Join(t.TempDir(), "run.wandb"))

	assert.False(t, settings.IsOffline())
	assert.False(t, settings.IsDeleteMediaAfterUpload())
}
