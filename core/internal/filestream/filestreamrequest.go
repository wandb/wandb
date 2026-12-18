package filestream

import (
	"maps"
	"time"

	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/sparselist"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// Event occupies one line in wandb-events.jsonl, either as JSON or as a
// sample for the server to render.
type Event struct {
	Line string

	sample      *spb.SystemMetricsSample
	sampleBytes int
	startTime   time.Time
}

func (e *Event) size() int {
	return len(e.Line) + e.sampleBytes
}

// FileStreamRequest is data that can be sent via filestream.
//
// A key property of requests is that a sequence of requests can be
// compressed into a single request. This is realized via [Merge].
type FileStreamRequest struct {
	// RunEvents contains serialized structured run events in recording order.
	RunEvents []string

	// HistoryLines is a list of lines to append to the run history.
	//
	// Each line is a JSON object mapping metric names to values.
	HistoryLines []string

	// TypedHistory holds prepared history rows to send as a protobuf MetricsBatch.
	TypedHistory *metricsbatch.Builder

	// Events share one offset. A synced log can switch formats between records.
	Events []Event

	// SummaryUpdates contains changes to the run's summary.
	SummaryUpdates *runsummary.Updates

	// ConsoleLines is updates to make to the run's output logs.
	//
	// Unlike history and system metrics, we often update past lines in
	// console logs due to terminal emulation. For example, this is how
	// tqdm-like progress bars work.
	ConsoleLines *sparselist.SparseList[string]

	// UploadedFiles is a set of files that have been uploaded.
	//
	// This is used in deployments where the backend cannot detect when
	// a file registered with the run has been fully uploaded to whatever
	// storage system.
	UploadedFiles map[string]struct{}

	// Preempting is whether the script is about to yield the processor.
	//
	// This happens on certain machines where a run can be suspended
	// indefinitely to free up resources, but resumed later. During
	// this time, the run can't send any heartbeats to the backend,
	// so we send a preempting signal to tell it that the run isn't
	// dead and send more updates later.
	Preempting bool

	// Complete is whether the run has been marked as finished.
	Complete bool

	// ExitCode is the run's source script's exit code, if the run is complete.
	ExitCode int32
}

// Merge updates this request with the next request.
//
// The resulting request has the same effect as if this request was
// sent first, and the next request was sent after.
func (r *FileStreamRequest) Merge(next *FileStreamRequest) {
	r.RunEvents = append(r.RunEvents, next.RunEvents...)
	r.HistoryLines = append(r.HistoryLines, next.HistoryLines...)
	r.Events = append(r.Events, next.Events...)

	if r.TypedHistory == nil {
		r.TypedHistory = next.TypedHistory
	} else {
		r.TypedHistory.Merge(next.TypedHistory)
	}

	if r.SummaryUpdates == nil {
		r.SummaryUpdates = next.SummaryUpdates
	} else {
		r.SummaryUpdates.Merge(next.SummaryUpdates)
	}

	if r.ConsoleLines == nil {
		r.ConsoleLines = next.ConsoleLines
	} else {
		r.ConsoleLines.Update(next.ConsoleLines)
	}

	if r.UploadedFiles == nil {
		r.UploadedFiles = next.UploadedFiles
	} else {
		maps.Copy(r.UploadedFiles, next.UploadedFiles)
	}

	r.Preempting = r.Preempting || next.Preempting

	if next.Complete {
		r.Complete = next.Complete
		r.ExitCode = next.ExitCode
	}
}

// FileStreamRequestJSON is an assembled request to the API.
//
// A [FileStreamRequest] sometimes requires multiple requests to
// represent it. This happens when non-consecutive runs of lines are
// updated in the console logs (only one run can be updated at a time
// due to the API's design), or to limit the request size.
//
// [FileStreamRequest] can be thought of as the "idealized" request;
// it is what we wish the API looked like.
type FileStreamRequestJSON struct {
	RunEvents    []string                    `json:"run_events,omitempty"`
	Files        map[string]OffsetAndContent `json:"files,omitempty"`
	Uploaded     []string                    `json:"uploaded,omitempty"`
	Preempting   *bool                       `json:"preempting,omitempty"`
	SummaryDelta bool                        `json:"summary_delta,omitempty"`

	Complete *bool  `json:"complete,omitempty"`
	ExitCode *int32 `json:"exitcode,omitempty"`

	// SystemMetrics is sent only in the protobuf body.
	SystemMetrics *filestreamv1.SystemMetricsChunk `json:"-"`

	TypedHistory *TypedHistoryChunk `json:"-"`
}

// TypedHistoryChunk is a contiguous run of prepared history rows ready to be
// packed into a protobuf MetricsBatch or rendered to JSONL on downgrade.
type TypedHistoryChunk struct {
	Offset int64
	Rows   []*metricsbatch.Row
}

// IsHeartbeat is true if this is a "heartbeat" request containing no data.
func (r *FileStreamRequestJSON) IsHeartbeat() bool {
	return r != nil &&
		r.TypedHistory == nil &&
		len(r.Files) == 0 &&
		len(r.RunEvents) == 0 &&
		len(r.Uploaded) == 0 &&
		r.SystemMetrics == nil &&
		r.Preempting == nil &&
		r.Complete == nil &&
		r.ExitCode == nil
}

// OffsetAndContent is a run of lines to update in a filestream file.
type OffsetAndContent struct {
	Offset  int      `json:"offset"`
	Content []string `json:"content"`
}
