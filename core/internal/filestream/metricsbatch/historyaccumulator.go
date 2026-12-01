package metricsbatch

import (
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// HistoryAccumulator batches prepared history rows in arrival order.
type HistoryAccumulator struct {
	maxBatchBytes int
	open          *builder
	sealed        []*filestreamv1.MetricsBatch
}

// NewHistoryAccumulator caps batches at a conservative encoded size, except
// that a single row larger than the cap gets its own batch.
func NewHistoryAccumulator(maxBatchBytes int) *HistoryAccumulator {
	return &HistoryAccumulator{
		maxBatchBytes: maxBatchBytes,
		open:          newBuilder(),
	}
}

// Append adds a prepared history row.
func (a *HistoryAccumulator) Append(row *Row) {
	if a.open.rows() != 0 {
		if fits, _ := a.open.tryAppend(row, a.maxBatchBytes); fits {
			return
		}
		a.seal()
	}
	a.open.append(row)
	if a.open.size > a.maxBatchBytes {
		a.seal()
	}
}

func (a *HistoryAccumulator) seal() {
	a.sealed = append(a.sealed, a.open.finish())
}

// Pop returns the oldest sealed batch, or the open batch if none is sealed.
// It returns nil when there are no rows.
func (a *HistoryAccumulator) Pop() *filestreamv1.MetricsBatch {
	if len(a.sealed) == 0 {
		if a.open.rows() == 0 {
			return nil
		}
		return a.open.finish()
	}
	batch := a.sealed[0]
	a.sealed[0] = nil
	a.sealed = a.sealed[1:]
	if len(a.sealed) == 0 {
		a.sealed = nil
	}
	return batch
}
