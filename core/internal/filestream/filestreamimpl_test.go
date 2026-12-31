package filestream

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/analytics"
	"github.com/wandb/wandb/core/internal/analyticstest"
	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/apitest"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/sparselist"
	"github.com/wandb/wandb/core/internal/wboperation"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestStopState_FeedbackTable(t *testing.T) {
	tests := []struct {
		name     string
		feedback []any
		want     bool
	}{
		{"default false", nil, false},
		{"false only -> false", []any{false}, false},
		{"true only -> true", []any{true}, true},
		{"false, non-bool, true -> true", []any{false, true}, true},
		{"true, non-bool, false -> true", []any{true, false}, true},
		{"non-bool ignored", []any{"nope", 1}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var fs fileStream
			ch := make(chan map[string]any, len(tc.feedback))
			var wg sync.WaitGroup
			fs.startProcessingFeedback(ch, &wg)

			for _, v := range tc.feedback {
				ch <- map[string]any{"stopped": v}
			}
			close(ch)
			wg.Wait()

			if got := fs.IsStopped(); got != tc.want {
				t.Fatalf("StopState = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFetchInitialState_SummaryDelta(t *testing.T) {
	const query = "ProjectAcceptsSummaryDelta"
	tests := []struct {
		name    string
		feature bool
		stub    func(*gqlmock.MockClient)
		want    bool
	}{
		{"accepted", true, func(c *gqlmock.MockClient) {
			c.StubMatchOnce(gqlmock.WithOpName(query),
				`{"project": {"acceptsSummaryDelta": true}}`)
		}, true},
		{"not accepted", true, func(c *gqlmock.MockClient) {
			c.StubMatchOnce(gqlmock.WithOpName(query),
				`{"project": {"acceptsSummaryDelta": false}}`)
		}, false},
		{"no project", true, func(c *gqlmock.MockClient) {
			c.StubMatchOnce(gqlmock.WithOpName(query), `{"project": null}`)
		}, false},
		{"query fails", true, func(c *gqlmock.MockClient) {
			c.StubMatchWithError(gqlmock.WithOpName(query), errors.New("down"))
		}, false},
		{"server without the feature is not asked", false, nil, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := gqlmock.NewMockClient()
			if tc.stub != nil {
				tc.stub(client)
			}
			fs := &fileStream{
				beforeRunEndCtx: t.Context(),
				settings:        settings.New(),
				logger:          observabilitytest.NewTestLogger(t),
				graphqlClient:   client,
				featureProvider: featurechecker.NewPreloaded(
					map[spb.ServerFeature]bool{
						spb.ServerFeature_FILESTREAM_SUMMARY_DELTA: tc.feature,
					}),
			}

			state := fs.fetchInitialState("entity", "project", nil)

			assert.Equal(t, tc.want, state.IncrementalSummaries)
			assert.True(t, client.AllStubsUsed())
			if !tc.feature {
				assert.Empty(t, client.AllRequests())
			}
		})
	}
}

func TestFetchInitialState_SlowFeatureLookupFallsBackToFullAndJSONL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := gqlmock.NewMockClient()
		client.StubMatchHang(gqlmock.WithOpName("ServerFeaturesQuery"))
		logger := observabilitytest.NewTestLogger(t)
		fs := &fileStream{
			beforeRunEndCtx: t.Context(),
			settings: settings.From(&spb.Settings{
				XFileStreamHistoryEncoding: wrapperspb.String("proto+v1"),
			}),
			logger:          logger,
			graphqlClient:   client,
			featureProvider: featurechecker.New(client, logger),
		}

		start := time.Now()
		state := fs.fetchInitialState("entity", "project", nil)
		assert.False(t, state.IncrementalSummaries)
		assert.False(t, fs.typedHistoryEnabled())
		assert.False(t, fs.typedSystemMetricsEnabled())
		assert.Equal(t, startupQueryTimeout, time.Since(start))
		assert.Len(t, client.AllRequests(), 1)
	})
}

func TestHistoryEncodingNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name              string
		setting           *wrapperspb.StringValue
		features          string
		discoveryOK       bool
		wantProto         bool
		wantSystemMetrics bool
	}{
		{name: "default"},
		{name: "explicit JSONL", setting: wrapperspb.String("jsonl")},
		{name: "unknown", setting: wrapperspb.String("bad")},
		{
			name: "enabled", setting: wrapperspb.String("proto+v1"),
			features:    `{"name":"FILESTREAM_PROTO_V1","isEnabled":true}`,
			discoveryOK: true, wantProto: true,
		},
		{
			name:        "typed system metrics enabled",
			features:    `{"name":"TYPED_SYSTEM_METRICS","isEnabled":true}`,
			discoveryOK: true, wantSystemMetrics: true,
		},
		{
			name: "disabled", setting: wrapperspb.String("proto+v1"),
			features:    `{"name":"FILESTREAM_PROTO_V1","isEnabled":false}`,
			discoveryOK: true,
		},
		{
			name: "absent", setting: wrapperspb.String("proto+v1"),
			discoveryOK: true,
		},
		{name: "lookup error", setting: wrapperspb.String("proto+v1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := observabilitytest.NewTestLogger(t)
			server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, `{}`)
				},
			))
			defer server.Close()
			baseURL, err := url.Parse(server.URL)
			require.NoError(t, err)
			client := retryablehttp.NewClient()
			client.Logger = nil
			mockGQL := gqlmock.NewMockClient()
			if tc.discoveryOK {
				mockGQL.StubMatchOnce(gqlmock.WithOpName("ServerFeaturesQuery"),
					`{"serverInfo":{"features":[`+tc.features+`]}}`)
			} else {
				mockGQL.StubMatchWithError(gqlmock.WithOpName("ServerFeaturesQuery"),
					errors.New("discovery failed"))
			}
			factory := FileStreamFactory{
				BaseURL:         baseURL,
				FeatureProvider: featurechecker.New(mockGQL, logger),
				Logger:          logger,
				Printer:         observability.NewPrinter(0),
				Settings: settings.From(&spb.Settings{
					XFileStreamHistoryEncoding: tc.setting,
					XFileStreamNoGzip:          wrapperspb.Bool(true),
				}),
			}
			fs := factory.New(client, t.Context(), time.Hour, nil).(*fileStream)
			assert.Empty(t, mockGQL.AllRequests())
			fs.Start("entity", "project", "run", "", nil)
			defer fs.FinishWithoutExit()

			wantMediaType := "application/json"
			if tc.wantProto {
				wantMediaType = protoContentType
			}
			for range 2 {
				_, mediaType, err := fs.marshalTimed(&FileStreamRequestJSON{})
				require.NoError(t, err)
				assert.Equal(t, wantMediaType, mediaType)
			}
			assert.Equal(t, tc.wantSystemMetrics, fs.typedSystemMetricsEnabled())
			assert.Len(t, mockGQL.AllRequests(), 1)
		})
	}
}

func TestSendProtobufHistory(t *testing.T) {
	for _, useGzip := range []bool{false, true} {
		name := "uncompressed"
		if useGzip {
			name = "gzip"
		}
		t.Run(name, func(t *testing.T) {
			server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, `{"stopped":true}`)
				},
			))
			defer server.Close()
			baseURL, err := url.Parse(server.URL)
			require.NoError(t, err)
			logger, logs := observabilitytest.NewDebugRecordingTestLogger(t)
			proxy := analyticstest.NewOpenTelemetryProxyTest(t)
			stats, err := filestreamstats.New(
				analytics.NewTelemetryRecorder(
					proxy.OpenTelemetryProxy,
					analytics.NewTelemetryContext(),
				),
				filestreamstats.ValueEncodingTyped,
				filestreamstats.WireEncodingJSONL,
			)
			require.NoError(t, err)
			factory := FileStreamFactory{
				BaseURL: baseURL,
				Stats:   stats,
				FeatureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
					spb.ServerFeature_FILESTREAM_PROTO_V1: true,
					spb.ServerFeature_FILESTREAM_GZIP:     useGzip,
				}),
				Logger:  logger,
				Printer: observability.NewPrinter(0),
				Settings: settings.From(&spb.Settings{
					XFileStreamHistoryEncoding: wrapperspb.String("proto+v1"),
				}),
			}
			client := retryablehttp.NewClient()
			client.Logger = nil
			fs := factory.New(client, t.Context(), time.Hour, nil).(*fileStream)
			fs.Start("entity", "project", "run", "", nil)
			defer fs.FinishWithoutExit()
			assert.Equal(t, filestreamstats.WireEncodingProtoV1, stats.WireEncoding())

			rh := runhistory.New()
			rh.SetInt(pathtree.PathOf("private-metric-key"), 1)
			row0, err := metricsbatch.Prepare(rh)
			require.NoError(t, err)
			row1, err := metricsbatch.Prepare(runhistory.New())
			require.NoError(t, err)
			rows := []*metricsbatch.Row{row0, row1}
			wantHistory := &filestreamv1.MetricsBatchChunk{
				Offset:   17,
				RowCount: 2,
				Batch:    metricsbatch.Build(rows),
			}
			data := &FileStreamRequestJSON{
				TypedHistory: &TypedHistoryChunk{Offset: 17, Rows: rows},
			}
			assert.False(t, data.IsHeartbeat())
			data.Files = map[string]OffsetAndContent{
				EventsFileName:  {Offset: 2, Content: []string{`{"cpu":3}`}},
				OutputFileName:  {Offset: 5, Content: []string{"first", "second"}},
				SummaryFileName: {Offset: 1, Content: []string{`{"accuracy":1}`}},
			}
			data.Uploaded = []string{"model.bin"}
			data.SummaryDelta = true
			data.Preempting = proto.Bool(false)
			data.Complete = proto.Bool(true)
			data.ExitCode = proto.Int32(0)

			feedback := make(chan map[string]any, 2)
			require.NoError(t, fs.send(data, feedback))
			require.NoError(t, fs.send(&FileStreamRequestJSON{}, feedback))
			requests := server.Requests()
			fs.FinishWithoutExit()
			assert.Equal(t, map[string]any{"stopped": true}, <-feedback)
			assert.Contains(t, logs.String(), "filestream: post response")
			assert.NotContains(t, logs.String(), "private-metric-key")
			require.NoError(t, proxy.Shutdown(t.Context()))
			count, ok := proxy.FindMetricWith(
				filestreamstats.MetricRequestCount,
				map[string]string{
					"wire_encoding":  filestreamstats.WireEncodingProtoV1,
					"request_result": filestreamstats.RequestResultOK,
				},
			)
			require.True(t, ok)
			assert.Equal(t, int64(1), count.Value)

			require.Len(t, requests, 2)
			for i, request := range requests {
				upload := decodeProtobufRequest(t, request, useGzip)
				if i == 1 {
					assert.True(t, proto.Equal(&filestreamv1.FileStreamUpload{}, upload))
					continue
				}
				assert.True(t, proto.Equal(wantHistory, upload.History))
				require.Len(t, upload.Files, len(data.Files))
				for _, chunk := range upload.Files {
					want, ok := data.Files[chunk.Name]
					require.True(t, ok)
					assert.Equal(t, int64(want.Offset), chunk.Offset)
					assert.Equal(t, want.Content, chunk.Content)
				}
				assert.Equal(t, data.Uploaded, upload.Uploaded)
				assert.Equal(t, data.Preempting, upload.Preempting)
				assert.Equal(t, data.Complete, upload.Complete)
				assert.Equal(t, data.ExitCode, upload.ExitCode)
				assert.Equal(t, proto.Bool(true), upload.SummaryDelta)
			}
		})
	}
}

