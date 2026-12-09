package filestream

import (
	"strings"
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
	batch := b.Pop()
	require.NotNil(t, batch)
	require.Equal(t, []string{"valid"}, batch.Keys)
	require.Equal(t, []string{"original"}, batch.Strings)
	require.Equal(t, []bool{false}, batch.HasSeq)
}

func TestHistoryUpdateTypedLineLimit(t *testing.T) {
	// Escaped characters expand in JSON so the rendered JSON line exceeds the
	// raw protobuf payload size.
	rh := runhistory.New()
	rh.SetString(pathtree.PathOf("k"), strings.Repeat("\x00", 20))
	line, err := rh.ToExtendedJSON()
	require.NoError(t, err)

	run := func(limit int32) []*FileStreamRequest {
		var requests []*FileStreamRequest
		require.NoError(t, (&HistoryUpdate{Row: rh, Cells: 1}).Apply(UpdateContext{
			MakeRequest: func(req *FileStreamRequest) {
				requests = append(requests, req)
			},
			Settings: settings.From(&spb.Settings{
				XFileStreamMaxLineBytes: wrapperspb.Int32(limit),
			}),
			Logger:       observability.NewNoOpLogger(),
			Printer:      observability.NewPrinter(0),
			typedHistory: true,
		}))
		return requests
	}

	require.Len(t, run(int32(len(line))), 1)
	require.Empty(t, run(int32(len(line)-1)))

	// A row whose upper bound exceeds the limit still passes when its exact
	// JSON line size fits.
	plain := runhistory.New()
	plain.SetString(pathtree.PathOf("k"), strings.Repeat("a", 20))
	plainLine, err := plain.ToExtendedJSON()
	require.NoError(t, err)
	plainRow, err := metricsbatch.Prepare(plain)
	require.NoError(t, err)
	require.Greater(t, plainRow.JSONLineSizeBound(), len(plainLine))
	rh = plain
	require.Len(t, run(int32(len(plainLine))), 1)
	require.Empty(t, run(int32(len(plainLine)-1)))
}
