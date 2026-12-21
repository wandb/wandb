package metricsbatch

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch/testfixtures"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestRowAppendJSONFixtures(t *testing.T) {
	for _, f := range testfixtures.Fixtures {
		t.Run(f.Name(), func(t *testing.T) {
			item := proto.Clone(f.Item).(*spb.HistoryItem)
			item.Key = "v"
			rh := history(t, &spb.HistoryItem{Key: "_step", ValueJson: "7"}, item)
			row, err := Prepare(rh)
			require.NoError(t, err)
			batch := build(t, row)

			var buf bytes.Buffer
			require.NoError(t, row.AppendJSON(&buf))
			line := buf.String()
			assert.False(t, strings.ContainsAny(line, "\r\n"))

			got, err := simplejsonext.UnmarshalObjectString(line)
			require.NoError(t, err)
			wantDecoded := testfixtures.DecodeBatch(t, roundTripBatch(t, batch))[0]
			require.Len(t, got, len(wantDecoded))
			for k, want := range wantDecoded {
				actual, ok := got[k]
				require.True(t, ok, "missing key %q", k)
				assert.True(
					t,
					sameRenderedValue(want.Value, actual),
					"key %q: got %#v (%T), want %#v (%T)",
					k, actual, actual, want.Value, want.Value,
				)
			}
		})
	}
}

// sameRenderedValue compares a decoded MetricsBatch value with a value
// round-tripped through simplejsonext, where integral floats like 1.0
// render as 1 and parse back as int64.
func sameRenderedValue(want, got any) bool {
	if testfixtures.SameValue(want, got) {
		return true
	}
	if wf, ok := want.(float64); ok {
		if gi, ok := got.(int64); ok {
			return !math.IsNaN(wf) && float64(gi) == wf
		}
	}
	return false
}

func TestRowAppendJSONShapes(t *testing.T) {
	cases := []struct {
		name string
		row  *Row
		want string
	}{
		{
			name: "single cell without step",
			row:  prepared(t, &spb.HistoryItem{Key: "a", ValueJson: "1"}),
			want: `{"a":1}`,
		},
		{
			name: "empty row",
			row:  prepared(t),
			want: `{}`,
		},
		{
			name: "step only",
			row:  prepared(t, &spb.HistoryItem{Key: "_step", ValueJson: "5"}),
			want: `{"_step":5}`,
		},
		{
			name: "step, non-finite floats, and nested json",
			row: prepared(t,
				&spb.HistoryItem{Key: "_step", ValueJson: "6"},
				&spb.HistoryItem{Key: "b", ValueJson: "NaN"},
				&spb.HistoryItem{Key: "c", ValueJson: "Infinity"},
				&spb.HistoryItem{Key: "d", ValueJson: "-Infinity"},
				&spb.HistoryItem{Key: "e", ValueJson: `{"k":[1,null]}`},
			),
			want: `{"_step":6,"b":NaN,"c":Infinity,"d":-Infinity,"e":{"k":[1,null]}}`,
		},
	}

	var buf bytes.Buffer
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf.Reset()
			require.NoError(t, tc.row.AppendJSON(&buf))
			assert.Equal(t, tc.want, buf.String())
		})
	}
}

func TestRowAppendJSONUnknownKindRedactsKey(t *testing.T) {
	row := &Row{
		cells: []cell{{
			key:  "secret-key",
			kind: filestreamv1.MetricsBatch_KIND_UNSPECIFIED,
		}},
	}
	var buf bytes.Buffer
	err := row.AppendJSON(&buf)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-key")
}

func TestRowAppendJSONMatchesToExtendedJSON(t *testing.T) {
	assertEquivalent := func(t *testing.T, items ...*spb.HistoryItem) {
		t.Helper()
		rh := history(t, items...)

		wantBytes, err := rh.ToExtendedJSON()
		require.NoError(t, err)
		wantObj, err := simplejsonext.UnmarshalObject(wantBytes)
		require.NoError(t, err)

		row, err := Prepare(rh)
		require.NoError(t, err)
		var buf bytes.Buffer
		require.NoError(t, row.AppendJSON(&buf))
		gotObj, err := simplejsonext.UnmarshalObjectString(buf.String())
		require.NoError(t, err)

		require.Len(t, gotObj, len(wantObj))
		for k, wantVal := range wantObj {
			gotVal, ok := gotObj[k]
			require.True(t, ok, "missing key %q", k)
			assert.True(
				t,
				testfixtures.SameValue(wantVal, gotVal),
				"key %q: got %#v (%T), want %#v (%T)",
				k, gotVal, gotVal, wantVal, wantVal,
			)
		}
	}

	for _, f := range testfixtures.Fixtures {
		t.Run("fixture/"+f.Name(), func(t *testing.T) {
			item := proto.Clone(f.Item).(*spb.HistoryItem)
			item.Key = "v"
			assertEquivalent(t, &spb.HistoryItem{Key: "_step", ValueJson: "7"}, item)
		})
	}

	cases := []struct {
		name  string
		items []*spb.HistoryItem
	}{
		{name: "empty"},
		{
			name:  "step only",
			items: []*spb.HistoryItem{{Key: "_step", ValueJson: "5"}},
		},
		{
			name: "nested tree and mixed scalars",
			items: []*spb.HistoryItem{
				{Key: "_step", ValueJson: "12"},
				{Key: "z", ValueJson: "-0.0"},
				{Key: "a", ValueJson: "NaN"},
				{Key: "inf", ValueJson: "Infinity"},
				{Key: "ninf", ValueJson: "-Infinity"},
				{Key: "str", ValueJson: `"line1\n\"quoted\"\u2603"`},
				{Key: "flag", ValueJson: "false"},
				{Key: "none", ValueJson: "null"},
				{NestedKey: []string{"nested", "x"}, ValueJson: "1.5"},
				{NestedKey: []string{"nested", "y"}, ValueJson: `[1,null,NaN,{"k":"v"}]`},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertEquivalent(t, tc.items...)
		})
	}
}
