package filestream_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	. "github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/sparselist"
)

// pop invokes [FileStreamState.Pop] with a test logger and printer.
func pop(
	t *testing.T,
	state *FileStreamState,
	request *FileStreamRequest,
) (*FileStreamRequestJSON, bool) {
	return state.Pop(
		request,
		observabilitytest.NewTestLogger(t),
		observability.NewPrinter(0),
	)
}

func TestState_IsAtSizeLimit_NotAtLimit(t *testing.T) {
	state := &FileStreamState{MaxRequestSizeBytes: 1}
	request := &FileStreamRequest{}

	assert.False(t, state.IsAtSizeLimit(request))
}

func TestState_IsAtSizeLimit_History(t *testing.T) {
	state := &FileStreamState{MaxRequestSizeBytes: 10}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"one", "two", "this line is too long"}

	assert.True(t, state.IsAtSizeLimit(request))
}

func TestState_IsAtSizeLimit_Events(t *testing.T) {
	state := &FileStreamState{MaxRequestSizeBytes: 10}
	request := &FileStreamRequest{}
	request.EventsLines = []string{"one", "two", "this line is too long"}

	assert.True(t, state.IsAtSizeLimit(request))
}

func TestState_IsAtSizeLimit_SummaryUpdates(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 10,
		LastRunSummarySize:  11,
	}
	request := &FileStreamRequest{}
	request.SummaryUpdates = runsummary.NoUpdates().
		Set(pathtree.PathOf("xyz"), 1)

	assert.True(t, state.IsAtSizeLimit(request))
}

func TestState_IsAtSizeLimit_UnsentSummary(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 10,
		LastRunSummarySize:  26,
		UnsentSummary:       "this is 26 characters long",
	}
	request := &FileStreamRequest{}

	assert.True(t, state.IsAtSizeLimit(request))
}

func TestState_IsAtSizeLimit_Console(t *testing.T) {
	state := &FileStreamState{MaxRequestSizeBytes: 10}
	request := &FileStreamRequest{}
	request.ConsoleLines = &sparselist.SparseList[string]{}
	request.ConsoleLines.Put(0, "one")
	request.ConsoleLines.Put(1, "two")
	request.ConsoleLines.Put(2, "this line is too long")

	assert.True(t, state.IsAtSizeLimit(request))
}

func TestState_IsAtSizeLimit_ConsoleSmallRun(t *testing.T) {
	state := &FileStreamState{MaxRequestSizeBytes: 10}
	request := &FileStreamRequest{}
	request.ConsoleLines = &sparselist.SparseList[string]{}
	request.ConsoleLines.Put(0, "one")
	request.ConsoleLines.Put(1, "two")
	request.ConsoleLines.Put(10, "too long but in a different run")

	assert.False(t, state.IsAtSizeLimit(request))
}

func TestState_Pop_HasSomethingEvenIfOverSizeLimit(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"this line is too long"}

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	assert.Equal(t,
		[]string{"this line is too long"},
		json.Files[HistoryFileName].Content)
}

func TestState_Pop_OmitsFilesIfNotUpdated(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}

	json, _ := pop(t, state, request)

	assert.Empty(t, json.Files)
}

func TestState_Pop_FullHistory(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 99,
		HistoryLineNum:      7,
	}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"one", "two", "three"}

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	chunk := json.Files[HistoryFileName]
	assert.Equal(t, []string{"one", "two", "three"}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.Empty(t, request.HistoryLines)
	assert.Equal(t, 10, state.HistoryLineNum)
}

func TestState_Pop_PartialHistory(t *testing.T) {
	state := &FileStreamState{HistoryLineNum: 7}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"one", "two", "three"}

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	chunk := json.Files[HistoryFileName]
	assert.Equal(t, []string{"one"}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.Equal(t, []string{"two", "three"}, request.HistoryLines)
	assert.Equal(t, 8, state.HistoryLineNum)
}

func TestState_Pop_FullEvents(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 99,
		EventsLineNum:       7,
	}
	request := &FileStreamRequest{}
	request.EventsLines = []string{"one", "two", "three"}

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	chunk := json.Files[EventsFileName]
	assert.Equal(t, []string{"one", "two", "three"}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.Empty(t, request.EventsLines)
	assert.Equal(t, 10, state.EventsLineNum)
}

