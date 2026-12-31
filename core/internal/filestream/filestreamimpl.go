package filestream

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-retryablehttp"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/wboperation"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// startProcessingUpdates asynchronously ingests updates.
//
// This returns a channel of requests to send.
func (fs *fileStream) startProcessingUpdates(
	updates <-chan Update,
) <-chan *FileStreamRequest {
	requests := make(chan *FileStreamRequest)

	go func() {
		defer close(requests)

		fs.logger.Debug("filestream: open", "path", fs.path)

		ctx := UpdateContext{
			MakeRequest: func(req *FileStreamRequest) { requests <- req },
			Settings:    fs.settings,
			Logger:      fs.logger,
			Printer:     fs.printer,
			Stats:       fs.stats,
		}
		for update := range updates {
			ctx.typedHistory = fs.typedHistoryEnabled()
			ctx.UseProto = fs.typedSystemMetricsEnabled()
			if err := update.Apply(ctx); err != nil {
				fs.logFatalAndStopWorking(err)
				break
			}
		}

		// Flush input channel if we exited early.
		for range updates {
		}
	}()

	return requests
}

// fetchInitialState negotiates filestream features and returns the initial transmit state.
func (fs *fileStream) fetchInitialState(
	entity string,
	project string,
	initialOffsets FileStreamOffsetMap,
) *FileStreamState {
	ctx, cancel := context.WithTimeout(fs.beforeRunEndCtx, startupQueryTimeout)
	defer cancel()

	state := &FileStreamState{
		MaxRequestSizeBytes: fs.requestSizeLimit(),
		MaxFileLineSize: max(
			int(fs.settings.GetFileStreamMaxLineBytes()),
			defaultMaxFileLineBytes,
		),
	}

	if initialOffsets != nil {
		state.HistoryLineNum = initialOffsets[HistoryChunk]
		state.EventsLineNum = initialOffsets[EventsChunk]
		state.SummaryLineNum = initialOffsets[SummaryChunk]
		state.ConsoleLineOffset = initialOffsets[OutputChunk]
	}

	if fs.featureProvider.Load(ctx) {
		fs.typedHistoryNegotiated = fs.settings.IsFileStreamHistoryProtoV1() &&
			fs.featureProvider.Enabled(ctx, spb.ServerFeature_FILESTREAM_PROTO_V1)
		fs.typedSystemMetricsNegotiated = fs.featureProvider.Enabled(
			ctx,
			spb.ServerFeature_TYPED_SYSTEM_METRICS,
		)
		fs.runEventsEnabled = fs.featureProvider.Enabled(ctx, spb.ServerFeature_RUN_EVENTS)
		state.IncrementalSummaries = fs.acceptsSummaryDelta(ctx, entity, project)
	}

	return state
}

// acceptsSummaryDelta returns whether the backend accepts incremental
// summaries for the project.
//
// Returns false if this cannot be determined.
func (fs *fileStream) acceptsSummaryDelta(ctx context.Context, entity, project string) bool {
	if !fs.featureProvider.Enabled(ctx, spb.ServerFeature_FILESTREAM_SUMMARY_DELTA) {
		return false
	}

	response, err := gql.ProjectAcceptsSummaryDelta(
		ctx,
		fs.graphqlClient,
		entity,
		project,
	)
	if err != nil {
		fs.logger.Warn(
			"filestream: sending full summaries after failing to check"+
				" for summary deltas",
			"error", err,
		)
		return false
	}

	return response.GetProject() != nil &&
		response.GetProject().GetAcceptsSummaryDelta()
}

// startTransmitting makes requests to the filestream API.
//
// It ingests a channel of requests and outputs a channel of API responses.
//
// Requests are batched to reduce the total number of HTTP requests.
// An empty "heartbeat" request is sent when there are no updates for too long,
// guaranteeing that a request is sent at least once every period specified
// by `heartbeatStopwatch`.
func (fs *fileStream) startTransmitting(
	requests <-chan *FileStreamRequest,
	state *FileStreamState,
) <-chan map[string]any {
	transmissions := CollectLoop{
		Logger:            fs.logger,
		Printer:           fs.printer,
		TransmitRateLimit: fs.transmitRateLimit,
	}.Start(state, requests)

	feedback := TransmitLoop{
		HeartbeatPeriod:        fs.heartbeatPeriod,
		Send:                   fs.send,
		LogFatalAndStopWorking: fs.logFatalAndStopWorking,
	}.Start(transmissions)

	return feedback
}

