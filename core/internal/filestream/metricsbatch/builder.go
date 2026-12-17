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

// Builder holds prepared history rows in arrival order and tracks their
// combined conservative framed protobuf size.
//
// The zero value is ready to use.
type Builder struct {
	ids       map[string]uint32
	pending   []*Row
	cellCount int
	size      int
}

func (b *Builder) ensureInit() {
	if b.ids == nil {
		b.reset()
	}
}

func (b *Builder) reset() {
	b.ids = make(map[string]uint32)
	b.pending = nil
	b.cellCount = 0
	b.size = baseBatchSize
}

// Append adds prepared history rows.
func (b *Builder) Append(rows ...*Row) {
	if len(rows) == 0 {
		return
	}
	b.ensureInit()
	for _, row := range rows {
		b.appendRow(row, b.computeAppendSize(row))
	}
}

// Merge appends all rows from other into b.
func (b *Builder) Merge(other *Builder) {
	if other == nil || len(other.pending) == 0 {
		return
	}
	b.Append(other.pending...)
}

// HasMore reports whether any rows can be popped.
func (b *Builder) HasMore() bool {
	return b != nil && len(b.pending) > 0
}

// SizeBytes returns the conservative framed size of all buffered rows, or 0
// if empty.
func (b *Builder) SizeBytes() int {
	if !b.HasMore() {
		return 0
	}
	return b.size + historyFramingOverhead
}

// Pop returns the longest prefix of rows whose conservative framed size fits
// in maxBytes (always at least one row when non-empty), together with that
// batch's conservative framed size.
func (b *Builder) Pop(maxBytes int) (rows []*Row, sizeBytes int) {
	if !b.HasMore() {
		return nil, 0
	}
	framedSize := b.size + historyFramingOverhead
	if framedSize <= maxBytes || len(b.pending) == 1 {
		return b.finish(), framedSize
	}

	all := b.finish()
	maxBatchBytes := maxBytes - historyFramingOverhead
	batch := &Builder{}
	batch.Append(all[0])
	i := 1
	for ; i < len(all); i++ {
		if fits, _ := batch.tryAppend(all[i], maxBatchBytes); !fits {
			break
		}
	}
	b.Append(all[i:]...)
	return batch.pending, batch.size + historyFramingOverhead
}

// tryAppend appends row if the resulting estimated batch size is at most
// maxBytes. It returns the estimate even if the row does not fit and the
// builder is unchanged.
func (b *Builder) tryAppend(row *Row, maxBytes int) (fits bool, sizeBytes int) {
	b.ensureInit()
	size := b.computeAppendSize(row)
	if size > maxBytes {
		return false, size
	}
	b.appendRow(row, size)
	return true, size
}

// computeAppendSize estimates the encoded batch size after appending row
// without changing the builder.
func (b *Builder) computeAppendSize(row *Row) int {
	size := b.size
	nextID := uint32(len(b.ids))
	// Prepared rows contain each top-level key at most once.
	for i := range row.cells {
		c := &row.cells[i]
		id, exists := b.ids[c.key]
		if !exists {
			id = nextID
			nextID++
		}
		size += cellWireSize(c, id, !exists)
	}
	return size + rowWireSize(row, uint32(b.cellCount+len(row.cells)))
}

func (b *Builder) appendRow(row *Row, size int) {
	for i := range row.cells {
		key := row.cells[i].key
		if _, ok := b.ids[key]; !ok {
			b.ids[key] = uint32(len(b.ids))
		}
	}
	b.pending = append(b.pending, row)
	b.cellCount += len(row.cells)
	b.size = size
}

func (b *Builder) finish() []*Row {
	rows := b.pending
	b.reset()
	return rows
}

// Build packs prepared rows into a columnar MetricsBatch.
func Build(rows []*Row) *filestreamv1.MetricsBatch {
	batch := &filestreamv1.MetricsBatch{
		SeqKey:  seqKey,
		RowEnds: make([]uint32, 0, len(rows)),
		Seqs:    make([]int64, 0, len(rows)),
		HasSeq:  make([]bool, 0, len(rows)),
	}
	ids := make(map[string]uint32)
	for _, row := range rows {
		for i := range row.cells {
			c := &row.cells[i]
			id, ok := ids[c.key]
			if !ok {
				id = uint32(len(batch.Keys))
				ids[c.key] = id
				batch.Keys = append(batch.Keys, c.key)
			}
			batch.CellKeys = append(batch.CellKeys, id)
			batch.CellKinds = append(batch.CellKinds, c.kind)
			switch c.kind {
			case filestreamv1.MetricsBatch_KIND_FLOAT:
				batch.Floats = append(batch.Floats, c.float)
			case filestreamv1.MetricsBatch_KIND_INT:
				batch.Ints = append(batch.Ints, c.int)
			case filestreamv1.MetricsBatch_KIND_BOOL:
				batch.Bools = append(batch.Bools, c.bool)
			case filestreamv1.MetricsBatch_KIND_STRING:
				batch.Strings = append(batch.Strings, c.text)
			case filestreamv1.MetricsBatch_KIND_JSON:
				batch.Jsons = append(batch.Jsons, c.text)
			}
		}
		batch.RowEnds = append(batch.RowEnds, uint32(len(batch.CellKinds)))
		batch.Seqs = append(batch.Seqs, row.step)
		batch.HasSeq = append(batch.HasSeq, row.hasStep)
	}
	return batch
}