func decodeProtobufRequest(
	t *testing.T,
	request apitest.RequestCopy,
	useGzip bool,
) *filestreamv1.FileStreamUpload {
	t.Helper()
	assert.Equal(t, http.MethodPost, request.Method)
	assert.Equal(t, "/files/entity/project/run/file_stream", request.URL.Path)
	assert.Equal(t, protoContentType, request.Header.Get("Content-Type"))
	body := request.Body
	if useGzip {
		assert.Equal(t, "gzip", request.Header.Get("Content-Encoding"))
		reader, err := gzip.NewReader(bytes.NewReader(body))
		require.NoError(t, err)
		body, err = io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
	} else {
		assert.Empty(t, request.Header.Get("Content-Encoding"))
	}

	upload := &filestreamv1.FileStreamUpload{}
	require.NoError(t, proto.Unmarshal(body, upload))
	return upload
}

func newDowngradeTestStream(
	t *testing.T,
	handler http.HandlerFunc,
	maxRequestBytes int,
) (*fileStream, *apitest.RecordingServer, *bytes.Buffer, *filestreamstats.Stats) {
	t.Helper()
	server := apitest.NewRecordingServer(apitest.WithHandlerFunc(handler))
	t.Cleanup(server.Close)
	baseURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	logger, logs := observabilitytest.NewDebugRecordingTestLogger(t)
	proxy := analyticstest.NewOpenTelemetryProxyTest(t)
	recorder := analytics.NewTelemetryRecorder(
		proxy.OpenTelemetryProxy,
		analytics.NewTelemetryContext(),
	)
	stats, err := filestreamstats.New(
		recorder,
		filestreamstats.ValueEncodingTyped,
		filestreamstats.WireEncodingProtoV1,
	)
	require.NoError(t, err)

	factory := FileStreamFactory{
		BaseURL: baseURL,
		FeatureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
			spb.ServerFeature_FILESTREAM_PROTO_V1:  true,
			spb.ServerFeature_TYPED_SYSTEM_METRICS: true,
		}),
		Logger:  logger,
		Printer: observability.NewPrinter(0),
		Settings: settings.From(&spb.Settings{
			XFileStreamHistoryEncoding: wrapperspb.String("proto+v1"),
			XFileStreamNoGzip:          wrapperspb.Bool(true),
		}),
		Stats:               stats,
		MaxRequestSizeBytes: maxRequestBytes,
	}
	client := retryablehttp.NewClient()
	client.Logger = nil
	client.CheckRetry = clients.RetryMostFailures
	client.RetryMax = 2
	client.RetryWaitMin = time.Millisecond
	client.RetryWaitMax = time.Millisecond

	fs := factory.New(client, t.Context(), time.Hour, rate.NewLimiter(rate.Inf, 1)).(*fileStream)
	return fs, server, logs, stats
}

func historyUpdate(step int64, key, value string) *HistoryUpdate {
	rh := runhistory.New()
	rh.SetInt(pathtree.PathOf("_step"), step)
	rh.SetString(pathtree.PathOf(key), value)
	return &HistoryUpdate{Row: rh, Cells: 2}
}

func TestDowngradeToJSONL_StatusCodes(t *testing.T) {
	for _, status := range []int{
		http.StatusUnsupportedMediaType,
		http.StatusBadRequest,
		http.StatusRequestEntityTooLarge,
	} {
		t.Run(fmt.Sprintf("%d", status), func(t *testing.T) {
			fs, server, logs, stats := newDowngradeTestStream(t, rejectProto(status), 0)
			const startOffset = 10
			fs.Start("entity", "project", "run", "", FileStreamOffsetMap{
				HistoryChunk: startOffset,
			})

			streamHistorySteps(fs, 0, 3)
			fs.FinishWithExit(0)

			assertDowngraded(t, server.Requests(), logs, stats, startOffset, status, 3)
		})
	}
}