// startProcessingFeedback processes feedback from the filestream API.
//
// This increments the wait group and decrements it after completing
// all work.
func (fs *fileStream) startProcessingFeedback(
	feedback <-chan map[string]any,
	wg *sync.WaitGroup,
) {
	wg.Add(1)
	go func() {
		defer wg.Done()

		for res := range feedback {
			if v, ok := res["stopped"]; ok {
				if stopped, ok := v.(bool); ok && stopped {
					fs.stopState.Store(true)
				}
			}
		}
	}()
}

func (fs *fileStream) requestSizeLimit() int {
	if fs.maxRequestSizeBytes > 0 {
		return fs.maxRequestSizeBytes
	}
	return defaultMaxRequestSizeBytes
}

func (fs *fileStream) send(
	data *FileStreamRequestJSON,
	feedbackChan chan<- map[string]any,
) error {
	// Stop working after death to avoid data corruption.
	if fs.isDead() {
		return fmt.Errorf("filestream: can't send because I am dead")
	}

	// The update goroutine may have prepared typed rows before the rejection.
	if fs.protoRejected.Load() && data.hasTypedData() {
		return fs.sendDowngraded(data, feedbackChan)
	}

	downgraded, err := fs.sendOnce(data, feedbackChan)
	if downgraded {
		return fs.sendDowngraded(data, feedbackChan)
	}
	return err
}

func (fs *fileStream) sendDowngraded(
	data *FileStreamRequestJSON,
	feedbackChan chan<- map[string]any,
) error {
	return fs.forEachDowngradedJSONL(
		data,
		func(req *FileStreamRequestJSON) error {
			if fs.isDead() {
				return fmt.Errorf("filestream: can't send because I am dead")
			}
			_, err := fs.sendOnce(req, feedbackChan)
			return err
		},
	)
}

func (fs *fileStream) downgradeToJSONL(ctx context.Context, statusCode int) {
	fs.protoRejected.Store(true)
	fs.stats.SetWireEncoding(filestreamstats.WireEncodingJSONL)
	fs.stats.RecordDowngrade(ctx, statusCode)
	fs.logger.Warn(
		"filestream: server rejected protobuf request, downgrading to JSONL",
		"status", statusCode,
	)
}

// sendOnce sends data once using the current wire encoding.
//
// It returns true (with a nil error) when a protobuf upload was rejected with
// HTTP 400, 415, or 413 (with typed data) and the stream was downgraded to
// JSONL, signaling the caller to resend data as JSONL.
func (fs *fileStream) sendOnce(
	data *FileStreamRequestJSON,
	feedbackChan chan<- map[string]any,
) (bool, error) {
	op := fs.trackUploadOperation(data)
	defer op.Finish()
	ctx := fs.requestContext(op)

	var report filestreamstats.RequestReport
	req, err := fs.prepareRequest(ctx, data, &report)
	if err != nil {
		return false, err
	}

	isHeartbeat := data.IsHeartbeat()
	if !isHeartbeat { // Heartbeats are not interesting to track.
		fs.logRequestSummary(data)

		// Record when send returns so that a request in flight when the run
		// exits counts toward the bytes uploaded during finish.
		report.Result = filestreamstats.RequestResultError
		defer func() { fs.stats.RecordRequest(ctx, report) }()
	}

	resp, err := fs.apiClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("filestream: failed to send: %v", err)
	}

	if req.Header.Get("Content-Type") == protoContentType &&
		(resp.StatusCode == http.StatusBadRequest ||
			resp.StatusCode == http.StatusUnsupportedMediaType ||
			(resp.StatusCode == http.StatusRequestEntityTooLarge && data.hasTypedData())) {
		_ = resp.Body.Close()
		fs.downgradeToJSONL(ctx, resp.StatusCode)
		return true, nil
	}

	if resp.StatusCode < 200 || resp.StatusCode > 300 {
		// If we reach here, that means all retries were exhausted. This could
		// mean, for instance, that the user's internet connection broke.
		return false, uploadResponseError(resp, req.URL)
	}
	report.Result = filestreamstats.RequestResultOK

	if !isHeartbeat {
		// Log after sending to record that the backend responded and should
		// have the data in the request.
		fs.logger.Info("filestream: request sent", "status", resp.Status)
	}

	fs.recordSuccessOrigin(resp)

	fs.receiveFeedback(resp.Body, feedbackChan)
	return false, nil
}

