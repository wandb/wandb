package filestream

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/nullify"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runsummary"
)

// FileStreamState turns a [FileStreamRequest] into sequence
// of [FileStreamRequestJSON].
type FileStreamState struct {
	// MaxRequestSizeBytes is an approximate maximum FileStream request size
	// in bytes.
	MaxRequestSizeBytes int

	// MaxFileLineSize is an approximate maximum per-line size in bytes for
	// the "Files" uploaded in FileStream.
	MaxFileLineSize int

	// HistoryLineNum is the line number where to append history.
	HistoryLineNum int

	// EventsLineNum is the line number where to append system metrics.
	EventsLineNum int

	// SummaryLineNum is the line number where to write the summary.
	//
	// The same line is always overwritten. The reason we don't solely
	// update line 0 is for compatibility with previous versions which
	// appended summaries. The backend only looks at the last line, so
	// to properly resume such a run we must update the last line.
	SummaryLineNum int

	// RunSummary is the run summary for the next request.
	//
	// With IncrementalSummaries, this is the changes to the run's summary
	// that have not been sent. Otherwise, it is the run's full summary.
	//
	// It may be nil.
	RunSummary *runsummary.RunSummary

	// IncrementalSummaries is whether summaries in requests contain only
	// the values that changed, leaving out latest history values.
	IncrementalSummaries bool

	// UnsentSummary is the serialized RunSummary if it did not fit in
	// a previous request.
	UnsentSummary string

	// LastRunSummarySize is the size in bytes of the RunSummary's
	// last successfully serialized JSON value.
	//
	// If there is a non-empty UnsentSummary, this is its length.
	LastRunSummarySize int

	// ConsoleLineOffset is an offset to add to all console updates.
	//
	// This is used when resuming a run, in which case we want the new
	// console logs to be appended to the old ones.
	ConsoleLineOffset int
}

func (s *FileStreamState) merge(request, next *FileStreamRequest) {
	request.Merge(next)
	if len(next.typedHistoryRows) == 0 {
		return
	}
	if request.typedHistory == nil {
		request.typedHistory = metricsbatch.NewHistoryAccumulator(s.MaxRequestSizeBytes)
	}
	for _, row := range next.typedHistoryRows {
		request.typedHistory.Append(row)
	}
}

// IsAtSizeLimit returns true if the next chunk of the request could
// contain more than around maxBytes of data.
func (s *FileStreamState) IsAtSizeLimit(request *FileStreamRequest) bool {
	approxSize, historyReady := request.typedHistory.SizeHint()
	if historyReady {
		return true
	}

	for _, line := range request.HistoryLines {
		approxSize += len(line)
		if approxSize >= s.MaxRequestSizeBytes {
			return true
		}
	}

	for _, line := range request.EventsLines {
		approxSize += len(line)
		if approxSize >= s.MaxRequestSizeBytes {
			return true
		}
	}

	approxSize += request.SystemMetricsSizeBytes
	if approxSize >= s.MaxRequestSizeBytes && len(request.SystemMetrics) > 0 {
		return true
	}

	// Use the last summary size to approximate the next.
	// It is too expensive to serialize the summary every time and too complex
	// to track its size incrementally.
	if !request.SummaryUpdates.IsEmpty() || s.UnsentSummary != "" {
		approxSize += s.LastRunSummarySize
		if approxSize >= s.MaxRequestSizeBytes {
			return true
		}
	}

	for line := range request.ConsoleLines.FirstRunValues() {
		approxSize += len(line)
		if approxSize >= s.MaxRequestSizeBytes {
			return true
		}
	}

	return false
}

// Pop extracts a chunk of data from the request, limiting its wire
// representation to approximately the maximum size.
//
// The second return value is true if there remains unsent data in the request.
func (s *FileStreamState) Pop(
	request *FileStreamRequest,
	logger *observability.CoreLogger,
	printer *observability.Printer,
) (*FileStreamRequestJSON, bool) {
	builder := &requestJSONBuilder{}
	builder.MaxSizeBytes = s.MaxRequestSizeBytes

	if request.typedHistory.HasMore() {
		s.popTypedHistory(builder, request)
	} else {
		s.popHistory(builder, request)
	}
	s.popEvents(builder, request)
	s.popSummary(builder, request, logger, printer)
	s.popConsoleLines(builder, request)

	s.popUploadedFiles(builder, request)
	s.popPreempting(builder, request)

	if !builder.HasMore && request.Complete {
		builder.Complete = true
		builder.ExitCode = request.ExitCode
	}

	return builder.Build(), builder.HasMore
}

