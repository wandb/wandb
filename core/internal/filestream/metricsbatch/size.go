package metricsbatch

import (
	"google.golang.org/protobuf/encoding/protowire"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

const maxLengthPrefixBytes = 5

var (
	metricsBatchFields = (&filestreamv1.MetricsBatch{}).ProtoReflect().Descriptor().Fields()
	keysField          = metricsBatchFields.ByName("keys").Number()
	stringsField       = metricsBatchFields.ByName("strings").Number()
	jsonsField         = metricsBatchFields.ByName("jsons").Number()

	packedColumnsOverhead = computePackedColumnsOverhead()
)

func computePackedColumnsOverhead() int {
	overhead := 0
	for i := range metricsBatchFields.Len() {
		field := metricsBatchFields.Get(i)
		if field.IsList() && field.IsPacked() {
			overhead += protowire.SizeTag(field.Number()) + maxLengthPrefixBytes
		}
	}
	return overhead
}

// cellWireSize returns the bytes contributed by a cell, excluding packed
// column framing. The batch estimate is an upper bound because it charges
// each packed column for the largest possible length prefix.
func cellWireSize(c *cell, id uint32, newKey bool) int {
	size := protowire.SizeVarint(uint64(id)) + protowire.SizeVarint(uint64(c.kind))
	if newKey {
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
