package metricsbatch

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
)

func TestHistoryFramingOverhead(t *testing.T) {
	upload := (&filestreamv1.FileStreamUpload{}).ProtoReflect().Descriptor().Fields()
	chunk := (&filestreamv1.MetricsBatchChunk{}).ProtoReflect().Descriptor().Fields()
	history := upload.ByName("history").Number()
	offset := chunk.ByName("offset").Number()
	rowCount := chunk.ByName("row_count").Number()
	batch := chunk.ByName("batch").Number()
	require.EqualValues(t, 2, history)
	require.EqualValues(t, 1, offset)
	require.EqualValues(t, 2, rowCount)
	require.EqualValues(t, 3, batch)

	overhead := protowire.SizeTag(history) + protowire.SizeTag(offset) +
		protowire.SizeTag(rowCount) + protowire.SizeTag(batch) +
		2*protowire.SizeVarint(^uint64(0)) + 2*maxLengthPrefixBytes
	require.Equal(t, historyFramingOverhead, overhead)
}

func TestHistoryAccumulatorExactFitAndRollover(t *testing.T) {
	first := historyRow(t, 1, "overlap", "a")
	second := historyRow(t, 2, "overlap", "b")
	third := historyRow(t, 3, "new", "c")

	oracle := newBuilder()
	oracle.append(first)
	oracle.append(second)
	batchLimit := oracle.size + historyFramingOverhead

	a := NewHistoryAccumulator(batchLimit)
	empty, charge := a.Pop()
	require.Nil(t, empty)
	require.Zero(t, charge)
	a.Append(first)
	a.Append(second)
	require.Equal(t, oracle.size, a.open.size)
	charge, ready := a.SizeHint()
	require.Equal(t, batchLimit, charge)
	require.True(t, ready)
	require.Empty(t, a.sealed)
	a.Append(third)
	sealed, charge := a.Pop()
	require.NotNil(t, sealed)
	require.Equal(t, batchLimit, charge)
	checkHistoryBatchForTest(t, sealed, charge)
	require.Equal(t, []int64{1, 2}, sealed.Seqs)
	require.Equal(t, []string{"overlap"}, sealed.Keys)
	require.Equal(t, []string{"a", "b"}, sealed.Strings)
	require.Empty(t, a.sealed)

	a.Append(historyRow(t, 4, "new", "d"))
	remaining := popHistoryBatchForTest(t, a)
	require.Equal(t, []int64{3, 4}, remaining.Seqs)
	require.Equal(t, []string{"new"}, remaining.Keys)
	require.Equal(t, []uint32{0, 0}, remaining.CellKeys)
	empty, charge = a.Pop()
	require.Nil(t, empty)
	require.Zero(t, charge)
	require.Equal(t, []int64{1, 2}, sealed.Seqs)
	require.Equal(t, []string{"a", "b"}, sealed.Strings)

	a = NewHistoryAccumulator(batchLimit - 1)
	a.Append(first)
	a.Append(second)
	require.Equal(t, []int64{1}, popHistoryBatchForTest(t, a).Seqs)
	require.Equal(t, []int64{2}, popHistoryBatchForTest(t, a).Seqs)
}

func TestHistoryAccumulatorOversizedSingleton(t *testing.T) {
	for _, batchLimit := range []int{8 << 20, 19 << 19} {
		t.Run(fmt.Sprint(batchLimit), func(t *testing.T) {
			a := NewHistoryAccumulator(batchLimit)
			a.Append(&Row{})
			a.Append(historyRow(t, 1, "wide", strings.Repeat("x", batchLimit)))
			head := popHistoryBatchForTest(t, a)
			require.Equal(t, []uint32{0}, head.RowEnds)
			require.Equal(t, []bool{false}, head.HasSeq)
			oversized := popHistoryBatchForTest(t, a)
			require.Greater(t, proto.Size(oversized), batchLimit)
			require.Equal(t, []int64{1}, oversized.Seqs)
			require.Len(t, oversized.Strings[0], batchLimit)
			a.Append(historyRow(t, 2, "small", "tail"))
			tail := popHistoryBatchForTest(t, a)
			require.Equal(t, []int64{2}, tail.Seqs)
			require.Equal(t, []string{"tail"}, tail.Strings)
			empty, charge := a.Pop()
			require.Nil(t, empty)
			require.Zero(t, charge)
		})
	}
}

func historyRow(t *testing.T, step int64, key, value string) *Row {
	t.Helper()
	rh := runhistory.New()
	rh.SetInt(pathtree.PathOf("_step"), step)
	rh.SetString(pathtree.PathOf(key), value)
	row, err := Prepare(rh)
	require.NoError(t, err)
	return row
}

func popHistoryBatchForTest(t *testing.T, a *HistoryAccumulator) *filestreamv1.MetricsBatch {
	t.Helper()
	batch, charge := a.Pop()
	require.NotNil(t, batch)
	checkHistoryBatchForTest(t, batch, charge)
	return batch
}

func checkHistoryBatchForTest(t *testing.T, batch *filestreamv1.MetricsBatch, charge int) {
	t.Helper()
	wire, err := proto.Marshal(batch)
	require.NoError(t, err)
	// A negative int64 occupies the maximum possible offset width.
	envelope := &filestreamv1.FileStreamUpload{
		History: &filestreamv1.MetricsBatchChunk{
			Offset:   -1,
			RowCount: int64(len(batch.RowEnds)),
			Batch:    batch,
		},
	}
	actual := proto.Size(envelope)
	require.GreaterOrEqual(t, charge, actual)
	require.LessOrEqual(t, charge-actual, packedColumnsOverhead+historyFramingOverhead)
	decoded := &filestreamv1.MetricsBatch{}
	require.NoError(t, proto.Unmarshal(wire, decoded))
	require.True(t, proto.Equal(batch, decoded))
}