func TestDowngradeToJSONL_HeartbeatBeforeHistory(t *testing.T) {
	fs, server, logs, stats := newDowngradeTestStream(
		t, rejectProto(http.StatusUnsupportedMediaType), 0,
	)
	const startOffset = 10
	fs.Start("entity", "project", "run", "", FileStreamOffsetMap{
		HistoryChunk: startOffset,
	})

	feedback := make(chan map[string]any, 2)
	require.NoError(t, fs.send(&FileStreamRequestJSON{}, feedback))
	streamHistorySteps(fs, 0, 2)
	fs.FinishWithExit(0)

	assertDowngraded(
		t, server.Requests(), logs, stats,
		startOffset, http.StatusUnsupportedMediaType, 2,
	)
}

func TestDowngradeToJSONL_EventsBeforeHistory(t *testing.T) {
	firstProtoSeen := make(chan struct{})
	var once sync.Once
	reject := rejectProto(http.StatusUnsupportedMediaType)
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") == protoContentType {
			once.Do(func() { close(firstProtoSeen) })
		}
		reject(w, r)
	}

	fs, server, logs, stats := newDowngradeTestStream(t, handler, 0)
	const startOffset = 10
	fs.Start("entity", "project", "run", "", FileStreamOffsetMap{
		HistoryChunk: startOffset,
	})

	fs.StreamUpdate(&StatsUpdate{
		StartTime: time.Unix(0, 0),
		Record: &spb.StatsRecord{
			Timestamp: timestamppb.New(time.Unix(1, 0)),
			Item:      []*spb.StatsItem{{Key: "cpu", ValueJson: "42"}},
		},
	})
	<-firstProtoSeen
	streamHistorySteps(fs, 0, 2)
	fs.FinishWithExit(0)

	bodies := assertDowngraded(
		t, server.Requests(), logs, stats,
		startOffset, http.StatusUnsupportedMediaType, 2,
	)
	sawEvents := false
	for _, body := range bodies {
		if events, ok := body.Files[EventsFileName]; ok && len(events.Content) > 0 {
			sawEvents = true
		}
	}
	assert.True(t, sawEvents)
}

func TestDowngradeToJSONL_QueuedRows(t *testing.T) {
	firstProtoSeen := make(chan struct{})
	releaseFirstProto := make(chan struct{})
	var once sync.Once
	reject := rejectProto(http.StatusUnsupportedMediaType)
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") == protoContentType {
			once.Do(func() {
				close(firstProtoSeen)
				<-releaseFirstProto
			})
		}
		reject(w, r)
	}

	fs, server, logs, stats := newDowngradeTestStream(t, handler, 160)
	const startOffset = 10
	fs.Start("entity", "project", "run", "", FileStreamOffsetMap{
		HistoryChunk: startOffset,
	})

	// Block row 0 in send() so later typed rows queue in TransmitChan,
	// CollectLoop's buffer, and the input channel before downgrade.
	fs.StreamUpdate(historyUpdate(0, "private-metric-key", strings.Repeat("a", 80)))
	<-firstProtoSeen
	for i := int64(1); i < 6; i++ {
		fs.StreamUpdate(historyUpdate(i, "private-metric-key", strings.Repeat("b", 80)))
	}
	close(releaseFirstProto)
	streamHistorySteps(fs, 6, 8)
	fs.FinishWithExit(0)

	assertDowngraded(
		t, server.Requests(), logs, stats,
		startOffset, http.StatusUnsupportedMediaType, 8,
	)
}

func streamHistorySteps(fs *fileStream, from, to int) {
	for i := from; i < to; i++ {
		fs.StreamUpdate(historyUpdate(int64(i), "private-metric-key", fmt.Sprintf("v%d", i)))
	}
}

func assertDowngraded(
	t *testing.T,
	reqs []apitest.RequestCopy,
	logs *bytes.Buffer,
	stats *filestreamstats.Stats,
	startOffset int,
	wantStatus int,
	wantTotalSteps int,
) []FileStreamRequestJSON {
	t.Helper()
	require.NotEmpty(t, reqs)
	assert.Equal(t, protoContentType, reqs[0].Header.Get("Content-Type"))

	var bodies []FileStreamRequestJSON
	var gotSteps []int64
	nextOffset := startOffset
	for _, req := range reqs[1:] {
		assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
		var body FileStreamRequestJSON
		require.NoError(t, json.Unmarshal(req.Body, &body))
		bodies = append(bodies, body)
		if hist, ok := body.Files[HistoryFileName]; ok {
			assert.Equal(t, nextOffset, hist.Offset)
			nextOffset += len(hist.Content)
			gotSteps = append(gotSteps, extractSteps(t, hist.Content)...)
		}
	}

	wantSteps := make([]int64, wantTotalSteps)
	for i := range wantTotalSteps {
		wantSteps[i] = int64(i)
	}
	assert.Equal(t, wantSteps, gotSteps)
	assert.Equal(t, filestreamstats.WireEncodingJSONL, stats.WireEncoding())

	logOutput := logs.String()
	assert.Equal(t, 1, strings.Count(logOutput, "downgrading to JSONL"))
	assert.Contains(t, logOutput, fmt.Sprintf(`"status":%d`, wantStatus))
	assert.NotContains(t, logOutput, "secret-server-response-body")
	assert.NotContains(t, logOutput, "private-metric-key")

	return bodies
}

