package testfixtures

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

// Cell is a decoded value and its protobuf kind.
type Cell struct {
	Kind  filestreamv1.MetricsBatch_Kind
	Value any
}

// DecodeUpload checks the envelope history rules and decodes the inner batch.
// It returns nil when the upload carries no typed history.
func DecodeUpload(t *testing.T, upload *filestreamv1.FileStreamUpload) []map[string]Cell {
	t.Helper()
	if upload.History == nil {
		return nil
	}
	for _, f := range upload.Files {
		require.NotEqual(
			t,
			"wandb-history.jsonl",
			f.Name,
			"typed upload contains JSONL history",
		)
	}
	rows := DecodeBatch(t, upload.History.Batch)
	require.EqualValues(t, upload.History.RowCount, len(rows))
	return rows
}

// DecodeBatch checks the inner wire batch and decodes its rows in order.
func DecodeBatch(t *testing.T, batch *filestreamv1.MetricsBatch) []map[string]Cell {
	t.Helper()

	const seqKey = "_step"
	require.NotNil(t, batch, "missing metrics batch")
	require.True(t, batch.SeqKey == seqKey, "wrong sequence column")
	cellCount := len(batch.CellKinds)
	require.Equal(t, cellCount, len(batch.CellKeys), "cell key count")
	if len(batch.RowEnds) > 0 {
		require.EqualValues(t, cellCount, batch.RowEnds[len(batch.RowEnds)-1])
	} else {
		require.Zero(t, cellCount)
	}
	if len(batch.Seqs) > 0 || len(batch.HasSeq) > 0 {
		require.Equal(t, len(batch.RowEnds), len(batch.Seqs), "sequence count")
		require.Equal(t, len(batch.RowEnds), len(batch.HasSeq), "sequence presence count")
	}

	checkDictionaryAndPayloads(t, batch)

	rows := make([]map[string]Cell, len(batch.RowEnds))
	next := make(map[filestreamv1.MetricsBatch_Kind]int)
	var start uint32
	for i, end := range batch.RowEnds {
		require.GreaterOrEqual(t, end, start)
		require.LessOrEqual(t, uint64(end), uint64(cellCount))
		row := make(map[string]Cell)
		for j := start; j < end; j++ {
			id := batch.CellKeys[j]
			require.Less(t, uint64(id), uint64(len(batch.Keys)))
			key := batch.Keys[id]
			_, repeated := row[key]
			require.False(t, repeated, "key repeated in a row")
			kind := batch.CellKinds[j]
			row[key] = Cell{kind, payload(t, batch, kind, next[kind])}
			next[kind]++
		}
		if len(batch.HasSeq) > 0 && batch.HasSeq[i] {
			row[seqKey] = Cell{filestreamv1.MetricsBatch_KIND_INT, batch.Seqs[i]}
		} else if len(batch.Seqs) > 0 {
			require.True(t, batch.Seqs[i] == 0, "absent sequence at row %d must be zero", i)
		}
		rows[i] = row
		start = end
	}
	return rows
}

func checkDictionaryAndPayloads(t *testing.T, batch *filestreamv1.MetricsBatch) {
	t.Helper()
	dictionary := make(map[string]bool)
	for _, key := range batch.Keys {
		require.True(t, key != "" && key != batch.SeqKey, "invalid dictionary key")
		require.False(t, dictionary[key], "duplicate dictionary key")
		dictionary[key] = true
	}

	counts := make(map[filestreamv1.MetricsBatch_Kind]int)
	for _, kind := range batch.CellKinds {
		_, known := filestreamv1.MetricsBatch_Kind_name[int32(kind)]
		require.True(
			t,
			known && kind != filestreamv1.MetricsBatch_KIND_UNSPECIFIED,
			"invalid cell kind",
		)
		counts[kind]++
	}
	for kind, length := range map[filestreamv1.MetricsBatch_Kind]int{
		filestreamv1.MetricsBatch_KIND_FLOAT:  len(batch.Floats),
		filestreamv1.MetricsBatch_KIND_INT:    len(batch.Ints),
		filestreamv1.MetricsBatch_KIND_BOOL:   len(batch.Bools),
		filestreamv1.MetricsBatch_KIND_STRING: len(batch.Strings),
		filestreamv1.MetricsBatch_KIND_JSON:   len(batch.Jsons),
	} {
		require.Equal(t, counts[kind], length, "cell kind payload count")
	}
}

func payload(
	t *testing.T,
	batch *filestreamv1.MetricsBatch,
	kind filestreamv1.MetricsBatch_Kind,
	i int,
) any {
	t.Helper()
	switch kind {
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		return batch.Floats[i]
	case filestreamv1.MetricsBatch_KIND_INT:
		return batch.Ints[i]
	case filestreamv1.MetricsBatch_KIND_BOOL:
		return batch.Bools[i]
	case filestreamv1.MetricsBatch_KIND_STRING:
		return batch.Strings[i]
	case filestreamv1.MetricsBatch_KIND_JSON:
		raw := batch.Jsons[i]
		require.False(t, strings.ContainsAny(raw, "\r\n"), "JSON cell contains raw newline")
		value, err := simplejsonext.UnmarshalString(raw)
		require.True(t, err == nil, "could not decode JSON cell at index %d", i)
		switch value.(type) {
		case []any, map[string]any:
		default:
			require.Fail(t, "KIND_JSON cell holds a scalar")
		}
		return value
	case filestreamv1.MetricsBatch_KIND_NULL:
		return nil
	default:
		t.Fatal("unknown cell kind")
		return nil
	}
}
