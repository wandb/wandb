package leet

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runmetric"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	// defaultHistoryLimit is how many rows QueryHistory returns per call
	// unless told otherwise.
	defaultHistoryLimit = 100

	// queryTailBytes is how far from the end of a .wandb file readExitRecord
	// starts reading.
	queryTailBytes = 64 * 1024
)

// HistoryQuery selects the metric series of a run for QueryHistory.
type HistoryQuery struct {
	Keys    []string `json:"keys"`
	XAxis   string   `json:"x_axis"`
	MinStep *int64   `json:"min_step"`
	MaxStep *int64   `json:"max_step"`
	Last    int      `json:"last"`
	Limit   int      `json:"limit"`
	After   string   `json:"after"`
}

func (q HistoryQuery) validate() error {
	switch {
	case len(q.Keys) == 0:
		return badRequest("keys required")
	case q.Last < 0, q.Limit < 0:
		return badRequest("last and limit must be >= 0")
	case q.MinStep != nil && q.MaxStep != nil && *q.MinStep > *q.MaxStep:
		return badRequest("min_step must be <= max_step")
	case q.Last > 0 && q.Limit > 0:
		return badRequest("last cannot be used with limit")
	}
	return nil
}

// QueryHistory writes the metric series of a run as one JSON object with the
// schema leet.history/1: its history rows.
//
// The run is runFile when given, else the run in wandbDir that run names,
// else the newest run in wandbDir, as resolveQueryRun decides.
func QueryHistory(wandbDir, runFile, run string, q HistoryQuery, w io.Writer) error {
	if err := q.validate(); err != nil {
		return err
	}
	path, err := resolveQueryRun(wandbDir, runFile, run)
	if err != nil {
		return err
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	stat, err := os.Stat(path)
	if err != nil {
		return err
	}
	reader, err := transactionlog.OpenReader(path, observability.NewNoOpLogger())
	if err != nil {
		return err
	}
	defer reader.Close()

	s := &historyScan{
		q:          q,
		path:       path,
		reader:     reader,
		metrics:    runmetric.New(),
		run:        readRunRecord(path),
		exit:       readExitRecord(path, stat.Size()),
		values:     make(map[string]float64),
		axes:       make(map[string]string),
		nonNumeric: make(map[string]bool),
		maxStep:    -1,
	}
	if q.After != "" {
		c, err := decodeCursor(q.After)
		if err != nil {
			return err
		}
		switch {
		case c.Version != 1:
			return badRequest("after: unsupported cursor version")
		case c.stale(s.run.GetRunId(), stat.Size()):
			return badRequest("after: the cursor is from another run or an older file")
		}
		for _, d := range c.Metrics {
			_ = s.metrics.ProcessRecord(&spb.MetricRecord{
				Name: d.Name, GlobName: d.Glob, StepMetric: d.Step,
			})
		}
		s.defs = c.Metrics
		s.maxStep = c.MaxStep
		if err := reader.SeekRecord(c.Offset); err != nil {
			return err
		}
	}

	return s.writeRows(w)
}

// historyScan reads the history of one run for QueryHistory.
type historyScan struct {
	q       HistoryQuery
	path    string
	reader  *transactionlog.Reader
	metrics *runmetric.MetricHandler
	// defs holds the define_metric rules seen so far, for the cursor.
	defs []metricDef

	run  *spb.RunRecord
	exit *spb.RunExitRecord

	// values holds one record's numeric items and is reused across records.
	values map[string]float64
	// axes is the x axis of every selected key seen with a numeric value.
	axes map[string]string
	// nonNumeric holds the selected keys seen without a numeric value.
	nonNumeric map[string]bool
	// xSeen is whether any record held a value for q.XAxis.
	xSeen bool
	// noStep is whether any history record had no step, as the records of
	// a shared-mode run do, and was left out.
	noStep bool
	// corrupt is whether the scan skipped corrupt data since the last object
	// was written, so that its rows may be missing.
	corrupt  bool
	warnings []string

	// offset is where the next read starts, which a cursor records.
	offset int64
	// atEOF is whether the last scan reached the end of the file or the
	// exit record, so that nothing more can be read until the file grows.
	atEOF       bool
	rowsScanned int
	// maxStep is the highest step seen, or -1.
	maxStep int64
}

// scan reads records up to the exit record or the end of the file, passing
// each history record to visit until it returns false, which leaves that
// record for the next scan.
func (s *historyScan) scan(visit func(*spb.HistoryRecord) bool) error {
	for {
		before := s.reader.NextRecordOffset()
		record, err := readRecord(s.reader)
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			s.offset, s.atEOF = before, true
			return nil
		case errors.Is(err, errCorruptSkipped):
			s.corrupt = true
			s.warnings = append(s.warnings, err.Error())
			continue
		case err != nil:
			return err
		}

		switch rec := record.RecordType.(type) {
		case *spb.Record_Run:
			if s.run == nil {
				s.run = rec.Run
			}
		case *spb.Record_Metric:
			_ = s.metrics.ProcessRecord(rec.Metric)
			if m := rec.Metric; m.GetStepMetric() != "" {
				def := metricDef{
					Name: m.GetName(), Glob: m.GetGlobName(), Step: m.GetStepMetric(),
				}
				s.defs = append(slices.DeleteFunc(s.defs, func(d metricDef) bool {
					return d.Name == def.Name && d.Glob == def.Glob
				}), def)
			}
		case *spb.Record_Exit:
			s.exit, s.atEOF = rec.Exit, true
			return nil
		case *spb.Record_History:
			if !visit(rec.History) {
				s.offset, s.atEOF = before, false
				return nil
			}
			s.rowsScanned++
		}
	}
}