func extractSteps(t *testing.T, lines []string) []int64 {
	t.Helper()
	steps := make([]int64, 0, len(lines))
	for _, line := range lines {
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &parsed))
		steps = append(steps, int64(parsed["_step"].(float64)))
	}
	return steps
}

func cpuSample(sec int64, label string) *spb.SystemMetricsSample {
	return &spb.SystemMetricsSample{
		Timestamp: timestamppb.New(time.Unix(sec, 500_000_000)),
		Writer:    &spb.WriterInfo{Label: label},
		Process:   &spb.ProcessMetrics{CpuRatio: proto.Float64(0.25)},
	}
}

func rejectProto(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") == protoContentType {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "secret-server-response-body")
			return
		}
		_, _ = io.WriteString(w, "{}")
	}
}

func TestDowngradeAtHistoryChunkBoundary(t *testing.T) {
	const (
		requestLimit = 192
		startOffset  = 7
		rowCount     = 3
	)
	for _, tc := range []struct {
		name     string
		rejectAt int
	}{
		{name: "first", rejectAt: 0},
		{name: "middle", rejectAt: 1},
		{name: "last", rejectAt: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, server, _, _ := newDowngradeTestStream(
				t,
				rejectTypedRequestAt(tc.rejectAt),
				requestLimit,
			)
			fs.typedHistoryNegotiated = true
			fs.path = "files/entity/project/run/file_stream"
			state := &FileStreamState{
				MaxRequestSizeBytes: fs.requestSizeLimit(),
				HistoryLineNum:      startOffset,
			}
			updates := make(chan Update, rowCount)
			for step := range rowCount {
				updates <- historyUpdate(int64(step), "metric", strings.Repeat("x", requestLimit*2/3))
			}
			close(updates)

			requests := CollectLoop{
				Logger:            fs.logger,
				Printer:           fs.printer,
				TransmitRateLimit: fs.transmitRateLimit,
			}.Start(state, fs.startProcessingUpdates(updates))
			defer requests.IgnoreFutureRequests()
			for req, ok := requests.NextRequest(nil); ok; req, ok = requests.NextRequest(nil) {
				feedback := make(chan map[string]any, rowCount)
				require.True(t, fs.send(req, feedback) == nil, "sending history failed")
			}

			require.Equal(t, state.HistoryLineNum, checkDowngradeOffsets(
				t, server.Requests(), startOffset, rowCount, tc.rejectAt,
			))
		})
	}
}

type syncUpdate chan struct{}

func (s syncUpdate) Apply(ctx UpdateContext) error {
	ctx.MakeRequest(&FileStreamRequest{})
	close(s)
	return nil
}

func TestDowngradeFlushesMixedHistoryWhileOpen(t *testing.T) {
	const startOffset = 7
	fs, server, _, _ := newDowngradeTestStream(t, rejectProto(http.StatusUnsupportedMediaType), 0)
	fs.typedHistoryNegotiated = true
	fs.path = "files/entity/project/run/file_stream"
	state := &FileStreamState{
		MaxRequestSizeBytes: fs.requestSizeLimit(),
		HistoryLineNum:      startOffset,
	}

	updates := make(chan Update)
	defer close(updates)
	requests := CollectLoop{
		Logger:            fs.logger,
		Printer:           fs.printer,
		TransmitRateLimit: fs.transmitRateLimit,
	}.Start(state, fs.startProcessingUpdates(updates))
	defer requests.IgnoreFutureRequests()

	syncCollectLoop := func() {
		done := make(syncUpdate)
		updates <- done
		<-done
	}

	// Pop row 0 as typed history before queuing later rows.
	updates <- historyUpdate(0, "metric", "v0")
	req0, ok := requests.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.NotNil(t, req0.TypedHistory)

	// Queue row 1 as typed history in CollectLoop's buffer, then downgrade on row 0.
	updates <- historyUpdate(1, "metric", "v1")
	syncCollectLoop()
	feedback := make(chan map[string]any, 4)
	require.NoError(t, fs.send(req0, feedback))

	// Queue row 2 as JSONL into the same buffer and leave input open.
	updates <- historyUpdate(2, "metric", "v2")
	syncCollectLoop()

	req1, ok := requests.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.NotNil(t, req1.TypedHistory)
	require.Empty(t, req1.Files)
	require.NoError(t, fs.send(req1, feedback))

	// Without another update or closing input, the buffered JSONL row must go out next.
	req2, ok := requests.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.Nil(t, req2.TypedHistory)
	require.Equal(t, startOffset+2, req2.Files[HistoryFileName].Offset)
	require.NoError(t, fs.send(req2, feedback))

	require.Equal(t, state.HistoryLineNum, checkDowngradeOffsets(
		t, server.Requests(), startOffset, 3, 0,
	))
}

