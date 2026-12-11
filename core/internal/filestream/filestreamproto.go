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

func forEachDowngradedJSONL(
	data *FileStreamRequestJSON,
	maxBytes int,
	emit func(*FileStreamRequestJSON) error,
) error {
	if data.TypedHistory == nil {
		return emit(data)
	}
	if _, ok := data.Files[HistoryFileName]; ok {
		return fmt.Errorf("filestream: request contains both typed and JSONL history")
	}

	otherBytes := totalFileBytes(data.Files)

	chunkOffset := int(data.TypedHistory.Offset)
	var chunk []string
	chunkBytes := 0
	var buf bytes.Buffer

	for _, row := range data.TypedHistory.Rows {
		buf.Reset()
		if err := row.AppendJSON(&buf); err != nil {
			return err
		}
		line := buf.String()
		if len(chunk) > 0 && chunkBytes+len(line) > maxBytes {
			err := emit(&FileStreamRequestJSON{
				Files: map[string]OffsetAndContent{
					HistoryFileName: {Offset: chunkOffset, Content: chunk},
				},
			})
			if err != nil {
				return err
			}
			chunkOffset += len(chunk)
			chunk = nil
			chunkBytes = 0
		}
		chunk = append(chunk, line)
		chunkBytes += len(line)
	}

	return emitDowngradedTail(data, chunkOffset, chunk, chunkBytes, otherBytes, maxBytes, emit)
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

func emitDowngradedTail(
	data *FileStreamRequestJSON,
	chunkOffset int,
	chunk []string,
	chunkBytes, otherBytes, maxBytes int,
	emit func(*FileStreamRequestJSON) error,
) error {
	if len(chunk) == 0 {
		req := *data
		req.TypedHistory = nil
		return emit(&req)
	}

	lastHistory := OffsetAndContent{Offset: chunkOffset, Content: chunk}
	if otherBytes > 0 && chunkBytes+otherBytes > maxBytes {
		err := emit(&FileStreamRequestJSON{
			Files: map[string]OffsetAndContent{HistoryFileName: lastHistory},
		})
		if err != nil {
			return err
		}
		tail := *data
		tail.TypedHistory = nil
		return emit(&tail)
	}

	tail := *data
	tail.TypedHistory = nil
	tail.Files = maps.Clone(data.Files)
	if tail.Files == nil {
		tail.Files = make(map[string]OffsetAndContent, 1)
	}
	tail.Files[HistoryFileName] = lastHistory
	return emit(&tail)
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
