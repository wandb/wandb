package stream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/google/wire"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/evaltables"
	"github.com/wandb/wandb/core/internal/featurechecker"
	fs "github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/mailbox"
	"github.com/wandb/wandb/core/internal/metricruntime"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/paths"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runbranch"
	"github.com/wandb/wandb/core/internal/runconsolelogs"
	"github.com/wandb/wandb/core/internal/runfiles"
	"github.com/wandb/wandb/core/internal/runhandle"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/runmetric"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/runupserter"
	"github.com/wandb/wandb/core/internal/runwork"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/sharedmode"
	"github.com/wandb/wandb/core/internal/watcher"
	"github.com/wandb/wandb/core/internal/wboperation"
	"github.com/wandb/wandb/core/pkg/artifacts"
	"github.com/wandb/wandb/core/pkg/launch"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

var stepMetric = pathtree.PathOf("_step")

var SenderProviders = wire.NewSet(
	wire.Struct(new(SenderFactory), "*"),
)

// SenderFactory constructs a Sender.
type SenderFactory struct {
	BaseURL                 api.WBBaseURL
	ClientID                sharedmode.ClientID
	CredentialProvider      api.CredentialProvider
	Logger                  *observability.CoreLogger
	Operations              *wboperation.WandbOperations
	Settings                *settings.Settings
	FeatureProvider         *featurechecker.FeatureProvider
	FileStreamFactory       *fs.FileStreamFactory
	FileTransferManager     filetransfer.FileTransferManager
	FileTransferStats       filetransfer.FileTransferStats
	FileWatcher             watcher.Watcher
	RunfilesUploaderFactory *runfiles.UploaderFactory
	GraphqlClient           graphql.Client
	Peeker                  *observability.Peeker
	Printer                 *observability.Printer
	RunHandle               *runhandle.RunHandle
	Mailbox                 *mailbox.Mailbox
	Stats                   *filestreamstats.Stats
}

// Sender performs blocking operations to process Work, such as uploading data.
type Sender struct {
	// mu is a coarse mutex for accessing non-threadsafe Sender state.
	//
	// It is locked while processing a Record and at specific times during
	// the finishRun goroutine to guard anything that's not threadsafe.
	mu sync.Mutex

	// runWork is the run's channel of records
	runWork runwork.RunWork

	// logger is the logger for the sender
	logger *observability.CoreLogger

	operations *wboperation.WandbOperations

	// receivedExitCh is closed once the Sender receives an Exit record.
	receivedExitCh chan struct{}

	// fileStreamStart tracks the goroutine that starts the FileStream
	// once the run is initialized.
	fileStreamStart sync.WaitGroup

	// settings is the settings for the sender
	settings *settings.Settings

	// graphqlClient makes GraphQL requests to the backend.
	//
	// It is nil in offline mode.
	graphqlClient graphql.Client

	// fileStream uploads data to the backend.
	//
	// It is nil in offline mode.
	fileStream fs.FileStream

	// fileTransferManager uploads and downloads files.
	//
	// It is nil in offline mode.
	fileTransferManager filetransfer.FileTransferManager

	// fileTransferStats tracks file upload progress
	fileTransferStats filetransfer.FileTransferStats

	// fileWatcher notifies when files in the file system are changed
	fileWatcher watcher.Watcher

	// runfilesUploader uploads a run's files, implementing `run.save()`.
	//
	// It is nil in offline mode.
	runfilesUploader runfiles.Uploader

	// artifactsSaver manages artifact uploads
	artifactsSaver *artifacts.ArtifactSaveManager

	// artifactWG is a wait group for artifact-related goroutines
	artifactWG sync.WaitGroup

	// evalTableUploader uploads EvalTables to CES.
	//
	// It is nil in offline mode.
	evalTableUploader *evaltables.Uploader

	// evalTableWG is a wait group for EvalTable upload goroutines.
	evalTableWG sync.WaitGroup

	// evalTablesCESEnabled reports whether the server supports CES EvalTables.
	evalTablesCESEnabled func() bool

	// runHandle is parts of the Stream initialized after the first RunRecord
	runHandle *runhandle.RunHandle

	// runSummary is the full summary for the run
	runSummary *runsummary.RunSummary

	// metricHandler tracks metric customizations set by `define_metric()`.
	metricHandler *runmetric.MetricHandler

	// stepTracker assigns increasing _step values and updates summary _step.
	stepTracker *HistoryStepTracker

	// runHistorySampler tracks samples of all metrics in the run's history.
	//
	// This is used to display the sparkline in the terminal at the end of
	// the run.
	runHistorySampler *runhistory.RunHistorySampler

	// jobBuilder creates "jobs" from the run, which allow users to re-run it
	// with different configurations.
	//
	// It is nil when offline or if job creation is disabled.
	jobBuilder *launch.JobBuilder

	// networkPeeker is a helper for peeking into network responses
	networkPeeker *observability.Peeker

	// printer sends messages to display in the run's terminal.
	printer *observability.Printer

	// mailbox is used to store cancel functions for each mailbox slot
	mailbox *mailbox.Mailbox

	// consoleLogsSender uploads captured console output.
	consoleLogsSender *runconsolelogs.Sender

	// stats measures the cost of the upload pipeline. It may be nil.
	stats *filestreamstats.Stats
}

// New returns a new Sender.
func (f *SenderFactory) New(runWork runwork.RunWork) *Sender {
	var fileStream fs.FileStream
	if !f.Settings.IsOffline() {
		fileStream = NewFileStream(
			runWork,
			f.FileStreamFactory,
			f.BaseURL,
			f.ClientID,
			f.CredentialProvider,
			f.Logger,
			f.Peeker,
			f.Settings,
		)
	}
	return f.NewWithFileStream(runWork, fileStream)
}

