package runsync

import (
	"path/filepath"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// MakeSyncSettings creates the settings for syncing a run.
//
// Settings are not stored in the transaction log, but some settings are
// important for correctly interpreting it, such as files_dir which is the
// base path for the relative file paths in the transaction log.
func MakeSyncSettings(
	globalSettings *spb.Settings,
	wandbFile string,
) *settings.Settings {
	syncSettings := proto.CloneOf(globalSettings)

	// For telemetry. We allow overriding this with an environment variable.
	if syncSettings.XApplication.GetValue() == "" {
		syncSettings.XApplication = wrapperspb.String("wandb-sync")
	}

	// Sync uploads online but must preserve local media for future replays.
	syncSettings.XOffline = nil
	syncSettings.DeleteMediaAfterUpload = nil

	syncSettings.FinishTimeout = nil
	syncSettings.InitTimeout = nil

	// This determines files_dir.
	syncSettings.SyncDir = wrapperspb.String(filepath.Dir(wandbFile))

	return settings.From(syncSettings)
}
