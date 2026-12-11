package filestreamv1_test

//go:generate go test -run=^TestGenerateCorpus$ . -generate-corpus

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/runhistory"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	corpusDir     = "testdata/corpus/v1"
	corpusVersion = "v1"
	seqKey        = "_step"
	maxCorpusSize = 1 << 20 // 1 MiB
)

var generateCorpus = flag.Bool(
	"generate-corpus",
	false,
	"write missing decode corpus files under testdata/corpus/v1",
)

type corpusManifest struct {
	Version string         `json:"version"`
	Cases   []manifestCase `json:"cases"`
}

type manifestCase struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	RowCount    int64  `json:"row_count"`
	Offset      int64  `json:"offset"`
}

type corpusCase struct {
	name        string
	description string
	offset      int64
	build       func(t *testing.T) *filestreamv1.FileStreamUpload
}

type typedValue struct {
	kind  filestreamv1.MetricsBatch_Kind
	value any
}

func TestGenerateCorpus(t *testing.T) {
	if !*generateCorpus {
		return
	}

	require.NoError(t, os.MkdirAll(corpusDir, 0o755))

	manifestPath := filepath.Join(corpusDir, "manifest.json")
	manifest := corpusManifest{Version: corpusVersion}
	existing := make(map[string]bool)
	if data, err := os.ReadFile(manifestPath); err == nil {
		require.NoError(t, json.Unmarshal(data, &manifest))
		for _, c := range manifest.Cases {
			existing[c.Name] = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}

	manifestDirty := len(manifest.Cases) == 0
	for _, tc := range corpusCases() {
		pbPath := filepath.Join(corpusDir, tc.name+".pb")
		jsonlPath := filepath.Join(corpusDir, tc.name+".jsonl")

		pbExists := fileExists(t, pbPath)
		jsonlExists := fileExists(t, jsonlPath)
		if pbExists && jsonlExists {
			continue
		}
		require.Equal(t, pbExists, jsonlExists,
			"partial corpus files for %s: delete neither or regenerate cleanly", tc.name)

		upload := tc.build(t)
		pbBytes, err := proto.Marshal(upload)
		require.NoError(t, err)

		var jsonlBytes []byte
		var rowCount int64
		if upload.History != nil {
			rows := decodeAndValidateUpload(t, upload)
			jsonlBytes = renderJSONL(t, rows)
			rowCount = upload.History.RowCount
		}

		require.NoError(t, os.WriteFile(pbPath, pbBytes, 0o644))
		require.NoError(t, os.WriteFile(jsonlPath, jsonlBytes, 0o644))

		if !existing[tc.name] {
			manifest.Cases = append(manifest.Cases, manifestCase{
				Name:        tc.name,
				Description: tc.description,
				RowCount:    rowCount,
				Offset:      tc.offset,
			})
			existing[tc.name] = true
			manifestDirty = true
		}
	}

	if manifestDirty {
		out, err := json.MarshalIndent(manifest, "", "  ")
		require.NoError(t, err)
		out = append(out, '\n')
		require.NoError(t, os.WriteFile(manifestPath, out, 0o644))
	}
}

func TestCorpus(t *testing.T) {
	manifestData, err := os.ReadFile(filepath.Join(corpusDir, "manifest.json"))
	require.NoError(t, err)

	var manifest corpusManifest
	require.NoError(t, json.Unmarshal(manifestData, &manifest))
	require.Equal(t, corpusVersion, manifest.Version)
	require.NotEmpty(t, manifest.Cases)

	// Check corpus directory size and 1:1 file membership with manifest.
	entries, err := os.ReadDir(corpusDir)
	require.NoError(t, err)
	var totalBytes int64
	diskFiles := make(map[string]bool)
	for _, entry := range entries {
		require.False(t, entry.IsDir(), "unexpected subdirectory %s in corpus", entry.Name())
		info, err := entry.Info()
		require.NoError(t, err)
		totalBytes += info.Size()
		diskFiles[entry.Name()] = true
	}
	assert.Less(t, totalBytes, int64(maxCorpusSize), "corpus exceeds 1 MiB budget")

	casesByName := make(map[string]corpusCase)
	for _, tc := range corpusCases() {
		require.False(t, casesByName[tc.name].build != nil, "duplicate case %s", tc.name)
		casesByName[tc.name] = tc
	}

	expectedFiles := map[string]bool{"manifest.json": true}
	seenManifest := make(map[string]bool)
	for _, mc := range manifest.Cases {
		require.False(t, seenManifest[mc.Name], "duplicate manifest entry %s", mc.Name)
		seenManifest[mc.Name] = true
		expectedFiles[mc.Name+".pb"] = true
		expectedFiles[mc.Name+".jsonl"] = true
	}
	assert.Equal(t, expectedFiles, diskFiles, "corpus files on disk must match manifest.json")
	assert.Len(t, seenManifest, len(casesByName), "manifest.json must list every corpus case")

	for _, mc := range manifest.Cases {
		t.Run(mc.Name, func(t *testing.T) {
			tc, ok := casesByName[mc.Name]
			require.True(t, ok, "manifest case %s missing from generator table", mc.Name)

			pbBytes, err := os.ReadFile(filepath.Join(corpusDir, mc.Name+".pb"))
			require.NoError(t, err)

			decoded := &filestreamv1.FileStreamUpload{}
			require.NoError(t, proto.Unmarshal(pbBytes, decoded))

			rows := decodeAndValidateUpload(t, decoded)
			if decoded.History != nil {
				assert.Equal(t, mc.Offset, decoded.History.Offset)
				assert.Equal(t, mc.RowCount, decoded.History.RowCount)
			} else {
				assert.Zero(t, mc.Offset)
				assert.Zero(t, mc.RowCount)
			}

			jsonlBytes, err := os.ReadFile(filepath.Join(corpusDir, mc.Name+".jsonl"))
			require.NoError(t, err)
			wantRows := parseJSONL(t, jsonlBytes)
			require.Len(t, rows, len(wantRows))
			for i := range rows {
				assertRowsEqual(t, i, wantRows[i], rows[i])
			}

			rebuilt := tc.build(t)
			assertUploadsEquivalent(t, rebuilt, decoded)
		})
	}
}

// assertUploadsEquivalent checks proto.Equal on the full FileStreamUpload,
// comparing MetricsBatch.Jsons by parsed JSON tree because simplejsonext
// marshals map keys in non-deterministic order.
func assertUploadsEquivalent(t *testing.T, want, got *filestreamv1.FileStreamUpload) {
	t.Helper()
	wantClone := proto.Clone(want).(*filestreamv1.FileStreamUpload)
	gotClone := proto.Clone(got).(*filestreamv1.FileStreamUpload)
	if wantClone.History != nil && gotClone.History != nil &&
		wantClone.History.Batch != nil && gotClone.History.Batch != nil {
		wantJSONs := wantClone.History.Batch.Jsons
		gotJSONs := gotClone.History.Batch.Jsons
		require.Len(t, gotJSONs, len(wantJSONs), "KIND_JSON payload count mismatch")
		for i := range wantJSONs {
			wv, err := simplejsonext.UnmarshalString(wantJSONs[i])
			require.NoError(t, err)
			gv, err := simplejsonext.UnmarshalString(gotJSONs[i])
			require.NoError(t, err)
			assert.True(t, sameValue(wv, gv), "KIND_JSON cell %d differs", i)
		}
		wantClone.History.Batch.Jsons = nil
		gotClone.History.Batch.Jsons = nil
	}
	assert.True(t, proto.Equal(wantClone, gotClone),
		"rebuilt FileStreamUpload differs from committed .pb")
}

func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	require.True(t, errors.Is(err, os.ErrNotExist), "stat %s: %v", path, err)
	return false
}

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
			row[key] = typedValue{kind: kind, value: decodePayload(t, batch, kind, next[kind])}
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
		parsed, err := simplejsonext.UnmarshalString(raw)
		require.NoError(t, err)
		switch parsed.(type) {
		case []any, map[string]any:
		default:
			require.Fail(t, "KIND_JSON cell holds a scalar")
		}
		return parsed
	default:
		return nil
	}
}

