// Package filestream communicates with the W&B backend filestream service.
package filestream

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/google/wire"
	"golang.org/x/time/rate"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/wboperation"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	BufferSize               = 32
	EventsFileName           = "wandb-events.jsonl"
	HistoryFileName          = "wandb-history.jsonl"
	SummaryFileName          = "wandb-summary.json"
	OutputFileName           = "output.log"
	defaultHeartbeatInterval = 30 * time.Second
	defaultTransmitInterval  = 15 * time.Second

	// How long to wait for filestream capability checks before uploading.
	startupQueryTimeout = 10 * time.Second

	// Maximum line length for filestream jsonl files, imposed by the back-end.
	//
	// See https://github.com/wandb/core/pull/7339 for history.
	defaultMaxFileLineBytes = (10 << 20) - (100 << 10)

	// defaultMaxRequestSizeBytes is a default approximate maximum size in bytes
	// for a FileStream request.
	defaultMaxRequestSizeBytes = 10 << 20

	// Retry filestream requests for 7 days before dropping chunk
	// retry_count = seconds_in_7_days / max_retry_time + num_retries_until_max_60_sec
	//             = 7 * 86400 / 60 + ceil(log2(60/2))
	//             = 10080 + 5
	DefaultRetryMax     = 10085
	DefaultRetryWaitMin = 2 * time.Second
	DefaultRetryWaitMax = 60 * time.Second
	// A 3-minute timeout for all filestream post requests
	DefaultNonRetryTimeout = 180 * time.Second
)

func maxFileLineBytes(s *settings.Settings) int {
	return cmp.Or(int(s.GetFileStreamMaxLineBytes()), defaultMaxFileLineBytes)
}

type ChunkTypeEnum int8
type FileStreamOffsetMap map[ChunkTypeEnum]int

const (
	NoneChunk ChunkTypeEnum = iota
	HistoryChunk
	OutputChunk
	EventsChunk
	SummaryChunk
)

type FileStream interface {
	// Start asynchronously begins to upload to the backend.
	//
	// All operations are associated with the specified run (defined by
	// `entity`, `project` and `runID`). In case we are resuming a run,
	// the `offsetMap` specifies the initial file offsets for each file
	// type (history, output logs, events, summary).
	Start(
		entity string,
		project string,
		runID string,
		segmentID string,
		offsetMap FileStreamOffsetMap,
	)

	// FinishWithExit marks the run as complete and blocks until all
	// uploads finish.
	FinishWithExit(exitCode int32)

	// FinishWithoutExit blocks until all uploads finish but does not
	// mark the run as complete.
	FinishWithoutExit()

	// StreamUpdate uploads information through the filestream API.
	StreamUpdate(update Update)

	// IsStopped returns whether the run has been requested to stop.
	//
	// This happens if the user pressed the Stop button in the UI.
	IsStopped() bool
}

