//go:build wireinject

package stream

import (
	"log/slog"

	"github.com/google/wire"
	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/mailbox"
	"github.com/wandb/wandb/core/internal/monitor"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runfiles"
	"github.com/wandb/wandb/core/internal/runhandle"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/sharedmode"
	"github.com/wandb/wandb/core/internal/systemmetrics"
	"github.com/wandb/wandb/core/internal/tensorboard"
	"github.com/wandb/wandb/core/internal/watcher"
	"github.com/wandb/wandb/core/internal/wboperation"
)

// InjectStream returns a new Stream.
func InjectStream(
	commit GitCommitHash,
	symonResourceManager *monitor.SymonResourceManager,
	debugCorePath DebugCorePath,
	logLevel slog.Level,
	settings *settings.Settings,
	filter systemmetrics.Filter,
) *Stream {
	wire.Build(streamProviders)
	return &Stream{}
}

var streamProviders = wire.NewSet(
	NewStream,
	wire.Bind(new(api.Peeker), new(*observability.Peeker)),
	wire.Struct(new(observability.Peeker)),
	BaseURLFromSettings,
	CredentialsFromSettings,
	featurechecker.New,
	filestream.FileStreamProviders,
	fileStreamStatsProviders,
	filetransfer.NewFileTransferStats,
	flowControlProviders,
	handlerProviders,
	mailbox.New,
	monitor.SystemMonitorProviders,
	NewFileTransferManager,
	NewGraphQLClient,
	provideFileWatcher,
	providePrinter,
	RecordParserProviders,
	runfiles.UploaderProviders,
	runhandle.New,
	SenderProviders,
	sharedmode.RandomClientID,
	streamLoggerProviders,
	tensorboard.TBHandlerProviders,
	wboperation.NewOperations,
	WriterProviders,
)

func providePrinter() *observability.Printer {
	return observability.NewPrinter(printerBufferSize)
}

func provideFileWatcher(logger *observability.CoreLogger) watcher.Watcher {
	return watcher.New(watcher.Params{Logger: logger})
}
