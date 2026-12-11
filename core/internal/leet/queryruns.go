package leet

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/wandb/wandb/core/internal/observability"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// defaultRunsLimit is how many runs ListRuns returns unless told otherwise.
const defaultRunsLimit = 200

// runStates are the states of a run in leet.runs/1.
var runStates = []string{"running", "finished", "failed", "crashed", "unknown"}

// RunsQuery selects the runs ListRuns returns.
type RunsQuery struct {
	Filter      string   `json:"filter"       doc:"List only the runs matching this filter, in the language of the LEET runs sidebar, e.g. 'name:resnet cfg.lr>=0.001'."`
	Glob        bool     `json:"glob"         doc:"Match the patterns of the filter as globs instead of regexes."`
	State       []string `json:"state"        doc:"States to list: running, finished, failed, crashed or unknown."`
	SummaryKeys []string `json:"summary_keys" doc:"Summary keys or globs with * and ? to return per run, e.g. val/loss or train/*, as updated in the last 2 MiB of the file. A glob never matches keys starting with _. Local paths only; for a W&B URL read the run's summary instead."`
	Limit       int      `json:"limit"        doc:"Runs to return, 0 for the default of 200."`
}

func (q RunsQuery) validate() error {
	if q.Limit < 0 {
		return badRequest("limit must be >= 0")
	}
	for _, state := range q.State {
		if !slices.Contains(runStates, state) {
			return badRequest("state must be one of %s", strings.Join(runStates, ", "))
		}
	}
	return nil
}

// filter returns q.Filter compiled as q.Glob says.
func (q RunsQuery) filter() runFilterQuery {
	mode := FilterModeRegex
	if q.Glob {
		mode = FilterModeGlob
	}
	return CompileRunFilterQuery(q.Filter, mode)
}

// lists reports whether q.State keeps a run in the given state.
func (q RunsQuery) lists(state string) bool {
	return len(q.State) == 0 || slices.Contains(q.State, state)
}

// ListRuns writes the runs of a wandb directory, newest first, as one JSON
// object with the schema leet.runs/1. Each run's identity comes from the
// first records of its .wandb file and its state, exit code, last step and,
// with q.SummaryKeys, latest summary values from the last records. states
// counts the runs q.Filter matches by state, and q.State keeps the runs in
// the states it names. The one
// run that queryRunFile names from runFile and wandbDir is listed alone.
func ListRuns(wandbDir, runFile string, q RunsQuery, w io.Writer) error {
	if err := q.validate(); err != nil {
		return err
	}
	limit := cmp.Or(q.Limit, defaultRunsLimit)

	file, err := queryRunFile(wandbDir, runFile)
	if err != nil {
		return err
	}
	path, err := filepath.Abs(cmp.Or(file, wandbDir))
	if err != nil {
		return err
	}
	var listings []runListing
	if file != "" {
		if _, err := os.Stat(path); err != nil {
			return err
		}
		wandbDir = filepath.Dir(filepath.Dir(path))
		listings = []runListing{{key: filepath.Base(filepath.Dir(path)), file: path}}
	} else {
		wandbDir = path
		if listings, err = dirListings(wandbDir); err != nil {
			return err
		}
	}

	query := q.filter()
	var g errgroup.Group
	g.SetLimit(maxConcurrentPreloads)
	for i := range listings {
		g.Go(func() error { listings[i].read(query.usesConfig()); return nil })
	}
	_ = g.Wait()

	warnings := configGapWarnings(listings)
	states := make(map[string]int)
	listings = slices.DeleteFunc(listings, func(l runListing) bool {
		if !query.Match(buildWorkspaceRunFilterData(l.key, l.run)) {
			return true
		}
		states[l.state()]++
		return !q.lists(l.state())
	})
	total := len(listings)
	listings = listings[:min(limit, total)]

	ds := loadDirState(wandbDir, observability.NewNoOpLogger())
	runs := make([]any, 0, len(listings))
	for i := range listings {
		runs = append(runs, listings[i].json(q.SummaryKeys, ds))
	}
	return encodeJSON(w, map[string]any{
		"schema":    "leet.runs/1",
		"source":    map[string]any{"kind": "local", "path": path, "url": nil},
		"runs":      runs,
		"total":     total,
		"states":    states,
		"truncated": total > len(runs),
		"warnings":  warnings,
	}, "")
}