func (s *FileStreamState) popTypedHistory(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	history := request.typedHistory
	rows, sizeBytes := history.Pop()
	builder.TypedHistory = &TypedHistoryChunk{
		Offset: int64(s.HistoryLineNum),
		Rows:   rows,
	}
	// History goes first, so an oversized singleton still makes progress.
	builder.ApproxSizeBytes = sizeBytes
	builder.HasMore = history.HasMore() || len(request.HistoryLines) > 0
	s.HistoryLineNum += len(rows)
}

func (s *FileStreamState) popHistory(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	poppedLines := false
	defer func() {
		if poppedLines {
			// Free unused memory.
			request.HistoryLines = slices.Clone(request.HistoryLines)
		}
	}()

	builder.HistoryChunk.Offset = s.HistoryLineNum

	for len(request.HistoryLines) > 0 {
		line := request.HistoryLines[0]

		if !builder.TryAddSize(len(line)) {
			builder.HasMore = true
			return
		}

		poppedLines = true
		builder.HistoryChunk.Content = append(builder.HistoryChunk.Content, line)
		request.HistoryLines = request.HistoryLines[1:]
		s.HistoryLineNum++
	}
}

func (s *FileStreamState) popEvents(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	// A stream sends its system metrics in one form, so a request holds
	// typed samples or events lines, never both.
	if len(request.SystemMetrics) > 0 {
		s.popSystemMetrics(builder, request)
		return
	}
	s.popEventsLines(builder, request)
}

func (s *FileStreamState) popEventsLines(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	poppedLines := false
	defer func() {
		if poppedLines {
			// Free unused memory.
			request.EventsLines = slices.Clone(request.EventsLines)
		}
	}()

	builder.EventsChunk.Offset = s.EventsLineNum

	for len(request.EventsLines) > 0 {
		line := request.EventsLines[0]

		if !builder.TryAddSize(len(line)) {
			builder.HasMore = true
			return
		}

		poppedLines = true
		builder.EventsChunk.Content = append(builder.EventsChunk.Content, line)
		request.EventsLines = request.EventsLines[1:]
		s.EventsLineNum++
	}
}

func (s *FileStreamState) popSystemMetrics(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	chunk := &filestreamv1.SystemMetricsChunk{
		Offset: int64(
			s.EventsLineNum,
		),
		RunStartedAt: timestamppb.New(request.SystemMetricsStartTime),
	}
	for len(request.SystemMetrics) > 0 {
		record := request.SystemMetrics[0]
		size := proto.Size(record)
		if !builder.TryAddSize(size) {
			builder.HasMore = true
			break
		}
		chunk.Records = append(chunk.Records, record)
		request.SystemMetrics = request.SystemMetrics[1:]
		request.SystemMetricsSizeBytes -= size
		s.EventsLineNum++
	}
	if len(chunk.Records) > 0 {
		builder.SystemMetrics = chunk
		request.SystemMetrics = slices.Clone(request.SystemMetrics)
	}
}

func (s *FileStreamState) popSummary(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
	logger *observability.CoreLogger,
	printer *observability.Printer,
) {
	if !request.SummaryUpdates.IsEmpty() {
		s.applySummaryUpdates(request.SummaryUpdates, logger)
		request.SummaryUpdates = nil
	}

	if s.UnsentSummary == "" {
		return
	}

	if len(s.UnsentSummary) > s.MaxFileLineSize {
		logger.Warn(
			"filestream: run summary line too long, skipping",
			"len", len(s.UnsentSummary),
			"max", s.MaxFileLineSize,
		)
		printer.
			AtMostEvery(time.Minute).
			Warnf(
				"Skipped uploading summary data that exceeded"+
					" size limit (%d > %d bytes).",
				len(s.UnsentSummary),
				s.MaxFileLineSize,
			)

		// Clear the unsent value; we will not attempt to send it unless
		// it is modified, in which case it'll be serialized again.
		s.UnsentSummary = ""
		if s.IncrementalSummaries {
			// Drop these changes so that they don't hold back later ones.
			s.RunSummary = nil
		}
		return
	}

	if !builder.TryAddSize(len(s.UnsentSummary)) {
		builder.HasMore = true
		return
	}

	builder.SummaryChunk.Offset = s.SummaryLineNum
	builder.SummaryChunk.Content = []string{s.UnsentSummary}
	builder.SummaryDelta = s.IncrementalSummaries
	s.UnsentSummary = ""
	if s.IncrementalSummaries {
		s.RunSummary = nil
	}
}