func uploadResponseError(resp *http.Response, requestURL *url.URL) error {
	defer resp.Body.Close()
	details, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	return fmt.Errorf(
		"filestream: failed to upload: %v url=%v: %s",
		resp.Status,
		requestURL,
		details,
	)
}

func (fs *fileStream) receiveFeedback(
	body io.ReadCloser,
	feedbackChan chan<- map[string]any,
) {
	defer body.Close()
	var res map[string]any
	if err := json.NewDecoder(body).Decode(&res); err != nil {
		// We don't fail (and stop uploading) if we can't parse the response,
		// as the responses are mostly informational.
		fs.logger.CaptureError("filestream",
			fmt.Errorf("filestream: json decode error: %v", err))
		return
	}

	fs.logger.Debug("filestream: post response", "response", res)
	feedbackChan <- res
}

// requestContext returns the context for a filestream request tracked by op.
//
// The context lets RetryPolicy retry 404s that lack the server's
// response-origin header if shouldRetryUnmarked404s allows it when the first
// one arrives. Deciding then keeps the server feature lookup, which may query
// GraphQL, off the path of requests that never get such a 404.
// prefetchFeatures loads the features ahead of time.
func (fs *fileStream) requestContext(
	op *wboperation.WandbOperation,
) context.Context {
	return withUnmarked404Retry(
		op.Context(fs.beforeRunEndCtx),
		fs.unmarked404RetryDeadline,
		fs.shouldRetryUnmarked404s,
		fs.logger,
		&fs.deferredTelemetry,
	)
}

// shouldRetryUnmarked404s reports whether a request that got a 404 without
// the server's response-origin header should retry it.
//
// That requires both of:
//
//   - a successful request in this run that carried the header, which shows
//     the header reaches this client
//   - the RESPONSE_ORIGIN_HEADER server feature, which old servers don't list
//     and which the server can turn off
//
// Otherwise, a 404 stops uploads as before.
//
// The request waits for the feature lookup, which queries GraphQL if
// prefetchFeatures hasn't cached the features. The lookup gives up after
// featureLookupTimeout, or at the unmarked-404 deadline if that comes first,
// since RetryPolicy ends ctx there. A lookup that gives up doesn't allow the
// retry.
func (fs *fileStream) shouldRetryUnmarked404s(ctx context.Context) bool {
	if !fs.sawMarkedSuccess.Load() {
		return false
	}

	ctx, cancel := context.WithTimeout(ctx, fs.featureLookupTimeout)
	defer cancel()

	return fs.featureProvider.Enabled(
		ctx,
		spb.ServerFeature_RESPONSE_ORIGIN_HEADER,
	)
}

// defaultFeatureLookupTimeout bounds the server feature lookup for unmarked
// 404 retries.
//
// Without it, a GraphQL failure that the GraphQL client retries, like a 503,
// could hold the request through the whole GraphQL retry sequence: about 16
// minutes at api.DefaultRetryMax and api.DefaultRetryWaitMax.
//
// The value is a judgment call, like defaultFeaturePrefetchTimeout: a few
// GraphQL attempts at the default backoff.
const defaultFeatureLookupTimeout = 30 * time.Second

// recordSuccessOrigin records whether a successful response carried the
// server's response-origin header.
//
// Until the server features are cached, such a response starts
// prefetchFeatures, unless it is running or failed less than
// featurePrefetchCooldown ago.
func (fs *fileStream) recordSuccessOrigin(resp *http.Response) {
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return
	}

	if !api.HasServerHeader(resp) {
		return
	}

	if !fs.sawMarkedSuccess.Swap(true) {
		fs.logger.Info(
			"filestream: server marks its responses with the" +
				" response-origin header")
	}

	if fs.featuresCached.Load() ||
		!fs.prefetching.CompareAndSwap(false, true) {
		return
	}

	// Checked again after taking prefetching: a prefetch records its result
	// before it releases prefetching, so one that just failed has already
	// set the cooldown.
	if fs.featuresCached.Load() ||
		time.Now().UnixNano() < fs.nextPrefetch.Load() {
		fs.prefetching.Store(false)
		return
	}

	go fs.prefetchFeatures()
}

