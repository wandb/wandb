package filestream

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	"github.com/wandb/wandb/core/internal/filestream/metricsbatch/testfixtures"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestHistoryUpdateRowFormatParity(t *testing.T) {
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
			require.NoError(t, rh.SetFromRecord(item), row.name)
		}
		update := &HistoryUpdate{Row: rh, Cells: len(row.items)}
		for _, useTyped := range []bool{false, true} {
			var requests []*FileStreamRequest
			ctx.typedHistory = useTyped
			ctx.MakeRequest = func(req *FileStreamRequest) { requests = append(requests, req) }
			require.NoError(t, update.Apply(ctx), row.name)
			require.Len(t, requests, 1, row.name)
			req := requests[0]
			if useTyped {
				require.Empty(t, req.HistoryLines, row.name)
				require.NotNil(t, req.TypedHistory, row.name)
				require.True(t, req.TypedHistory.HasMore(), row.name)
				popped, _ := req.TypedHistory.Pop(1024)
				require.False(t, req.TypedHistory.HasMore(), row.name)
				require.Len(t, popped, 1, row.name)
				typed = append(typed, popped[0])
			} else {
				require.Nil(t, req.TypedHistory, row.name)
				require.Len(t, req.HistoryLines, 1, row.name)
				decoded, err := simplejsonext.UnmarshalObjectString(req.HistoryLines[0])
				require.NoError(t, err, row.name)
				jsonl = append(jsonl, decoded)
			}
		}
	}

	wire, err := proto.Marshal(metricsbatch.Build(typed))
	require.NoError(t, err)
	batch := &filestreamv1.MetricsBatch{}
	require.NoError(t, proto.Unmarshal(wire, batch))

	decoded := testfixtures.DecodeBatch(t, batch)
	require.Len(t, decoded, len(jsonl))
	require.Equal(t, int64(1<<53+1), jsonl[0]["_step"])
	for i, row := range rows {
		assert.True(t, maps.EqualFunc(jsonl[i], decoded[i], func(j any, c testfixtures.Cell) bool {
			return testfixtures.SameHistoryValue(j, c.Value)
		}), row.name)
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
	require.True(t, requests[0].TypedHistory.HasMore())
	rh.SetString(pathtree.PathOf("valid"), "changed")
	rows, _ := requests[0].TypedHistory.Pop(1024)
	require.Len(t, rows, 1)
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
