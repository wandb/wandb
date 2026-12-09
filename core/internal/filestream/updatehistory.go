package filestream

import (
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
	if ctx.typedHistory {
		return u.applyTyped(ctx)
	}

	applyTime := time.Now()

	line, err := u.Row.ToExtendedJSON()
	renderDuration := time.Since(applyTime)
	if err != nil {
		return fmt.Errorf(
			"filestream: failed to serialize history: %v", err)
	}

	ctx.Stats.RecordSegment(
		context.Background(),
		filestreamstats.SegmentUploadRender,
		filestreamstats.StreamHistory,
		renderDuration,
	)

	maxLineBytes := maxHistoryLineBytes(ctx)
	if len(line) > maxLineBytes {
		skipOversizedHistoryLine(ctx, len(line), maxLineBytes)
	} else {
		ctx.MakeRequest(&FileStreamRequest{
			HistoryLines: []string{string(line)},
		})
		ctx.Stats.AddRow(u.Cells)
	}

	return nil
}

func (u *HistoryUpdate) applyTyped(ctx UpdateContext) error {
	start := time.Now()
	row, err := metricsbatch.Prepare(u.Row)
	ctx.Stats.RecordSegment(
		context.Background(),
		filestreamstats.SegmentUploadRender,
		filestreamstats.StreamHistory,
		time.Since(start),
	)
	if err != nil {
		ctx.Logger.CaptureWarn("filestream: partially prepared typed history row", "error", err)
	}

	maxLineBytes := maxHistoryLineBytes(ctx)
	if row.JSONLineSizeBound() > maxLineBytes {
		line, err := u.Row.ToExtendedJSON()
		if err != nil {
			return fmt.Errorf("filestream: failed to serialize history: %v", err)
		}
		if len(line) > maxLineBytes {
			skipOversizedHistoryLine(ctx, len(line), maxLineBytes)
			return nil
		}
	}

	ctx.MakeRequest(&FileStreamRequest{
		typedHistoryRows: []*metricsbatch.Row{row},
	})
	ctx.Stats.AddRow(u.Cells)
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