// applySummaryUpdates updates RunSummary and serializes it into UnsentSummary.
func (s *FileStreamState) applySummaryUpdates(
	updates *runsummary.Updates,
	logger *observability.CoreLogger,
) {
	if s.RunSummary == nil {
		s.RunSummary = runsummary.New()
	}

	if s.IncrementalSummaries {
		updates.ApplyWithoutHistory(s.RunSummary)
	} else {
		updates.Apply(s.RunSummary)
	}

	if s.IncrementalSummaries && s.RunSummary.IsEmpty() {
		// Nothing is left to send.
		s.RunSummary = nil
		s.UnsentSummary = ""
		return
	}

	summaryJSON, err := s.RunSummary.Serialize()
	if err != nil {
		// On error, we don't modify UnsentSummary so that we still upload
		// a previous successfully-serialized value.
		logger.CaptureError(
			"filestream",
			fmt.Errorf("filestream: failed to serialize summary: %v", err),
		)
	} else {
		s.UnsentSummary = string(summaryJSON)
		s.LastRunSummarySize = len(summaryJSON)
	}
}

func (s *FileStreamState) popConsoleLines(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	builder.ConsoleLinesChunk.Offset =
		s.ConsoleLineOffset + request.ConsoleLines.FirstIndex()

	for idx, line := range request.ConsoleLines.FirstRun() {
		if !builder.TryAddSize(len(line)) {
			builder.HasMore = true
			return
		}

		builder.ConsoleLinesChunk.Content = append(
			builder.ConsoleLinesChunk.Content,
			line,
		)
		request.ConsoleLines.Delete(idx)
	}

	// We can only upload one consecutive run of console lines at a time.
	if request.ConsoleLines.Len() > 0 {
		builder.HasMore = true
	}
}

func (s *FileStreamState) popUploadedFiles(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	builder.Uploaded = slices.Collect(maps.Keys(request.UploadedFiles))
	request.UploadedFiles = nil
}

func (s *FileStreamState) popPreempting(
	builder *requestJSONBuilder,
	request *FileStreamRequest,
) {
	builder.Preempting = request.Preempting
	request.Preempting = false
}

// requestJSONBuilder builds a [FileStreamRequestJSON].
type requestJSONBuilder struct {
	ApproxSizeBytes, MaxSizeBytes int
	HasMore                       bool

	HistoryChunk      OffsetAndContent
	TypedHistory      *TypedHistoryChunk
	EventsChunk       OffsetAndContent
	SummaryChunk      OffsetAndContent
	ConsoleLinesChunk OffsetAndContent
	SystemMetrics     *filestreamv1.SystemMetricsChunk

	Uploaded     []string
	Preempting   bool
	SummaryDelta bool

	Complete bool
	ExitCode int32 // only sent if Complete
}

// TryAddSize returns whether n more bytes can be added to the request
// and updates the request size if so.
func (b *requestJSONBuilder) TryAddSize(n int) bool {
	newSize := b.ApproxSizeBytes + n

	if b.ApproxSizeBytes == 0 || newSize <= b.MaxSizeBytes {
		b.ApproxSizeBytes = newSize
		return true
	} else {
		return false
	}
}

// Build returns the JSON value to upload.
func (x *requestJSONBuilder) Build() *FileStreamRequestJSON {
	json := &FileStreamRequestJSON{}
	json.TypedHistory = x.TypedHistory
	json.Files = make(map[string]OffsetAndContent)

	if len(x.HistoryChunk.Content) > 0 {
		json.Files[HistoryFileName] = x.HistoryChunk
	}
	if len(x.EventsChunk.Content) > 0 {
		json.Files[EventsFileName] = x.EventsChunk
	}
	if len(x.SummaryChunk.Content) > 0 {
		json.Files[SummaryFileName] = x.SummaryChunk
	}
	if len(x.ConsoleLinesChunk.Content) > 0 {
		json.Files[OutputFileName] = x.ConsoleLinesChunk
	}

	json.Uploaded = x.Uploaded
	json.SystemMetrics = x.SystemMetrics
	json.Preempting = nullify.NilIfZero(x.Preempting)
	json.SummaryDelta = x.SummaryDelta

	if x.Complete {
		complete := x.Complete
		json.Complete = &complete

		exitCode := x.ExitCode
		json.ExitCode = &exitCode
	}

	return json
}