// NewWithFileStream returns a new Sender that uses the given FileStream.
//
// Tests use this to inject a fake FileStream. Production code should use New.
func (f *SenderFactory) NewWithFileStream(
	runWork runwork.RunWork,
	fileStream fs.FileStream,
) *Sender {
	var runfilesUploader runfiles.Uploader
	if !f.Settings.IsOffline() {
		runfilesUploader = f.RunfilesUploaderFactory.New(
			/*batchDelay=*/ 5*time.Second,
			runWork,
			fileStream,
		)
	}

	// Resolve server feature flags lazily, off the connection's request loop.
	//
	// SenderFactory.New runs synchronously in that loop (via handleInformInit),
	// so querying features here would block the loop on a network round-trip.
	featureCtx := runWork.BeforeEndCtx()
	structuredConsoleLogs := sync.OnceValue(func() bool {
		return f.FeatureProvider.Enabled(
			featureCtx,
			spb.ServerFeature_STRUCTURED_CONSOLE_LOGS,
		)
	})
	useArtifactProjectEntityInfo := sync.OnceValue(func() bool {
		return f.FeatureProvider.Enabled(
			featureCtx,
			spb.ServerFeature_USE_ARTIFACT_WITH_ENTITY_AND_PROJECT_INFORMATION,
		)
	})
	serverProvidesArtifactDigestAlgorithm := sync.OnceValue(func() bool {
		return f.FeatureProvider.Enabled(
			featureCtx,
			spb.ServerFeature_ARTIFACT_DIGEST_ALGORITHM,
		)
	})
	evalTablesCESEnabled := sync.OnceValue(func() bool {
		return f.FeatureProvider.Enabled(
			featureCtx,
			spb.ServerFeature_EVAL_TABLES_CES,
		)
	})

	consoleLogsSenderParams := runconsolelogs.Params{
		FilesDir:              f.Settings.GetFilesDir(),
		EnableCapture:         f.Settings.IsConsoleCaptureEnabled(),
		Logger:                f.Logger,
		FileStreamOrNil:       fileStream,
		Label:                 f.Settings.GetLabel(),
		RunfilesUploaderOrNil: runfilesUploader,
		Multipart:             f.Settings.IsConsoleMultipart(),
		ChunkMaxBytes:         f.Settings.GetConsoleChunkMaxBytes(),
		ChunkMaxSeconds:       f.Settings.GetConsoleChunkMaxSeconds(),
		Structured:            structuredConsoleLogs,
	}

	s := &Sender{
		runWork:             runWork,
		logger:              f.Logger,
		operations:          f.Operations,
		receivedExitCh:      make(chan struct{}),
		settings:            f.Settings,
		fileStream:          fileStream,
		fileTransferManager: f.FileTransferManager,
		fileTransferStats:   f.FileTransferStats,
		fileWatcher:         f.FileWatcher,
		runfilesUploader:    runfilesUploader,
		artifactsSaver: artifacts.NewArtifactSaveManager(
			f.Logger,
			f.FileStreamFactory.Printer,
			f.GraphqlClient,
			f.FileTransferManager,
			useArtifactProjectEntityInfo,
			serverProvidesArtifactDigestAlgorithm,
		),
		networkPeeker:     f.Peeker,
		printer:           f.Printer,
		graphqlClient:     f.GraphqlClient,
		mailbox:           f.Mailbox,
		runHandle:         f.RunHandle,
		runSummary:        runsummary.New(),
		metricHandler:     runmetric.New(),
		stepTracker:       NewHistoryStepTracker(f.Logger),
		runHistorySampler: runhistory.NewRunHistorySampler(),
		consoleLogsSender: runconsolelogs.New(consoleLogsSenderParams),
		stats:             f.Stats,

		evalTablesCESEnabled: evalTablesCESEnabled,
	}

	if !s.settings.IsOffline() {
		s.evalTableUploader = evaltables.NewUploader(evaltables.UploaderParams{
			CredentialProvider: f.CredentialProvider,
			GraphqlClient:      f.GraphqlClient,
			Logger:             f.Logger,
			Settings:           f.Settings,
		})
	}

	if !s.settings.IsOffline() && !s.settings.IsJobCreationDisabled() {
		s.jobBuilder = launch.NewJobBuilder(s.settings, s.logger, false)
	}

	return s
}

// Do processes all work on the input channel.
func (s *Sender) Do(allWork <-chan runwork.Work) {
	defer s.logger.Reraise("stream")
	s.logger.Info("sender: started")

	s.startFileStreamAfterRunInit()

	hangDetectionInChan := make(chan runwork.Work, 32)
	hangDetectionOutChan := make(chan struct{}, 32)
	go s.warnOnLongOperations(hangDetectionInChan, hangDetectionOutChan)

	for work := range allWork {
		hangDetectionInChan <- work

		s.logger.Debug("sender: got work", "work", work)

		s.mu.Lock()
		work.Process(s.sendRecord)
		s.mu.Unlock()

		hangDetectionOutChan <- struct{}{}
	}

	close(hangDetectionInChan)
	close(hangDetectionOutChan)

	s.fileStreamStart.Wait()

	s.logger.Info("sender: closed")
}

// warnOnLongOperations logs a warning for each message received
// on the first channel for which no message is received on the second
// channel within some time.
func (s *Sender) warnOnLongOperations(
	hangDetectionInChan <-chan runwork.Work,
	hangDetectionOutChan <-chan struct{},
) {
outerLoop:
	for work := range hangDetectionInChan {
		start := time.Now()

		for i := 0; ; i++ {
			select {
			case <-hangDetectionOutChan:
				if i > 0 {
					s.logger.CaptureInfo(
						"sender: succeeded after taking longer than expected",
						"seconds", time.Since(start).Seconds(),
						"work", work.DebugInfo(),
					)
				}

				continue outerLoop

			case <-time.After(10 * time.Minute):
				if i < 6 {
					s.logger.CaptureWarn(
						"sender: taking a long time",
						"seconds", time.Since(start).Seconds(),
						"work", work.DebugInfo(),
					)
				}
			}
		}
	}
}