func TestState_Pop_PartialEvents(t *testing.T) {
	state := &FileStreamState{EventsLineNum: 7}
	request := &FileStreamRequest{}
	request.EventsLines = []string{"one", "two", "three"}

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	chunk := json.Files[EventsFileName]
	assert.Equal(t, []string{"one"}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.Equal(t, []string{"two", "three"}, request.EventsLines)
	assert.Equal(t, 8, state.EventsLineNum)
}

func TestState_Pop_AllSummaryUpdates(t *testing.T) {
	state := &FileStreamState{MaxFileLineSize: 99, SummaryLineNum: 7}
	request := &FileStreamRequest{}
	request.SummaryUpdates = runsummary.NoUpdates().
		Set(pathtree.PathOf("xyz"), 9)

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	chunk := json.Files[SummaryFileName]
	assert.Equal(t, []string{`{"xyz":9}`}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.Nil(t, request.SummaryUpdates)
	assert.False(t, json.SummaryDelta)
	assert.Zero(t, state.UnsentSummary)
	assert.Equal(t, 9, state.LastRunSummarySize)
	assert.Equal(t, 7, state.SummaryLineNum) // never updated; see docs
}

func TestState_Pop_SummaryWithBufferedHistory(t *testing.T) {
	const firstRow = `{"acc":0.4}`
	const lastRow = `{"step":1,"acc":0.5}`
	const summary = `{"acc":9}`

	for _, tc := range []struct {
		name          string
		incremental   bool
		firstSummary  []string
		secondSummary []string
	}{
		{"full summary fits beside first row", false, []string{summary}, nil},
		{"incremental summary waits for last row", true, nil, []string{summary}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &FileStreamState{
				IncrementalSummaries: tc.incremental,
				MaxRequestSizeBytes:  len(lastRow) + len(summary),
				MaxFileLineSize:      len(summary),
			}
			request := &FileStreamRequest{
				HistoryLines: []string{firstRow, lastRow},
				SummaryUpdates: runsummary.NoUpdates().
					Set(pathtree.PathOf("acc"), 9),
			}

			chunk, more := pop(t, state, request)
			require.True(t, more)
			assert.Equal(t, []string{firstRow}, chunk.Files[HistoryFileName].Content)
			assert.Equal(t, tc.firstSummary, chunk.Files[SummaryFileName].Content)
			assert.False(t, chunk.SummaryDelta)

			chunk, more = pop(t, state, request)
			require.False(t, more)
			assert.Equal(t, []string{lastRow}, chunk.Files[HistoryFileName].Content)
			assert.Equal(t, tc.secondSummary, chunk.Files[SummaryFileName].Content)
			assert.Equal(t, tc.incremental, chunk.SummaryDelta)
		})
	}
}

func TestState_Pop_AllUnsentSummary(t *testing.T) {
	state := &FileStreamState{
		MaxFileLineSize:    99,
		SummaryLineNum:     7,
		UnsentSummary:      "test summary",
		LastRunSummarySize: 12,
	}
	request := &FileStreamRequest{}

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	chunk := json.Files[SummaryFileName]
	assert.Equal(t, []string{`test summary`}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.Nil(t, request.SummaryUpdates)
	assert.Zero(t, state.UnsentSummary)
	assert.Equal(t, 12, state.LastRunSummarySize)
	assert.Equal(t, 7, state.SummaryLineNum) // never updated; see docs
}

func TestState_Pop_SummaryUpdatesTooLarge(t *testing.T) {
	state := &FileStreamState{MaxFileLineSize: 99, SummaryLineNum: 7}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"the history"}
	request.SummaryUpdates = runsummary.NoUpdates().
		Set(pathtree.PathOf("key"), "value")

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	assert.NotContains(t, json.Files, SummaryFileName)
	assert.Nil(t, request.SummaryUpdates)
	assert.Equal(t, `{"key":"value"}`, state.UnsentSummary)
	assert.Equal(t, 15, state.LastRunSummarySize)
	assert.Equal(t, 7, state.SummaryLineNum)
}

func TestState_Pop_UnsentSummaryTooLarge(t *testing.T) {
	state := &FileStreamState{
		MaxFileLineSize:    99,
		SummaryLineNum:     7,
		UnsentSummary:      "unsent summary",
		LastRunSummarySize: 14,
	}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"the history"}

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	assert.NotContains(t, json.Files, SummaryFileName)
	assert.Equal(t, "unsent summary", state.UnsentSummary)
	assert.Equal(t, 14, state.LastRunSummarySize)
	assert.Equal(t, 7, state.SummaryLineNum)
}

