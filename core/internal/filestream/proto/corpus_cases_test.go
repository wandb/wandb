package filestreamv1_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	"github.com/wandb/wandb/core/internal/filestream/metricsbatch/testfixtures"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/runhistory"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func historyRow(t *testing.T, items ...*spb.HistoryItem) *metricsbatch.Row {
	t.Helper()
	rh := runhistory.New()
	for _, item := range items {
		require.NoError(t, rh.SetFromRecord(item))
	}
	row, err := metricsbatch.Prepare(rh)
	require.NoError(t, err)
	return row
}

func historyUpload(
	t *testing.T,
	offset int64,
	rows ...*metricsbatch.Row,
) *filestreamv1.FileStreamUpload {
	t.Helper()
	batch := metricsbatch.Build(rows)
	return &filestreamv1.FileStreamUpload{
		History: &filestreamv1.MetricsBatchChunk{
			Offset:   offset,
			RowCount: int64(len(batch.RowEnds)),
			Batch:    batch,
		},
	}
}

func corpusCases() []corpusCase {
	return []corpusCase{
		{
			name:        "kind_null",
			description: "Single row containing only KIND_NULL",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(
					t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.None("v"),
				))
			},
		},
		{
			name:        "kind_bool",
			description: "Single row containing only KIND_BOOL",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Boolean("f", false),
					testfixtures.Boolean("t", true),
				))
			},
		},
		{
			name:        "kind_int",
			description: "Single row containing only KIND_INT",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Integer("neg", -42),
					testfixtures.Integer("pos", 7),
					testfixtures.Integer("zero", 0),
				))
			},
		},
		{
			name:        "kind_float",
			description: "Single row containing only KIND_FLOAT including integral floats and signed zero",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Number("frac", 1.0/3.0),
					testfixtures.Number("integral", 1.0),
					testfixtures.Number("max", math.MaxFloat64),
					testfixtures.Number("neg_zero", math.Copysign(0, -1)),
					testfixtures.Number("pos_zero", 0.0),
					testfixtures.Number("subnormal", math.SmallestNonzeroFloat64),
				))
			},
		},
		{
			name:        "kind_string",
			description: "Single row containing only KIND_STRING",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Text("numeric", "007"),
					testfixtures.Text("plain", "hello"),
					testfixtures.Text("unicode", "héllo 🌍"),
				))
			},
		},
		{
			name:        "kind_json",
			description: "Nested objects and arrays encoded as KIND_JSON",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.JSON("arr", `[1,2.5,"three",null]`),
					testfixtures.JSON("empty_arr", `[]`),
					testfixtures.JSON(
						"nested",
						`{"b":1.5,"a":[1,-0.5,NaN,{"z":9007199254740993,"y":"x"}]}`,
					),
					testfixtures.JSON("obj", `{"a":1,"b":"x"}`),
				))
			},
		},
		{
			name:        "all_kinds",
			description: "Single row with every MetricsBatch cell kind",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.None("k_null"),
					testfixtures.Boolean("k_bool", true),
					testfixtures.Integer("k_int", 42),
					testfixtures.Number("k_float", 1.0),
					testfixtures.Text("k_string", "val"),
					testfixtures.JSON("k_json", `{"items":[1,2],"ok":true}`),
				))
			},
		},
		{
			name:        "sparse_rows",
			description: "Multiple rows where metric keys appear and disappear",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(
						t,
						testfixtures.Integer(seqKey, 0),
						testfixtures.Number("loss", 1.5),
						testfixtures.Integer("epoch", 0),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 1),
						testfixtures.Number("acc", 0.75),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 2),
						testfixtures.Number("loss", 0.5),
						testfixtures.Text("note", "lr drop"),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 3),
						testfixtures.Number("acc", 0.9),
						testfixtures.Integer("epoch", 1),
					),
				)
			},
		},
		{
			name:        "kind_change",
			description: "Same metric key changing kind across rows",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(
						t,
						testfixtures.Integer(seqKey, 0),
						testfixtures.Integer("metric", 1),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 1),
						testfixtures.Number("metric", 1.5),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 2),
						testfixtures.Text("metric", "text"),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 3),
						testfixtures.Boolean("metric", true),
					),
					historyRow(t, testfixtures.Integer(seqKey, 4), testfixtures.None("metric")),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 5),
						testfixtures.JSON("metric", `[1,2]`),
					),
				)
			},
		},
		{
			name:        "non_finite_floats",
			description: "NaN, +Infinity, and -Infinity as top-level and nested floats",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Number("nan", math.NaN()),
					testfixtures.Number("pos_inf", math.Inf(1)),
					testfixtures.Number("neg_inf", math.Inf(-1)),
					testfixtures.JSON("nested", `{"nan":NaN,"pos":Infinity,"neg":-Infinity}`),
				))
			},
		},
		{
			name:        "int64_boundaries",
			description: "int64 at 2^53+1, -(2^53+1), MinInt64, and MaxInt64",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Integer("above_2p53", 1<<53+1),
					testfixtures.Integer("below_neg_2p53", -(1<<53+1)),
					testfixtures.Integer("min_int64", math.MinInt64),
					testfixtures.Integer("max_int64", math.MaxInt64),
				))
			},
		},
		{
			name:        "string_edge_cases",
			description: "Empty string and strings with control-character and quote escapes",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					testfixtures.Integer(seqKey, 0),
					testfixtures.Text("empty", ""),
					testfixtures.Text("escapes", "a\"b\\c\n\t\r\x01"),
					testfixtures.Text("slashes", "a/b</script>&"),
				))
			},
		},
		{
			name:        "zero_cells_row",
			description: "Rows with zero metric cells (with and without _step)",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(t),
					historyRow(t, testfixtures.Integer(seqKey, 1)),
				)
			},
		},
		{
			name:        "zero_rows_batch",
			description: "MetricsBatchChunk with zero rows",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0)
			},
		},
		{
			name:        "no_step",
			description: "Rows without _step mixed with a row carrying _step",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(t, testfixtures.Number("loss", 0.5)),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 1),
						testfixtures.Number("loss", 0.25),
					),
					historyRow(t, testfixtures.Number("loss", 0.125)),
				)
			},
		},
		{
			name:        "nonzero_offset",
			description: "History chunk starting at a nonzero row offset",
			offset:      42,
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 42,
					historyRow(
						t,
						testfixtures.Integer(seqKey, 42),
						testfixtures.Number("loss", 0.42),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 43),
						testfixtures.Number("loss", 0.43),
					),
					historyRow(
						t,
						testfixtures.Integer(seqKey, 44),
						testfixtures.Number("loss", 0.44),
					),
				)
			},
		},
		{
			name:        "envelope_complete",
			description: "Envelope with files, uploaded, complete=true, preempting=false, and exit_code=0",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return &filestreamv1.FileStreamUpload{
					Files: []*filestreamv1.FileStreamChunk{
						{
							Name:    "wandb-events.jsonl",
							Offset:  0,
							Content: []string{`{"_timestamp":1700000000,"system.cpu":42.5}`},
						},
						{
							Name:    "output.log",
							Offset:  10,
							Content: []string{"training complete"},
						},
					},
					Uploaded:   []string{"wandb-summary.json"},
					Preempting: proto.Bool(false),
					Complete:   proto.Bool(true),
					ExitCode:   proto.Int32(0),
				}
			},
		},
		{
			name:        "heartbeat",
			description: "Empty FileStreamUpload heartbeat with no history or files",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return &filestreamv1.FileStreamUpload{}
			},
		},
		{
			name:        "whale_sparse_mixed",
			description: "Reduced sparse_mixed whale shape (64 rows, 256-key space, 16 cells/row)",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				const (
					rowCount = 64
					keySpace = 256
					width    = 16
				)
				rows := make([]*metricsbatch.Row, rowCount)
				for r := range rowCount {
					items := make([]*spb.HistoryItem, 0, width+1)
					items = append(items, testfixtures.Integer(seqKey, int64(r)))
					for c := range width {
						keyIdx := (r*37 + c*61) % keySpace
						key := fmt.Sprintf("sparse_%04d", keyIdx)
						items = append(items, whaleMixedItem(key, r, c))
					}
					rows[r] = historyRow(t, items...)
				}
				return historyUpload(t, 0, rows...)
			},
		},
		{
			name:        "whale_wide_mixed",
			description: "Reduced wide_mixed whale shape (8 rows, 256 keys/row)",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				const (
					rowCount = 8
					width    = 256
				)
				rows := make([]*metricsbatch.Row, rowCount)
				for r := range rowCount {
					items := make([]*spb.HistoryItem, 0, width+1)
					items = append(items, testfixtures.Integer(seqKey, int64(r)))
					for c := range width {
						items = append(items, whaleMixedItem(fmt.Sprintf("wide_%05d", c), r, c))
					}
					rows[r] = historyRow(t, items...)
				}
				return historyUpload(t, 0, rows...)
			},
		},
	}
}

// whaleMixedItem matches the mixedValue distribution from encodingbench/workloads.go.
func whaleMixedItem(key string, rowIdx, colIdx int) *spb.HistoryItem {
	switch colIdx % 5 {
	case 0:
		return testfixtures.None(key)
	case 1:
		return testfixtures.Boolean(key, (rowIdx+colIdx)%2 == 0)
	case 2:
		return testfixtures.Number(key, float64(rowIdx*31+colIdx)/7)
	case 3:
		length := 8 + (rowIdx+colIdx)%96
		return testfixtures.Text(key, strings.Repeat(string(rune('a'+colIdx%26)), length))
	default:
		return testfixtures.JSON(
			key,
			fmt.Sprintf(`[%d,%d,{"bucket":%d}]`, rowIdx, colIdx, colIdx%16),
		)
	}
}