// respond responds with a "Response" proto.
func (s *Sender) respond(
	request *runwork.Request,
	response *spb.Response,
) {
	request.Respond(&spb.ServerResponse{
		ServerResponseType: &spb.ServerResponse_ResultCommunicate{
			ResultCommunicate: &spb.Result{
				ResultType: &spb.Result_Response{
					Response: response,
				},
			},
		},
	})
}

func (s *Sender) SendRecord(record *spb.Record, request *runwork.Request) {
	// this is for testing purposes only yet
	s.sendRecord(record, request)
}

// sendRecord sends a record
//
//gocyclo:ignore
func (s *Sender) sendRecord(record *spb.Record, request *runwork.Request) {
	switch x := record.RecordType.(type) {
	case *spb.Record_Header:
		// no-op
	case *spb.Record_Footer:
		// no-op
	case *spb.Record_Final:
		// no-op
	case *spb.Record_Exit:
		s.sendExit(x.Exit, request)
	case *spb.Record_Alert:
		s.sendAlert(record, x.Alert)
	case *spb.Record_Metric:
		s.sendMetric(record, x.Metric)
	case *spb.Record_Files:
		s.sendFiles(record, x.Files)
	case *spb.Record_History:
		s.sendHistory(x.History)
	case *spb.Record_Summary:
		s.sendSummary(record, x.Summary)
	case *spb.Record_Config:
		s.sendConfig(record, x.Config)
	case *spb.Record_Stats:
		s.sendSystemMetrics(x.Stats)
	case *spb.Record_OutputRaw:
		s.sendOutputRaw(record, x.OutputRaw)
	case *spb.Record_OutputLogger:
		s.sendOutputLogger(record, x.OutputLogger)
	case *spb.Record_Output:
		s.sendOutput(record, x.Output)
	case *spb.Record_Telemetry:
		s.sendTelemetry(record, x.Telemetry)
	case *spb.Record_Environment:
		s.sendEnvironment(x.Environment)
	case *spb.Record_Preempting:
		s.sendPreempting(x.Preempting)
	case *spb.Record_Request:
		s.sendRequest(record, x.Request, request)
	case *spb.Record_UseArtifact:
		s.sendUseArtifact(record)
	case *spb.Record_Artifact:
		s.sendArtifact(record, x.Artifact)
	case *spb.Record_EvalTable:
		s.sendEvalTable(x.EvalTable)
	case nil:
		s.logger.CaptureFatalAndPanic(
			"stream",
			fmt.Errorf(
				"sender: sendRecord: nil RecordType, number %d",
				record.GetNum(),
			),
		)
	default:
		s.logger.CaptureFatalAndPanic(
			"stream",
			fmt.Errorf(
				"sender: sendRecord: unexpected type %T, number %d",
				x,
				record.GetNum(),
			),
		)
	}
}

// sendRequest sends a request
func (s *Sender) sendRequest(
	record *spb.Record,
	requestRecord *spb.Request,
	request *runwork.Request,
) {
	switch x := requestRecord.RequestType.(type) {
	// These requests were removed from the client, so we don't need to
	// handle them. Keep for now, remove in the future:
	case *spb.Request_ServerInfo:
	case *spb.Request_CheckVersion:

	case *spb.Request_NetworkStatus:
		s.sendRequestNetworkStatus(x.NetworkStatus, request)

	case *spb.Request_SampledHistory:
		s.sendRequestSampledHistory(x.SampledHistory, request)

	case *spb.Request_LogArtifact:
		s.sendRequestLogArtifact(x.LogArtifact, request)
	case *spb.Request_LinkArtifact:
		s.sendLinkArtifact(x.LinkArtifact, request)
	case *spb.Request_DownloadArtifact:
		s.sendRequestDownloadArtifact(x.DownloadArtifact, request)

	case *spb.Request_UploadEvalTable:
		s.sendRequestUploadEvalTable(x.UploadEvalTable, request)

	case *spb.Request_SenderRead:
		// TODO: implement this

	case *spb.Request_StopStatus:
		s.sendRequestStopStatus(request)
	case *spb.Request_JobInput:
		s.sendRequestJobInput(x.JobInput)

	case nil:
		s.logger.CaptureFatalAndPanic(
			"stream",
			errors.New("sender: sendRequest: nil RequestType"),
		)
	default:
		s.logger.CaptureFatalAndPanic(
			"stream",
			fmt.Errorf("sender: sendRequest: unexpected type %T", x),
		)
	}
}

// startFileStreamAfterRunInit schedules a goroutine that waits for the run
// to finish initializing, then calls FileStream.Start().
//
// The goroutine returns early if the exit record is received before the run
// initializes.
func (s *Sender) startFileStreamAfterRunInit() {
	if s.fileStream == nil {
		return
	}

	s.fileStreamStart.Go(func() {
		defer s.logger.Reraise("stream")

		select {
		case <-s.receivedExitCh:
			return
		case <-s.runHandle.ReadyOrFailed():
		}

		upserter, err := s.runHandle.Upserter()
		if err != nil {
			s.logger.Error(
				fmt.Sprintf("sender: startFileStreamAfterRunInit: %v", err))
			return
		}

		runPath := upserter.RunPath()

		s.fileStream.Start(
			runPath.Entity,
			runPath.Project,
			runPath.RunID,
			upserter.SegmentID(),
			upserter.FileStreamOffsets(),
		)
	})
}

func (s *Sender) sendRequestNetworkStatus(
	_ *spb.NetworkStatusRequest,
	request *runwork.Request,
) {
	response := s.networkPeeker.Read()

	s.respond(request,
		&spb.Response{
			ResponseType: &spb.Response_NetworkStatusResponse{
				NetworkStatusResponse: &spb.NetworkStatusResponse{
					NetworkResponses: response,
				},
			},
		},
	)
}

func (s *Sender) sendRequestSampledHistory(
	record *spb.SampledHistoryRequest,
	request *runwork.Request,
) {
	s.respond(request, &spb.Response{
		ResponseType: &spb.Response_SampledHistoryResponse{
			SampledHistoryResponse: &spb.SampledHistoryResponse{
				Item: s.runHistorySampler.Get(),
			},
		},
	})
}

