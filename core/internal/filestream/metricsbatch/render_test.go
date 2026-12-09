package metricsbatch

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestRenderJSONLFixtures(t *testing.T) {
	for _, f := range fixtures {
		t.Run(f.name, func(t *testing.T) {
			item := proto.Clone(f.item).(*spb.HistoryItem)
			item.Key = "v"
			rh := history(t, &spb.HistoryItem{Key: "_step", ValueJson: "7"}, item)
			row, err := Prepare(rh)
			require.NoError(t, err)
			batch := build(t, row)

			lines, err := RenderJSONL(batch)
			require.NoError(t, err)
			require.Len(t, lines, 1)
			line := lines[0]
			assert.False(t, strings.ContainsAny(line, "\r\n"))
			assert.LessOrEqual(t, len(line), row.JSONLineSizeBound())

			got, err := simplejsonext.UnmarshalObjectString(line)
			require.NoError(t, err)
			wantDecoded := checkAndDecode(t, batch)[0]
			require.Len(t, got, len(wantDecoded))
			for k, want := range wantDecoded {
				actual, ok := got[k]
				require.True(t, ok, "missing key %q", k)
				assert.True(
					t,
					sameRenderedValue(want.value, actual),
					"key %q: got %#v (%T), want %#v (%T)",
					k, actual, actual, want.value, want.value,
				)
			}
		})
	}
}

// sameRenderedValue compares a decoded MetricsBatch value with a value
// round-tripped through simplejsonext, where integral floats like 1.0
// render as 1 and parse back as int64.
func sameRenderedValue(want, got any) bool {
	if sameValue(want, got) {
		return true
	}
	if wf, ok := want.(float64); ok {
		if gi, ok := got.(int64); ok {
			return !math.IsNaN(wf) && float64(gi) == wf
		}
	}
	return false
}

func TestRenderJSONLRowShapes(t *testing.T) {
	lines, err := RenderJSONL(nil)
	require.NoError(t, err)
	assert.Empty(t, lines)

	lines, err = RenderJSONL(newBuilder().finish())
	require.NoError(t, err)
	assert.Empty(t, lines)

	batch := build(t,
		prepared(t, &spb.HistoryItem{Key: "a", ValueJson: "1"}),
		prepared(t),
		prepared(t, &spb.HistoryItem{Key: "_step", ValueJson: "5"}),
		prepared(t,
			&spb.HistoryItem{Key: "_step", ValueJson: "6"},
			&spb.HistoryItem{Key: "b", ValueJson: "NaN"},
			&spb.HistoryItem{Key: "c", ValueJson: "Infinity"},
			&spb.HistoryItem{Key: "d", ValueJson: "-Infinity"},
			&spb.HistoryItem{Key: "e", ValueJson: `{"k":[1,null]}`},
		),
	)
	lines, err = RenderJSONL(batch)
	require.NoError(t, err)
	assert.Equal(t, []string{
		`{"a":1}`,
		`{}`,
		`{"_step":5}`,
		`{"_step":6,"b":NaN,"c":Infinity,"d":-Infinity,"e":{"k":[1,null]}}`,
	}, lines)
}

func TestRenderJSONLMalformedBatch(t *testing.T) {
	cases := []struct {
		name  string
		batch *filestreamv1.MetricsBatch
	}{
		{
			name: "key index out of range",
			batch: &filestreamv1.MetricsBatch{
				Keys:      []string{"secret-key"},
				RowEnds:   []uint32{1},
				CellKeys:  []uint32{5},
				CellKinds: []filestreamv1.MetricsBatch_Kind{kNull},
			},
		},
		{
			name: "missing float payload",
			batch: &filestreamv1.MetricsBatch{
				Keys:      []string{"secret-key"},
				RowEnds:   []uint32{1},
				CellKeys:  []uint32{0},
				CellKinds: []filestreamv1.MetricsBatch_Kind{kFloat},
			},
		},
		{
			name: "unknown kind",
			batch: &filestreamv1.MetricsBatch{
				Keys:     []string{"secret-key"},
				RowEnds:  []uint32{1},
				CellKeys: []uint32{0},
				CellKinds: []filestreamv1.MetricsBatch_Kind{
					filestreamv1.MetricsBatch_KIND_UNSPECIFIED,
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RenderJSONL(tc.batch)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "secret-key")
		})
	}
}
