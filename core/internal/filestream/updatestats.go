package filestream

import (
	"fmt"
	"time"

	"github.com/wandb/simplejsonext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/observability"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// StatsUpdate contains system metrics collected at a point in time.
type StatsUpdate struct {
	StartTime time.Time
	Record    *spb.StatsRecord
}

func (u *StatsUpdate) Apply(ctx UpdateContext) error {
	maxLineBytes := maxFileLineBytes(ctx.Settings)

	if sample := u.Record.GetSample(); sample != nil && ctx.UseProto {
		size := proto.Size(sample)
		if size > maxLineBytes {
			ctx.Logger.CaptureWarn(
				"filestream: system metrics sample too large, skipping",
				"len", size,
				"max", maxLineBytes,
			)
			return nil
		}

		// Before assigning an offset, make sure even a JSON retry without
		// readings fits. The fixed keys and two float64s fit in 96 bytes.
		if maxLineBytes < 96 {
			metadata, err := statsLine(sample.GetTimestamp(), u.StartTime, nil, "", ctx.Logger)
			if err != nil || len(metadata) > maxLineBytes {
				ctx.Logger.CaptureWarn(
					"filestream: event metadata too large, skipping",
					"len", len(metadata),
					"max", maxLineBytes,
				)
				return nil
			}
		}
		ctx.MakeRequest(&FileStreamRequest{
			Events: []Event{{sample: sample, sampleBytes: size, startTime: u.StartTime}},
		})
		return nil
	}

	// A typed-only record has nothing to send to the legacy events file.
	if u.Record.GetSample() != nil && len(u.Record.GetItem()) == 0 {
		return nil
	}

	line, err := statsLine(u.Record.GetTimestamp(), u.StartTime, u.Record.Item, "", ctx.Logger)

	switch {
	case err != nil:
		// This is a non-blocking failure, so we don't return an error.
		ctx.Logger.CaptureError(
			"filestream",
			fmt.Errorf(
				"filestream: failed to marshal system metrics: %v",
				err,
			),
		)
	case len(line) > maxLineBytes:
		// This is a non-blocking failure as well.
		ctx.Logger.CaptureWarn(
			"filestream: system metrics line too long, skipping",
			"len", len(line),
			"max", maxLineBytes,
		)
	default:
		ctx.MakeRequest(&FileStreamRequest{
			Events: []Event{{Line: string(line)}},
		})
	}

	return nil
}

// statsLine renders the same events row for legacy logs and protobuf retries.
func statsLine(
	timestamp *timestamppb.Timestamp,
	startTime time.Time,
	items []*spb.StatsItem,
	suffix string,
	logger *observability.CoreLogger,
) ([]byte, error) {
	row := make(map[string]any, len(items)+3)
	row["_wandb"] = true
	row["_timestamp"] = float64(timestamp.GetSeconds()) + float64(timestamp.GetNanos())/1e9
	row["_runtime"] = timestamp.AsTime().Sub(startTime).Seconds()

	for _, item := range items {
		val, err := simplejsonext.UnmarshalString(item.ValueJson)
		if err != nil {
			logger.CaptureError(
				"filestream",
				fmt.Errorf("filestream: failed to marshal StatsItem: %v", err),
				"key", item.Key,
			)
			continue
		}

		row["system."+item.Key+suffix] = val
	}

	return simplejsonext.Marshal(row)
}
