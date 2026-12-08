package filestream

import (
	"encoding/json"
	"errors"
	"net/url"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/settings"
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
	for _, enabled := range []bool{false, true} {
		name := map[bool]string{false: "unsupported", true: "supported"}[enabled]
		t.Run(name, func(t *testing.T) {
			printer := observability.NewPrinter(10)
			fs := &fileStream{
				beforeRunEndCtx: t.Context(),
				baseURL:         &url.URL{Scheme: "https", Host: "example.com"},
				settings: settings.From(
					&spb.Settings{XFileStreamNoGzip: wrapperspb.Bool(true)},
				),
				logger:  observabilitytest.NewTestLogger(t),
				printer: printer,
				featureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
					spb.ServerFeature_RUN_EVENTS: enabled,
				}),
			}
			complete, preempting, exitCode := true, true, int32(42)
			data := &FileStreamRequestJSON{
				RunEvents: []string{`{"event_id":"first"}`},
				Files: map[string]OffsetAndContent{
					HistoryFileName: {Offset: 5, Content: []string{`{"loss":1}`}},
				},
				Uploaded: []string{"model.pt"}, Preempting: &preempting,
				SummaryDelta: true, Complete: &complete, ExitCode: &exitCode,
			}
			for range 3 {
				var report filestreamstats.RequestReport
				req, err := fs.prepareRequest(t.Context(), data, &report)
				require.NoError(t, err)
				var body map[string]json.RawMessage
				raw, err := req.BodyBytes()
				require.NoError(t, err)
				require.NoError(t, json.Unmarshal(raw, &body))
				if enabled {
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
				assert.Equal(t, []string{`{"event_id":"first"}`}, data.RunEvents)
			}
			warnings := printer.Read()
			if enabled {
				assert.Empty(t, warnings)
			} else {
				require.Len(t, warnings, 1)
				assert.Equal(t, observability.Warning, warnings[0].Severity)
				assert.Contains(t, warnings[0].Content, "not be uploaded")
				assert.Contains(t, warnings[0].Content, "transaction log (local run files)")
			}
		})
	}
}

func TestPrepareRequest_RunEventsSurviveFeatureLookupFailure(t *testing.T) {
	client := gqlmock.NewMockClient()
	client.StubMatchWithError(gqlmock.WithOpName("ServerFeaturesQuery"), errors.New("down"))
	client.StubMatchOnce(gqlmock.WithOpName("ServerFeaturesQuery"),
		`{"serverInfo":{"features":[{"name":"RUN_EVENTS","isEnabled":true}]}}`)
	logger := observabilitytest.NewTestLogger(t)
	fs := &fileStream{
		beforeRunEndCtx: t.Context(),
		baseURL:         &url.URL{Scheme: "https", Host: "example.com"},
		settings:        settings.From(&spb.Settings{XFileStreamNoGzip: wrapperspb.Bool(true)}),
		logger:          logger,
		printer:         observability.NewPrinter(10),
		featureProvider: featurechecker.New(client, logger),
	}
	data := &FileStreamRequestJSON{RunEvents: []string{`{"event_id":"retry"}`}}
	for _, wantEvents := range []bool{false, true} {
		var report filestreamstats.RequestReport
		req, err := fs.prepareRequest(t.Context(), data, &report)
		require.NoError(t, err)
		var body map[string]json.RawMessage
		raw, err := req.BodyBytes()
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &body))
		assert.Equal(t, wantEvents, body["run_events"] != nil)
	}
	assert.Equal(t, []string{`{"event_id":"retry"}`}, data.RunEvents)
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
