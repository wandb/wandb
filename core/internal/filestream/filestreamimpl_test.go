package filestream

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/featurechecker"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/settings"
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

func TestFetchInitialState_SlowFeatureLookupFallsBackToFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := gqlmock.NewMockClient()
		client.StubMatchHang(gqlmock.WithOpName("ServerFeaturesQuery"))
		logger := observabilitytest.NewTestLogger(t)
		fs := &fileStream{
			beforeRunEndCtx: t.Context(),
			settings:        settings.New(),
			logger:          logger,
			graphqlClient:   client,
			featureProvider: featurechecker.New(client, logger),
		}

		start := time.Now()
		state := fs.fetchInitialState("entity", "project", nil)
		assert.False(t, state.IncrementalSummaries)
		assert.Equal(t, summaryDeltaQueryTimeout, time.Since(start))
		assert.Len(t, client.AllRequests(), 1)
	})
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
				logger:  observabilitytest.NewTestLogger(t),
				printer: printer,
				featureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
					spb.ServerFeature_RUN_EVENTS: tc.enabled,
				}),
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

func TestPrepareRequest_WithoutEventsDoesNotCheckFeature(t *testing.T) {
	client := gqlmock.NewMockClient()
	logger := observabilitytest.NewTestLogger(t)
	fs := &fileStream{
		beforeRunEndCtx: t.Context(),
		baseURL:         &url.URL{Scheme: "https", Host: "example.com"},
		settings:        settings.From(&spb.Settings{XFileStreamNoGzip: wrapperspb.Bool(true)}),
		logger:          logger,
		featureProvider: featurechecker.New(client, logger),
	}
	var report filestreamstats.RequestReport
	_, err := fs.prepareRequest(t.Context(), &FileStreamRequestJSON{}, &report)
	require.NoError(t, err)
	assert.Empty(t, client.AllRequests())
}
