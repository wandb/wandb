package filestream

import (
	"encoding/json"
	"math"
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
	"github.com/wandb/wandb/core/internal/sparselist"
)

func TestTypedHistoryReservation(t *testing.T) {
	for _, requestBytes := range []int{defaultMaxRequestSizeBytes, 15<<20 + 3} {
		state := &FileStreamState{MaxRequestSizeBytes: requestBytes}
		buffer := &FileStreamRequest{}
		state.merge(buffer, typedHistoryUpdate(&metricsbatch.Row{}))
		require.False(t, state.IsAtSizeLimit(buffer))

		// Keep the payload length in the same varint width while sizing
		// the fixture for the reservation boundary.
		payloadBytes := requestBytes - 256
		probe := metricsbatch.NewHistoryAccumulator(math.MaxInt)
		probe.Append(historyRow(t, 1, "metric", strings.Repeat("x", payloadBytes)))
		sizeBytes, _ := probe.SizeHint()
		payloadBytes += requestBytes - sizeBytes
		for _, delta := range []int{-1, 0} {
			buffer := &FileStreamRequest{}
			state.merge(buffer, typedHistoryUpdate(
				historyRow(t, 1, "metric", strings.Repeat("x", payloadBytes+delta)),
			))
			bytes, ready := buffer.typedHistory.SizeHint()
			require.Equal(t, requestBytes+delta, bytes)
			require.Equal(t, delta == 0, ready)
			require.Equal(t, delta == 0, state.IsAtSizeLimit(buffer))
		}
	}
}

func TestTypedHistoryAtRequestLimitDefersOtherData(t *testing.T) {
	row := historyRow(t, 1, "metric", "value")
	probe := metricsbatch.NewHistoryAccumulator(math.MaxInt)
	probe.Append(row)
	historyBytes, _ := probe.SizeHint()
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
	state.merge(buffer, typedHistoryUpdate(row))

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
	state.merge(buffer, typedHistoryUpdate(
		&metricsbatch.Row{},
		historyRow(t, 123, "metric", strings.Repeat("v", 65)),
	))
	buffer.ConsoleLines = &sparselist.SparseList[string]{}
	buffer.ConsoleLines.Put(2, "a")
	buffer.ConsoleLines.Put(3, "b")
	historyBytes, historyReady := buffer.typedHistory.SizeHint()
	require.False(t, historyReady)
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
	state.merge(buffer, typedHistoryUpdate(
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
	mixed.HistoryLines = []string{"legacy"}
	requests <- mixed
	output := loop.Start(&FileStreamState{MaxRequestSizeBytes: 99999}, requests)
	defer output.IgnoreFutureRequests()

	first, ok := output.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.NotNil(t, first.TypedHistory)
	require.Empty(t, first.Files)

	// No further input arrives; the JSONL row must not wait for any.
	second, ok := output.NextRequest(time.After(5 * time.Second))
	require.True(t, ok)
	require.Nil(t, second.TypedHistory)
	require.Equal(t, OffsetAndContent{Offset: 1, Content: []string{"legacy"}},
		second.Files[HistoryFileName])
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
	return &FileStreamRequest{typedHistoryRows: rows}
}

func popTypedHistoryForTest(
	state *FileStreamState,
	buffer *FileStreamRequest,
) (*FileStreamRequestJSON, bool) {
	return state.Pop(buffer, observability.NewNoOpLogger(), observability.NewPrinter(0))
}
