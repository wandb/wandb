package leet

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runsummary"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// QueryError is an error that a query verb reports to its caller with a
// code: run_not_found, path_not_found or bad_request.
type QueryError struct {
	Code    string
	Message string
}

func (e *QueryError) Error() string { return e.Message }

// RunDoc documents the run input of the queries of one run.
const RunDoc = "The run to read: its directory name, its ID or its display name." +
	" Defaults to the newest run in the wandb directory."

func badRequest(format string, args ...any) error {
	return &QueryError{Code: "bad_request", Message: fmt.Sprintf(format, args...)}
}

// WriteQueryError writes err as one line of JSON:
//
//	{"schema":"leet.error/1","error":"bad_request","message":"..."}
//
// An error that is not a QueryError has the code "path_not_found" when a
// file or directory does not exist and "internal" otherwise.
func WriteQueryError(w io.Writer, err error) {
	code := "internal"
	var qerr *QueryError
	switch {
	case errors.As(err, &qerr):
		code = qerr.Code
	case errors.Is(err, fs.ErrNotExist):
		code = "path_not_found"
	}
	_ = encodeJSON(w, map[string]any{
		"schema":  "leet.error/1",
		"error":   code,
		"message": err.Error(),
	}, "")
}

// historyCursor is where a page of history rows ended, for the call that
// continues after it, with the define_metric rules and the highest step
// seen before that point.
type historyCursor struct {
	Version int         `json:"v"`
	Offset  int64       `json:"o"`
	RunID   string      `json:"f"`
	Size    int64       `json:"n"`
	Metrics []metricDef `json:"m"`
	MaxStep int64       `json:"t"`
}

// stale reports whether the cursor is from another run than runID or from
// a file that was larger than size. A cursor issued before the run wrote
// its ID fits any run.
func (c historyCursor) stale(runID string, size int64) bool {
	return (c.RunID != "" && c.RunID != runID) || c.Size > size
}

// metricDef is a define_metric rule: the step metric of a key or of a glob.
type metricDef struct {
	Name string `json:"n,omitempty"`
	Glob string `json:"g,omitempty"`
	Step string `json:"s"`
}

func encodeCursor(c any) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor decodes a cursor into c, a pointer to a cursor struct.
func decodeCursor(s string, c any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(b, c)
	}
	if err != nil {
		return badRequest("after: not a cursor from a previous call")
	}
	return nil
}

// WandbDir returns the wandb directory of dir: its .wandb or wandb
// subdirectory, as wandb.init writes it, when that holds run directories
// and dir holds none, else dir itself.
func WandbDir(dir string) string {
	if dir == "" {
		return dir
	}
	for _, d := range []string{dir, filepath.Join(dir, ".wandb"), filepath.Join(dir, "wandb")} {
		if HasRuns(d) {
			return d
		}
	}
	return dir
}

// HasRuns reports whether dir holds run directories.
func HasRuns(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return e.IsDir() && !parseRunDirTimestamp(e.Name()).IsZero()
	})
}

// QueryRunFile returns the one .wandb file a query names: runFile when
// given, else wandbDir itself when it is a file, else the .wandb file of
// the run directory wandbDir names, else "". A wandbDir that is neither a
// directory nor a regular .wandb file is a bad_request error.
func QueryRunFile(wandbDir, runFile string) (string, error) {
	if runFile != "" {
		return runFile, nil
	}
	if info, err := os.Stat(wandbDir); err == nil && !info.IsDir() {
		if !info.Mode().IsRegular() || filepath.Ext(wandbDir) != ".wandb" {
			return "", badRequest("not a .wandb file: %s", wandbDir)
		}
		return wandbDir, nil
	}
	if id := extractRunID(filepath.Base(wandbDir)); id != "" {
		return filepath.Join(wandbDir, "run-"+id+".wandb"), nil
	}
	return "", nil
}

// resolveQueryRun returns the .wandb file a query reads: the one
// QueryRunFile names, else the run in wandbDir that run names by its
// directory, its ID or its display name, else the newest run in wandbDir.
func resolveQueryRun(wandbDir, runFile, run string) (string, error) {
	runFile, err := QueryRunFile(wandbDir, runFile)
	if err != nil {
		return "", err
	}
	if runFile != "" {
		if run != "" {
			return "", badRequest("run cannot be used with a run's path")
		}
		return runFile, nil
	}

	runKeys, err := scanWandbRunDirs(wandbDir)
	if err != nil {
		return "", err
	}
	runKeys = slices.DeleteFunc(runKeys, func(key string) bool {
		return runWandbFile(wandbDir, key) == ""
	})

	if run == "" {
		if len(runKeys) > 0 {
			return runWandbFile(wandbDir, runKeys[0]), nil
		}
		path, err := resolveWandbFile("", wandbDir)
		if err != nil {
			return "", &QueryError{
				Code:    "run_not_found",
				Message: fmt.Sprintf("no runs in %q", wandbDir),
			}
		}
		return path, nil
	}

	for _, key := range runKeys {
		if key == run || extractRunID(key) == run {
			return runWandbFile(wandbDir, key), nil
		}
	}
	return runNamed(wandbDir, runKeys, run)
}

// runNamed returns the .wandb file of the one run among runKeys whose
// display name is name.
func runNamed(wandbDir string, runKeys []string, name string) (string, error) {
	var named []string
	for _, key := range runKeys {
		if readRunRecord(runWandbFile(wandbDir, key)).GetDisplayName() == name {
			named = append(named, key)
		}
	}
	switch len(named) {
	case 0:
		return "", &QueryError{
			Code:    "run_not_found",
			Message: fmt.Sprintf("no run %q in %q", name, wandbDir),
		}
	case 1:
		return runWandbFile(wandbDir, named[0]), nil
	}
	ids := make([]string, len(named))
	for i, key := range named {
		ids[i] = extractRunID(key)
	}
	return "", badRequest("%d runs are named %q: name one by ID: %s",
		len(named), name, strings.Join(ids, ", "))
}

