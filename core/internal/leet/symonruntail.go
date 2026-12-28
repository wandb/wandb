package leet

import (
	"cmp"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	runTailBytes        = 4 << 20
	runTailBudget       = 40 * time.Millisecond
	symonSparklineWidth = 12
)

type runProgress struct {
	Name, Project string
	StartTime     time.Time
	Step          int64 // -1 before the first step
	StepRate      float64
	Metric        string
	Values        []float64
	Finished      bool
}

type loggedStep struct {
	at   time.Time
	step int64
}

type symonRunTail struct {
	reader   *transactionlog.Reader
	file     os.FileInfo
	skipTo   int64 // first tail block, after reading the run record
	progress runProgress
	values   map[string]float64 // scratch space shared across rows
	steps    []loggedStep
}

// updateTails splits one read budget between the live logs. A reader stays
// open until its file disappears, is replaced, or the pane is hidden.
func (s *SymonSampler) updateTails(runs []SymonRun) {
	if len(runs) == 0 && len(s.tails) == 0 {
		return
	}
	next := make(map[string]*symonRunTail, len(runs))
	for i := range runs {
		run := &runs[i]
		deadline := time.Now().Add(runTailBudget / time.Duration(len(runs)))
		tail := s.tails[run.Path]
		if tail != nil && os.SameFile(tail.file, run.file) {
			delete(s.tails, run.Path)
		} else {
			tail = openSymonRunTail(run, s.logger)
			if tail == nil {
				continue
			}
		}
		next[run.Path] = tail
		tail.read(deadline)
		// The UI may still be rendering when the next sample arrives.
		progress := tail.progress
		progress.Values = slices.Clone(progress.Values)
		run.progress = &progress
		if !progress.StartTime.IsZero() {
			run.Since = progress.StartTime
		}
	}
	for _, tail := range s.tails {
		tail.close()
	}
	s.tails = next
}

// The path can change between discovering the writable log and opening it.
// Do not follow a replacement symlink or block on a FIFO.
func openSymonRunTail(run *SymonRun, logger *observability.CoreLogger) *symonRunTail {
	f, err := os.OpenFile(run.Path, os.O_RDONLY|runReadFlags, 0)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, run.file) {
		_ = f.Close()
		return nil
	}
	reader, err := transactionlog.NewReader(f, logger)
	if err != nil {
		_ = f.Close()
		return nil
	}
	return &symonRunTail{
		reader:   reader,
		file:     info,
		skipTo:   (info.Size() - runTailBytes) &^ (32*1024 - 1),
		progress: runProgress{Step: -1},
		values:   make(map[string]float64),
	}
}

func (t *symonRunTail) close() {
	if t.reader != nil {
		t.reader.Close()
		t.reader = nil
	}
}

func (t *symonRunTail) read(deadline time.Time) {
	for t.reader != nil && time.Now().Before(deadline) {
		record, err := readRecord(t.reader)
		switch {
		case err == nil:
			t.apply(record)
			continue
		case errors.Is(err, errCorruptSkipped):
			continue
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			// Retry the same record when the writer has appended more data.
			err = t.reader.ResetLastRead()
		}
		if err != nil {
			t.close()
		}
		break
	}
	now := time.Now()
	t.trimSteps(now)
	t.progress.StepRate = 0
	if n := len(t.steps); n >= 2 {
		first, last := t.steps[0], t.steps[n-1]
		// Include idle time since the last step and tolerate clock skew.
		elapsed := max(now.Sub(first.at), last.at.Sub(first.at))
		t.progress.StepRate = float64(last.step-first.step) / elapsed.Seconds()
	}
}

func (t *symonRunTail) apply(record *spb.Record) {
	// Only take the run metadata from the head of a large log. Starting on
	// a LevelDB block boundary skips a record that began in an earlier block.
	if t.skipTo > 0 {
		next := t.reader.NextRecordOffset()
		if record.GetRun() == nil && next < min(t.skipTo, queryHeadBytes) {
			return
		}
		if next < t.skipTo && t.reader.SeekRecord(t.skipTo) != nil {
			t.close()
			return
		}
		t.skipTo = 0
	}
	p := &t.progress
	switch rec := record.RecordType.(type) {
	case *spb.Record_Run:
		p.Name = cmp.Or(rec.Run.GetDisplayName(), p.Name, rec.Run.GetRunId())
		p.Project = cmp.Or(rec.Run.GetProject(), p.Project)
		if ts := rec.Run.GetStartTime(); ts != nil {
			p.StartTime = ts.AsTime()
		}
	case *spb.Record_History:
		t.applyHistory(rec.History)
	case *spb.Record_Exit:
		p.Finished = true
	}
}

func (t *symonRunTail) applyHistory(h *spb.HistoryRecord) {
	p := &t.progress
	if step, ok := historyRowValues(h, t.values); ok {
		p.Step = max(p.Step, step)
		if ts, ok := t.values["_timestamp"]; ok && isFinite(ts) {
			t.addStep(loggedStep{unixSeconds(ts), step})
		} else {
			t.steps = t.steps[:0]
		}
	}
	if key := pickRunMetric(p.Metric, t.values); key != p.Metric {
		p.Metric, p.Values = key, p.Values[:0]
	}
	if value, ok := t.values[p.Metric]; ok && isFinite(value) {
		if len(p.Values) == symonSparklineWidth {
			copy(p.Values, p.Values[1:])
			p.Values = p.Values[:symonSparklineWidth-1]
		}
		p.Values = append(p.Values, value)
	}
}

// Keep one point per second plus the latest point, even at high logging rates.
func (t *symonRunTail) addStep(s loggedStep) {
	t.trimSteps(s.at)
	if n := len(t.steps); n > 0 {
		last := t.steps[n-1]
		switch {
		case s.at.Before(last.at) || s.step < last.step:
			t.steps = t.steps[:0]
		case s.at.Equal(last.at) || n > 1 && last.at.Sub(t.steps[n-2].at) < time.Second:
			t.steps[n-1] = s
			return
		}
	}
	t.steps = append(t.steps, s)
}

func (t *symonRunTail) trimSteps(now time.Time) {
	for len(t.steps) > 0 && now.Sub(t.steps[0].at) > time.Minute {
		t.steps = t.steps[1:]
	}
}

// Follow the first loss-like series, using the first numeric metric by
// name until a loss is logged.
func pickRunMetric(current string, values map[string]float64) string {
	if strings.Contains(strings.ToLower(current), "loss") {
		return current
	}
	var loss, first string
	for k, v := range values {
		if strings.HasPrefix(k, "_") || !isFinite(v) {
			continue
		}
		if first == "" || k < first {
			first = k
		}
		if (loss == "" || k < loss) && strings.Contains(strings.ToLower(k), "loss") {
			loss = k
		}
	}
	return cmp.Or(loss, current, first)
}