func (s *Sender) sendJobFlush(upserter *runupserter.RunUpserter) {
	if s.jobBuilder == nil {
		return
	}

	output := s.runSummary.ToNestedMaps()

	op := s.operations.New("saving job artifact")
	defer op.Finish()

	artifact, err := s.jobBuilder.Build(
		op.Context(s.runWork.BeforeEndCtx()),
		s.graphqlClient,
		upserter.ConfigMap(),
		upserter.RunPath(),
		output,
	)
	if err != nil {
		s.logger.Error(
			"sender: sendDefer: failed to build job artifact", "error", err,
		)
		return
	}
	if artifact == nil {
		s.logger.Info("sender: sendDefer: no job artifact to save")
		return
	}

	result := <-s.artifactsSaver.Save(
		op.Context(s.runWork.BeforeEndCtx()),
		artifact,
		0,
		"",
	)
	if result.Err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: failed to save job artifact: %v", result.Err),
		)
	}
}

// startFinishRun flushes all asynchronous work and shuts down all subcomponents
// at the end of a run.
//
// Everything happens in a separate goroutine during which the Sender
// continues to process incoming work.
func (s *Sender) startFinishRun(
	exitRecord *spb.RunExitRecord,
	exitRequest *runwork.Request,
) {
	go func() {
		defer s.logger.Reraise("stream")
		s.finishRunSync(exitRecord, exitRequest)
	}()
}

// finishRunSync implements the startFinishRun goroutine.
//
// Subcomponents (such as the console logs sender, run files uploader and
// FileStream) may depend on each other, so this method shuts down data
// producers before consumers.
//
// This starts after an Exit record is received, after which no more
// run-modifying records can be generated. Requests may still be processed.
//
// At the end, a response is sent to the exitRequest (if any).
//
// If the exit request is cancelled, the run is aborted.
func (s *Sender) finishRunSync(
	exitRecord *spb.RunExitRecord,
	exitRequest *runwork.Request,
) {
	// NOTE: Using an atomic because timeout callback runs in a goroutine.
	// It's possible we say we timed out when all data uploaded successfully
	// if it got really close to the timeout, but that's OK.
	var timedOut atomic.Bool
	s.stats.StartFinish()

	defer func() {
		s.respondExit(exitRequest, timedOut.Load())
	}()

	// Abort upload operations after a timeout, if configured.
	if timeout := s.settings.GetFinishTimeout(); timeout > 0 {
		cancelTimeout := time.AfterFunc(
			timeout,
			func() {
				s.printer.Errorf("Timed out finishing run.")
				timedOut.Store(true)
				s.runWork.Abort()
			},
		)
		defer cancelTimeout.Stop()
	}

	// Abort upload operations if the Exit request is cancelled before
	// we can respond to it.
	//
	// The shutdown stages will all still happen, but faster.
	if exitRequest != nil {
		cancelAbortOnRequestFinish := context.AfterFunc(
			exitRequest.Context(),
			s.runWork.Abort,
		)
		defer cancelAbortOnRequestFinish()
	}

	// We may start to exit before receiving a run record, like when syncing
	// an empty file. If we did receive a run record, wait for initialization
	// to complete before continuing.
	var upserterOrNil *runupserter.RunUpserter
	if s.runHandle.BeganInit() {
		select {
		case <-s.runWork.BeforeEndCtx().Done():
		case <-s.runHandle.ReadyOrFailed():
		}

		upserterOrNil, _ = s.runHandle.Upserter()
	}

	// Finish uploading captured console logs.
	s.consoleLogsSender.Finish()

	// Finalize and upload the run's summary and config.
	s.mu.Lock()
	if upserterOrNil != nil {
		// Set the final _runtime summary based on the exit record.
		updates := metricruntime.SetInSummary(
			runsummary.NoUpdates(),
			metricruntime.FromExitRecord(
				upserterOrNil.StartRuntime(),
				exitRecord,
			))
		s.updateSummary(updates)

		s.uploadSummaryFile()
		upserterOrNil.Finish()
		s.uploadConfigFile(upserterOrNil)
	}
	s.mu.Unlock()

	// Wait for artifacts operations to complete here to detect
	// code artifacts, then upload the code (aka "job") artifact, if any.
	s.artifactWG.Wait()

	// Finish EvalTable uploads, which queue their media files for upload,
	// before uploading the remaining run files.
	s.evalTableWG.Wait()

	s.mu.Lock()
	if upserterOrNil != nil {
		s.sendJobFlush(upserterOrNil)
	}
	s.mu.Unlock()

	// Finish uploading non-artifact files.
	//
	// Order matters: we must stop watching files first, since that pushes
	// updates to the runfiles uploader. The uploader creates file upload
	// tasks, so it must be flushed before we close the file transfer
	// manager.
	s.fileWatcher.Finish()
	if s.fileTransferManager != nil {
		s.runfilesUploader.UploadRemaining()
		s.runfilesUploader.Finish()
		s.fileTransferManager.Close()
	}

	// Report the run's telemetry metrics.
	s.stats.RecordRun(context.Background())

	// Mark the run finished, after the FileStream has started.
	s.fileStreamStart.Wait()
	if s.fileStream != nil {
		if exitRecord.NotComplete || !s.settings.ShouldUpdateFinishState() {
			s.fileStream.FinishWithoutExit()
		} else {
			s.fileStream.FinishWithExit(exitRecord.ExitCode)
		}
	}
	s.stats.RecordFinish(context.Background())

	// Indicate that `run.finish()` is done.
	//
	// TODO: Remove this once deemed safe. It was used in the old code for
	// printing `run.finish()` progress, and it was necessary to "close"
	// the progress bar shown in Jupyter. Yes, that was the only purpose.
	s.fileTransferStats.SetDone()

	// Unblock any printer reads.
	s.printer.Close()
}

