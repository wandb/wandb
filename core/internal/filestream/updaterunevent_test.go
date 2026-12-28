package filestream_test

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/featurechecker"
	. "github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestRunEventUpdate_JSON(t *testing.T) {
	for _, tc := range []struct {
		name   string
		event  *spb.EventRecord
		suffix string
	}{
		{"none", &spb.EventRecord{}, ""},
		{"step zero", &spb.EventRecord{Anchor: &spb.EventRecord_Step{Step: 0}}, `,"step":0`},
		{"metric zero", &spb.EventRecord{Anchor: &spb.EventRecord_Metric{Metric: &spb.EventMetricAnchor{Name: "tokens", Value: 0}}}, `,"at_metric":"tokens","at_metric_value":0`},
		{"metric exponent", &spb.EventRecord{Anchor: &spb.EventRecord_Metric{Metric: &spb.EventMetricAnchor{Name: "tokens", Value: 4.2e9}}}, `,"at_metric":"tokens","at_metric_value":4.2e+09`},
		{"time zero", &spb.EventRecord{Anchor: &spb.EventRecord_Time{Time: timestamppb.New(time.UnixMilli(0))}}, `,"at_time_ms":0`},
		{"message empty", &spb.EventRecord{Message: proto.String("")}, `,"message":""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := tc.event
			event.EventId = "stable-id"
			event.LoggedAt = timestamppb.New(time.UnixMilli(1234))
			event.Name = "checkpoint"
			event.Level = spb.EventLevel_EVENT_LEVEL_WARN
			var request *FileStreamRequest
			update, err := NewRunEventUpdate(event)
			require.NoError(t, err)
			require.NoError(t, update.Apply(UpdateContext{
				MakeRequest: func(r *FileStreamRequest) { request = r },
			}))
			require.Len(t, request.RunEvents, 1)
			want := `{"event_id":"stable-id","logged_at_ms":1234,"name":"checkpoint","level":"WARN"` + tc.suffix + `,"attributes":{}}`
			assert.Equal(t, want, request.RunEvents[0])
			chunk, more := pop(t, &FileStreamState{MaxRequestSizeBytes: 10000}, request)
			assert.False(t, more)
			assert.False(t, chunk.IsHeartbeat())
			encoded, err := json.Marshal(chunk)
			require.NoError(t, err)
			var wire map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(encoded, &wire))
			assert.NotContains(t, wire, "events")
			var lines []string
			require.NoError(t, json.Unmarshal(wire["run_events"], &lines))
			assert.Equal(t, []string{want}, lines)
		})
	}
}

func TestRunEventUpdate_Attributes(t *testing.T) {
	var request *FileStreamRequest
	update, err := NewRunEventUpdate(&spb.EventRecord{
		EventId:  "id",
		Name:     "checkpoint",
		Message:  proto.String("Saved"),
		Level:    spb.EventLevel_EVENT_LEVEL_INFO,
		LoggedAt: timestamppb.New(time.UnixMilli(1234)),
		Attributes: map[string]*spb.EventAttributeValue{
			"text":          {Value: &spb.EventAttributeValue_Text{Text: "model"}},
			"count":         {Value: &spb.EventAttributeValue_Integer{Integer: math.MinInt64}},
			"score":         {Value: &spb.EventAttributeValue_Number{Number: 4.2e9}},
			"negative_zero": {Value: &spb.EventAttributeValue_Number{Number: math.Copysign(0, -1)}},
			"saved":         {Value: &spb.EventAttributeValue_Boolean{Boolean: false}},
		},
	})
	require.NoError(t, err)
	require.NoError(
		t,
		update.Apply(UpdateContext{MakeRequest: func(r *FileStreamRequest) { request = r }}),
	)
	assert.Equal(
		t,
		`{"event_id":"id","logged_at_ms":1234,"name":"checkpoint","level":"INFO","message":"Saved","attributes":{"count":{"type":"int64","value":"-9223372036854775808"},"negative_zero":{"type":"float64","value":"-0"},"saved":{"type":"bool","value":"false"},"score":{"type":"float64","value":"4.2e+09"},"text":{"type":"string","value":"model"}}}`,
		request.RunEvents[0],
	)
}

func TestRunEventUpdate_NonFiniteAttributes(t *testing.T) {
	for _, tc := range []struct {
		value float64
		want  string
	}{
		{math.Inf(1), "+Inf"},
		{math.Inf(-1), "-Inf"},
		{math.NaN(), "NaN"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			update, err := NewRunEventUpdate(&spb.EventRecord{
				Attributes: map[string]*spb.EventAttributeValue{
					"grad_norm": {Value: &spb.EventAttributeValue_Number{Number: tc.value}},
				},
			})
			require.NoError(t, err)
			var event struct {
				Attributes map[string]map[string]string `json:"attributes"`
			}
			require.NoError(t, json.Unmarshal([]byte(update), &event))
			want := map[string]string{"type": "float64", "value": tc.want}
			assert.Equal(t, want, event.Attributes["grad_norm"])
		})
	}
}

func TestRunEvents_MergeAndSplit(t *testing.T) {
	first := `{"event_id":"first"}`
	second := `{"event_id":"second"}`
	request := &FileStreamRequest{
		HistoryLines: []string{"history"},
		Events:       []Event{{Line: "system"}},
		RunEvents:    []string{first},
	}
	request.Merge(&FileStreamRequest{RunEvents: []string{second}, Complete: true})
	require.Equal(t, []string{first, second}, request.RunEvents)
	state := &FileStreamState{MaxRequestSizeBytes: 1}
	assert.True(t, state.IsAtSizeLimit(&FileStreamRequest{RunEvents: request.RunEvents}))
	var chunks []*FileStreamRequestJSON
	for more := true; more; {
		var chunk *FileStreamRequestJSON
		chunk, more = pop(t, state, request)
		chunks = append(chunks, chunk)
		require.LessOrEqual(t, len(chunks), 4)
		if more {
			assert.Nil(t, chunk.Complete)
		}
	}
	require.Len(t, chunks, 4)
	assert.Equal(t, []string{"history"}, chunks[0].Files[HistoryFileName].Content)
	assert.Equal(t, []string{"system"}, chunks[1].Files[EventsFileName].Content)
	assert.Equal(t, []string{first}, chunks[2].RunEvents)
	assert.Equal(t, []string{second}, chunks[3].RunEvents)
	require.NotNil(t, chunks[3].Complete)
	assert.True(t, *chunks[3].Complete)
	assert.Empty(t, request.RunEvents)
	chunk, more := pop(t, state, request)
	assert.False(t, more)
	assert.Empty(t, chunk.RunEvents)
}

func TestRunEvents_WithSummaryDelta(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes:  1,
		MaxFileLineSize:      99,
		IncrementalSummaries: true,
	}
	request := &FileStreamRequest{
		RunEvents: []string{`{"event_id":"first"}`},
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("set"), 1).
			SetFromHistory(pathtree.PathOf("logged"), 2),
		Complete: true,
	}

	first, more := pop(t, state, request)
	require.True(t, more)
	assert.Equal(t, []string{`{"event_id":"first"}`}, first.RunEvents)
	assert.NotContains(t, first.Files, SummaryFileName)
	assert.False(t, first.SummaryDelta)
	assert.Nil(t, first.Complete)

	last, more := pop(t, state, request)
	require.False(t, more)
	assert.Empty(t, last.RunEvents)
	assert.Equal(t, []string{`{"set":1}`}, last.Files[SummaryFileName].Content)
	assert.True(t, last.SummaryDelta)
	require.NotNil(t, last.Complete)
	assert.True(t, *last.Complete)
	assert.Nil(t, state.RunSummary)
}

func TestRunEvents_BeforeStartAndRetry(t *testing.T) {
	var bodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/files/entity/project/run/file_stream", r.URL.Path)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		bodies = append(bodies, body)
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			_, _ = w.Write([]byte("{}"))
		}
	}))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	logger := observabilitytest.NewTestLogger(t)
	printer := observability.NewPrinter(0)
	defer printer.Close()
	factory := &FileStreamFactory{
		BaseURL: baseURL, Settings: settings.From(&spb.Settings{}),
		Logger: logger, Printer: printer,
		FeatureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
			spb.ServerFeature_RUN_EVENTS: true,
		}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fs := factory.New(api.NewClient(api.ClientOptions{
		RetryMax: 1, RetryWaitMin: time.Nanosecond, RetryWaitMax: time.Nanosecond,
	}), ctx, time.Hour, rate.NewLimiter(rate.Inf, 1))
	for _, id := range []string{"first", "second"} {
		update, err := NewRunEventUpdate(&spb.EventRecord{EventId: id})
		require.NoError(t, err)
		fs.StreamUpdate(update)
	}
	fs.Start("entity", "project", "run", "", nil)
	fs.FinishWithoutExit()

	require.GreaterOrEqual(t, len(bodies), 2)
	assert.Equal(t, bodies[0], bodies[1])
	var ids []string
	for _, body := range bodies[1:] {
		var request struct {
			RunEvents []string `json:"run_events"`
		}
		require.NoError(t, json.Unmarshal(body, &request))
		for _, event := range request.RunEvents {
			var decoded struct {
				ID string `json:"event_id"`
			}
			require.NoError(t, json.Unmarshal([]byte(event), &decoded))
			ids = append(ids, decoded.ID)
		}
	}
	assert.Equal(t, []string{"first", "second"}, ids)
}
