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

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/sparselist"
	"github.com/wandb/wandb/core/internal/systemmetrics"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestProtobufBody(t *testing.T) {
	writer := &spb.WriterInfo{Id: "writer", Hostname: "host", Rank: proto.Int32(0)}
	samples := []*spb.SystemMetricsSample{
		{
			Writer:             writer,
			Sequence:           7,
			Timestamp:          timestamppb.New(time.Unix(100, 123)),
			WindowMs:           2000,
			SamplingIntervalMs: 1000,
			Host:               &spb.HostMetrics{UptimeS: proto.Float64(10)},
		},
		{
			Writer:             proto.CloneOf(writer),
			Sequence:           9,
			Timestamp:          timestamppb.New(time.Unix(102, 456)),
			WindowMs:           3000,
			SamplingIntervalMs: 1000,
			Host:               &spb.HostMetrics{UptimeS: proto.Float64(12)},
		},
	}
	console := &sparselist.SparseList[string]{}
	console.Put(2, "console 1")
	console.Put(3, "console 2")
	summary, err := runsummary.FromProto(&spb.SummaryRecord{
		Update: []*spb.SummaryItem{{Key: "loss", ValueJson: "2"}},
	})
	require.NoError(t, err)
	request := &FileStreamRequest{
		HistoryLines:   []string{`{"loss":1}`, `{"loss":2}`},
		ConsoleLines:   console,
		SummaryUpdates: summary,
		UploadedFiles:  map[string]struct{}{"model.bin": {}},
		Preempting:     true,
		Complete:       true,
		ExitCode:       3,
	}
	startTime := time.Unix(90, 789).UTC()
	for _, sample := range samples {
		record := systemmetrics.StatsRecord(sample)
		record.Sample = sample
		require.NoError(t, (&StatsUpdate{
			StartTime: startTime,
			Record:    record,
		}).Apply(UpdateContext{
			UseProto:    func() bool { return true },
			MakeRequest: request.Merge,
			Settings:    settings.New(),
		}))
	}
	state := FileStreamState{
		MaxRequestSizeBytes:  1 << 20,
		MaxFileLineSize:      1 << 20,
		IncrementalSummaries: true,
	}
	data, more := state.Pop(request, observability.NewNoOpLogger(), observability.NewPrinter(0))
	require.False(t, more)
	beforeSend := time.Now()
	body, contentType, err := marshalRequest(data)
	afterSend := time.Now()
	require.NoError(t, err)
	require.Equal(t, "application/vnd.wandb.filestream.proto+v1", contentType)
	var upload filestreamv1.FileStreamUpload
	require.NoError(t, proto.Unmarshal(body, &upload))

	files := make(map[string]*filestreamv1.FileStreamChunk)
	for _, file := range upload.Files {
		files[file.Name] = file
	}
	require.Len(t, files, 3)
	assert.NotContains(t, files, EventsFileName)
	assert.Equal(t, int64(0), files[HistoryFileName].Offset)
	assert.Equal(t, []string{`{"loss":1}`, `{"loss":2}`}, files[HistoryFileName].Content)
	assert.Equal(t, int64(2), files[OutputFileName].Offset)
	assert.Equal(t, []string{"console 1", "console 2"}, files[OutputFileName].Content)
	assert.Equal(t, int64(0), files[SummaryFileName].Offset)
	assert.Equal(t, []string{`{"loss":2}`}, files[SummaryFileName].Content)
	assert.True(t, upload.SummaryDelta)
	assert.Nil(t, upload.History)
	assert.Equal(t, []string{"model.bin"}, upload.Uploaded)
	require.NotNil(t, upload.Preempting)
	assert.True(t, *upload.Preempting)
	require.NotNil(t, upload.Complete)
	assert.True(t, *upload.Complete)
	require.NotNil(t, upload.ExitCode)
	assert.Equal(t, int32(3), *upload.ExitCode)

	chunk := upload.SystemMetrics
	require.NotNil(t, chunk)
	assert.Equal(t, int64(0), chunk.Offset)
	assert.True(t, proto.Equal(writer, chunk.Writer))
	require.Len(t, chunk.Records, 2)
	require.NotNil(t, chunk.RunStartedAt)
	assert.Equal(t, startTime, chunk.RunStartedAt.AsTime())
	require.NotNil(t, chunk.SentAt)
	assert.False(t, chunk.SentAt.AsTime().Before(beforeSend))
	assert.False(t, chunk.SentAt.AsTime().After(afterSend))
	for i, record := range chunk.Records {
		assert.Nil(t, record.Writer)
		expected := proto.CloneOf(samples[i])
		expected.Writer = nil
		assert.True(t, proto.Equal(expected, record))
	}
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

	assert.Empty(t, request.SystemMetrics)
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
	body, contentType, err := marshalRequest(data)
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
