package filestreamv1_test

//go:generate go test -run=^TestGenerateCorpus$ . -generate-corpus

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

var generateCorpus = flag.Bool(
	"generate-corpus",
	false,
	"write missing decode corpus files under testdata/corpus/v1",
)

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

func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	require.True(t, errors.Is(err, os.ErrNotExist), "stat %s: %v", path, err)
	return false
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
		buf.WriteString(tv.raw)
	default:
		require.Failf(t, "unexpected kind", "%v", tv.kind)
	}
}
