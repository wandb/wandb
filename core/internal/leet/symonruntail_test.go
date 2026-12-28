package leet

import (
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/observability"
	txnlogtest "github.com/wandb/wandb/core/internal/transactionlogtest"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestSymonRunTailFollowsGrowingLog(t *testing.T) {
	w, path := txnlogtest.NewWriter(t, &txnlogtest.WriterOptions{Version: 1})
	start := time.Now().Add(-5 * time.Second).Truncate(time.Second)
	require.NoError(t, w.Write(&spb.Record{RecordType: &spb.Record_Run{Run: &spb.RunRecord{
		DisplayName: "owl", Project: "nlp", StartTime: timestamppb.New(start),
	}}}))
	row := func(step int64, value *spb.HistoryItem) {
		t.Helper()
		at := float64(start.Unix()) + float64(step)/4
		history := &spb.HistoryRecord{Item: []*spb.HistoryItem{
			{Key: "_step", Value: &spb.HistoryItem_Integer{Integer: step}},
			{Key: "_timestamp", Value: &spb.HistoryItem_Number{Number: at}},
			value,
		}}
		require.NoError(t, w.Write(&spb.Record{RecordType: &spb.Record_History{History: history}}))
	}
	row(0, &spb.HistoryItem{Key: "loss", ValueJson: "99"})
	// The skipped opening history should not appear in the sparkline.
	output := &spb.OutputRawRecord{Line: strings.Repeat("x", runTailBytes+65536)}
	require.NoError(t, w.Write(&spb.Record{RecordType: &spb.Record_OutputRaw{OutputRaw: output}}))
	row(1, &spb.HistoryItem{Key: "acc", ValueJson: "0.5"})
	require.NoError(t, w.Flush())

	file, err := os.Stat(path)
	require.NoError(t, err)
	run := &SymonRun{Path: path, file: file}
	tail := openSymonRunTail(run, observability.NewNoOpLogger())
	require.NotNil(t, tail)
	defer tail.close()
	tail.read(time.Now().Add(time.Second))
	require.Equal(t, "owl", tail.progress.Name)
	require.Equal(t, "nlp", tail.progress.Project)
	require.True(t, start.Equal(tail.progress.StartTime))
	require.Equal(t, "acc", tail.progress.Metric)

	row(2, &spb.HistoryItem{
		NestedKey: []string{"train", "loss"},
		Value:     &spb.HistoryItem_Number{Number: 1.25},
	})
	row(3, &spb.HistoryItem{Key: "train.loss", ValueJson: "0.75"})
	require.NoError(t, w.Close())
	tail.read(time.Now().Add(time.Second))
	require.Equal(t, int64(3), tail.progress.Step)
	require.Positive(t, tail.progress.StepRate)
	require.Less(t, tail.progress.StepRate, 4.0)
	require.Equal(t, "train.loss", tail.progress.Metric)
	require.Equal(t, []float64{1.25, 0.75}, tail.progress.Values)
}

func TestSymonRunTailStepRateDecaysWhileIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tail symonRunTail
		tail.addStep(loggedStep{at: time.Now().Add(-4 * time.Second), step: 0})
		tail.addStep(loggedStep{at: time.Now(), step: 8})

		tail.read(time.Now())
		require.Equal(t, 2.0, tail.progress.StepRate)
		time.Sleep(4 * time.Second)
		tail.read(time.Now())
		require.Equal(t, 1.0, tail.progress.StepRate)
		time.Sleep(time.Minute)
		tail.read(time.Now())
		require.Zero(t, tail.progress.StepRate)
	})
}

func TestSymonRunTailStepRateExpires(t *testing.T) {
	var tail symonRunTail
	now := time.Now()
	for step := range int64(1000) {
		tail.addStep(loggedStep{at: now.Add(time.Duration(step/500) * time.Second), step: step})
	}
	require.Len(t, tail.steps, 2)
	tail.trimSteps(now.Add(62 * time.Second))
	require.Empty(t, tail.steps)
}

func TestSymonRunRow(t *testing.T) {
	run := SymonRun{progress: &runProgress{
		Name: "\x1b[31mowl\x1b[0m\nrun", Project: "nlp", Step: 42, Metric: "loss",
		Values: []float64{-1e308, 0, 1e308},
	}}
	row := run.row(140)
	require.Contains(t, row, "owl run")
	require.NotContains(t, row, "\x1b")
	require.Contains(t, row, "step 42")
	require.Contains(t, row, "▁▅█")
}
