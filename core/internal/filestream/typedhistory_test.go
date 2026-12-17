package filestream

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/sparselist"
)

func TestTypedHistoryReservation(t *testing.T) {
	for _, requestBytes := range []int{defaultMaxRequestSizeBytes, 15<<20 + 3} {
		state := &FileStreamState{MaxRequestSizeBytes: requestBytes}
		buffer := &FileStreamRequest{}
		buffer.Merge(typedHistoryUpdate(&metricsbatch.Row{}))
		require.False(t, state.IsAtSizeLimit(buffer))

		// Keep the payload length in the same varint width while sizing
		// the fixture for the reservation boundary.
		payloadBytes := requestBytes - 256
		probe := &metricsbatch.Builder{}
		probe.Append(historyRow(t, 1, "metric", strings.Repeat("x", payloadBytes)))
		payloadBytes += requestBytes - probe.SizeBytes()
		for _, delta := range []int{-1, 0} {
			buffer := &FileStreamRequest{}
			buffer.Merge(typedHistoryUpdate(
				historyRow(t, 1, "metric", strings.Repeat("x", payloadBytes+delta)),
			))
			require.Equal(t, requestBytes+delta, buffer.TypedHistory.SizeBytes())
			require.Equal(t, delta == 0, state.IsAtSizeLimit(buffer))
		}
	}
}

func TestTypedHistoryAtRequestLimitDefersOtherData(t *testing.T) {
	row := historyRow(t, 1, "metric", "value")
	probe := &metricsbatch.Builder{}
	probe.Append(row)
	historyBytes := probe.SizeBytes()
	state := &FileStreamState{
		MaxRequestSizeBytes: historyBytes,
		MaxFileLineSize:     historyBytes,
		UnsentSummary:       "{}",
	}
	console := &sparselist.SparseList[string]{}
	console.Put(0, "output")
	buffer := &FileStreamRequest{
		Events:       []Event{{Line: "event"}},
		ConsoleLines: console,
	}
	buffer.Merge(typedHistoryUpdate(row))

	first, more := popTypedHistoryForTest(state, buffer)
	require.True(t, more)
	require.NotNil(t, first.TypedHistory)
	require.Empty(t, first.Files)

	last, more := popTypedHistoryForTest(state, buffer)
	require.False(t, more)
	require.Nil(t, last.TypedHistory)
	require.Equal(t, []string{"event"}, last.Files[EventsFileName].Content)
	require.Equal(t, []string{"{}"}, last.Files[SummaryFileName].Content)
	require.Equal(t, []string{"output"}, last.Files[OutputFileName].Content)
}

func TestTypedHistoryPopSharesBudget(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 180,
		MaxFileLineSize:     120,
		HistoryLineNum:      127,
		EventsLineNum:       12,
		UnsentSummary:       "{}",
		LastRunSummarySize:  2,
	}
	buffer := &FileStreamRequest{Complete: true, ExitCode: 7}
	buffer.Merge(typedHistoryUpdate(
		&metricsbatch.Row{},
		historyRow(t, 123, "metric", strings.Repeat("v", 65)),
	))
	buffer.ConsoleLines = &sparselist.SparseList[string]{}
	buffer.ConsoleLines.Put(2, "a")
	buffer.ConsoleLines.Put(3, "b")
	historyBytes := buffer.TypedHistory.SizeBytes()
	require.Less(t, historyBytes, state.MaxRequestSizeBytes)
	event := strings.Repeat("e", state.MaxRequestSizeBytes-historyBytes-3)
	buffer.Events = []Event{{Line: event}}

	require.True(t, state.IsAtSizeLimit(buffer))
	first, more := popTypedHistoryForTest(state, buffer)
	require.True(t, more)
	require.Nil(t, first.Complete)
	require.NotContains(t, first.Files, HistoryFileName)
	require.Equal(t, OffsetAndContent{Offset: 12, Content: []string{event}},
		first.Files[EventsFileName])
	require.Equal(t, []string{"{}"}, first.Files[SummaryFileName].Content)
	require.Equal(t, OffsetAndContent{Offset: 2, Content: []string{"a"}},
		first.Files[OutputFileName])
	require.EqualValues(t, 127, first.TypedHistory.Offset)
	require.Len(t, first.TypedHistory.Rows, 2)
	batch := metricsbatch.Build(first.TypedHistory.Rows)
	require.Equal(t, []bool{false, true}, batch.HasSeq)
	require.Equal(t, 129, state.HistoryLineNum)
	require.Less(t, proto.Size(&filestreamv1.FileStreamUpload{
		History: &filestreamv1.MetricsBatchChunk{
			Offset:   first.TypedHistory.Offset,
			RowCount: int64(len(first.TypedHistory.Rows)),
			Batch:    batch,
		},
	}), historyBytes)

	last, more := popTypedHistoryForTest(state, buffer)
	require.False(t, more)
	require.Nil(t, last.TypedHistory)
	require.Equal(t, OffsetAndContent{Offset: 3, Content: []string{"b"}},
		last.Files[OutputFileName])
	require.NotNil(t, last.Complete)
	require.True(t, *last.Complete)
	require.NotNil(t, last.ExitCode)
	require.EqualValues(t, 7, *last.ExitCode)
	require.Equal(t, 129, state.HistoryLineNum)
}