// respondExit constructs and sends a response to an exit request.
func (s *Sender) respondExit(
	exitRequest *runwork.Request,
	timedOut bool,
) {
	exitResponse := &spb.ServerResponse{
		ServerResponseType: &spb.ServerResponse_ResultCommunicate{
			ResultCommunicate: &spb.Result{
				ResultType: &spb.Result_ExitResult{
					ExitResult: &spb.RunExitResult{
						TimedOut: timedOut,
					},
				},
			},
		},
	}

	exitRequest.Respond(exitResponse)
}

func (s *Sender) sendTelemetry(_ *spb.Record, telemetry *spb.TelemetryRecord) {
	if s.settings.IsOffline() {
		return
	}

	upserter, ok := s.mustInitialize("sendTelemetry")
	if !ok {
		return
	}

	upserter.UpdateTelemetry(telemetry)
}

func (s *Sender) sendEnvironment(environment *spb.EnvironmentRecord) {
	if s.settings.IsOffline() {
		return
	}

	upserter, ok := s.mustInitialize("sendEnvironment")
	if !ok {
		return
	}

	upserter.UpdateEnvironment(environment)

	// TODO: only upload the wandb-metadata.json file if the server
	// does not understand environment info in the config.
	s.uploadMetadataFile(upserter)
}

func (s *Sender) uploadMetadataFile(upserter *runupserter.RunUpserter) {
	if s.runfilesUploader == nil {
		return
	}

	if !s.settings.IsPrimary() {
		return
	}

	environment, err := upserter.EnvironmentJSON()
	if err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf(
				"sender: failed to serialize run environment info: %v",
				err,
			),
		)
		return
	}

	if err := s.scheduleFileUpload(
		environment,
		MetaFileName,
		filetransfer.RunFileKindWandb,
	); err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf(
				"sender: failed to upload run's %s file: %v",
				MetaFileName,
				err,
			),
		)
	}
}

func (s *Sender) sendPreempting(record *spb.RunPreemptingRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendPreempting")
		return
	}

	if s.fileStream == nil {
		return
	}

	s.fileStream.StreamUpdate(&fs.PreemptingUpdate{Record: record})
}

func (s *Sender) sendLinkArtifact(
	msg *spb.LinkArtifactRequest,
	request *runwork.Request,
) {
	if s.settings.IsOffline() {
		request.WillNotRespond()
		return
	}

	var response spb.LinkArtifactResponse
	linker := artifacts.ArtifactLinker{
		Ctx:           s.runWork.BeforeEndCtx(),
		Logger:        s.logger,
		LinkArtifact:  msg,
		GraphqlClient: s.graphqlClient,
	}
	linkResponse, err := linker.Link()
	if err != nil {
		response.ErrorMessage = err.Error()
		s.logger.Error("sender: linkArtifact:", "error", err.Error())
	}

	if linkResponse != nil && linkResponse.LinkArtifact.VersionIndex != nil {
		v := int32(*linkResponse.LinkArtifact.VersionIndex)
		response.VersionIndex = &v
	} else {
		response.VersionIndex = nil
	}

	s.respond(request, &spb.Response{
		ResponseType: &spb.Response_LinkArtifactResponse{
			LinkArtifactResponse: &response,
		},
	})
}

func (s *Sender) sendUseArtifact(record *spb.Record) {
	if s.settings.IsOffline() {
		return
	}

	if s.jobBuilder == nil {
		s.logger.Warn("sender: sendUseArtifact: job builder disabled, skipping")
		return
	}

	s.jobBuilder.HandleUseArtifactRecord(record)
}

// sendHistory queues a history record for uploading to the server.
//
// If the history record does not contain a _step value, this method will
// auto-assign one. It will also update the run summary's _step value.
//
// In shared mode, the server assigns steps, so _step is left unset.
func (s *Sender) sendHistory(record *spb.HistoryRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendHistory")
		return
	}

	upserter, ok := s.mustInitialize("sendHistory")
	if !ok {
		return
	}

	// Measure re-reading the history items produced by the handler.
	ingestStart := time.Now()
	history := runhistory.New()
	var readCounts filestreamstats.HistoryReadCounts
	for _, item := range record.GetItem() {
		if err := history.SetFromRecord(item); err != nil {
			s.logger.CaptureError(
				"stream",
				fmt.Errorf("sender: failed to parse history item: %v", err),
				"key", item.GetKey(),
				"nested_key", item.GetNestedKey(),
			)
		} else {
			readCounts.Add(item)
		}
	}
	ingestDuration := time.Since(ingestStart)
	s.stats.RecordSegment(
		context.Background(),
		filestreamstats.SegmentUploadIngest,
		filestreamstats.StreamHistory,
		ingestDuration,
	)
	s.stats.RecordHistoryReads(
		context.Background(),
		filestreamstats.SegmentUploadIngest,
		readCounts,
	)

	s.runHistorySampler.SampleNext(history)

	summaryUpdates := runsummary.NoUpdates()

	if runtime := metricruntime.FromHistoryRecord(
		upserter.StartRuntime(),
		history,
		record,
	); runtime != -1 {
		metricruntime.SetInHistory(history, runtime)
		metricruntime.SetInSummary(summaryUpdates, runtime)
	}

	if !s.settings.IsSharedMode() {
		step := s.stepTracker.ApplyHistoryStep(
			upserter.StartingStep(),
			history,
		)
		summaryUpdates.SetFromHistory(stepMetric, step)
	}

	if s.fileStream != nil {
		s.fileStream.StreamUpdate(&fs.HistoryUpdate{
			Row: history,
			// Record the cell count as a denominator for other cost metrics.
			Cells: len(record.GetItem()),
		})
	}

	s.updateSummary(summaryUpdates)
}

func (s *Sender) sendSummary(_ *spb.Record, summary *spb.SummaryRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendSummary")
		return
	}

	updates, err := runsummary.FromProto(summary)
	if err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: error parsing summary: %v", err),
		)
		// Continue, partial success is possible.
	}

	// Always ignore the step and runtime summaries. The step can be derived
	// from history records, and the runtime from history and exit records.
	updates.Ignore(stepMetric)
	metricruntime.IgnoreInSummary(updates)

	s.updateSummary(updates)
}

