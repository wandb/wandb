package metricsbatch

import (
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

func TestBuilderExactFitAndRollover(t *testing.T) {
	first := historyRow(t, 1, "overlap", "a")
	second := historyRow(t, 2, "overlap", "b")
	third := historyRow(t, 3, "new", "c")

	oracle := &Builder{}
	oracle.Append(first, second)
	batchLimit := oracle.SizeBytes()

	b := &Builder{}
	empty, charge := b.Pop(batchLimit)
	require.Nil(t, empty)
	require.Zero(t, charge)
	b.Append(first, second)
	require.Equal(t, batchLimit, b.SizeBytes())
	b.Append(third)
	sealedRows, charge := b.Pop(batchLimit)
	require.NotNil(t, sealedRows)
	require.Equal(t, batchLimit, charge)
	sealed := Build(sealedRows)
	checkHistoryBatchForTest(t, sealed, charge)
	require.Equal(t, []int64{1, 2}, sealed.Seqs)
	require.Equal(t, []string{"overlap"}, sealed.Keys)
	require.Equal(t, []string{"a", "b"}, sealed.Strings)

	other := &Builder{}
	other.Append(historyRow(t, 4, "new", "d"))
	b.Merge(other)
	remaining := popHistoryBatchForTest(t, b, batchLimit)
	require.Equal(t, []int64{3, 4}, remaining.Seqs)
	require.Equal(t, []string{"new"}, remaining.Keys)
	require.Equal(t, []uint32{0, 0}, remaining.CellKeys)
	empty, charge = b.Pop(batchLimit)
	require.Nil(t, empty)
	require.Zero(t, charge)
	require.Equal(t, []int64{1, 2}, sealed.Seqs)
	require.Equal(t, []string{"a", "b"}, sealed.Strings)

	b = &Builder{}
	b.Append(first, second)
	require.Equal(t, []int64{1}, popHistoryBatchForTest(t, b, batchLimit-1).Seqs)
	require.Equal(t, []int64{2}, popHistoryBatchForTest(t, b, batchLimit-1).Seqs)
}

func TestBuilderOversizedSingleton(t *testing.T) {
	const batchLimit = 1024
	b := &Builder{}
	b.Append(&Row{}, historyRow(t, 1, "wide", strings.Repeat("x", batchLimit)))
	head := popHistoryBatchForTest(t, b, batchLimit)
	require.Equal(t, []uint32{0}, head.RowEnds)
	require.Equal(t, []bool{false}, head.HasSeq)
	oversized := popHistoryBatchForTest(t, b, batchLimit)
	require.Greater(t, proto.Size(oversized), batchLimit)
	require.Equal(t, []int64{1}, oversized.Seqs)
	require.Len(t, oversized.Strings[0], batchLimit)
	b.Append(historyRow(t, 2, "small", "tail"))
	tail := popHistoryBatchForTest(t, b, batchLimit)
	require.Equal(t, []int64{2}, tail.Seqs)
	require.Equal(t, []string{"tail"}, tail.Strings)
	empty, charge := b.Pop(batchLimit)
	require.Nil(t, empty)
	require.Zero(t, charge)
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

func popHistoryBatchForTest(
	t *testing.T,
	b *Builder,
	maxBytes int,
) *filestreamv1.MetricsBatch {
	t.Helper()
	rows, charge := b.Pop(maxBytes)
	require.NotNil(t, rows)
	batch := Build(rows)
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