// defaultFeaturePrefetchTimeout is how long prefetchFeatures tries each time.
//
// The value is a judgment call: a few GraphQL attempts at the default
// backoff, while keeping other feature lookups from waiting long on it.
const defaultFeaturePrefetchTimeout = 30 * time.Second

// defaultFeaturePrefetchCooldown is how long to wait after a failed
// prefetchFeatures before starting another.
//
// The value is a judgment call. Uploads succeed as often as every 15
// seconds, so without it a GraphQL failure that uploads don't share would
// get a features query after each one.
const defaultFeaturePrefetchCooldown = time.Minute

// prefetchFeatures loads the server features while the server is reachable.
//
// Server features are cached, so shouldRetryUnmarked404s can then decide
// without GraphQL, which a load balancer outage would also break.
//
// It gives up after featurePrefetchTimeout. Loading holds the feature
// provider's lock, including through GraphQL retry waits, and other lookups,
// like the console log format check, wait on that lock. If it gives up,
// nothing is cached, and a marked success after featurePrefetchCooldown
// starts it again.
func (fs *fileStream) prefetchFeatures() {
	defer fs.prefetching.Store(false)

	ctx, cancel := context.WithTimeout(
		fs.beforeRunEndCtx,
		fs.featurePrefetchTimeout,
	)
	defer cancel()

	if fs.featureProvider.Load(ctx) {
		fs.featuresCached.Store(true)
	} else {
		fs.nextPrefetch.Store(
			time.Now().Add(fs.featurePrefetchCooldown).UnixNano())
	}
}