// updateSummary applies updates to the run summary and streams them to
// the backend if we are online.
func (s *Sender) updateSummary(updates *runsummary.Updates) {
	updates.Apply(s.runSummary)
	if s.fileStream != nil {
		s.fileStream.StreamUpdate(&fs.SummaryUpdate{Updates: updates})
	}
}

func (s *Sender) uploadSummaryFile() {
	if s.runfilesUploader == nil {
		return
	}

	if !s.settings.IsPrimary() {
		return
	}

	summary, err := s.runSummary.Serialize()
	if err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: failed to serialize run summary: %v", err),
		)
		return
	}

	if err := s.scheduleFileUpload(
		summary,
		SummaryFileName,
		filetransfer.RunFileKindWandb,
	); err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: failed to upload run summary: %v", err),
		)
	}
}

func (s *Sender) uploadConfigFile(upserter *runupserter.RunUpserter) {
	if s.runfilesUploader == nil {
		return
	}

	if !s.settings.IsPrimary() {
		return
	}

	config, err := upserter.ConfigYAML()
	if err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: failed to serialize run config: %v", err),
		)
		return
	}

	if err := s.scheduleFileUpload(
		config,
		ConfigFileName,
		filetransfer.RunFileKindWandb,
	); err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: failed to upload run config: %v", err),
		)
	}
}

// scheduleFileUpload creates and uploads a run file.
//
// The file is created in the run's files directory and uploaded
// asynchronously.
func (s *Sender) scheduleFileUpload(
	content []byte,
	runPathStr string,
	fileKind filetransfer.RunFileKind,
) error {
	if s.runfilesUploader == nil {
		return errors.New("runfilesUploader is nil")
	}

	maybeRunPath, err := paths.Relative(runPathStr)
	if err != nil {
		return err
	}
	runPath := *maybeRunPath

	if err := os.WriteFile(
		filepath.Join(
			s.settings.GetFilesDir(),
			string(runPath),
		),
		content,
		0o644,
	); err != nil {
		return err
	}

	s.runfilesUploader.UploadNow(runPath, fileKind)
	return nil
}

// sendConfig updates the run's config and schedules an upload.
func (s *Sender) sendConfig(_ *spb.Record, configRecord *spb.ConfigRecord) {
	if s.settings.IsOffline() {
		return
	}

	upserter, ok := s.mustInitialize("sendConfig")
	if !ok {
		return
	}

	upserter.UpdateConfig(configRecord)
}

// sendSystemMetrics sends a system metrics record via the file stream
func (s *Sender) sendSystemMetrics(record *spb.StatsRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendSystemMetrics")
		return
	}

	if s.fileStream == nil {
		return
	}

	upserter, ok := s.mustInitialize("sendSystemMetrics")
	if !ok {
		return
	}

	// This is a sanity check to ensure that the start time is set
	// before sending system metrics, it should always be set
	// when the run is initialized
	// If it's not set, we log an error and return
	startTime := upserter.StartTime()
	if startTime.IsZero() {
		s.logger.CaptureError(
			"stream",
			errors.New("sender: sendSystemMetrics: start time not set"),
		)
		return
	}

	s.fileStream.StreamUpdate(&fs.StatsUpdate{
		StartTime: startTime,
		Record:    record,
	})
}

func (s *Sender) sendOutput(_ *spb.Record, _ *spb.OutputRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendOutput")
		return
	}

	// TODO: implement me
}

func (s *Sender) sendOutputRaw(_ *spb.Record, outputRaw *spb.OutputRawRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendOutputRaw")
		return
	}

	s.consoleLogsSender.StreamLogs(outputRaw)
}

func (s *Sender) sendOutputLogger(_ *spb.Record, outputLogger *spb.OutputLoggerRecord) {
	if s.receivedExit() {
		s.logCalledAfterExit("sendOutputLogger")
		return
	}

	s.consoleLogsSender.StreamLoggerOutput(outputLogger)
}

func (s *Sender) sendAlert(_ *spb.Record, alert *spb.AlertRecord) {
	if s.graphqlClient == nil {
		return
	}

	upserter, ok := s.mustInitialize("sendAlert")
	if !ok {
		return
	}
	runPath := upserter.RunPath()

	// TODO: handle invalid alert levels
	severity := gql.AlertSeverity(alert.Level)

	data, err := gql.NotifyScriptableRunAlert(
		s.runWork.BeforeEndCtx(),
		s.graphqlClient,
		runPath.Entity,
		runPath.Project,
		runPath.RunID,
		alert.Title,
		alert.Text,
		&severity,
		&alert.WaitDuration,
	)
	if err != nil {
		s.logger.CaptureError(
			"stream",
			fmt.Errorf(
				"sender: sendAlert: failed to notify scriptable run alert: %v",
				err,
			),
		)
	} else {
		s.logger.Info("sender: sendAlert: notified scriptable run alert", "data", data)
	}

}

// sendExit sends an exit record to the server and triggers the shutdown of
// the stream.
func (s *Sender) sendExit(
	record *spb.RunExitRecord,
	request *runwork.Request,
) {
	select {
	case <-s.receivedExitCh:
		s.logger.CaptureError(
			"stream",
			errors.New("sender: received exit more than once, ignoring"),
		)
		request.WillNotRespond()
		return
	default:
	}

	close(s.receivedExitCh)
	s.startFinishRun(record, request)
}

// sendMetric updates the metrics in the run config.
func (s *Sender) sendMetric(_ *spb.Record, metric *spb.MetricRecord) {
	if s.settings.IsOffline() {
		return
	}

	upserter, ok := s.mustInitialize("sendMetric")
	if !ok {
		return
	}

	// Skip uploading expanded metrics.
	if metric.GetExpandedFromGlob() {
		return
	}

	if err := s.metricHandler.ProcessRecord(metric); err != nil {
		s.logger.CaptureError("stream",
			fmt.Errorf("sender: sendMetric: %v", err))
		return
	}

	upserter.UpdateMetrics(s.metricHandler.ToRunConfigData())
}