// renderJSONL formats decoded rows as compact extended-JSON lines, writing
// integral floats with a ".0" suffix so readers preserve KIND_FLOAT.
func renderJSONL(t *testing.T, rows []map[string]typedValue) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, row := range rows {
		keys := make([]string, 0, len(row))
		for k := range row {
			keys = append(keys, k)
		}
		slices.Sort(keys)

		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			keyJSON, err := simplejsonext.Marshal(k)
			require.NoError(t, err)
			buf.Write(keyJSON)
			buf.WriteByte(':')
			writeTypedValue(t, &buf, row[k])
		}
		buf.WriteString("}\n")
	}
	return buf.Bytes()
}

func writeTypedValue(t *testing.T, buf *bytes.Buffer, tv typedValue) {
	t.Helper()
	switch tv.kind {
	case filestreamv1.MetricsBatch_KIND_NULL:
		buf.WriteString("null")
	case filestreamv1.MetricsBatch_KIND_BOOL:
		if tv.value.(bool) {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case filestreamv1.MetricsBatch_KIND_INT:
		buf.WriteString(strconv.FormatInt(tv.value.(int64), 10))
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		f := tv.value.(float64)
		switch {
		case math.IsNaN(f):
			buf.WriteString("NaN")
		case math.IsInf(f, 1):
			buf.WriteString("Infinity")
		case math.IsInf(f, -1):
			buf.WriteString("-Infinity")
		default:
			s := strconv.FormatFloat(f, 'g', -1, 64)
			if !strings.ContainsAny(s, ".eE") {
				s += ".0"
			}
			buf.WriteString(s)
		}
	case filestreamv1.MetricsBatch_KIND_STRING:
		s, err := simplejsonext.Marshal(tv.value.(string))
		require.NoError(t, err)
		buf.Write(s)
	case filestreamv1.MetricsBatch_KIND_JSON:
		s, err := simplejsonext.Marshal(tv.value)
		require.NoError(t, err)
		buf.Write(s)
	default:
		require.Failf(t, "unexpected kind", "%v", tv.kind)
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

// --- Case construction helpers (always through RunHistory + metricsbatch) ---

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
					itemJSON("nested", `{"b":1.0,"a":[1,-0.0,NaN,{"z":9007199254740993,"y":"x"}]}`),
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