// prepareRequest creates the FileStream request.
//
// On success, it sets all fields of RequestReport.
func (fs *fileStream) prepareRequest(
	ctx context.Context,
	data *FileStreamRequestJSON,
	report *filestreamstats.RequestReport,
) (*retryablehttp.Request, error) {
	if len(data.RunEvents) > 0 && !fs.runEventsEnabled {
		data.RunEvents = nil
		fs.warnRunEvents.Do(func() {
			warning := "Run events will not be uploaded to this W&B server"
			if !fs.settings.IsSkipTransactionLog() {
				warning += "; they remain in the run's transaction log (local run files)"
			}
			fs.printer.Warnf("%s.", warning)
		})
	}

	body, contentType, err := fs.marshalTimed(data)
	if err != nil {
		return nil, err
	}
	useGzip := fs.settings.IsFileStreamGzipEnabled() &&
		fs.featureProvider.Enabled(ctx, spb.ServerFeature_FILESTREAM_GZIP)

	requestBody := body
	if useGzip {
		compressed, err := fs.gzipTimed(body)
		if err != nil {
			return nil, fmt.Errorf("filestream: compress request: %v", err)
		}
		requestBody = compressed
	}

	req, err := retryablehttp.NewRequestWithContext(
		ctx,
		http.MethodPost,
		fs.baseURL.JoinPath(fs.path).String(),
		bytes.NewReader(requestBody),
	)
	if err != nil {
		return nil, fmt.Errorf("filestream: error constructing request: %v", err)
	}

	req.Header.Set("Content-Type", contentType)
	if useGzip {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if fs.segmentID != "" {
		req.Header.Set("X-Wandb-Segment-ID", fs.segmentID)
	}

	report.UncompressedBytes = len(body)
	report.CompressedBytes = len(requestBody)
	report.Compressed = useGzip
	report.WireEncoding = filestreamstats.WireEncodingJSONL
	if contentType == protoContentType {
		report.WireEncoding = filestreamstats.WireEncodingProtoV1
	}
	return req, nil
}

// marshalTimed encodes a request and tracks how long it takes.
func (fs *fileStream) marshalTimed(
	data *FileStreamRequestJSON,
) ([]byte, string, error) {
	marshalStart := time.Now()

	encoded, contentType, err := marshalRequest(data, fs.typedHistoryEnabled())
	if err != nil {
		return nil, "", err
	}

	fs.stats.RecordSegment(
		fs.beforeRunEndCtx,
		filestreamstats.SegmentRequestMarshal,
		filestreamstats.StreamNone,
		time.Since(marshalStart),
	)

	return encoded, contentType, nil
}

// gzipTimed compresses the data and tracks how long it takes.
//
// We compress all at once, instead of as the request is being sent,
// because the full request must be stored in memory anyway to support retries.
func (fs *fileStream) gzipTimed(data []byte) ([]byte, error) {
	compressStart := time.Now()

	var compressed bytes.Buffer
	gzipWriter := gzip.NewWriter(&compressed)
	if _, err := gzipWriter.Write(data); err != nil {
		return nil, err
	}
	if err := gzipWriter.Close(); err != nil {
		return nil, err
	}

	fs.stats.RecordSegment(
		fs.beforeRunEndCtx,
		filestreamstats.SegmentRequestCompress,
		filestreamstats.StreamNone,
		time.Since(compressStart),
	)

	return compressed.Bytes(), nil
}

// trackUploadOperation returns a WandbOperation for tracking
// a filestream upload.
func (fs *fileStream) trackUploadOperation(
	data *FileStreamRequestJSON,
) *wboperation.WandbOperation {
	parts := make([]string, 0, 3)

	if history := data.TypedHistory; history != nil && len(history.Rows) > 0 {
		parts = append(parts,
			fmt.Sprintf("history steps %d-%d",
				history.Offset, history.Offset+int64(len(history.Rows))-1))
	} else if history, ok := data.Files[HistoryFileName]; ok && len(history.Content) > 0 {
		parts = append(parts,
			fmt.Sprintf("history steps %d-%d",
				history.Offset,
				history.Offset+len(history.Content)-1))
	}

	if summary, ok := data.Files[SummaryFileName]; ok && len(summary.Content) > 0 {
		parts = append(parts, "summary")
	}

	if console, ok := data.Files[OutputFileName]; ok && len(console.Content) > 0 {
		parts = append(parts,
			fmt.Sprintf("console lines %d-%d",
				console.Offset,
				console.Offset+len(console.Content)-1))
	}

	if len(parts) == 0 {
		// Shouldn't happen, but guard against future bugs.
		return fs.operations.New("uploading data")
	} else {
		return fs.operations.New("uploading " + strings.Join(parts, ", "))
	}
}

// logRequestSummary logs a little information about a request at INFO level.
//
// When metrics don't show up in the UI, this helps determine whether they were
// even sent.
func (fs *fileStream) logRequestSummary(data *FileStreamRequestJSON) {
	// 11 = number of attribute pairs logged below
	attrs := make([]any, 0, 11*2)

	attrs = append(attrs, "total_files", len(data.Files))

	if history := data.TypedHistory; history != nil {
		attrs = append(attrs,
			"history_offset", history.Offset,
			"history_lines", len(history.Rows))
	} else if history, ok := data.Files[HistoryFileName]; ok {
		attrs = append(attrs,
			"history_offset", history.Offset,
			"history_lines", len(history.Content))
	}
	if events, ok := data.Files[EventsFileName]; ok {
		attrs = append(attrs,
			"events_offset", events.Offset,
			"events_lines", len(events.Content))
	} else if data.SystemMetrics != nil {
		attrs = append(attrs,
			"events_offset", data.SystemMetrics.Offset,
			"events_lines", len(data.SystemMetrics.Records))
	}
	if console, ok := data.Files[OutputFileName]; ok {
		attrs = append(attrs,
			"console_offset", console.Offset,
			"console_lines", len(console.Content))
	}

	if len(data.Uploaded) > 0 {
		attrs = append(attrs, "uploaded_len", len(data.Uploaded))
	}

	if data.Preempting != nil {
		attrs = append(attrs, "preempting", *data.Preempting)
	}
	if data.Complete != nil {
		attrs = append(attrs, "complete", *data.Complete)
	}
	if data.ExitCode != nil {
		attrs = append(attrs, "exit_code", *data.ExitCode)
	}

	fs.logger.Info("filestream: sending request", attrs...)
}