// readRunRecord returns the run record among the first maxRecordsToScan
// records of a .wandb file, or nil.
func readRunRecord(path string) *spb.RunRecord {
	reader, err := transactionlog.OpenReader(path, observability.NewNoOpLogger())
	if err != nil {
		return nil
	}
	defer reader.Close()

	for range maxRecordsToScan {
		record, err := reader.Read()
		if err != nil {
			return nil
		}
		if run := record.GetRun(); run != nil {
			return run
		}
	}
	return nil
}

// queryTailBytes is how far from the end of a .wandb file readRunTail
// starts reading: 64 LevelDB blocks.
const queryTailBytes = 64 * 32 * 1024

// queryHeadBytes is how far into a .wandb file readHeadConfig reads:
// 4 LevelDB blocks.
const queryHeadBytes = 4 * 32 * 1024

// readHeadConfig returns the config updates among the records in the first
// queryHeadBytes of a .wandb file, where a run that sets its config right
// after wandb.init writes them.
func readHeadConfig(path string) []*spb.ConfigItem {
	reader, err := transactionlog.OpenReader(path, observability.NewNoOpLogger())
	if err != nil {
		return nil
	}
	defer reader.Close()

	var items []*spb.ConfigItem
	for reader.NextRecordOffset() < queryHeadBytes {
		record, err := reader.Read()
		if err != nil {
			break
		}
		items = append(items, record.GetConfig().GetUpdate()...)
	}
	return items
}

// runTail is what the last records of a .wandb file say about a run.
type runTail struct {
	exit *spb.RunExitRecord
	// step is the higher of the highest history step and the summary's
	// _step, or -1.
	step int64
	// summary holds the summary values updated within the tail by top-level
	// key, nested values assembled as wandb leet inspect --summary shows
	// them, or is nil when no summary record was read.
	summary map[string]any
	// config holds the config updates within the tail.
	config []*spb.ConfigItem
}

// readRunTail reads the records in the last queryTailBytes of a .wandb file
// of the given size, or all of a shorter file, leaving out a record that
// started before the tail.
func readRunTail(path string, size int64) runTail {
	tail := runTail{step: -1}
	reader, err := transactionlog.OpenReader(path, observability.NewNoOpLogger())
	if err != nil {
		return tail
	}
	defer reader.Close()

	if start := (size - queryTailBytes) &^ (32*1024 - 1); start > 0 {
		if err := reader.SeekRecord(start); err != nil {
			return tail
		}
	}
	var summary *runsummary.RunSummary
	for {
		record, err := readRecord(reader)
		if errors.Is(err, errCorruptSkipped) {
			continue
		}
		if err != nil {
			break
		}
		summary = tail.add(record, summary)
	}
	if summary != nil {
		tail.summary = summary.ToNestedMaps()
		if step, ok := tail.summary["_step"].(int64); ok {
			tail.step = max(tail.step, step)
		}
	}
	return tail
}

// add records what one record of the tail says: the exit, a history step,
// or a summary update, which it applies to summary, creating it for the
// first one, and returns.
func (t *runTail) add(
	record *spb.Record,
	summary *runsummary.RunSummary,
) *runsummary.RunSummary {
	switch rec := record.RecordType.(type) {
	case *spb.Record_Exit:
		t.exit = rec.Exit
	case *spb.Record_History:
		if step, ok := historyStep(rec.History); ok {
			t.step = max(t.step, step)
		}
	case *spb.Record_Config:
		t.config = append(t.config, rec.Config.GetUpdate()...)
	case *spb.Record_Summary:
		if summary == nil {
			summary = runsummary.New()
		}
		updates, _ := runsummary.FromProto(rec.Summary)
		updates.Apply(summary)
	}
	return summary
}

// querySource returns the source field of a query object for a local run.
func querySource(path, entity, project, runID string) map[string]any {
	return map[string]any{
		"kind":    "local",
		"path":    path,
		"url":     nil,
		"entity":  orNil(entity),
		"project": orNil(project),
		"run_id":  orNil(runID),
	}
}

// parseSince parses a --since value: an RFC 3339 time, or a duration such
// as 10m for the caller to anchor.
func parseSince(s string) (time.Time, time.Duration, error) {
	if s == "" {
		return time.Time{}, 0, nil
	}
	if at, err := time.Parse(time.RFC3339, s); err == nil {
		return at, 0, nil
	}
	ago, err := time.ParseDuration(s)
	if err != nil || ago <= 0 {
		return time.Time{}, 0,
			badRequest("since must be an RFC 3339 time or a duration such as 10m")
	}
	return time.Time{}, ago, nil
}

// matchKey reports whether key matches pattern: the key itself, or a glob
// with * and ? anchored at both ends. A glob never matches an internal key
// starting with "_".
func matchKey(pattern, key string) bool {
	if !strings.ContainsAny(pattern, "*?") {
		return pattern == key
	}
	return !strings.HasPrefix(key, "_") && wildcardMatch(pattern, key)
}

// unmatchedKeyWarnings returns a warning for every pattern that matches
// none of the keys.
func unmatchedKeyWarnings(patterns, keys []string) []string {
	warnings := []string{}
	for _, pattern := range patterns {
		if !slices.ContainsFunc(keys, func(key string) bool { return matchKey(pattern, key) }) {
			warnings = append(warnings, fmt.Sprintf("no key matches %q", pattern))
		}
	}
	return warnings
}
