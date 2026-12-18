package filestreamv1_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch/testfixtures"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

func parseJSONL(t *testing.T, data []byte) []map[string]testfixtures.Cell {
	t.Helper()
	if len(data) == 0 {
		return nil
	}
	rawLines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	rows := make([]map[string]testfixtures.Cell, len(rawLines))
	for i, line := range rawLines {
		parsed, err := simplejsonext.Unmarshal(line)
		require.NoError(t, err, "line %d", i)
		obj, ok := parsed.(map[string]any)
		require.True(t, ok, "line %d is not a JSON object", i)
		row := make(map[string]testfixtures.Cell, len(obj))
		for k, v := range obj {
			row[k] = classifyParsed(t, v)
		}
		rows[i] = row
	}
	return rows
}

func classifyParsed(t *testing.T, v any) testfixtures.Cell {
	t.Helper()
	switch v.(type) {
	case nil:
		return testfixtures.Cell{Kind: filestreamv1.MetricsBatch_KIND_NULL, Value: nil}
	case bool:
		return testfixtures.Cell{Kind: filestreamv1.MetricsBatch_KIND_BOOL, Value: v}
	case int64:
		return testfixtures.Cell{Kind: filestreamv1.MetricsBatch_KIND_INT, Value: v}
	case float64:
		return testfixtures.Cell{Kind: filestreamv1.MetricsBatch_KIND_FLOAT, Value: v}
	case string:
		return testfixtures.Cell{Kind: filestreamv1.MetricsBatch_KIND_STRING, Value: v}
	case []any, map[string]any:
		return testfixtures.Cell{Kind: filestreamv1.MetricsBatch_KIND_JSON, Value: v}
	default:
		require.Failf(t, "unexpected parsed type", "%T", v)
		return testfixtures.Cell{}
	}
}

func assertRowsEqual(t *testing.T, rowIdx int, want, got map[string]testfixtures.Cell) {
	t.Helper()
	require.Len(t, got, len(want), "row %d key count mismatch", rowIdx)
	for k, wv := range want {
		gv, ok := got[k]
		require.True(t, ok, "row %d missing expected key", rowIdx)
		require.Equal(t, wv.Kind, gv.Kind, "row %d kind mismatch", rowIdx)
		require.True(
			t,
			testfixtures.SameValue(wv.Value, gv.Value),
			"row %d value mismatch",
			rowIdx,
		)
	}
}