// sendFiles uploads files according to a FilesRecord
func (s *Sender) sendFiles(_ *spb.Record, filesRecord *spb.FilesRecord) {
	if s.runfilesUploader == nil {
		return
	}

	// The file uploader will fail if the run has not been initialized.
	if _, ok := s.mustInitialize("sendFiles"); !ok {
		return
	}

	s.runfilesUploader.Process(filesRecord)
}

func (s *Sender) sendArtifact(_ *spb.Record, msg *spb.ArtifactRecord) {
	if s.settings.IsOffline() {
		return
	}

	upserter, ok := s.mustInitialize("sendArtifact")
	if !ok {
		return
	}

	// A run's artifacts go where the run is, as resolved by its upsert.
	//
	// An offline run's artifact records have no entity, and `wandb sync`
	// options such as --entity change only the run record.
	runPath := upserter.RunPath()
	msg = proto.CloneOf(msg)
	msg.Entity = runPath.Entity
	msg.Project = runPath.Project
	msg.RunId = runPath.RunID

	op := s.operations.New(
		fmt.Sprintf(
			"uploading artifact %s",
			msg.Name))

	resultChan := s.artifactsSaver.Save(
		op.Context(s.runWork.BeforeEndCtx()),
		msg,
		0,
		"",
	)

	s.artifactWG.Add(1)
	go func() {
		defer s.artifactWG.Done()
		result := <-resultChan
		op.Finish()
		if result.Err != nil {
			s.logger.CaptureError(
				"stream",
				fmt.Errorf("sender: failed to log artifact: %v", result.Err),
				"artifactID", result.ArtifactID,
			)
		}
	}()
}

func (s *Sender) sendRequestLogArtifact(
	msg *spb.LogArtifactRequest,
	request *runwork.Request,
) {
	if s.settings.IsOffline() {
		request.WillNotRespond()
		return
	}

	op := s.operations.New(
		fmt.Sprintf(
			"uploading artifact %s",
			msg.Artifact.Name))

	resultChan := s.artifactsSaver.Save(
		op.Context(s.runWork.BeforeEndCtx()),
		msg.Artifact,
		msg.HistoryStep,
		msg.StagingDir,
	)

	s.artifactWG.Add(1)
	go func() {
		defer s.artifactWG.Done()

		var response spb.LogArtifactResponse

		result := <-resultChan
		op.Finish()

		if result.Err != nil {
			response.ErrorMessage = result.Err.Error()
			s.logger.CaptureError(
				"stream",
				fmt.Errorf("sender: failed to log artifact: %v", result.Err),
				"artifactID", result.ArtifactID,
			)
		} else {
			response.ArtifactId = result.ArtifactID
		}

		if msg.Artifact.GetType() == "code" {
			s.jobBuilder.SetRunCodeArtifact(
				response.ArtifactId,
				msg.Artifact.GetName(),
			)
		}

		s.respond(request,
			&spb.Response{
				ResponseType: &spb.Response_LogArtifactResponse{
					LogArtifactResponse: &response,
				},
			})
	}()
}

// sendRequestUploadEvalTable creates an EvalTable in CES and responds,
// then adds its rows in the background.
//
// The upload is an operation that finishing the run waits for.
func (s *Sender) sendRequestUploadEvalTable(
	msg *spb.UploadEvalTableRequest,
	request *runwork.Request,
) {
	respond := func(response *spb.UploadEvalTableResponse) {
		s.respond(request,
			&spb.Response{
				ResponseType: &spb.Response_UploadEvalTableResponse{
					UploadEvalTableResponse: response,
				},
			})
	}

	name := msg.GetTable().GetName()
	op := s.operations.New(fmt.Sprintf("uploading eval table %s", name))
	ctx := op.Context(s.runWork.BeforeEndCtx())

	// Stop creating the table if the client cancels the request.
	// Adding rows continues after the response, which ends the request.
	createCtx, cancelCreate := context.WithCancel(ctx)
	if request != nil {
		context.AfterFunc(request.Context(), cancelCreate)
	}

	s.evalTableWG.Add(1)
	go func() {
		defer s.evalTableWG.Done()
		defer op.Finish()
		defer cancelCreate()

		table, created, err := s.createEvalTable(
			createCtx,
			func(runPath runbranch.RunPath) (*evaltables.EncodedTable, error) {
				return evaltables.Encode(createCtx, msg.GetTable(), runPath)
			},
			msg.GetTable().GetUploadMediaPaths(),
		)
		switch {
		case evaltables.IsUsageError(err):
			respond(&spb.UploadEvalTableResponse{
				Error: &spb.ErrorInfo{
					Code:    spb.ErrorInfo_USAGE,
					Message: err.Error(),
				},
			})
			return
		case err != nil:
			s.captureEvalTableError(createCtx, err)
			respond(&spb.UploadEvalTableResponse{
				Error: &spb.ErrorInfo{Message: err.Error()},
			})
			return
		}
		defer s.closeEvalTable(table)

		respond(&spb.UploadEvalTableResponse{
			EvaluationId:        created.EvaluationID,
			EvaluationVersionId: table.EvaluationVersionID(),
			DatasetId:           created.DatasetID,
		})

		if err := created.Finish(ctx); err != nil {
			s.printer.Errorf("Failed to upload EvalTable %q: %v", name, err)
			s.captureEvalTableError(ctx, err)
		}
	}()
}

