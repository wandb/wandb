package filestream

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/sparselist"
	"github.com/wandb/wandb/core/internal/systemmetrics"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// TestProtobufBody checks the fields a protobuf body carries besides the
// typed samples.
func TestProtobufBody(t *testing.T) {
	sample := &spb.SystemMetricsSample{Host: &spb.HostMetrics{UptimeS: proto.Float64(10)}}
	console := &sparselist.SparseList[string]{}
	console.Put(2, "console 1")
	console.Put(3, "console 2")
	summary, err := runsummary.FromProto(&spb.SummaryRecord{
		Update: []*spb.SummaryItem{{Key: "loss", ValueJson: "2"}},
	})
	require.NoError(t, err)
	events := []string{`{"event_id":"first"}`, `{"event_id":"second"}`}
	request := &FileStreamRequest{
		RunEvents:      events,
		HistoryLines:   []string{`{"loss":1}`, `{"loss":2}`},
		ConsoleLines:   console,
		SummaryUpdates: summary,
		UploadedFiles:  map[string]struct{}{"model.bin": {}},
		Preempting:     true,
		Complete:       true,
		ExitCode:       3,
	}
	record := systemmetrics.StatsRecord(sample)
	record.Sample = sample
	require.NoError(t, (&StatsUpdate{Record: record}).Apply(UpdateContext{
		UseProto:    func() bool { return true },
		MakeRequest: request.Merge,
		Settings:    settings.New(),
	}))
	state := FileStreamState{
		MaxRequestSizeBytes:  1 << 20,
		MaxFileLineSize:      1 << 20,
		IncrementalSummaries: true,
	}
	data, more := state.Pop(request, observability.NewNoOpLogger(), observability.NewPrinter(0))
	require.False(t, more)
	body, contentType, err := marshalRequest(data, false)
	require.NoError(t, err)
	require.Equal(t, "application/vnd.wandb.filestream.proto+v1", contentType)
	var upload filestreamv1.FileStreamUpload
	require.NoError(t, proto.Unmarshal(body, &upload))

	files := make(map[string]*filestreamv1.FileStreamChunk)
	for _, file := range upload.Files {
		files[file.Name] = file
	}
	require.Len(t, files, 3)
	assert.Equal(t, int64(0), files[HistoryFileName].Offset)
	assert.Equal(t, []string{`{"loss":1}`, `{"loss":2}`}, files[HistoryFileName].Content)
	assert.Equal(t, int64(2), files[OutputFileName].Offset)
	assert.Equal(t, []string{"console 1", "console 2"}, files[OutputFileName].Content)
	assert.Equal(t, []string{`{"loss":2}`}, files[SummaryFileName].Content)
	assert.True(t, upload.GetSummaryDelta())
	assert.Equal(t, []string{"model.bin"}, upload.Uploaded)
	assert.True(t, upload.GetPreempting())
	assert.True(t, upload.GetComplete())
	assert.Equal(t, int32(3), upload.GetExitCode())
	assert.Len(t, upload.GetSystemMetrics().GetRecords(), 1)
	assert.Equal(t, events, upload.GetRunEvents())
}

func TestRunEventSizeWithTypedMetrics(t *testing.T) {
	sample := &spb.SystemMetricsSample{Sequence: 1}
	event := `{"event_id":"first"}`
	eventSize := proto.Size(&filestreamv1.FileStreamUpload{RunEvents: []string{event}})
	size := proto.Size(sample) + eventSize
	for _, limit := range []int{size - 1, size, size + 1} {
		request := &FileStreamRequest{
			Events:    []Event{{sample: sample, sampleBytes: proto.Size(sample)}},
			RunEvents: []string{event},
		}
		state := FileStreamState{MaxRequestSizeBytes: limit}
		assert.Equal(t, limit <= size, state.IsAtSizeLimit(request))
		data, more := state.Pop(request, observability.NewNoOpLogger(), observability.NewPrinter(0))
		require.NotNil(t, data.SystemMetrics)
		assert.Equal(t, limit < size, more)
		if more {
			assert.Empty(t, data.RunEvents)
			assert.Equal(t, []string{event}, request.RunEvents)
		} else {
			assert.Equal(t, []string{event}, data.RunEvents)
		}
	}
}

func TestProtobufBodyWithTypedHistoryAndSystemMetrics(t *testing.T) {
	row, err := metricsbatch.Prepare(runhistory.New())
	require.NoError(t, err)
	data := &FileStreamRequestJSON{
		TypedHistory:  &TypedHistoryChunk{Offset: 3, Rows: []*metricsbatch.Row{row}},
		SystemMetrics: &filestreamv1.SystemMetricsChunk{Offset: 5},
	}

	body, contentType, err := marshalRequest(data, true)
	require.NoError(t, err)
	require.Equal(t, protoContentType, contentType)
	var upload filestreamv1.FileStreamUpload
	require.NoError(t, proto.Unmarshal(body, &upload))
	require.NotNil(t, upload.History)
	assert.Equal(t, int64(3), upload.History.Offset)
	assert.Equal(t, int64(1), upload.History.RowCount)
	require.NotNil(t, upload.SystemMetrics)
	assert.EqualValues(t, 5, upload.SystemMetrics.Offset)
}