func rejectTypedRequestAt(rejectAt int) http.HandlerFunc {
	protoAttempts := 0
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") == protoContentType {
			protoAttempts++
			if protoAttempts == rejectAt+1 {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
		}
		_, _ = io.WriteString(w, `{}`)
	}
}

func checkDowngradeOffsets(
	t *testing.T,
	requests []apitest.RequestCopy,
	startOffset, wantRows, rejectAt int,
) int {
	t.Helper()
	require.Len(t, requests, wantRows+1)
	nextOffset := startOffset
	for i, request := range requests {
		step := int64(nextOffset - startOffset)
		if i <= rejectAt {
			history := decodeProtobufRequest(t, request, false).History
			require.NotNil(t, history)
			require.EqualValues(t, nextOffset, history.Offset)
			require.EqualValues(t, 1, history.RowCount)
			require.Len(t, history.GetBatch().GetRowEnds(), 1)
			require.True(
				t,
				slices.Equal(history.GetBatch().GetSeqs(), []int64{step}),
				"incorrect typed row",
			)
			if i == rejectAt {
				continue
			}
			nextOffset += int(history.RowCount)
		} else {
			require.Equal(t, "application/json", request.Header.Get("Content-Type"))
			var upload FileStreamRequestJSON
			require.NoError(t, json.Unmarshal(request.Body, &upload))
			chunk := upload.Files[HistoryFileName]
			require.Equal(t, nextOffset, chunk.Offset)
			require.Len(t, chunk.Content, 1)
			require.True(
				t,
				slices.Equal(extractSteps(t, chunk.Content), []int64{step}),
				"incorrect JSONL row",
			)
			nextOffset += len(chunk.Content)
		}
	}
	return nextOffset
}

func TestDowngradeSystemMetricsWithoutHistory(t *testing.T) {
	fs, server, _, _ := newDowngradeTestStream(t, rejectProto(http.StatusRequestEntityTooLarge), 0)
	fs.settings.Proto.XFileStreamHistoryEncoding = nil
	fs.Start("entity", "project", "run", "", nil)
	defer fs.FinishWithoutExit()

	require.True(t, fs.typedSystemMetricsEnabled())

	// Simulate a second sample already queued when the first upload fails.
	feedback := make(chan map[string]any, 2)
	for offset := int64(7); offset <= 8; offset++ {
		data := &FileStreamRequestJSON{SystemMetrics: &filestreamv1.SystemMetricsChunk{
			Offset:       offset,
			RunStartedAt: timestamppb.New(time.Unix(100, 0)),
			Records:      []*spb.SystemMetricsSample{cpuSample(102, "worker")},
		}}
		require.NoError(t, fs.send(data, feedback))
	}
	require.False(t, fs.typedSystemMetricsEnabled())
	reqs := server.Requests()
	require.Len(t, reqs, 3)
	assert.Equal(t, protoContentType, reqs[0].Header.Get("Content-Type"))
	for i, req := range reqs[1:] {
		require.Equal(t, "application/json", req.Header.Get("Content-Type"))
		var body FileStreamRequestJSON
		require.NoError(t, json.Unmarshal(req.Body, &body))
		events := body.Files[EventsFileName]
		assert.Equal(t, 7+i, events.Offset)
		assert.Len(t, events.Content, 1)
	}
}

