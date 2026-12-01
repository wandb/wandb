package metricsbatch

import (
	"slices"

	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

type builder struct {
	ids   map[string]uint32
	batch *filestreamv1.MetricsBatch
	size  int
}

func newBuilder() *builder {
	b := &builder{}
	b.reset()
	return b
}

func (b *builder) reset() {
	b.ids = make(map[string]uint32)
	b.batch = &filestreamv1.MetricsBatch{SeqKey: seqKey}
	b.size = proto.Size(b.batch) + packedColumnsOverhead
}

// tryAppend appends row if the resulting estimated batch size is at most
// maxBytes. It returns the estimate even if the row does not fit and the
// builder is unchanged.
func (b *builder) tryAppend(row *Row, maxBytes int) (fits bool, sizeBytes int) {
	size := b.computeAppendSize(row)
	if size > maxBytes {
		return false, size
	}
	b.appendColumns(row)
	b.size = size
	return true, size
}

// computeAppendSize estimates the encoded batch size after appending row
// without changing the builder.
func (b *builder) computeAppendSize(row *Row) int {
	size := b.size
	nextID := uint32(len(b.batch.Keys))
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
	return size + rowWireSize(row, uint32(len(b.batch.CellKinds)+len(row.cells)))
}

// append adds a prepared row to the batch.
//
// New keys get dictionary IDs in the order they appear.
func (b *builder) append(row *Row) {
	b.size = b.computeAppendSize(row)
	b.appendColumns(row)
}

func (b *builder) appendColumns(row *Row) {
	batch := b.batch
	b.reserve(row)
	for i := range row.cells {
		c := &row.cells[i]
		id, ok := b.ids[c.key]
		if !ok {
			id = uint32(len(batch.Keys))
			b.ids[c.key] = id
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
	rowEnd := uint32(len(batch.CellKinds))
	batch.RowEnds = append(batch.RowEnds, rowEnd)
	batch.Seqs = append(batch.Seqs, row.step)
	batch.HasSeq = append(batch.HasSeq, row.hasStep)
}

func (b *builder) reserve(row *Row) {
	batch := b.batch
	batch.CellKeys = slices.Grow(batch.CellKeys, len(row.cells))
	batch.CellKinds = slices.Grow(batch.CellKinds, len(row.cells))
	batch.Floats = slices.Grow(batch.Floats, row.counts[filestreamv1.MetricsBatch_KIND_FLOAT])
	batch.Ints = slices.Grow(batch.Ints, row.counts[filestreamv1.MetricsBatch_KIND_INT])
	batch.Bools = slices.Grow(batch.Bools, row.counts[filestreamv1.MetricsBatch_KIND_BOOL])
	batch.Strings = slices.Grow(batch.Strings, row.counts[filestreamv1.MetricsBatch_KIND_STRING])
	batch.Jsons = slices.Grow(batch.Jsons, row.counts[filestreamv1.MetricsBatch_KIND_JSON])
}

func (b *builder) rows() int {
	return len(b.batch.RowEnds)
}

func (b *builder) finish() *filestreamv1.MetricsBatch {
	batch := b.batch
	b.reset()
	return batch
}