func TestState_Pop_IncrementalSummary(t *testing.T) {
	state := &FileStreamState{
		MaxFileLineSize:      99,
		SummaryLineNum:       7,
		IncrementalSummaries: true,
	}

	// Only the values that are not in the run's history are sent.
	json, hasMore := pop(t, state, &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("set"), 1).
			SetFromHistory(pathtree.PathOf("logged"), 2),
	})
	assert.False(t, hasMore)
	chunk := json.Files[SummaryFileName]
	assert.Equal(t, []string{`{"set":1}`}, chunk.Content)
	assert.Equal(t, 7, chunk.Offset)
	assert.True(t, json.SummaryDelta)

	// Values that were sent are not sent again.
	json, _ = pop(t, state, &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("other"), 3),
	})
	assert.Equal(t, []string{`{"other":3}`}, json.Files[SummaryFileName].Content)

	// Without changes to send, there is no summary.
	json, _ = pop(t, state, &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			SetFromHistory(pathtree.PathOf("logged"), 4).
			Remove(pathtree.PathOf("set")),
	})
	assert.NotContains(t, json.Files, SummaryFileName)
	assert.False(t, json.SummaryDelta)
}

func TestState_Pop_IncrementalSummary_UnsentChangesAccumulate(t *testing.T) {
	const history = "the history"
	state := &FileStreamState{
		MaxRequestSizeBytes:  len(history),
		MaxFileLineSize:      99,
		IncrementalSummaries: true,
	}
	request := &FileStreamRequest{
		HistoryLines: []string{history},
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("a"), 1).
			Set(pathtree.PathOf("b"), 2),
	}

	json, hasMore := pop(t, state, request)
	assert.True(t, hasMore)
	assert.NotContains(t, json.Files, SummaryFileName)

	// A history value replaces an unsent change to the same key.
	request.Merge(&FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			SetFromHistory(pathtree.PathOf("a"), 3).
			Set(pathtree.PathOf("c"), 4),
	})
	json, hasMore = pop(t, state, request)
	assert.False(t, hasMore)
	lines := json.Files[SummaryFileName].Content
	require.Len(t, lines, 1)
	assert.JSONEq(t, `{"b":2,"c":4}`, lines[0])
}

func TestState_Pop_IncrementalSummary_NoChangesLeft(t *testing.T) {
	const history = "the history"
	state := &FileStreamState{
		MaxRequestSizeBytes:  len(history),
		MaxFileLineSize:      99,
		IncrementalSummaries: true,
	}
	request := &FileStreamRequest{
		HistoryLines:   []string{history},
		SummaryUpdates: runsummary.NoUpdates().Set(pathtree.PathOf("a"), 1),
	}
	_, hasMore := pop(t, state, request)
	assert.True(t, hasMore)

	request.Merge(&FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			SetFromHistory(pathtree.PathOf("a"), 2),
	})
	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	assert.NotContains(t, json.Files, SummaryFileName)
	assert.Zero(t, state.UnsentSummary)
}

func TestState_Pop_IncrementalSummary_LineTooLong(t *testing.T) {
	state := &FileStreamState{
		MaxFileLineSize:      10,
		IncrementalSummaries: true,
	}

	json, _ := pop(t, state, &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("long"), "0123456789"),
	})
	assert.NotContains(t, json.Files, SummaryFileName)

	// The changes that were too long do not hold back later ones.
	json, _ = pop(t, state, &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().Set(pathtree.PathOf("a"), 1),
	})
	assert.Equal(t, []string{`{"a":1}`}, json.Files[SummaryFileName].Content)
}

