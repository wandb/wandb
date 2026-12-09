package metricsbatch

import (
	"math"
	"strconv"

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
)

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

const (
	maxJSONFloatLen = 24 // -1.7976931348623157e+308
	maxJSONIntLen   = 20 // -9223372036854775808
	maxJSONBoolLen  = 5  // false
	maxJSONNullLen  = 4  // null
)

// JSONLineSizeBound returns an O(cells) upper bound on JSONLineSize without
// formatting numbers or scanning strings for escapes.
func (r *Row) JSONLineSizeBound() int {
	n := 2 // '{' and '}'
	members := 0
	if r.hasStep {
		n += len(seqKey) + 3 + maxJSONIntLen // `"_step":` + int64
		members = 1
	}
	for i := range r.cells {
		c := &r.cells[i]
		members++
		n += 6*len(c.key) + 3 // worst-case \u00XX per byte + `"":`
		switch c.kind {
		case filestreamv1.MetricsBatch_KIND_NULL:
			n += maxJSONNullLen
		case filestreamv1.MetricsBatch_KIND_BOOL:
			n += maxJSONBoolLen
		case filestreamv1.MetricsBatch_KIND_INT:
			n += maxJSONIntLen
		case filestreamv1.MetricsBatch_KIND_FLOAT:
			n += maxJSONFloatLen
		case filestreamv1.MetricsBatch_KIND_STRING:
			n += 6*len(c.text) + 2
		case filestreamv1.MetricsBatch_KIND_JSON:
			n += len(c.text)
		}
	}
	if members > 1 {
		n += members - 1 // ',' between members
	}
	return n
}

// JSONLineSize returns the exact byte length of the row when rendered as a
// compact extended-JSON object line (matching Gorilla's line-length check).
func (r *Row) JSONLineSize() int {
	var buf [32]byte
	n := 2 // '{' and '}'
	members := 0
	if r.hasStep {
		n += jsonStringLen(seqKey) + 1 + len(strconv.AppendInt(buf[:0], r.step, 10))
		members = 1
	}
	for i := range r.cells {
		c := &r.cells[i]
		members++
		n += jsonStringLen(c.key) + 1 // key + ':'
		switch c.kind {
		case filestreamv1.MetricsBatch_KIND_NULL:
			n += len("null")
		case filestreamv1.MetricsBatch_KIND_BOOL:
			if c.bool {
				n += len("true")
			} else {
				n += len("false")
			}
		case filestreamv1.MetricsBatch_KIND_INT:
			n += len(strconv.AppendInt(buf[:0], c.int, 10))
		case filestreamv1.MetricsBatch_KIND_FLOAT:
			switch {
			case math.IsNaN(c.float):
				n += len("NaN")
			case math.IsInf(c.float, 1):
				n += len("Infinity")
			case math.IsInf(c.float, -1):
				n += len("-Infinity")
			default:
				n += len(strconv.AppendFloat(buf[:0], c.float, 'g', -1, 64))
			}
		case filestreamv1.MetricsBatch_KIND_STRING:
			n += jsonStringLen(c.text)
		case filestreamv1.MetricsBatch_KIND_JSON:
			n += len(c.text)
		}
	}
	if members > 1 {
		n += members - 1 // ',' between members
	}
	return n
}

func jsonStringLen(s string) int {
	n := len(s) + 2
	for i := range len(s) {
		switch c := s[i]; c {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			n++
		default:
			if c < 0x20 {
				n += 5 // \u00XX replaces 1 byte with 6
			}
		}
	}
	return n
}