// fileStream is a stream of data to the server
type fileStream struct {
	// The relative path on the server to which to make requests.
	//
	// This must not include the schema and hostname prefix.
	path string

	// segmentID identifies the segment of run data being uploaded.
	//
	// When the same data is reuploaded by syncing a .wandb file, the same
	// ID is used. If this is the empty string, then no ID was assigned,
	// like when syncing a .wandb file from a previous SDK version.
	segmentID string

	mu              sync.Mutex
	isFinished      bool
	beforeRunEndCtx context.Context

	processChan  chan Update
	feedbackWait *sync.WaitGroup

	// settings is the settings for the filestream
	settings *settings.Settings

	// A logger for internal debug logging.
	logger *observability.CoreLogger

	// The context in which to track filestream operations.
	operations *wboperation.WandbOperations

	// A way to print console messages to the user.
	printer *observability.Printer

	// featureProvider indicates which features the server supports.
	featureProvider *featurechecker.FeatureProvider

	warnRunEvents sync.Once

	// useProto checks support for typed system metrics once per stream.
	useProto func() bool

	// graphqlClient is used to ask whether the backend accepts
	// incremental summaries.
	graphqlClient graphql.Client

	// History and system metrics negotiate separately. A rejected protobuf
	// upload disables both for the rest of this stream.
	typedHistoryNegotiated bool
	protoRejected          atomic.Bool

	// maxRequestSizeBytes is the approximate maximum request size in bytes.
	maxRequestSizeBytes int
	// The client for making API requests.
	apiClient api.RetryableClient
	baseURL   *url.URL

	// The rate limit for sending data to the backend.
	transmitRateLimit *rate.Limiter

	// How long to wait between sending heartbeats to the backend
	// to prove the run is still alive.
	heartbeatPeriod time.Duration

	// A channel that is closed if there is a fatal error.
	deadChan     chan struct{}
	deadChanOnce *sync.Once

	// stopState is the last-known stopped status as reported by the backend.
	//
	// Once it becomes true, it does not switch back to false.
	stopState atomic.Bool

	// stats measures the cost of the upload pipeline for this run.
	//
	// It may be nil, in which case nothing is measured.
	stats *filestreamstats.Stats

	// sawMarkedSuccess is whether a request in this run succeeded with the
	// server's response-origin header (api.ServerHeader).
	//
	// Until it does, a 404 without the header is not retried: the header may
	// never reach this client, for example because a proxy strips it.
	//
	// Once it becomes true, it does not switch back to false.
	sawMarkedSuccess atomic.Bool

	// unmarked404RetryDeadline is how long a request retries 404s that lack
	// the response-origin header. See RetryPolicy.
	//
	// It is DefaultUnmarked404RetryDeadline; tests shorten it.
	unmarked404RetryDeadline time.Duration

	// featurePrefetchTimeout bounds the server feature load that the first
	// marked success starts. See prefetchFeatures.
	//
	// It is defaultFeaturePrefetchTimeout; tests shorten it.
	featurePrefetchTimeout time.Duration

	// featureLookupTimeout bounds the server feature lookup that a 404
	// without the response-origin header starts. See shouldRetryUnmarked404s.
	//
	// It is defaultFeatureLookupTimeout; tests shorten it.
	featureLookupTimeout time.Duration

	// featuresCached is whether prefetchFeatures has loaded the server
	// features. After that, it doesn't run again.
	featuresCached atomic.Bool

	// prefetching is whether prefetchFeatures is running.
	prefetching atomic.Bool

	// nextPrefetch is the earliest time, in Unix nanoseconds, at which
	// prefetchFeatures may start again after it failed.
	nextPrefetch atomic.Int64

	// featurePrefetchCooldown is how long to wait after a failed
	// prefetchFeatures before starting another.
	//
	// It is defaultFeaturePrefetchCooldown; tests change it.
	featurePrefetchCooldown time.Duration
}

func (fs *fileStream) typedHistoryEnabled() bool {
	return fs.typedHistoryNegotiated && !fs.protoRejected.Load()
}

func (fs *fileStream) typedSystemMetricsEnabled() bool {
	return !fs.protoRejected.Load() && fs.useProto()
}

// FileStreamProviders binds FileStreamFactory.
var FileStreamProviders = wire.NewSet(
	wire.Struct(new(FileStreamFactory), "*"),
)

type FileStreamFactory struct {
	BaseURL         api.WBBaseURL
	FeatureProvider *featurechecker.FeatureProvider
	GraphqlClient   graphql.Client
	Logger          *observability.CoreLogger
	Operations      *wboperation.WandbOperations
	Printer         *observability.Printer
	Settings        *settings.Settings
	Stats           *filestreamstats.Stats

	// MaxRequestSizeBytes, if positive, replaces the settings-derived limit and its 10 MiB minimum.
	MaxRequestSizeBytes int `wire:"-"`
}

// New returns a new FileStream.
func (f *FileStreamFactory) New(
	apiClient api.RetryableClient,
	beforeRunEndCtx context.Context,
	heartbeatPeriod time.Duration,
	transmitRateLimit *rate.Limiter,
) FileStream {
	// Panic early to avoid surprises. These fields are required.
	switch {
	case f.FeatureProvider == nil:
		panic("filestream: nil feature provider")
	case f.Logger == nil:
		panic("filestream: nil logger")
	case f.Printer == nil:
		panic("filestream: nil printer")
	}

	maxRequestBytes := defaultMaxRequestSizeBytes
	if f.Settings != nil {
		maxRequestBytes = max(int(f.Settings.GetFileStreamMaxBytes()), defaultMaxRequestSizeBytes)
	}
	if f.MaxRequestSizeBytes > 0 {
		maxRequestBytes = f.MaxRequestSizeBytes
	}

	fs := &fileStream{
		beforeRunEndCtx: beforeRunEndCtx,
		settings:        f.Settings,
		featureProvider: f.FeatureProvider,
		useProto: sync.OnceValue(func() bool {
			ctx, cancel := context.WithTimeout(beforeRunEndCtx, defaultFeatureLookupTimeout)
			defer cancel()
			return f.FeatureProvider.Enabled(ctx, spb.ServerFeature_TYPED_SYSTEM_METRICS)
		}),
		graphqlClient:       f.GraphqlClient,
		logger:              f.Logger,
		operations:          f.Operations,
		printer:             f.Printer,
		apiClient:           apiClient,
		baseURL:             f.BaseURL,
		processChan:         make(chan Update, BufferSize),
		feedbackWait:        &sync.WaitGroup{},
		deadChanOnce:        &sync.Once{},
		deadChan:            make(chan struct{}),
		stats:               f.Stats,
		maxRequestSizeBytes: maxRequestBytes,

		unmarked404RetryDeadline: DefaultUnmarked404RetryDeadline,
		featurePrefetchTimeout:   defaultFeaturePrefetchTimeout,
		featureLookupTimeout:     defaultFeatureLookupTimeout,
		featurePrefetchCooldown:  defaultFeaturePrefetchCooldown,
	}

	fs.heartbeatPeriod = heartbeatPeriod
	if fs.heartbeatPeriod < time.Second { // Prevent spammy mistakes.
		fs.heartbeatPeriod = defaultHeartbeatInterval
	}

	fs.transmitRateLimit = transmitRateLimit
	if fs.transmitRateLimit == nil {
		fs.transmitRateLimit = rate.NewLimiter(rate.Every(defaultTransmitInterval), 1)
	}

	return fs
}

