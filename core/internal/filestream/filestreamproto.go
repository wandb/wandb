package filestream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/systemmetrics"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const protoContentType = "application/vnd.wandb.filestream.proto+v1"

func (r *FileStreamRequestJSON) hasTypedData() bool {
	return r.TypedHistory != nil || r.SystemMetrics != nil
}

func marshalRequest(data *FileStreamRequestJSON, preferProto bool) ([]byte, string, error) {
	if preferProto || data.hasTypedData() {
		body, err := proto.Marshal(data.toProto())
		if err != nil {
			return nil, "", fmt.Errorf("filestream: protobuf marshal error in send(): %v", err)
		}
		return body, protoContentType, nil
	}

	body, err := json.Marshal(data)
	if err != nil {
		return nil, "", fmt.Errorf("filestream: json marshal error in send(): %v", err)
	}
	return body, "application/json", nil
}

// JSON lines can be larger than their protobuf representation. Split them
// as we render, retaining the other files and completion flags for the tail.
func (fs *fileStream) forEachDowngradedJSONL(
	data *FileStreamRequestJSON,
	emit func(*FileStreamRequestJSON) error,
) error {
	if !data.hasTypedData() {
		return emit(data)
	}
	if _, ok := data.Files[HistoryFileName]; ok && data.TypedHistory != nil {
		return fmt.Errorf("filestream: request contains both typed and JSONL history")
	}
	if _, ok := data.Files[EventsFileName]; ok && data.SystemMetrics != nil {
		return fmt.Errorf("filestream: request contains both typed and JSONL events")
	}

	maxBytes := fs.requestSizeLimit()
	pending := make(map[string]OffsetAndContent)
	size := 0
	flushBefore := func(n int) error {
		if n == 0 || len(pending) == 0 || size+n <= maxBytes {
			return nil
		}
		err := emit(&FileStreamRequestJSON{Files: pending})
		pending = make(map[string]OffsetAndContent)
		size = 0
		return err
	}
	add := func(name string, offset int, line string) error {
		if err := flushBefore(len(line)); err != nil {
			return err
		}
		chunk := pending[name]
		if len(chunk.Content) == 0 {
			chunk.Offset = offset
		}
		chunk.Content = append(chunk.Content, line)
		pending[name] = chunk
		size += len(line)
		return nil
	}

	if err := fs.renderTypedLines(data, add); err != nil {
		return err
	}
	tailBytes := totalFileBytes(data.Files)
	for _, event := range data.RunEvents {
		tailBytes += len(event)
	}
	if err := flushBefore(tailBytes); err != nil {
		return err
	}
	tail := *data
	tail.TypedHistory = nil
	tail.SystemMetrics = nil
	maps.Copy(pending, data.Files)
	tail.Files = pending
	return emit(&tail)
}

func (fs *fileStream) renderTypedLines(
	data *FileStreamRequestJSON,
	add func(name string, offset int, line string) error,
) error {
	if history := data.TypedHistory; history != nil {
		var buf bytes.Buffer
		for i, row := range history.Rows {
			buf.Reset()
			if err := row.AppendJSON(&buf); err != nil {
				return err
			}
			if err := add(HistoryFileName, int(history.Offset)+i, buf.String()); err != nil {
				return err
			}
		}
	}

	metrics := data.SystemMetrics
	for i, sample := range metrics.GetRecords() {
		line, err := fs.renderEvent(metrics, sample)
		if err != nil {
			return err
		}
		if err := add(EventsFileName, int(metrics.Offset)+i, string(line)); err != nil {
			return err
		}
	}
	return nil
}

func (fs *fileStream) renderEvent(
	metrics *filestreamv1.SystemMetricsChunk,
	sample *spb.SystemMetricsSample,
) ([]byte, error) {
	items := systemmetrics.Items(sample)
	suffix := ""
	if label := sample.GetWriter().GetLabel(); label != "" {
		suffix = "/l:" + label
	}

	ts, start := sample.GetTimestamp(), metrics.RunStartedAt.AsTime()
	limit := maxFileLineBytes(fs.settings)
	// Bound the repeated label before building the JSON keys.
	if suffix == "" || len(items) <= limit/len(suffix) {
		line, err := statsLine(ts, start, items, suffix, fs.logger)
		if err != nil || len(line) <= limit {
			return line, err
		}
	}

	// Pop already assigned offsets. Keep the timestamp so later events stay in place.
	fs.logger.CaptureWarn(
		"filestream: system metrics line too long, omitting readings",
		"max",
		limit,
	)
	return statsLine(ts, start, nil, "", fs.logger)
}

func totalFileBytes(files map[string]OffsetAndContent) int {
	total := 0
	for _, chunk := range files {
		for _, line := range chunk.Content {
			total += len(line)
		}
	}
	return total
}

// toProto builds the wire body without modifying records from the transaction log.
func (r *FileStreamRequestJSON) toProto() *filestreamv1.FileStreamUpload {
	upload := &filestreamv1.FileStreamUpload{
		RunEvents:  r.RunEvents,
		Uploaded:   r.Uploaded,
		Preempting: r.Preempting,
		Complete:   r.Complete,
		ExitCode:   r.ExitCode,
	}
	if r.SummaryDelta {
		upload.SummaryDelta = proto.Bool(true)
	}
	if r.TypedHistory != nil {
		upload.History = &filestreamv1.MetricsBatchChunk{
			Offset:   r.TypedHistory.Offset,
			RowCount: int64(len(r.TypedHistory.Rows)),
			Batch:    metricsbatch.Build(r.TypedHistory.Rows),
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Files)) {
		chunk := r.Files[name]
		upload.Files = append(upload.Files, &filestreamv1.FileStreamChunk{
			Name: name, Offset: int64(chunk.Offset), Content: chunk.Content,
		})
	}
	if r.SystemMetrics != nil {
		chunk := proto.CloneOf(r.SystemMetrics)
		chunk.SentAt = timestamppb.Now()
		if len(chunk.Records) > 0 {
			chunk.Writer = chunk.Records[0].GetWriter()
		}
		for _, record := range chunk.Records {
			if proto.Equal(record.Writer, chunk.Writer) {
				record.Writer = nil
			}
		}
		upload.SystemMetrics = chunk
	}
	return upload
}
