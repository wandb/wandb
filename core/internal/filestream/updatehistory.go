package filestream

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/runhistory"
)

// HistoryUpdate contains run metrics from `run.log()`.
type HistoryUpdate struct {
	Row   *runhistory.RunHistory
	Cells int
}

func (u *HistoryUpdate) Apply(ctx UpdateContext) error {
	start := time.Now()
	row, err := metricsbatch.Prepare(u.Row)
	if err != nil {
		ctx.Logger.CaptureWarn("filestream: partially prepared history row", "error", err)
	}

	if ctx.typedHistory {
		ctx.Stats.RecordSegment(
			context.Background(),
			filestreamstats.SegmentUploadRender,
			filestreamstats.StreamHistory,
			time.Since(start),
		)

		maxLineBytes := maxHistoryLineBytes(ctx)
		if size := row.ProtoSizeBound(); size > maxLineBytes {
			skipOversizedHistoryLine(ctx, size, maxLineBytes)
			return nil
		}

		history := &metricsbatch.Builder{}
		history.Append(row)
		ctx.MakeRequest(&FileStreamRequest{
			TypedHistory: history,
		})
		ctx.Stats.AddRow(u.Cells)
		return nil
	}

	var buf bytes.Buffer
	if err := row.AppendJSON(&buf); err != nil {
		return fmt.Errorf("filestream: failed to serialize history: %v", err)
	}
	ctx.Stats.RecordSegment(
		context.Background(),
		filestreamstats.SegmentUploadRender,
		filestreamstats.StreamHistory,
		time.Since(start),
	)

	maxLineBytes := maxHistoryLineBytes(ctx)
	if buf.Len() > maxLineBytes {
		skipOversizedHistoryLine(ctx, buf.Len(), maxLineBytes)
	} else {
		ctx.MakeRequest(&FileStreamRequest{
			HistoryLines: []string{buf.String()},
		})
		ctx.Stats.AddRow(u.Cells)
	}

	return nil
}

func maxHistoryLineBytes(ctx UpdateContext) int {
	// Override the default max line length if the user has set a custom value.
	maxLineBytes := ctx.Settings.GetFileStreamMaxLineBytes()
	if maxLineBytes == 0 {
		return defaultMaxFileLineBytes
	}
	return int(maxLineBytes)
}

func skipOversizedHistoryLine(ctx UpdateContext, lineBytes, maxLineBytes int) {
	// We consider this non-blocking. We'll upload a run with some missing
	// data, but it's better than not uploading anything at all, as long
	// as we inform the user.
	ctx.Logger.CaptureWarn(
		"filestream: run history line too long, skipping",
		"len", lineBytes,
		"max", maxLineBytes,
	)
	ctx.Printer.
		AtMostEvery(time.Minute).
		Warnf(
			"Skipped uploading run.log() data that exceeded"+
				" size limit (%d > %d).",
			lineBytes,
			maxLineBytes,
		)
}
