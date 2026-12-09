package filestream

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
)

const protoContentType = "application/vnd.wandb.filestream.proto+v1"

func marshalRequest(data *FileStreamRequestJSON, preferProto bool) ([]byte, string, error) {
	if preferProto || data.TypedHistory != nil || data.SystemMetrics != nil {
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

func splitTypedHistoryToJSONL(
	data *FileStreamRequestJSON,
	maxBytes int,
) ([]*FileStreamRequestJSON, error) {
	if data.TypedHistory == nil {
		return []*FileStreamRequestJSON{data}, nil
	}
	if _, ok := data.Files[HistoryFileName]; ok {
		return nil, fmt.Errorf("filestream: request contains both typed and JSONL history")
	}

	lines, err := metricsbatch.RenderJSONL(data.TypedHistory.Batch)
	if err != nil {
		return nil, fmt.Errorf("filestream: render typed history as JSONL: %w", err)
	}
	if len(lines) == 0 {
		req := *data
		req.TypedHistory = nil
		return []*FileStreamRequestJSON{&req}, nil
	}

	otherBytes := 0
	for _, chunk := range data.Files {
		for _, line := range chunk.Content {
			otherBytes += len(line)
		}
	}

	baseOffset := int(data.TypedHistory.Offset)
	var reqs []*FileStreamRequestJSON
	chunkStart, chunkBytes := 0, 0
	for i, line := range lines {
		if i > chunkStart && chunkBytes+len(line) > maxBytes {
			reqs = append(reqs, &FileStreamRequestJSON{
				Files: map[string]OffsetAndContent{
					HistoryFileName: {
						Offset:  baseOffset + chunkStart,
						Content: lines[chunkStart:i],
					},
				},
			})
			chunkStart, chunkBytes = i, 0
		}
		chunkBytes += len(line)
	}

	lastHistory := OffsetAndContent{
		Offset:  baseOffset + chunkStart,
		Content: lines[chunkStart:],
	}
	if otherBytes > 0 && chunkBytes+otherBytes > maxBytes {
		reqs = append(reqs, &FileStreamRequestJSON{
			Files: map[string]OffsetAndContent{HistoryFileName: lastHistory},
		})
		tail := *data
		tail.TypedHistory = nil
		return append(reqs, &tail), nil
	}

	tail := *data
	tail.TypedHistory = nil
	tail.Files = maps.Clone(data.Files)
	if tail.Files == nil {
		tail.Files = make(map[string]OffsetAndContent, 1)
	}
	tail.Files[HistoryFileName] = lastHistory
	return append(reqs, &tail), nil
}

// toProto builds the wire body without modifying records from the transaction log.
func (r *FileStreamRequestJSON) toProto() *filestreamv1.FileStreamUpload {
	upload := &filestreamv1.FileStreamUpload{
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