func TestOversizedTypedSampleIsSkipped(t *testing.T) {
	request := &FileStreamRequest{}
	sample := &spb.SystemMetricsSample{Host: &spb.HostMetrics{UptimeS: proto.Float64(1)}}

	require.NoError(t, (&StatsUpdate{Record: &spb.StatsRecord{Sample: sample}}).Apply(UpdateContext{
		UseProto:    func() bool { return true },
		MakeRequest: request.Merge,
		Settings: settings.From(&spb.Settings{
			XFileStreamMaxLineBytes: wrapperspb.Int32(1),
		}),
		Logger: observability.NewNoOpLogger(),
	}))

	assert.Empty(t, request.Events)
}

func TestLegacyStatsUseJSON(t *testing.T) {
	logger := observability.NewNoOpLogger()
	request := &FileStreamRequest{}
	require.NoError(t, (&StatsUpdate{
		StartTime: time.Unix(100, 0),
		Record: &spb.StatsRecord{
			Timestamp: timestamppb.New(time.Unix(102, 500_000_000)),
			Item:      []*spb.StatsItem{{Key: "cpu", ValueJson: "25"}},
		},
	}).Apply(UpdateContext{
		UseProto: func() bool {
			t.Error("UseProto called for a record without a sample")
			return true
		},
		MakeRequest: request.Merge,
		Settings:    settings.New(),
		Logger:      logger,
	}))
	state := FileStreamState{
		MaxRequestSizeBytes: 1 << 20,
		MaxFileLineSize:     1 << 20,
	}
	data, more := state.Pop(request, logger, observability.NewPrinter(0))
	require.False(t, more)
	body, contentType, err := marshalRequest(data, false)
	require.NoError(t, err)
	require.Equal(t, "application/json", contentType)
	var upload FileStreamRequestJSON
	require.NoError(t, json.Unmarshal(body, &upload))
	events := upload.Files[EventsFileName]
	require.Len(t, events.Content, 1)
	assert.JSONEq(t,
		`{"_runtime":2.5,"_timestamp":102.5,"_wandb":true,"system.cpu":25}`,
		events.Content[0])
}

func TestProtobufWriterOverride(t *testing.T) {
	writer := &spb.WriterInfo{Id: "first"}
	other := &spb.WriterInfo{Id: "second"}
	upload := (&FileStreamRequestJSON{SystemMetrics: &filestreamv1.SystemMetricsChunk{
		Records: []*spb.SystemMetricsSample{{Writer: writer}, {Writer: other}},
	}}).toProto()
	assert.True(t, proto.Equal(writer, upload.SystemMetrics.Writer))
	assert.Nil(t, upload.SystemMetrics.Records[0].Writer)
	assert.True(t, proto.Equal(other, upload.SystemMetrics.Records[1].Writer))
}

// A synced log can contain both legacy records and typed samples. Each POST
// carries just one representation, but they share the same events offset.
func TestMixedStatsKeepLogOrder(t *testing.T) {
	request := &FileStreamRequest{}
	ctx := UpdateContext{
		UseProto:    func() bool { return true },
		MakeRequest: request.Merge,
		Settings:    settings.New(),
		Logger:      observability.NewNoOpLogger(),
	}
	for i := range 3 {
		ts := timestamppb.New(time.Unix(100+int64(i), 0))
		record := &spb.StatsRecord{Timestamp: ts}
		if i == 1 {
			record.Sample = &spb.SystemMetricsSample{Timestamp: ts, Sequence: 2}
		}
		require.NoError(t, (&StatsUpdate{Record: record, StartTime: time.Unix(100, 0)}).Apply(ctx))
	}
	request.Complete = true

	state := FileStreamState{MaxRequestSizeBytes: 1 << 20, EventsLineNum: 7}
	printer := observability.NewPrinter(0)
	first, more := state.Pop(request, ctx.Logger, printer)
	require.True(t, more)
	require.Nil(t, first.Complete)
	require.Nil(t, first.SystemMetrics)
	require.Equal(t, 7, first.Files[EventsFileName].Offset)
	require.Len(t, first.Files[EventsFileName].Content, 1)
	require.Contains(t, first.Files[EventsFileName].Content[0], `"_timestamp":100`)

	second, more := state.Pop(request, ctx.Logger, printer)
	require.True(t, more)
	require.Nil(t, second.Complete)
	require.NotContains(t, second.Files, EventsFileName)
	require.Equal(t, int64(8), second.SystemMetrics.GetOffset())
	require.Len(t, second.SystemMetrics.GetRecords(), 1)
	require.Equal(t, uint64(2), second.SystemMetrics.Records[0].Sequence)

	last, more := state.Pop(request, ctx.Logger, printer)
	require.False(t, more)
	require.Equal(t, proto.Bool(true), last.Complete)
	require.Nil(t, last.SystemMetrics)
	require.Equal(t, 9, last.Files[EventsFileName].Offset)
	require.Len(t, last.Files[EventsFileName].Content, 1)
	require.Contains(t, last.Files[EventsFileName].Content[0], `"_timestamp":102`)
}
