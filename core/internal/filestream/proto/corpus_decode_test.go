package filestreamv1_test

import (
	"bytes"
	"maps"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// decodeAndValidateUpload checks all envelope and MetricsBatch wire proto
// validation rules and returns the decoded history rows (nil if no history).
func decodeAndValidateUpload(
	t *testing.T,
	upload *filestreamv1.FileStreamUpload,
) []map[string]typedValue {
	t.Helper()

	if upload.History == nil {
		return nil
	}
	for _, f := range upload.Files {
		require.NotEqual(t, "wandb-history.jsonl", f.Name,
			"envelope cannot carry both history and wandb-history.jsonl")
	}

	chunk := upload.History
	require.NotNil(t, chunk.Batch)
	batch := chunk.Batch

	require.EqualValues(t, len(batch.RowEnds), chunk.RowCount)
	assert.Equal(t, seqKey, batch.SeqKey)

	cellCount := len(batch.CellKinds)
	require.Len(t, batch.CellKeys, cellCount)
	if len(batch.RowEnds) > 0 {
		require.EqualValues(t, cellCount, batch.RowEnds[len(batch.RowEnds)-1])
	} else {
		require.Zero(t, cellCount)
	}
	if len(batch.Seqs) > 0 || len(batch.HasSeq) > 0 {
		require.Len(t, batch.Seqs, len(batch.RowEnds))
		require.Len(t, batch.HasSeq, len(batch.RowEnds))
	}

	dictionary := make(map[string]bool, len(batch.Keys))
	for _, key := range batch.Keys {
		require.NotEmpty(t, key)
		require.NotEqual(t, seqKey, key)
		require.False(t, dictionary[key], "duplicate dictionary key")
		dictionary[key] = true
	}

	counts := make(map[filestreamv1.MetricsBatch_Kind]int)
	for _, kind := range batch.CellKinds {
		_, known := filestreamv1.MetricsBatch_Kind_name[int32(kind)]
		require.True(t, known)
		require.NotEqual(t, filestreamv1.MetricsBatch_KIND_UNSPECIFIED, kind)
		counts[kind]++
	}
	require.Len(t, batch.Floats, counts[filestreamv1.MetricsBatch_KIND_FLOAT])
	require.Len(t, batch.Ints, counts[filestreamv1.MetricsBatch_KIND_INT])
	require.Len(t, batch.Bools, counts[filestreamv1.MetricsBatch_KIND_BOOL])
	require.Len(t, batch.Strings, counts[filestreamv1.MetricsBatch_KIND_STRING])
	require.Len(t, batch.Jsons, counts[filestreamv1.MetricsBatch_KIND_JSON])

	rows := make([]map[string]typedValue, len(batch.RowEnds))
	next := make(map[filestreamv1.MetricsBatch_Kind]int)
	var start uint32
	for i, end := range batch.RowEnds {
		require.GreaterOrEqual(t, end, start)
		row := make(map[string]typedValue, end-start+1)
		for j := start; j < end; j++ {
			id := batch.CellKeys[j]
			require.Less(t, int(id), len(batch.Keys))
			key := batch.Keys[id]
			_, repeated := row[key]
			require.False(t, repeated, "key repeated in a row")
			kind := batch.CellKinds[j]
			row[key] = decodePayload(t, batch, kind, next[kind])
			next[kind]++
		}
		if len(batch.HasSeq) > 0 && batch.HasSeq[i] {
			row[seqKey] = typedValue{
				kind:  filestreamv1.MetricsBatch_KIND_INT,
				value: batch.Seqs[i],
			}
		} else if len(batch.Seqs) > 0 {
			assert.Zero(t, batch.Seqs[i])
		}
		rows[i] = row
		start = end
	}
	return rows
}

func decodePayload(
	t *testing.T,
	batch *filestreamv1.MetricsBatch,
	kind filestreamv1.MetricsBatch_Kind,
	i int,
) typedValue {
	t.Helper()
	switch kind {
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		return typedValue{kind: kind, value: batch.Floats[i]}
	case filestreamv1.MetricsBatch_KIND_INT:
		return typedValue{kind: kind, value: batch.Ints[i]}
	case filestreamv1.MetricsBatch_KIND_BOOL:
		return typedValue{kind: kind, value: batch.Bools[i]}
	case filestreamv1.MetricsBatch_KIND_STRING:
		return typedValue{kind: kind, value: batch.Strings[i]}
	case filestreamv1.MetricsBatch_KIND_JSON:
		raw := batch.Jsons[i]
		parsed, err := simplejsonext.UnmarshalString(raw)
		require.NoError(t, err)
		switch parsed.(type) {
		case []any, map[string]any:
		default:
			require.Fail(t, "KIND_JSON cell holds a scalar")
		}
		return typedValue{kind: kind, value: parsed, raw: raw}
	default:
		return typedValue{kind: kind}
	}
}

func parseJSONL(t *testing.T, data []byte) []map[string]typedValue {
	t.Helper()
	if len(data) == 0 {
		return nil
	}
	rawLines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	rows := make([]map[string]typedValue, len(rawLines))
	for i, line := range rawLines {
		parsed, err := simplejsonext.Unmarshal(line)
		require.NoError(t, err, "line %d", i)
		obj, ok := parsed.(map[string]any)
		require.True(t, ok, "line %d is not a JSON object", i)
		row := make(map[string]typedValue, len(obj))
		for k, v := range obj {
			row[k] = classifyParsed(t, v)
		}
		rows[i] = row
	}
	return rows
}

func classifyParsed(t *testing.T, v any) typedValue {
	t.Helper()
	switch v.(type) {
	case nil:
		return typedValue{kind: filestreamv1.MetricsBatch_KIND_NULL, value: nil}
	case bool:
		return typedValue{kind: filestreamv1.MetricsBatch_KIND_BOOL, value: v}
	case int64:
		return typedValue{kind: filestreamv1.MetricsBatch_KIND_INT, value: v}
	case float64:
		return typedValue{kind: filestreamv1.MetricsBatch_KIND_FLOAT, value: v}
	case string:
		return typedValue{kind: filestreamv1.MetricsBatch_KIND_STRING, value: v}
	case []any, map[string]any:
		return typedValue{kind: filestreamv1.MetricsBatch_KIND_JSON, value: v}
	default:
		require.Failf(t, "unexpected parsed type", "%T", v)
		return typedValue{}
	}
}

func assertRowsEqual(t *testing.T, rowIdx int, want, got map[string]typedValue) {
	t.Helper()
	require.Len(t, got, len(want), "row %d key count mismatch", rowIdx)
	for k, wv := range want {
		gv, ok := got[k]
		require.True(t, ok, "row %d missing expected key", rowIdx)
		require.Equal(t, wv.kind, gv.kind, "row %d kind mismatch", rowIdx)
		require.True(t, sameValue(wv.value, gv.value), "row %d value mismatch", rowIdx)
	}
}

// sameValue compares decoded values without int64/float64 coercion:
// floats compare by bit pattern (with all NaNs equal), and JSON trees
// compare recursively independent of object member order.
func sameValue(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && (math.Float64bits(x) == math.Float64bits(y) ||
			math.IsNaN(x) && math.IsNaN(y))
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, sameValue)
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, sameValue)
	default:
		return a == b
	}
}