func (fs *fileStream) Start(
	entity string,
	project string,
	runID string,
	segmentID string,
	offsetMap FileStreamOffsetMap,
) {
	fs.logger.Debug("filestream: start", "path", fs.path)

	fs.segmentID = segmentID
	fs.path = fmt.Sprintf(
		"files/%s/%s/%s/file_stream",
		entity,
		project,
		runID,
	)

	state := fs.fetchInitialState(entity, project, offsetMap)
	requestedEncoding := filestreamstats.WireEncodingJSONL
	if fs.settings.IsFileStreamHistoryProtoV1() {
		requestedEncoding = filestreamstats.WireEncodingProtoV1
	}
	fs.stats.SetWireEncodingRequested(requestedEncoding)
	if fs.typedHistoryEnabled() {
		fs.stats.SetWireEncoding(filestreamstats.WireEncodingProtoV1)
	}
	transmitChan := fs.startProcessingUpdates(fs.processChan)
	feedbackChan := fs.startTransmitting(transmitChan, state)
	fs.startProcessingFeedback(feedbackChan, fs.feedbackWait)
}

func (fs *fileStream) StreamUpdate(update Update) {
	fs.logger.Debug("filestream: stream update", "update", update)

	fs.mu.Lock()
	defer fs.mu.Unlock()

	if fs.isFinished {
		fs.logger.CaptureError(
			"filestream",
			fmt.Errorf("filestream: StreamUpdate after Finish"),
		)
		return
	}

	select {
	case fs.processChan <- update:
	case <-fs.deadChan:
		// Ignore everything if the filestream is dead.
	case <-fs.beforeRunEndCtx.Done():
		// Ignore new requests if the run got aborted.
	}
}

func (fs *fileStream) FinishWithExit(exitCode int32) {
	fs.StreamUpdate(&ExitUpdate{ExitCode: exitCode})
	fs.FinishWithoutExit()
}

func (fs *fileStream) FinishWithoutExit() {
	fs.mu.Lock()
	if fs.isFinished {
		fs.mu.Unlock()
		return
	}
	fs.isFinished = true
	fs.mu.Unlock()

	close(fs.processChan)
	fs.feedbackWait.Wait()
	fs.logger.Debug("filestream: closed")
}

// IsStopped implements FileStream.IsStopped.
func (fs *fileStream) IsStopped() bool { return fs.stopState.Load() }

// logFatalAndStopWorking logs a fatal error and kills the filestream.
//
// After this, most filestream operations are no-ops. This is meant for
// when we can't guarantee correctness, in which case we stop uploading
// data but continue to save it to disk to avoid data loss.
func (fs *fileStream) logFatalAndStopWorking(err error) {
	if fs.settings.IsStopOnFatalError() {
		fs.stopState.Store(true)
	}

	fs.logger.CaptureFatal(
		"filestream",
		fmt.Errorf("filestream: fatal error: %v", err),
	)
	fs.deadChanOnce.Do(func() {
		close(fs.deadChan)
		fs.printer.Errorf(
			"Fatal error while uploading data. Some run data will" +
				" not be synced, but it will still be written to disk. Use" +
				" `wandb sync` at the end of the run to try uploading.",
		)
	})
}

// isDead reports whether the filestream has been killed.
func (fs *fileStream) isDead() bool {
	select {
	case <-fs.deadChan:
		return true
	default:
		return false
	}
}