// rowValues fills s.values with a history record's numeric items and returns
// its step, or false when the record has no step or is outside the requested
// step range.
func (s *historyScan) rowValues(h *spb.HistoryRecord) (int64, bool) {
	step, ok := historyRowValues(h, s.values)
	if !ok {
		s.noStep = true
		return 0, false
	}
	s.values["_step"] = float64(step)
	if _, ok := s.values[s.q.XAxis]; ok {
		s.xSeen = true
	}
	s.maxStep = max(s.maxStep, step)
	if (s.q.MinStep != nil && step < *s.q.MinStep) || (s.q.MaxStep != nil && step > *s.q.MaxStep) {
		return 0, false
	}
	media := historyMediaKeys(h)
	for _, item := range h.GetItem() {
		if _, _, ok := historyMediaField(item, media); ok {
			continue
		}
		key := historyItemKey(item)
		if _, ok := s.values[key]; ok || key == "" || !s.selected(key) {
			continue
		}
		s.nonNumeric[key] = true
	}
	return step, true
}

// selected reports whether key matches any of the requested keys.
func (s *historyScan) selected(key string) bool {
	return slices.ContainsFunc(s.q.Keys, func(p string) bool { return matchKey(p, key) })
}

// axis returns the x axis of a selected key.
func (s *historyScan) axis(key string) string {
	if s.q.XAxis != "" {
		return s.q.XAxis
	}
	return cmp.Or(s.metrics.StepMetric(key), "_step")
}

// row returns the selected values of a history record with its _step,
// _runtime, _timestamp and the x axis of each selected key, or nil when the
// record has no selected value or no finite value for q.XAxis.
func (s *historyScan) row(h *spb.HistoryRecord) map[string]any {
	step, ok := s.rowValues(h)
	if !ok {
		return nil
	}
	if !s.hasX() {
		return nil
	}

	var row map[string]any
	for key, v := range s.values {
		if !s.selected(key) {
			continue
		}
		if row == nil {
			row = make(map[string]any)
		}
		row[key] = v
		axis := s.axis(key)
		s.axes[key] = axis
		if x, ok := s.values[axis]; ok && axis != "_step" {
			row[axis] = x
		}
	}
	if row == nil {
		return nil
	}
	row["_step"] = step
	for _, key := range []string{"_runtime", "_timestamp"} {
		if v, ok := s.values[key]; ok {
			row[key] = v
		}
	}
	return row
}

// hasX reports whether the record in s.values has a finite value for
// q.XAxis, when the query names one.
func (s *historyScan) hasX() bool {
	if s.q.XAxis == "" {
		return true
	}
	x, ok := s.values[s.q.XAxis]
	return ok && isFinite(x)
}

// readPage reads rows until the end of the file, or with limit > 0 until
// the row after the first limit rows, which it leaves for the next page.
// With last > 0 it keeps only the last rows and reports how many it left
// out that way.
func (s *historyScan) readPage(limit, last int) (rows []any, dropped int, err error) {
	err = s.scan(func(h *spb.HistoryRecord) bool {
		if limit > 0 && len(rows) == limit {
			// Only peek: the next page returns this row and records its keys.
			axes, nonNumeric := maps.Clone(s.axes), maps.Clone(s.nonNumeric)
			defer func() { s.axes, s.nonNumeric = axes, nonNumeric }()
			return s.row(h) == nil
		}
		row := s.row(h)
		if row == nil {
			return true
		}
		rows = append(rows, row)
		if last > 0 && len(rows) > last {
			rows, dropped = rows[1:], dropped+1
		}
		return true
	})
	return rows, dropped, err
}

