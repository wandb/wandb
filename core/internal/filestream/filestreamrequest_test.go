package filestream_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	. "github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/sparselist"
)

func TestHistory_MergeAppends(t *testing.T) {
	req1 := &FileStreamRequest{HistoryLines: []string{"original"}}
	req2 := &FileStreamRequest{HistoryLines: []string{"new"}}

	req1.Merge(req2)

	assert.Equal(t, []string{"original", "new"}, req1.HistoryLines)
}

func TestTypedHistory_MergeAppends(t *testing.T) {
	makeBuilder := func(step int64) *metricsbatch.Builder {
		rh := runhistory.New()
		rh.SetInt(pathtree.PathOf("_step"), step)
		row, err := metricsbatch.Prepare(rh)
		assert.NoError(t, err)
		b := &metricsbatch.Builder{}
		b.Append(row)
		return b
	}

	req1 := &FileStreamRequest{}
	req1.Merge(&FileStreamRequest{TypedHistory: makeBuilder(1)})
	req1.Merge(&FileStreamRequest{TypedHistory: makeBuilder(2)})

	rows, _ := req1.TypedHistory.Pop(1024)
	assert.Equal(t, []int64{1, 2}, metricsbatch.Build(rows).Seqs)
}

func TestEvents_MergeAppends(t *testing.T) {
	req1 := &FileStreamRequest{Events: []Event{{Line: "original"}}}
	req2 := &FileStreamRequest{Events: []Event{{Line: "new"}}}

	req1.Merge(req2)

	assert.Equal(t, []Event{{Line: "original"}, {Line: "new"}}, req1.Events)
}

func TestSummary_MergeNil_NoChange(t *testing.T) {
	req1 := &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("xyz"), 1),
	}
	req2 := &FileStreamRequest{}

	req1.Merge(req2)

	assert.NotNil(t, req1.SummaryUpdates)
}

func TestSummary_MergeNilAndNonNil_UsesLatest(t *testing.T) {
	req1 := &FileStreamRequest{}
	req2 := &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("xyz"), 3),
	}

	req1.Merge(req2)

	assert.Equal(t, req2.SummaryUpdates, req1.SummaryUpdates)
}

func TestSummary_Merge_CombinesUpdates(t *testing.T) {
	req1 := &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("abc"), 1),
	}
	req2 := &FileStreamRequest{
		SummaryUpdates: runsummary.NoUpdates().
			Set(pathtree.PathOf("xyz"), 2),
	}

	req1.Merge(req2)

	assert.Equal(t,
		runsummary.NoUpdates().
			Set(pathtree.PathOf("abc"), 1).
			Set(pathtree.PathOf("xyz"), 2),
		req1.SummaryUpdates)
}

func TestConsole_MergeUpdatesPreferringLast(t *testing.T) {
	req1 := &FileStreamRequest{ConsoleLines: &sparselist.SparseList[string]{}}
	req1.ConsoleLines.Put(0, "req1 - 0")
	req1.ConsoleLines.Put(5, "req1 - 5")
	req2 := &FileStreamRequest{ConsoleLines: &sparselist.SparseList[string]{}}
	req2.ConsoleLines.Put(0, "req2 - 0")
	req2.ConsoleLines.Put(6, "req2 - 6")

	req1.Merge(req2)

	assert.Equal(t,
		[]sparselist.Run[string]{
			{Start: 0, Items: []string{"req2 - 0"}},
			{Start: 5, Items: []string{"req1 - 5", "req2 - 6"}},
		},
		req1.ConsoleLines.ToRuns())
}

func TestUploadedFiles_MergeIsUnion(t *testing.T) {
	req1 := &FileStreamRequest{UploadedFiles: map[string]struct{}{
		"file1": {},
		"file2": {},
	}}
	req2 := &FileStreamRequest{UploadedFiles: map[string]struct{}{
		"file3": {},
	}}

	req1.Merge(req2)

	assert.Equal(t, map[string]struct{}{
		"file1": {},
		"file2": {},
		"file3": {},
	}, req1.UploadedFiles)
}

func TestExitCode_MergeTakesLatest(t *testing.T) {
	req1 := &FileStreamRequest{Complete: true, ExitCode: 111}
	req2 := &FileStreamRequest{Complete: true, ExitCode: 222}

	req1.Merge(req2)

	assert.True(t, req1.Complete)
	assert.EqualValues(t, 222, req1.ExitCode)
}

func TestExitCode_MergeIgnoresIfNotComplete(t *testing.T) {
	req1 := &FileStreamRequest{Complete: true, ExitCode: 111}
	req2 := &FileStreamRequest{Complete: false, ExitCode: 222}

	req1.Merge(req2)

	assert.True(t, req1.Complete)
	assert.EqualValues(t, 111, req1.ExitCode)
}

func TestIsHeartbeat(t *testing.T) {
	someBool := true
	someInt := int32(0)
	testCases := []struct {
		Name        string
		Request     *FileStreamRequestJSON
		IsHeartbeat bool
	}{
		{"nil", nil, false},
		{"empty", &FileStreamRequestJSON{}, true},
		// A few important cases. There's no way to test that the
		// implementation exhaustively checks all fields.
		{"with Complete", &FileStreamRequestJSON{Complete: &someBool}, false},
		{"with ExitCode", &FileStreamRequestJSON{ExitCode: &someInt}, false},
		{"with Files", &FileStreamRequestJSON{Files: map[string]OffsetAndContent{
			"some-file": {},
		}}, false},
	}

	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			assert.Equal(t, tc.IsHeartbeat, tc.Request.IsHeartbeat())
		})
	}
}
