package filestream

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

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