func TestState_Pop_SummaryLineTooLong(t *testing.T) {
	state := &FileStreamState{
		MaxFileLineSize:    1,
		SummaryLineNum:     7,
		UnsentSummary:      "too long",
		LastRunSummarySize: 8,
	}
	request := &FileStreamRequest{}
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	printer := observability.NewPrinter(100)

	json, hasMore := state.Pop(request, logger, printer)

	assert.False(t, hasMore)
	assert.NotContains(t, json.Files, SummaryFileName)
	assert.Zero(t, state.UnsentSummary)
	assert.Equal(t, 8, state.LastRunSummarySize)
	assert.Equal(t, 7, state.SummaryLineNum)
	assert.Contains(t,
		logs.String(),
		"filestream: run summary line too long, skipping")
	messages := printer.Read()
	assert.Len(t, messages, 1)
	assert.Equal(t, observability.Warning, messages[0].Severity)
	assert.Equal(t,
		"Skipped uploading summary data that exceeded size limit"+
			" (8 > 1 bytes).",
		messages[0].Content)
}

func TestState_Pop_FullConsoleLines(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 99,
		ConsoleLineOffset:   7,
	}
	request := &FileStreamRequest{}
	request.ConsoleLines = &sparselist.SparseList[string]{}
	request.ConsoleLines.Put(10, "line 17")
	request.ConsoleLines.Put(11, "line 18")

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	chunk := json.Files[OutputFileName]
	assert.Equal(t, []string{"line 17", "line 18"}, chunk.Content)
	assert.Equal(t, 17, chunk.Offset)
	assert.Zero(t, request.ConsoleLines.Len())
	assert.Equal(t, 7, state.ConsoleLineOffset) // never updated
}

func TestState_Pop_ConsoleLinesLimitedBySize(t *testing.T) {
	state := &FileStreamState{ConsoleLineOffset: 7}
	request := &FileStreamRequest{}
	request.ConsoleLines = &sparselist.SparseList[string]{}
	request.ConsoleLines.Put(6, "line 13")
	request.ConsoleLines.Put(7, "line 14")

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	chunk := json.Files[OutputFileName]
	assert.Equal(t, []string{"line 13"}, chunk.Content)
	assert.Equal(t, 13, chunk.Offset)
	assert.Equal(t, 1, request.ConsoleLines.Len())
	assert.Equal(t, 7, state.ConsoleLineOffset) // never updated
}

func TestState_Pop_ConsoleLinesMoreThanOneRun(t *testing.T) {
	state := &FileStreamState{
		MaxRequestSizeBytes: 99,
		ConsoleLineOffset:   7,
	}
	request := &FileStreamRequest{}
	request.ConsoleLines = &sparselist.SparseList[string]{}
	request.ConsoleLines.Put(10, "run1_a")
	request.ConsoleLines.Put(11, "run1_b")
	request.ConsoleLines.Put(20, "run2_a")

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	chunk := json.Files[OutputFileName]
	assert.Equal(t, []string{"run1_a", "run1_b"}, chunk.Content)
	assert.Equal(t, 17, chunk.Offset)
	assert.Equal(t, 1, request.ConsoleLines.Len())
	assert.Equal(t, 7, state.ConsoleLineOffset) // never updated
}

func TestState_Pop_UploadedFiles(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}
	request.UploadedFiles = map[string]struct{}{
		"file1": {},
		"file2": {},
	}

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	assert.ElementsMatch(t, []string{"file1", "file2"}, json.Uploaded)
	assert.Empty(t, request.UploadedFiles)
}

func TestState_Pop_Preempting(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}
	request.Preempting = true

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	assert.True(t, *json.Preempting)
	assert.False(t, request.Preempting)
}

func TestState_Pop_ExitCode(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}
	request.Complete = true
	request.ExitCode = 1

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	assert.True(t, *json.Complete)
	assert.EqualValues(t, 1, *json.ExitCode)
	assert.True(t, request.Complete)           // not changed
	assert.EqualValues(t, 1, request.ExitCode) // not changed
}

func TestState_Pop_NoExitCodeIfNotComplete(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}
	request.Complete = false
	request.ExitCode = 1

	json, hasMore := pop(t, state, request)

	assert.False(t, hasMore)
	assert.Nil(t, json.Complete)
	assert.Nil(t, json.ExitCode)
}

func TestState_Pop_NoExitCodeIfPartial(t *testing.T) {
	state := &FileStreamState{}
	request := &FileStreamRequest{}
	request.HistoryLines = []string{"sent", "not sent due to size"}
	request.Complete = true
	request.ExitCode = 1

	json, hasMore := pop(t, state, request)

	assert.True(t, hasMore)
	assert.Nil(t, json.Complete)
	assert.Nil(t, json.ExitCode)
}
