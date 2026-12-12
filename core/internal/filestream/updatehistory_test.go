package filestream

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestHistoryUpdateRowFormatParity(t *testing.T) {
	const wideStep int64 = 1<<53 + 1
	rows := []struct {
		name  string
		items []*spb.HistoryItem
	}{
		{name: "sparse row with wide step", items: []*spb.HistoryItem{
			{Key: "_step", ValueJson: "9007199254740993"},
			{Key: "metric", ValueJson: "7"},
			{Key: "nested", ValueJson: `{"array":[Infinity,{"leaf":null}]}`},
		}},
		{name: "empty row"},
		{name: "kind change to integral float", items: []*spb.HistoryItem{
			{Key: "metric", Value: &spb.HistoryItem_Number{Number: 1}},
		}},
	}

	var jsonl []map[string]any
	var typed []*metricsbatch.Row
	ctx := UpdateContext{Settings: settings.New(), Logger: observability.NewNoOpLogger()}
	for _, row := range rows {
		rh := runhistory.New()
		for _, item := range row.items {
			require.True(
				t,
				rh.SetFromRecord(item) == nil,
				"could not decode history item: %s",
				row.name,
			)
		}
		update := &HistoryUpdate{Row: rh, Cells: len(row.items)}
		for _, useTyped := range []bool{false, true} {
			var requests []*FileStreamRequest
			ctx.typedHistory = useTyped
			ctx.MakeRequest = func(req *FileStreamRequest) { requests = append(requests, req) }
			require.True(
				t,
				update.Apply(ctx) == nil,
				"could not apply history update: %s",
				row.name,
			)
			require.Equal(t, 1, len(requests), "%s", row.name)
			req := requests[0]
			if useTyped {
				require.Equal(t, 0, len(req.HistoryLines), "%s: JSONL line count", row.name)
				require.Equal(t, 1, len(req.typedHistoryRows), "%s: typed row count", row.name)
				typed = append(typed, req.typedHistoryRows[0])
			} else {
				require.Equal(t, 0, len(req.typedHistoryRows), "%s: typed row count", row.name)
				require.Equal(t, 1, len(req.HistoryLines), "%s: JSONL line count", row.name)
				decoded, err := simplejsonext.UnmarshalObjectString(req.HistoryLines[0])
				require.True(t, err == nil, "could not decode JSONL row: %s", row.name)
				jsonl = append(jsonl, decoded)
			}
		}
	}
	wire, err := proto.Marshal(metricsbatch.Build(typed))
	require.NoError(t, err)
	batch := &filestreamv1.MetricsBatch{}
	require.NoError(t, proto.Unmarshal(wire, batch))

	require.True(t, batch.SeqKey == "_step", "unexpected sequence column name")
	require.Equal(t, []bool{true, false, false}, batch.HasSeq)
	require.Equal(t, len(rows), len(batch.Seqs))
	require.True(t, batch.Seqs[0] == wideStep, "wide sequence value changed")
	require.Equal(t, []uint32{2, 2, 3}, batch.RowEnds)
	require.True(t, slices.Equal(batch.Keys, []string{"metric", "nested"}), "unexpected dictionary")
	require.Equal(t, []uint32{0, 1, 0}, batch.CellKeys)
	require.Equal(t, []filestreamv1.MetricsBatch_Kind{
		filestreamv1.MetricsBatch_KIND_INT,
		filestreamv1.MetricsBatch_KIND_JSON,
		filestreamv1.MetricsBatch_KIND_FLOAT,
	}, batch.CellKinds)
	require.Equal(t, 1, len(batch.Ints))
	require.Equal(t, 1, len(batch.Jsons))
	require.Equal(t, 1, len(batch.Floats))

	nested, err := simplejsonext.UnmarshalString(batch.Jsons[0])
	require.True(t, err == nil, "could not decode typed JSON cell")
	wantRows := []map[string]any{
		{"_step": batch.Seqs[0], "metric": batch.Ints[0], "nested": nested},
		{},
		{"metric": int64(1)}, // JSONL decodes the integral float as an integer.
	}
	require.True(t, batch.Floats[0] == 1.0, "typed integral float changed")
	for i, want := range wantRows {
		require.True(
			t,
			maps.EqualFunc(want, jsonl[i], reflect.DeepEqual),
			"unexpected JSONL row at index %d",
			i,
		)
	}
}

func TestHistoryUpdatePreparesTypedRow(t *testing.T) {
	rh := runhistory.New()
	rh.SetString(pathtree.PathOf("valid"), "original")
	rh.SetString(pathtree.PathOf("invalid"), "\xff")
	rh.SetString(pathtree.PathOf("_step"), "not-an-int")
	update := &HistoryUpdate{Row: rh, Cells: 3}

	var requests []*FileStreamRequest
	require.NoError(t, update.Apply(UpdateContext{
		MakeRequest: func(req *FileStreamRequest) {
			requests = append(requests, req)
		},
		Settings:     settings.New(),
		Logger:       observability.NewNoOpLogger(),
		Printer:      observability.NewPrinter(0),
		typedHistory: true,
	}))
	require.Len(t, requests, 1)
	require.Empty(t, requests[0].HistoryLines)
	require.Len(t, requests[0].typedHistoryRows, 1)
	rh.SetString(pathtree.PathOf("valid"), "changed")
	b := metricsbatch.NewHistoryAccumulator(1024)
	b.Append(requests[0].typedHistoryRows[0])
	rows, _ := b.Pop()
	require.NotNil(t, rows)
	batch := metricsbatch.Build(rows)
	require.Equal(t, []string{"valid"}, batch.Keys)
	require.Equal(t, []string{"original"}, batch.Strings)
	require.Equal(t, []bool{false}, batch.HasSeq)
}

func TestHistoryUpdateTypedSizeLimit(t *testing.T) {
	rh := runhistory.New()
	rh.SetInt(pathtree.PathOf("_step"), 7)
	rh.SetString(pathtree.PathOf("msg"), "hello")

	row, err := metricsbatch.Prepare(rh)
	require.NoError(t, err)
	bound := row.ProtoSizeBound()

	run := func(limit int32) []*FileStreamRequest {
		t.Helper()
		var requests []*FileStreamRequest
		s := settings.From(&spb.Settings{
			XFileStreamMaxLineBytes: wrapperspb.Int32(limit),
		})
		require.NoError(t, (&HistoryUpdate{Row: rh, Cells: 2}).Apply(UpdateContext{
			MakeRequest: func(req *FileStreamRequest) {
				requests = append(requests, req)
			},
			Settings:     s,
			Logger:       observability.NewNoOpLogger(),
			Printer:      observability.NewPrinter(0),
			typedHistory: true,
		}))
		return requests
	}

	require.Len(t, run(int32(bound)), 1)
	require.Empty(t, run(int32(bound-1)))
}
