package filestreamv1_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

const (
	corpusDir     = "testdata/corpus/v1"
	corpusVersion = "v1"
	seqKey        = "_step"
	maxCorpusSize = 1 << 20 // 1 MiB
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
	raw   string // original wire JSON for KIND_JSON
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
