package metricsbatch

import (
	"maps"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

func TestMetricsBatchSizingConstants(t *testing.T) {
	fields := (&filestreamv1.MetricsBatch{}).ProtoReflect().Descriptor().Fields()
	require.EqualValues(t, keysField, fields.ByName("keys").Number())
	require.EqualValues(t, stringsField, fields.ByName("strings").Number())
	require.EqualValues(t, jsonsField, fields.ByName("jsons").Number())

	var packed []string
	overhead := 0
	for i := range fields.Len() {
		field := fields.Get(i)
		if field.IsList() && field.IsPacked() {
			packed = append(packed, string(field.Name()))
			overhead += protowire.SizeTag(field.Number()) + maxLengthPrefixBytes
		}
	}
	require.ElementsMatch(t, []string{
		"row_ends", "cell_keys", "cell_kinds", "floats", "ints", "bools", "seqs", "has_seq",
	}, packed)
	require.Len(t, packed, packedColumnCount)
	require.Equal(t, overhead, packedColumnsOverhead)
	require.Equal(t, 48, packedColumnsOverhead)
	require.Equal(
		t,
		proto.Size(&filestreamv1.MetricsBatch{SeqKey: seqKey})+packedColumnsOverhead,
		baseBatchSize,
	)
}

func TestBuilderTryAppendRejectsWithoutMutation(t *testing.T) {
	b := newBuilder()
	b.append(&Row{cells: []cell{{key: "shared", kind: filestreamv1.MetricsBatch_KIND_NULL}}})

	row := &Row{
		cells: []cell{
			{key: "shared", kind: filestreamv1.MetricsBatch_KIND_BOOL, bool: true},
			{key: "new", kind: filestreamv1.MetricsBatch_KIND_STRING, text: "value"},
		},
		step:    math.MinInt64,
		hasStep: true,
	}
	beforeRows := append([]*Row(nil), b.pending...)
	beforeCells := b.cellCount
	ids := maps.Clone(b.ids)
	size := b.size
	fits, predicted := b.tryAppend(row, size)
	require.False(t, fits)
	fits, rejectedSize := b.tryAppend(row, predicted-1)
	require.False(t, fits)
	require.Equal(t, predicted, rejectedSize)
	require.Equal(t, beforeRows, b.pending)
	require.Equal(t, beforeCells, b.cellCount)
	require.Equal(t, ids, b.ids)
	require.Equal(t, size, b.size)

	fits, acceptedSize := b.tryAppend(row, predicted)
	require.True(t, fits)
	require.Equal(t, predicted, acceptedSize)
}

func TestBuilderTryAppend(t *testing.T) {
	b := newBuilder()
	check := func(row *Row) {
		t.Helper()
		fits, predicted := b.tryAppend(row, math.MaxInt)
		require.True(t, fits)
		require.Equal(t, predicted, b.size)
		actual := proto.Size(Build(b.pending))
		require.GreaterOrEqual(t, predicted, actual)
		require.LessOrEqual(t, predicted-actual, packedColumnsOverhead)
	}

	check(&Row{})
	check(&Row{step: math.MinInt64, hasStep: true})
	check(&Row{cells: []cell{
		{key: "null", kind: filestreamv1.MetricsBatch_KIND_NULL},
		{key: "float", kind: filestreamv1.MetricsBatch_KIND_FLOAT, float: math.Inf(1)},
		{key: "int", kind: filestreamv1.MetricsBatch_KIND_INT, int: math.MaxInt64},
		{key: "bool", kind: filestreamv1.MetricsBatch_KIND_BOOL, bool: true},
		{key: "string", kind: filestreamv1.MetricsBatch_KIND_STRING, text: ""},
		{
			key:  strings.Repeat("k", 128),
			kind: filestreamv1.MetricsBatch_KIND_JSON,
			text: "[" + strings.Repeat("0,", 128) + "0]",
		},
	}})

	// Cross key-ID and row-end varint widths and packed lengths at 128
	// and 16384 bytes, with both new and repeated keys.
	wide := &Row{}
	for i := range 16385 {
		wide.cells = append(wide.cells, cell{
			key:  strconv.Itoa(i),
			kind: filestreamv1.MetricsBatch_KIND_NULL,
		})
	}
	check(&Row{cells: wide.cells[:121]})
	check(&Row{cells: wide.cells[121:122]})
	check(&Row{cells: wide.cells[122:8180]})
	check(&Row{cells: wide.cells[8180:]})
	check(&Row{cells: []cell{wide.cells[0], wide.cells[128], wide.cells[16384]}})

	finishedSize := b.size
	finished := Build(b.finish())
	require.Equal(t, proto.Size(Build(nil))+packedColumnsOverhead, b.size)
	check(&Row{cells: []cell{wide.cells[16384]}})
	require.GreaterOrEqual(t, finishedSize, proto.Size(finished))
	require.LessOrEqual(t, finishedSize-proto.Size(finished), packedColumnsOverhead)
}

func TestRowProtoSizeBound(t *testing.T) {
	wide := &Row{}
	for i := range 200 {
		wide.cells = append(wide.cells, cell{
			key:  strconv.Itoa(i),
			kind: filestreamv1.MetricsBatch_KIND_NULL,
		})
	}

	cases := []struct {
		name string
		row  *Row
	}{
		{name: "empty", row: &Row{}},
		{name: "step only", row: &Row{step: math.MinInt64, hasStep: true}},
		{
			name: "all kinds",
			row: &Row{
				step:    42,
				hasStep: true,
				cells: []cell{
					{key: "null", kind: filestreamv1.MetricsBatch_KIND_NULL},
					{key: "float", kind: filestreamv1.MetricsBatch_KIND_FLOAT, float: math.Inf(1)},
					{key: "int", kind: filestreamv1.MetricsBatch_KIND_INT, int: math.MaxInt64},
					{key: "bool", kind: filestreamv1.MetricsBatch_KIND_BOOL, bool: true},
					{key: "string", kind: filestreamv1.MetricsBatch_KIND_STRING, text: "hello"},
					{
						key:  strings.Repeat("k", 128),
						kind: filestreamv1.MetricsBatch_KIND_JSON,
						text: "[" + strings.Repeat("0,", 128) + "0]",
					},
				},
			},
		},
		{name: "wide row crossing varint boundary", row: wide},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bound := tc.row.ProtoSizeBound()
			b := newBuilder()
			b.append(tc.row)
			actual := proto.Size(Build(b.finish()))
			require.GreaterOrEqual(t, bound, actual)
			require.LessOrEqual(t, bound-actual, packedColumnsOverhead)
		})
	}
}