func TestDowngradeSplitResend(t *testing.T) {
	const budget, lineLimit = 400, 140
	handler := rejectProto(http.StatusUnsupportedMediaType)
	fs, server, logs, _ := newDowngradeTestStream(t, handler, budget)
	fs.settings.Proto.XFileStreamMaxLineBytes = wrapperspb.Int32(lineLimit)
	fs.Start("entity", "project", "run", "", nil)
	defer fs.FinishWithoutExit()

	// The batch stores the long key once. JSON repeats it for each step.
	request := typedHistoryUpdate()
	for i := range 7 {
		request.TypedHistory.Append(historyRow(t, int64(i), strings.Repeat("m", 64), "x"))
	}
	// The middle sample fits as protobuf but exceeds the line limit as JSON.
	for i, label := range []string{"a", strings.Repeat("w", 84), "b"} {
		sample := cpuSample(102+int64(i), label)
		request.Events = append(request.Events, Event{
			sample: sample, sampleBytes: proto.Size(sample), startTime: time.Unix(100, 0),
		})
	}
	request.ConsoleLines = &sparselist.SparseList[string]{}
	request.ConsoleLines.Put(3, "log line")
	request.UploadedFiles = map[string]struct{}{"model.bin": {}}
	request.Preempting = true
	request.Complete = true
	state := FileStreamState{
		MaxRequestSizeBytes: budget,
		MaxFileLineSize:     lineLimit,
		HistoryLineNum:      20,
		EventsLineNum:       7,
		SummaryLineNum:      2,
		UnsentSummary:       `{"acc":1}`,
	}
	data, more := popTypedHistoryForTest(&state, request)
	require.False(t, more)

	feedback := make(chan map[string]any, 10)
	require.NoError(t, fs.send(data, feedback))

	reqs := server.Requests()
	require.GreaterOrEqual(t, len(reqs), 4, "1 rejected proto + at least 3 JSONL chunks")
	assert.Equal(t, protoContentType, reqs[0].Header.Get("Content-Type"))

	jsonReqs := reqs[1:]
	var gotSteps []int64
	var events []string
	for i, req := range jsonReqs {
		assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
		var body FileStreamRequestJSON
		require.NoError(t, json.Unmarshal(req.Body, &body))
		if hist, ok := body.Files[HistoryFileName]; ok {
			assert.Equal(t, 20+len(gotSteps), hist.Offset)
			gotSteps = append(gotSteps, extractSteps(t, hist.Content)...)
		}
		if chunk, ok := body.Files[EventsFileName]; ok {
			assert.Equal(t, 7+len(events), chunk.Offset)
			events = append(events, chunk.Content...)
		}
		isLast := i == len(jsonReqs)-1
		if !isLast {
			assert.NotContains(t, body.Files, SummaryFileName)
			assert.NotContains(t, body.Files, OutputFileName)
			assert.Empty(t, body.Uploaded)
			assert.Nil(t, body.Preempting)
			assert.Nil(t, body.Complete)
			assert.Nil(t, body.ExitCode)
		} else {
			assert.Equal(t, data.Files[SummaryFileName], body.Files[SummaryFileName])
			assert.Equal(t, data.Files[OutputFileName], body.Files[OutputFileName])
			assert.Equal(t, data.Uploaded, body.Uploaded)
			assert.Equal(t, data.Preempting, body.Preempting)
			assert.Equal(t, data.Complete, body.Complete)
			assert.Equal(t, data.ExitCode, body.ExitCode)
		}
	}
	assert.Equal(t, []int64{0, 1, 2, 3, 4, 5, 6}, gotSteps)
	assert.Contains(t, logs.String(), "system metrics line too long")
	wantEvents := []string{
		`{"_wandb":true,"_timestamp":102.5,"_runtime":2.5,"system.cpu/l:a":25}`,
		`{"_wandb":true,"_timestamp":103.5,"_runtime":3.5}`,
		`{"_wandb":true,"_timestamp":104.5,"_runtime":4.5,"system.cpu/l:b":25}`,
	}
	require.Len(t, events, len(wantEvents))
	for i, want := range wantEvents {
		assert.JSONEq(t, want, events[i])
	}
}

func TestDowngradeTailCountsRunEvents(t *testing.T) {
	const budget = 400
	fs, _, _, _ := newDowngradeTestStream(t, rejectProto(http.StatusUnsupportedMediaType), budget)

	request := typedHistoryUpdate()
	for i := range 3 {
		request.TypedHistory.Append(historyRow(t, int64(i), strings.Repeat("m", 64), "x"))
	}
	state := FileStreamState{MaxRequestSizeBytes: budget, MaxFileLineSize: budget}
	data, more := popTypedHistoryForTest(&state, request)
	require.False(t, more)
	event := `{"id":"e1","name":"` + strings.Repeat("e", 200) + `"}`
	data.RunEvents = []string{event}

	var emitted []*FileStreamRequestJSON
	require.NoError(t, fs.forEachDowngradedJSONL(data, func(r *FileStreamRequestJSON) error {
		emitted = append(emitted, r)
		return nil
	}))

	require.Len(t, emitted, 2)
	assert.Empty(t, emitted[0].RunEvents)
	last := emitted[len(emitted)-1]
	assert.Equal(t, []string{event}, last.RunEvents)
	assert.NotContains(t, last.Files, HistoryFileName)
	body, err := json.Marshal(last)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(body), budget)
}

func TestDowngradeSecondFailureStopsStream(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") == protoContentType {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "bad jsonl")
	}

	fs, server, _, _ := newDowngradeTestStream(t, handler, 0)
	fs.Start("entity", "project", "run", "", nil)
	fs.StreamUpdate(historyUpdate(0, "loss", "1.0"))
	fs.FinishWithExit(0)

	assert.True(t, fs.isDead())
	reqs := server.Requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, protoContentType, reqs[0].Header.Get("Content-Type"))
	assert.Equal(t, "application/json", reqs[1].Header.Get("Content-Type"))
}

