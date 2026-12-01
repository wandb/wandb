package metricsbatch

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
)

func TestHistoryAccumulatorExactFitAndRollover(t *testing.T) {
	first := historyRow(t, 1, "overlap", "a")
	second := historyRow(t, 2, "overlap", "b")
	third := historyRow(t, 3, "new", "c")

	oracle := newBuilder()
	oracle.append(first)
	oracle.append(second)
	batchLimit := oracle.size

	a := NewHistoryAccumulator(batchLimit)
	require.Nil(t, a.Pop())
	a.Append(first)
	a.Append(second)
	require.Equal(t, batchLimit, a.open.size)
	require.Empty(t, a.sealed)
	a.Append(third)
	sealed := popHistoryBatchForTest(t, a)
	require.Equal(t, []int64{1, 2}, sealed.Seqs)
	require.Equal(t, []string{"overlap"}, sealed.Keys)
	require.Equal(t, []string{"a", "b"}, sealed.Strings)
	require.Empty(t, a.sealed)

	a.Append(historyRow(t, 4, "new", "d"))
	remaining := popHistoryBatchForTest(t, a)
	require.Equal(t, []int64{3, 4}, remaining.Seqs)
	require.Equal(t, []string{"new"}, remaining.Keys)
	require.Equal(t, []uint32{0, 0}, remaining.CellKeys)
	require.Nil(t, a.Pop())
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
			require.Nil(t, a.Pop())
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
	batch := a.Pop()
	require.NotNil(t, batch)
	wire, err := proto.Marshal(batch)
	require.NoError(t, err)
	decoded := &filestreamv1.MetricsBatch{}
	require.NoError(t, proto.Unmarshal(wire, decoded))
	require.True(t, proto.Equal(batch, decoded))
	return batch
}
