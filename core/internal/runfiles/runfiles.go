// Package runfiles deals with the saved files of a W&B run.
//
// This includes files saved via `wandb.save(...)` and internally created
// files. It's separate from "artifacts", which is a newer model and exists
// in parallel to this.
package runfiles

import (
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/google/wire"

	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/paths"
	"github.com/wandb/wandb/core/internal/runhandle"
	"github.com/wandb/wandb/core/internal/runwork"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/watcher"
	"github.com/wandb/wandb/core/internal/wboperation"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// UploaderProviders binds UploaderFactory.
var UploaderProviders = wire.NewSet(
	wire.Struct(new(UploaderFactory), "*"),
)

// Uploader uploads the files in a run's files directory.
type Uploader interface {
	// Process handles a file save record from a client.
	Process(record *spb.FilesRecord)

	// UploadNow asynchronously uploads a run file.
	//
	// The path is relative to the run's file directory.
	UploadNow(path paths.RelativePath, category filetransfer.RunFileKind)

	// UploadAtEnd marks a file to be uploaded at the end of the run.
	//
	// The path is relative to the run's file directory.
	UploadAtEnd(path paths.RelativePath, category filetransfer.RunFileKind)

	// KeepLocal exempts a run-relative path from after-upload cleanup without
	// scheduling an upload.
	KeepLocal(path paths.RelativePath)

	// UploadRemaining asynchronously uploads all files that should be
	// uploaded at the end of the run.
	UploadRemaining()

	// Finish waits for uploads to finish and queues their filestream updates.
	// After this, only WaitForCleanup may be called.
	Finish()

	// WaitForCleanup waits for local cleanup of acknowledged uploads.
	// Call it after Finish and after draining filestream: acknowledgments
	// can arrive until filestream finishes.
	WaitForCleanup()
}

// UploaderTesting has additional test-only Uploader methods.
type UploaderTesting interface {
	// FlushSchedulingForTest blocks until all requested uploads are scheduled.
	//
	// If no more Process / Upload methods are invoked and no upload tasks
	// complete after this method, then no more upload tasks will be created.
	FlushSchedulingForTest()
}

// UploaderFactory constructs Uploader instances.
type UploaderFactory struct {
	FileTransfer filetransfer.FileTransferManager
	FileWatcher  watcher.Watcher
	GraphQL      graphql.Client
	Logger       *observability.CoreLogger
	Operations   *wboperation.WandbOperations
	RunHandle    *runhandle.RunHandle
	Settings     *settings.Settings
}

// New returns a new Uploader.
//
// batchDelay is how long to wait to batch upload operations. Uploads scheduled
// within this duration of each other are combined into a single GraphQL call.
// It also affects how often "live" files are reuploaded.
func (f *UploaderFactory) New(
	batchDelay time.Duration,
	extraWork runwork.ExtraWork,
	fileStream filestream.FileStream,
) Uploader {
	return newUploader(f, batchDelay, extraWork, fileStream)
}