func TestTypedHistoryPopOversizedAndSeparateFromJSONL(t *testing.T) {
	state := &FileStreamState{MaxRequestSizeBytes: 160, HistoryLineNum: 5}
	buffer := &FileStreamRequest{
		HistoryLines: []string{"legacy"},
		Events:       []Event{{Line: "event"}},
	}
	buffer.Merge(typedHistoryUpdate(
		historyRow(t, 1, "small", "first"),
		historyRow(t, 2, "large", strings.Repeat("x", state.MaxRequestSizeBytes)),
	))
	require.True(t, state.IsAtSizeLimit(buffer))

	first, more := popTypedHistoryForTest(state, buffer)
	require.True(t, more)
	require.NotContains(t, first.Files, HistoryFileName)
	require.EqualValues(t, 5, first.TypedHistory.Offset)
	require.Len(t, first.TypedHistory.Rows, 1)
	require.Equal(t, []int64{1}, metricsbatch.Build(first.TypedHistory.Rows).Seqs)

	buffer.Events = []Event{{Line: "after oversized"}}
	second, more := popTypedHistoryForTest(state, buffer)
	require.True(t, more)
	require.Empty(t, second.Files)
	require.EqualValues(t, 6, second.TypedHistory.Offset)
	require.Len(t, second.TypedHistory.Rows, 1)
	require.Equal(t, []int64{2}, metricsbatch.Build(second.TypedHistory.Rows).Seqs)
	require.False(t, second.IsHeartbeat())
	wire, err := json.Marshal(second)
	require.NoError(t, err)
	require.JSONEq(t, `{}`, string(wire))

	third, more := popTypedHistoryForTest(state, buffer)
	require.False(t, more)
	require.Nil(t, third.TypedHistory)
	require.Equal(t, OffsetAndContent{Offset: 7, Content: []string{"legacy"}},
		third.Files[HistoryFileName])
	require.Equal(t, []string{"after oversized"}, third.Files[EventsFileName].Content)
	require.Equal(t, 8, state.HistoryLineNum)
}

func TestTypedHistoryPopUnaffectedByAppend(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes:  280,
		MaxFileLineSize:      99,
		IncrementalSummaries: true,
		UnsentSummary:        `{"score":9}`,
	}
	head := historyRow(t, 1, "head", strings.Repeat("a", 128))
	tail := historyRow(t, 2, "tail", strings.Repeat("b", 128))
	buffer := typedHistoryUpdate(head, tail)

	first, more := popTypedHistoryForTest(state, buffer)
	require.True(t, more)
	require.NotNil(t, first.TypedHistory)
	require.NotContains(t, first.Files, SummaryFileName)
	before := metricsbatch.Build(first.TypedHistory.Rows)

	added := historyRow(t, 3, "added", "c")
	buffer.Merge(typedHistoryUpdate(added))
	rest, more := popTypedHistoryForTest(state, buffer)
	require.False(t, more)
	require.NotNil(t, rest.TypedHistory)
	require.Equal(t, []string{`{"score":9}`}, rest.Files[SummaryFileName].Content)
	require.True(t, rest.SummaryDelta)
	require.True(t, proto.Equal(metricsbatch.Build([]*metricsbatch.Row{tail, added}),
		metricsbatch.Build(rest.TypedHistory.Rows)), "remaining history changed")
	require.True(t, proto.Equal(before, metricsbatch.Build(first.TypedHistory.Rows)),
		"appending changed popped history")
}