// configGapWarnings returns a warning when the filter read the config of
// runs whose files are too large for their start and end to cover them.
func configGapWarnings(listings []runListing) []string {
	gaps := 0
	for i := range listings {
		if listings[i].configGap {
			gaps++
		}
	}
	if gaps == 0 {
		return []string{}
	}
	return []string{fmt.Sprintf("%d runs were read at their start and end only:"+
		" the filter does not see config they set in between", gaps)}
}

// dirListings returns a listing for each run of a wandb directory that has
// a .wandb file, newest first.
func dirListings(wandbDir string) ([]runListing, error) {
	runKeys, err := scanWandbRunDirs(wandbDir)
	if err != nil {
		return nil, err
	}
	var listings []runListing
	for _, key := range runKeys {
		if file := runWandbFile(wandbDir, key); file != "" {
			listings = append(listings, runListing{key: key, file: file})
		}
	}
	return listings, nil
}

// runListing is what the first and last records of a run's .wandb file say
// about it.
type runListing struct {
	key, file string
	run       RunMsg
	tail      runTail
	lastWrite time.Time

	// configGap is whether config was read from a file too large for its
	// start and end to cover it.
	configGap bool
}

// read reads the run's identity from the first records of its file and
// its state from the last ones. With config, it also applies the config
// updates among them to the config of the run record, which holds only
// what wandb.init was given.
func (l *runListing) read(config bool) {
	var size int64
	if stat, err := os.Stat(l.file); err == nil {
		l.lastWrite, size = stat.ModTime(), stat.Size()
	}
	l.tail = readRunTail(l.file, size)
	run := readRunRecord(l.file)
	if run == nil {
		return
	}
	if config {
		updates := l.tail.config
		if size > queryTailBytes {
			updates = append(readHeadConfig(l.file), updates...)
			l.configGap = size > queryHeadBytes+queryTailBytes
		}
		run.Config = &spb.ConfigRecord{Update: append(run.GetConfig().GetUpdate(), updates...)}
	}
	l.run = runMsgFromRecord(l.file, run)
}

func (l *runListing) state() string {
	return strings.ToLower(runState(l.tail.exit, l.run.ID != "", l.lastWrite).String())
}

func (l *runListing) json(summaryKeys []string, ds *dirState) map[string]any {
	state, detail := runStateDetail(l.tail.exit, l.run.ID != "", l.lastWrite)
	out := map[string]any{
		"run_key":      l.key,
		"run_id":       orNil(l.run.ID),
		"name":         orNil(l.run.DisplayName),
		"entity":       orNil(l.run.Entity),
		"project":      orNil(l.run.Project),
		"state":        strings.ToLower(state.String()),
		"state_detail": detail,
		"start_time":   rfc3339OrNil(l.run.StartTime),
		"last_write":   rfc3339OrNil(l.lastWrite),
		"exit_code":    nil,
		"step":         nil,
		"tags":         append([]string{}, l.run.Tags...),
		"notes":        orNil(l.run.Notes),
		"file":         nil,
		"selected":     slices.Contains(ds.SelectedRuns, l.key),
		"pinned":       ds.PinnedRun == l.key,
	}
	if !l.lastWrite.IsZero() {
		out["file"] = l.file
	}
	if l.tail.exit != nil {
		out["exit_code"] = l.tail.exit.GetExitCode()
	}
	if l.tail.step >= 0 {
		out["step"] = l.tail.step
	}
	if len(summaryKeys) > 0 {
		out["summary"] = nil
		if l.tail.summary != nil {
			values := make(map[string]any)
			for key, value := range l.tail.summary {
				if slices.ContainsFunc(summaryKeys, func(p string) bool {
					return matchKey(p, key)
				}) {
					values[key] = value
				}
			}
			out["summary"] = values
		}
	}
	return out
}

func rfc3339OrNil(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}