// sendEvalTable uploads an EvalTable that an offline run recorded.
//
// It does nothing in offline mode, so that `wandb sync` uploads the table,
// and skips the upload if the server doesn't support CES EvalTables.
func (s *Sender) sendEvalTable(msg *spb.EvalTableRecord) {
	if s.evalTableUploader == nil {
		return
	}

	name := msg.GetTable().GetName()
	op := s.operations.New(fmt.Sprintf("uploading eval table %s", name))
	ctx := op.Context(s.runWork.BeforeEndCtx())

	s.evalTableWG.Add(1)
	go func() {
		defer s.evalTableWG.Done()
		defer op.Finish()

		if !s.evalTablesCESEnabled() {
			s.printer.Warnf(
				"Skipped uploading EvalTable %q because the server doesn't"+
					" support CES EvalTables.",
				name,
			)
			return
		}

		table, created, err := s.createEvalTable(
			ctx,
			func(runPath runbranch.RunPath) (*evaltables.EncodedTable, error) {
				return evaltables.EncodeRecord(ctx, msg, runPath, s.settings.GetSyncDir())
			},
			msg.GetTable().GetUploadMediaPaths(),
		)
		if err == nil {
			err = created.Finish(ctx)
			s.closeEvalTable(table)
		}
		if err != nil {
			s.printer.Errorf("Failed to upload EvalTable %q: %v", name, err)
			s.captureEvalTableError(ctx, err,
				"evaluationVersionID", msg.GetEvaluationVersionId())
		}
	}()
}

// createEvalTable validates and encodes an EvalTable of the run, then
// creates it in CES and queues the run files that its media cells
// reference.
//
// The caller must Close the returned table.
func (s *Sender) createEvalTable(
	ctx context.Context,
	encode func(runbranch.RunPath) (*evaltables.EncodedTable, error),
	mediaPaths []string,
) (*evaltables.EncodedTable, *evaltables.CreatedTable, error) {
	upserter, err := s.runHandle.Upserter()
	if err != nil {
		return nil, nil, fmt.Errorf("sender: createEvalTable: %v", err)
	}

	table, err := encode(upserter.RunPath())
	if err != nil {
		return nil, nil, err
	}

	if len(mediaPaths) > 0 {
		files := &spb.FilesRecord{}
		for _, path := range mediaPaths {
			files.Files = append(files.Files, &spb.FilesItem{
				Path:   path,
				Policy: spb.FilesItem_NOW,
				Type:   spb.FilesItem_MEDIA,
			})
		}
		s.runfilesUploader.Process(files)
	}

	created, err := s.evalTableUploader.Create(ctx, table)
	if err != nil {
		s.closeEvalTable(table)
		return nil, nil, err
	}
	return table, created, nil
}

func (s *Sender) closeEvalTable(table *evaltables.EncodedTable) {
	if err := table.Close(); err != nil {
		s.logger.CaptureError("stream", fmt.Errorf("sender: closeEvalTable: %v", err))
	}
}

// captureEvalTableError reports an unexpected EvalTable upload error.
//
// It skips usage errors, and uploads stopped by the client or the run ending.
func (s *Sender) captureEvalTableError(ctx context.Context, err error, args ...any) {
	if evaltables.IsUsageError(err) || ctx.Err() != nil {
		return
	}
	s.logger.CaptureError(
		"stream",
		fmt.Errorf("sender: failed to upload EvalTable: %v", err),
		args...,
	)
}

func (s *Sender) sendRequestDownloadArtifact(
	msg *spb.DownloadArtifactRequest,
	request *runwork.Request,
) {
	var response spb.DownloadArtifactResponse

	if s.graphqlClient == nil {
		// Offline mode handling:
		s.logger.Error(
			"sender: sendRequestDownloadArtifact: cannot download artifact in offline mode",
		)
		response.ErrorMessage = "Artifact downloads are not supported in offline mode."
	} else if err := artifacts.NewArtifactDownloader(
		s.runWork.BeforeEndCtx(),
		s.graphqlClient,
		s.fileTransferManager,
		s.logger,
		s.settings.GetExtraHTTPHeaders(),
		msg.ArtifactId,
		msg.DownloadRoot,
		msg.AllowMissingReferences,
		msg.SkipCache,
		msg.PathPrefix,
	).Download(); err != nil {
		// Online mode handling: error during download
		s.logger.CaptureError(
			"stream",
			fmt.Errorf("sender: failed to download artifact: %v", err),
		)
		response.ErrorMessage = err.Error()
	}

	s.respond(request,
		&spb.Response{
			ResponseType: &spb.Response_DownloadArtifactResponse{
				DownloadArtifactResponse: &response,
			},
		})
}

func (s *Sender) sendRequestStopStatus(request *runwork.Request) {
	s.respond(request, &spb.Response{
		ResponseType: &spb.Response_StopStatusResponse{
			StopStatusResponse: &spb.StopStatusResponse{
				RunShouldStop: s.fileStream != nil && s.fileStream.IsStopped(),
			},
		},
	})
}

func (s *Sender) sendRequestJobInput(request *spb.JobInputRequest) {
	if s.jobBuilder == nil {
		s.logger.Warn("sender: sendJobInput: job builder disabled, skipping")
		return
	}
	s.jobBuilder.HandleJobInputRequest(request)
}

// mustInitialize asserts that run initialization has begun and waits for it
// to complete successfully.
//
// Returns (nil, false) and logs an error using the method name on failure.
func (s *Sender) mustInitialize(
	method string,
) (*runupserter.RunUpserter, bool) {
	if !s.runHandle.BeganInit() {
		s.logger.CaptureError("stream",
			fmt.Errorf("sender: %s called before init", method))
		return nil, false
	}

	select {
	case <-s.runWork.BeforeEndCtx().Done():
	case <-s.runHandle.ReadyOrFailed():
	}

	upserter, err := s.runHandle.Upserter()
	if err != nil {
		s.logger.Error(fmt.Sprintf("sender: %s: %v", method, err))
		return nil, false
	}

	return upserter, true
}

// receivedExit returns true if an Exit record has been received.
func (s *Sender) receivedExit() bool {
	select {
	case <-s.receivedExitCh:
		return true
	default:
		return false
	}
}

// logCalledAfterExit logs an error for a method wrongly called after an Exit
// record has been received.
func (s *Sender) logCalledAfterExit(method string) {
	s.logger.CaptureError(
		"stream",
		fmt.Errorf("sender: %s called after exit", method),
	)
}
