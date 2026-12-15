package filestreamv1_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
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
	b := metricsbatch.NewBuilder()
	for _, r := range rows {
		b.Append(r)
	}
	batch := b.Finish()
	return &filestreamv1.FileStreamUpload{
		History: &filestreamv1.MetricsBatchChunk{
			Offset:   offset,
			RowCount: int64(len(batch.RowEnds)),
			Batch:    batch,
		},
	}
}

func itemNull(key string) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_None{None: structpb.NullValue_NULL_VALUE},
	}
}

func itemBool(key string, v bool) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_Boolean{Boolean: v},
	}
}

func itemInt(key string, v int64) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_Integer{Integer: v},
	}
}

func itemFloat(key string, v float64) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_Number{Number: v},
	}
}

func itemString(key, v string) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_Text{Text: v},
	}
}

func itemJSON(key, v string) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_Json{Json: v},
	}
}

func corpusCases() []corpusCase {
	return []corpusCase{
		{
			name:        "kind_null",
			description: "Single row containing only KIND_NULL",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t, itemInt(seqKey, 0), itemNull("v")))
			},
		},
		{
			name:        "kind_bool",
			description: "Single row containing only KIND_BOOL",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemBool("f", false),
					itemBool("t", true),
				))
			},
		},
		{
			name:        "kind_int",
			description: "Single row containing only KIND_INT",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemInt("neg", -42),
					itemInt("pos", 7),
					itemInt("zero", 0),
				))
			},
		},
		{
			name:        "kind_float",
			description: "Single row containing only KIND_FLOAT including integral floats and signed zero",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemFloat("frac", 1.0/3.0),
					itemFloat("integral", 1.0),
					itemFloat("max", math.MaxFloat64),
					itemFloat("neg_zero", math.Copysign(0, -1)),
					itemFloat("pos_zero", 0.0),
					itemFloat("subnormal", math.SmallestNonzeroFloat64),
				))
			},
		},
		{
			name:        "kind_string",
			description: "Single row containing only KIND_STRING",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemString("numeric", "007"),
					itemString("plain", "hello"),
					itemString("unicode", "héllo 🌍"),
				))
			},
		},
		{
			name:        "kind_json",
			description: "Nested objects and arrays encoded as KIND_JSON",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemJSON("arr", `[1,2.5,"three",null]`),
					itemJSON("empty_arr", `[]`),
					itemJSON("nested", `{"b":1.5,"a":[1,-0.5,NaN,{"z":9007199254740993,"y":"x"}]}`),
					itemJSON("obj", `{"a":1,"b":"x"}`),
				))
			},
		},
		{
			name:        "all_kinds",
			description: "Single row with every MetricsBatch cell kind",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemNull("k_null"),
					itemBool("k_bool", true),
					itemInt("k_int", 42),
					itemFloat("k_float", 1.0),
					itemString("k_string", "val"),
					itemJSON("k_json", `{"items":[1,2],"ok":true}`),
				))
			},
		},
		{
			name:        "sparse_rows",
			description: "Multiple rows where metric keys appear and disappear",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(t, itemInt(seqKey, 0), itemFloat("loss", 1.5), itemInt("epoch", 0)),
					historyRow(t, itemInt(seqKey, 1), itemFloat("acc", 0.75)),
					historyRow(
						t,
						itemInt(seqKey, 2),
						itemFloat("loss", 0.5),
						itemString("note", "lr drop"),
					),
					historyRow(t, itemInt(seqKey, 3), itemFloat("acc", 0.9), itemInt("epoch", 1)),
				)
			},
		},
		{
			name:        "kind_change",
			description: "Same metric key changing kind across rows",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(t, itemInt(seqKey, 0), itemInt("metric", 1)),
					historyRow(t, itemInt(seqKey, 1), itemFloat("metric", 1.5)),
					historyRow(t, itemInt(seqKey, 2), itemString("metric", "text")),
					historyRow(t, itemInt(seqKey, 3), itemBool("metric", true)),
					historyRow(t, itemInt(seqKey, 4), itemNull("metric")),
					historyRow(t, itemInt(seqKey, 5), itemJSON("metric", `[1,2]`)),
				)
			},
		},
		{
			name:        "non_finite_floats",
			description: "NaN, +Infinity, and -Infinity as top-level and nested floats",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemFloat("nan", math.NaN()),
					itemFloat("pos_inf", math.Inf(1)),
					itemFloat("neg_inf", math.Inf(-1)),
					itemJSON("nested", `{"nan":NaN,"pos":Infinity,"neg":-Infinity}`),
				))
			},
		},
		{
			name:        "int64_boundaries",
			description: "int64 at 2^53+1, -(2^53+1), MinInt64, and MaxInt64",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemInt("above_2p53", 1<<53+1),
					itemInt("below_neg_2p53", -(1<<53+1)),
					itemInt("min_int64", math.MinInt64),
					itemInt("max_int64", math.MaxInt64),
				))
			},
		},
		{
			name:        "string_edge_cases",
			description: "Empty string and strings with control-character and quote escapes",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0, historyRow(t,
					itemInt(seqKey, 0),
					itemString("empty", ""),
					itemString("escapes", "a\"b\\c\n\t\r\x01"),
					itemString("slashes", "a/b</script>&"),
				))
			},
		},
		{
			name:        "zero_cells_row",
			description: "Rows with zero metric cells (with and without _step)",
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 0,
					historyRow(t),
					historyRow(t, itemInt(seqKey, 1)),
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
					historyRow(t, itemFloat("loss", 0.5)),
					historyRow(t, itemInt(seqKey, 1), itemFloat("loss", 0.25)),
					historyRow(t, itemFloat("loss", 0.125)),
				)
			},
		},
		{
			name:        "nonzero_offset",
			description: "History chunk starting at a nonzero row offset",
			offset:      42,
			build: func(t *testing.T) *filestreamv1.FileStreamUpload {
				return historyUpload(t, 42,
					historyRow(t, itemInt(seqKey, 42), itemFloat("loss", 0.42)),
					historyRow(t, itemInt(seqKey, 43), itemFloat("loss", 0.43)),
					historyRow(t, itemInt(seqKey, 44), itemFloat("loss", 0.44)),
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
					items = append(items, itemInt(seqKey, int64(r)))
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
					items = append(items, itemInt(seqKey, int64(r)))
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
		return itemNull(key)
	case 1:
		return itemBool(key, (rowIdx+colIdx)%2 == 0)
	case 2:
		return itemFloat(key, float64(rowIdx*31+colIdx)/7)
	case 3:
		length := 8 + (rowIdx+colIdx)%96
		return itemString(key, strings.Repeat(string(rune('a'+colIdx%26)), length))
	default:
		return itemJSON(key, fmt.Sprintf(`[%d,%d,{"bucket":%d}]`, rowIdx, colIdx, colIdx%16))
	}
}