func TestCollectLoopTypedHistoryFlush(t *testing.T) {
	for _, flush := range []string{"input close", "preemption", "sealed backlog"} {
		t.Run(flush, func(t *testing.T) {
			limiter := rate.NewLimiter(rate.Every(time.Hour), 1)
			require.True(t, limiter.Allow())
			loop := CollectLoop{
				Logger:            observability.NewNoOpLogger(),
				Printer:           observability.NewPrinter(0),
				TransmitRateLimit: limiter,
			}
			requests := make(chan *FileStreamRequest, 2)
			requests <- typedHistoryUpdate(historyRow(t, 1, "small", "first"))
			switch flush {
			case "input close":
				close(requests)
			case "preemption":
				requests <- &FileStreamRequest{Preempting: true}
			case "sealed backlog":
				requests <- typedHistoryUpdate(historyRow(t, 2, "large", strings.Repeat("x", 100)))
			}
			output := loop.Start(&FileStreamState{MaxRequestSizeBytes: 160}, requests)
			defer output.IgnoreFutureRequests()
			if flush != "input close" {
				defer close(requests)
			}

			first, ok := output.NextRequest(time.After(5 * time.Second))
			require.True(t, ok)
			require.NotNil(t, first.TypedHistory)
			require.Equal(t, []int64{1}, metricsbatch.Build(first.TypedHistory.Rows).Seqs)
			if flush == "preemption" {
				require.NotNil(t, first.Preempting)
				require.True(t, *first.Preempting)
			}
			if flush == "sealed backlog" {
				second, ok := output.NextRequest(time.After(5 * time.Second))
				require.True(t, ok)
				require.NotNil(t, second.TypedHistory)
				require.EqualValues(t, 1, second.TypedHistory.Offset)
				require.Equal(t, []int64{2}, metricsbatch.Build(second.TypedHistory.Rows).Seqs)
			}
		})
	}
}

func TestCollectLoopSendsJSONLHistoryAfterTypedHistory(t *testing.T) {
	loop := CollectLoop{
		Logger:            observability.NewNoOpLogger(),
		Printer:           observability.NewPrinter(0),
		TransmitRateLimit: rate.NewLimiter(rate.Inf, 1),
	}
	requests := make(chan *FileStreamRequest, 1)
	defer close(requests)
	mixed := typedHistoryUpdate(historyRow(t, 1, "small", "first"))
	mixed.HistoryLines = []string{`{"score":1}`}
	mixed.Summary = &SummaryUpdate{Updates: runsummary.NoUpdates().Set(pathtree.PathOf("score"), 9)}
	requests <- mixed
	output := loop.Start(&FileStreamState{
		MaxRequestSizeBytes:  99999,
		MaxFileLineSize:      99,
		IncrementalSummaries: true,
	}, requests)
	defer output.IgnoreFutureRequests()

	first, ok := output.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.NotNil(t, first.TypedHistory)
	require.Empty(t, first.Files)

	// No further input arrives; the JSONL row must not wait for any.
	second, ok := output.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.Nil(t, second.TypedHistory)
	require.Equal(t, OffsetAndContent{Offset: 1, Content: []string{`{"score":1}`}},
		second.Files[HistoryFileName])
	require.Equal(t, []string{`{"score":9}`}, second.Files[SummaryFileName].Content)
	require.True(t, second.SummaryDelta)
}

func historyRow(t *testing.T, step int64, key, value string) *metricsbatch.Row {
	t.Helper()
	rh := runhistory.New()
	rh.SetInt(pathtree.PathOf("_step"), step)
	rh.SetString(pathtree.PathOf(key), value)
	row, err := metricsbatch.Prepare(rh)
	require.NoError(t, err)
	return row
}

func typedHistoryUpdate(rows ...*metricsbatch.Row) *FileStreamRequest {
	b := &metricsbatch.Builder{}
	b.Append(rows...)
	return &FileStreamRequest{TypedHistory: b}
}

func popTypedHistoryForTest(
	state *FileStreamState,
	buffer *FileStreamRequest,
) (*FileStreamRequestJSON, bool) {
	return state.Pop(buffer, observability.NewNoOpLogger(), observability.NewPrinter(0))
}
