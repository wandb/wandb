package metricsbatch

import (
	"google.golang.org/protobuf/encoding/protowire"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

const (
	keysField    = 1
	stringsField = 8
	jsonsField   = 9

	maxLengthPrefixBytes = 5
	// row_ends, cell_keys, cell_kinds, floats, ints, bools, seqs and has_seq
	// each have a one-byte tag and a length prefix of at most five bytes.
	packedColumnCount     = 8
	packedColumnsOverhead = packedColumnCount * (1 + maxLengthPrefixBytes)

	// seq_key (field 12) has a 1-byte tag, a 1-byte length prefix, and seqKey.
	baseBatchSize = 1 + 1 + len(seqKey) + packedColumnsOverhead
)

// ProtoSizeBound returns a conservative upper bound on the encoded protobuf
// size of a single-row MetricsBatch containing r: the row's cells, every key
// it references, its row-level columns, and batch framing overhead.
func (r *Row) ProtoSizeBound() int {
	size := baseBatchSize
	for i := range r.cells {
		size += cellWireSize(&r.cells[i], uint32(i), true)
	}
	return size + rowWireSize(r, uint32(len(r.cells)))
}

// cellWireSize returns the bytes contributed by a cell, excluding packed
// column framing. The batch estimate is an upper bound because it charges
// each packed column for the largest possible length prefix.
func cellWireSize(c *cell, id uint32, includeKey bool) int {
	size := protowire.SizeVarint(uint64(id)) + protowire.SizeVarint(uint64(c.kind))
	if includeKey {
		size += sizedField(keysField, len(c.key))
	}
	switch c.kind {
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		size += 8
	case filestreamv1.MetricsBatch_KIND_INT:
		size += protowire.SizeVarint(protowire.EncodeZigZag(c.int))
	case filestreamv1.MetricsBatch_KIND_BOOL:
		size++
	case filestreamv1.MetricsBatch_KIND_STRING:
		size += sizedField(stringsField, len(c.text))
	case filestreamv1.MetricsBatch_KIND_JSON:
		size += sizedField(jsonsField, len(c.text))
	}
	return size
}

// rowWireSize returns the bytes contributed by the row-level columns, excluding
// packed column framing. Charging the maximum rather than the actual prefix
// lengths keeps the batch estimate an upper bound.
func rowWireSize(row *Row, rowEnd uint32) int {
	return protowire.SizeVarint(uint64(rowEnd)) +
		protowire.SizeVarint(protowire.EncodeZigZag(row.step)) + 1
}

func sizedField(field protowire.Number, payloadBytes int) int {
	return protowire.SizeTag(field) + protowire.SizeBytes(payloadBytes)
}
