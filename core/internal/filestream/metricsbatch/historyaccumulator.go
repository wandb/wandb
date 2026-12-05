package metricsbatch

import (
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// historyFramingOverhead is the upper bound of the on-wire byte count for
// the FileStreamUpload and contained messages.
// FileStreamUpload.history's 1 tag + prefix => maxLengthPrefixBytes
// MetricsBatchChunk's offset (varint) and row_count (varint) => 2 * 10 bytes
// MetricsBatch's 1 tag + prefix => maxLengthPrefixBytes
const historyFramingOverhead = 4 + 2*10 + 2*maxLengthPrefixBytes

type sealedHistoryBatch struct {
	batch     *filestreamv1.MetricsBatch
	sizeBytes int
}

// HistoryAccumulator batches prepared history rows in arrival order.
type HistoryAccumulator struct {
	maxBatchBytes int
	open          *builder
	sealed        []sealedHistoryBatch
}

// NewHistoryAccumulator caps the conservative framed size of a history batch,
// except that a single row larger than the cap gets its own batch.
func NewHistoryAccumulator(maxHistoryBytes int) *HistoryAccumulator {
	return &HistoryAccumulator{
		maxBatchBytes: maxHistoryBytes - historyFramingOverhead,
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
	sizeBytes := a.open.size + historyFramingOverhead
	a.sealed = append(a.sealed, sealedHistoryBatch{
		batch:     a.open.finish(),
		sizeBytes: sizeBytes,
	})
}

// HasMore reports whether any sealed or open batch can be popped.
func (a *HistoryAccumulator) HasMore() bool {
	return a != nil && (len(a.sealed) > 0 || a.open.rows() > 0)
}

// SizeHint is the typed counterpart of IsAtSizeLimit: a waiting sealed batch
// means full. Otherwise it reports the open batch's conservative framed size.
func (a *HistoryAccumulator) SizeHint() (sizeBytes int, ready bool) {
	if a == nil {
		return 0, false
	}
	if len(a.sealed) > 0 {
		return 0, true
	}
	if a.open.rows() == 0 {
		return 0, false
	}
	return a.open.size + historyFramingOverhead, a.open.size >= a.maxBatchBytes
}

// Pop returns the oldest sealed batch, or the open batch if none is sealed,
// together with its conservative framed size.
// It returns nil when there are no rows.
func (a *HistoryAccumulator) Pop() (batch *filestreamv1.MetricsBatch, sizeBytes int) {
	if len(a.sealed) == 0 {
		if a.open.rows() == 0 {
			return nil, 0
		}
		sizeBytes = a.open.size + historyFramingOverhead
		return a.open.finish(), sizeBytes
	}
	sealed := a.sealed[0]
	a.sealed[0] = sealedHistoryBatch{}
	a.sealed = a.sealed[1:]
	if len(a.sealed) == 0 {
		a.sealed = nil
	}
	return sealed.batch, sealed.sizeBytes
}