func TestPrepareRequest_RunEvents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		skipLog bool
		warning string
	}{
		{"unsupported with log", false, false, "Run events will not be uploaded to this W&B server; they remain in the run's transaction log (local run files)."},
		{"unsupported without log", false, true, "Run events will not be uploaded to this W&B server."},
		{"supported with log", true, false, ""},
		{"supported without log", true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			printer := observability.NewPrinter(10)
			fs := &fileStream{
				beforeRunEndCtx: t.Context(),
				baseURL:         &url.URL{Scheme: "https", Host: "example.com"},
				settings: settings.From(
					&spb.Settings{
						XFileStreamNoGzip:   wrapperspb.Bool(true),
						XSkipTransactionLog: wrapperspb.Bool(tc.skipLog),
					},
				),
				logger:           observabilitytest.NewTestLogger(t),
				printer:          printer,
				runEventsEnabled: tc.enabled,
			}
			prepare := func(
				metrics *filestreamv1.SystemMetricsChunk,
			) (body []byte, contentType, encoding string) {
				t.Helper()
				complete, preempting, exitCode := true, true, int32(42)
				data := &FileStreamRequestJSON{
					RunEvents: []string{`{"event_id":"first"}`},
					Files: map[string]OffsetAndContent{
						HistoryFileName: {Offset: 5, Content: []string{`{"loss":1}`}},
					},
					Uploaded:      []string{"model.pt"},
					Preempting:    &preempting,
					SummaryDelta:  true,
					Complete:      &complete,
					ExitCode:      &exitCode,
					SystemMetrics: metrics,
				}
				var report filestreamstats.RequestReport
				req, err := fs.prepareRequest(t.Context(), data, &report)
				require.NoError(t, err)
				raw, err := req.BodyBytes()
				require.NoError(t, err)
				return raw, req.Header.Get("Content-Type"), report.WireEncoding
			}

			jsonBody, jsonType, jsonEncoding := prepare(nil)
			t.Run("JSON", func(t *testing.T) {
				assert.Equal(t, "application/json", jsonType)
				assert.Equal(t, filestreamstats.WireEncodingJSONL, jsonEncoding)
				var body map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(jsonBody, &body))
				if tc.enabled {
					assert.JSONEq(t, `["{\"event_id\":\"first\"}"]`, string(body["run_events"]))
				} else {
					assert.NotContains(t, body, "run_events")
				}
				delete(body, "run_events")
				rest, err := json.Marshal(body)
				require.NoError(t, err)
				assert.JSONEq(t, `{
					"files":{"wandb-history.jsonl":{"offset":5,"content":["{\"loss\":1}"]}},
					"uploaded":["model.pt"],"preempting":true,"summary_delta":true,
					"complete":true,"exitcode":42
				}`, string(rest))
			})

			protoBody, protoType, protoEncoding := prepare(&filestreamv1.SystemMetricsChunk{
				Records: []*spb.SystemMetricsSample{{Sequence: 1}},
			})
			t.Run("protobuf", func(t *testing.T) {
				assert.Equal(t, protoContentType, protoType)
				assert.Equal(t, filestreamstats.WireEncodingProtoV1, protoEncoding)
				var upload filestreamv1.FileStreamUpload
				require.NoError(t, proto.Unmarshal(protoBody, &upload))
				require.Len(t, upload.GetSystemMetrics().GetRecords(), 1)
				if tc.enabled {
					assert.Equal(t, []string{`{"event_id":"first"}`}, upload.GetRunEvents())
				} else {
					assert.Empty(t, upload.GetRunEvents())
				}
			})

			warnings := printer.Read()
			if tc.enabled {
				assert.Empty(t, warnings)
			} else {
				require.Len(t, warnings, 1)
				assert.Equal(t, observability.Warning, warnings[0].Severity)
				assert.Equal(t, tc.warning, warnings[0].Content)
			}
		})
	}
}

func TestSend_RunEventsOmittedOnFeatureLookupFailure(t *testing.T) {
	requests := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		requests <- body
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	client := gqlmock.NewMockClient()
	client.StubMatchWithError(gqlmock.WithOpName("ServerFeaturesQuery"), errors.New("down"))
	logger := observabilitytest.NewTestLogger(t)
	fs := &fileStream{
		beforeRunEndCtx: t.Context(),
		baseURL:         baseURL,
		settings:        settings.From(&spb.Settings{XFileStreamNoGzip: wrapperspb.Bool(true)}),
		logger:          logger,
		printer:         observability.NewPrinter(10),
		featureProvider: featurechecker.New(client, logger),
		apiClient:       api.NewClient(api.ClientOptions{NonRetryTimeout: time.Second}),
		operations:      wboperation.NewOperations(),
	}
	fs.fetchInitialState("entity", "project", nil)
	data := &FileStreamRequestJSON{
		RunEvents: []string{`{"event_id":"omitted"}`},
		Files: map[string]OffsetAndContent{
			HistoryFileName: {Offset: 5, Content: []string{`{"loss":1}`}},
		},
	}

	require.NoError(t, fs.send(data, make(chan map[string]any, 1)))

	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(<-requests, &body))
	assert.NotContains(t, body, "run_events")
	assert.JSONEq(
		t,
		`{"wandb-history.jsonl":{"offset":5,"content":["{\"loss\":1}"]}}`,
		string(body["files"]),
	)
	assert.Len(t, client.AllRequests(), 1)
	assert.True(t, client.AllStubsUsed())
}

func TestPrepareRequest_WithoutEventsDoesNotWarn(t *testing.T) {
	fs := &fileStream{
		baseURL:  &url.URL{Scheme: "https", Host: "example.com"},
		settings: settings.From(&spb.Settings{XFileStreamNoGzip: wrapperspb.Bool(true)}),
		printer:  observability.NewPrinter(10),
	}
	var report filestreamstats.RequestReport
	_, err := fs.prepareRequest(t.Context(), &FileStreamRequestJSON{}, &report)
	require.NoError(t, err)
	assert.Empty(t, fs.printer.Read())
}