func (s *historyScan) writeRows(w io.Writer) error {
	limit := cmp.Or(s.q.Limit, defaultHistoryLimit)
	var rows []any
	var dropped int
	var err error
	if s.q.Last > 0 {
		rows, dropped, err = s.readPage(0, s.q.Last)
	} else {
		rows, dropped, err = s.readPage(limit, 0)
	}
	if err != nil {
		return err
	}
	return s.writeObject(w, rows, dropped > 0 || !s.atEOF, !s.atEOF, nil)
}

// done is whether the run has exited and everything up to its exit record
// was read.
func (s *historyScan) done() bool {
	return s.exit != nil && s.atEOF
}

func (s *historyScan) writeObject(
	w io.Writer,
	rows []any,
	truncated, hasMore bool,
	warnings []string,
) error {
	out, err := s.envelope(warnings)
	if err != nil {
		return err
	}
	if rows == nil {
		rows = []any{}
	}
	out["rows"] = rows
	out["truncated"] = truncated
	out["has_more"] = hasMore
	if len(rows) > 0 {
		x := cmp.Or(s.q.XAxis, "_step")
		out["coverage"].(map[string]any)["first_x"] = rows[0].(map[string]any)[x]
		out["coverage"].(map[string]any)["last_x"] = rows[len(rows)-1].(map[string]any)[x]
	}
	return encodeJSON(w, out, "")
}

// envelope returns the fields shared by every history object, with
// next_cursor set unless the run has exited and everything was read.
func (s *historyScan) envelope(warnings []string) (map[string]any, error) {
	stat, err := os.Stat(s.path)
	if err != nil {
		return nil, err
	}

	keys := slices.AppendSeq(make([]string, 0, len(s.axes)), maps.Keys(s.axes))
	slices.Sort(keys)
	skipped := make(map[string]any)
	for key := range s.nonNumeric {
		if _, ok := s.axes[key]; !ok {
			skipped[key] = "non_numeric"
		}
	}
	warnings = append(append([]string{}, s.warnings...), warnings...)
	seen := slices.AppendSeq(slices.Clone(keys), maps.Keys(s.nonNumeric))
	switch {
	case s.noStep:
		warnings = append(warnings, "history records without a step were left out")
	case s.q.XAxis != "" && !s.xSeen && s.rowsScanned > 0:
		warnings = append(warnings,
			fmt.Sprintf("x axis %q was not found in any row", s.q.XAxis))
	case s.q.After == "" && s.atEOF && s.q.MinStep == nil && s.q.MaxStep == nil:
		// Only a read of every row can tell that a pattern matches no key.
		warnings = append(warnings, unmatchedKeyWarnings(s.q.Keys, seen)...)
	}
	out := map[string]any{
		"schema": "leet.history/1",
		"source": map[string]any{
			"kind":    "local",
			"path":    s.path,
			"url":     nil,
			"entity":  orNil(s.run.GetEntity()),
			"project": orNil(s.run.GetProject()),
			"run_id":  orNil(s.run.GetRunId()),
		},
		"state": strings.ToLower(
			runState(s.exit, s.run != nil, stat.ModTime()).String(),
		),
		"exit_code":        nil,
		"run_id":           orNil(s.run.GetRunId()),
		"run_name":         orNil(s.run.GetDisplayName()),
		"requested_keys":   s.q.Keys,
		"keys":             keys,
		"axes":             maps.Clone(s.axes),
		"x_axis":           orNil(s.q.XAxis),
		"skipped_keys":     skipped,
		"exact":            !s.corrupt,
		"retrieval_method": "local_scan",
		"total_steps":      nil,
		"rows_scanned":     s.rowsScanned,
		"coverage": map[string]any{
			"first_x":            nil,
			"last_x":             nil,
			"requested_min_step": s.q.MinStep,
			"requested_max_step": s.q.MaxStep,
		},
		"next_cursor": nil,
		"warnings":    warnings,
	}
	if s.atEOF && s.maxStep >= 0 {
		out["total_steps"] = s.maxStep
	}
	if s.exit != nil {
		out["exit_code"] = s.exit.GetExitCode()
	}
	if !s.done() {
		out["next_cursor"] = encodeCursor(historyCursor{
			Version: 1,
			Offset:  s.offset,
			RunID:   s.run.GetRunId(),
			Size:    stat.Size(),
			Metrics: s.defs,
			MaxStep: s.maxStep,
		})
	}
	s.warnings, s.rowsScanned, s.corrupt = nil, 0, false
	return out, nil
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}
