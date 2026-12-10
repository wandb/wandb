package leet

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runmetric"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// LevelDBHistorySource handles reading records from a W&B LevelDB-style transaction log (.wandb file).
type LevelDBHistorySource struct {
	mu sync.Mutex

	runPath string

	// store is a W&B LevelDB-style transaction log that may be actively written.
	store *LiveStore
	// metricHandler accumulates define_metric records to resolve custom
	// x-axes. Definitions apply only to later history records.
	metricHandler *runmetric.MetricHandler
	// exitSeen is true if the exit record has been seen.
	exitSeen bool
	// exitCode is the exit code of the run if the exit record has been seen.
	exitCode int32
	// fileCompleteEmitted is true after the terminal FileCompleteMsg has been emitted.
	fileCompleteEmitted bool
}

func NewLevelDBHistorySource(
	runPath string,
	logger *observability.CoreLogger,
) (*LevelDBHistorySource, error) {
	store, err := NewLiveStore(runPath, logger)
	if err != nil {
		return nil, err
	}
	return &LevelDBHistorySource{
		runPath:       runPath,
		store:         store,
		metricHandler: runmetric.New(),
	}, nil
}

// InitializeLevelDBHistorySource returns a tea.Cmd that initializes a
// LevelDBHistorySource for the given run path.
func InitializeLevelDBHistorySource(
	runPath string,
	logger *observability.CoreLogger,
) tea.Cmd {
	return func() tea.Msg {
		source, err := NewLevelDBHistorySource(runPath, logger)
		if err != nil {
			return ErrorMsg{
				Err: fmt.Errorf(
					"leveldbhistory: failed to create live store: %v",
					err,
				),
			}
		}

		return InitMsg{Source: source}
	}
}

// Read implements HistorySource.Read.
func (hs *LevelDBHistorySource) Read(
	chunkSize int,
	maxTimePerChunk time.Duration,
) (tea.Msg, error) {
	hs.mu.Lock()
	defer hs.mu.Unlock()

	if hs.store == nil {
		return ChunkedBatchMsg{
			Msgs:    []tea.Msg{},
			HasMore: false,
		}, nil
	}
	if hs.exitSeen && hs.fileCompleteEmitted {
		return ChunkedBatchMsg{
			Msgs:    []tea.Msg{},
			HasMore: false,
		}, io.EOF
	}

	var msgs []tea.Msg
	history := historyAccumulator{metricHandler: hs.metricHandler}
	var summaries []SummaryMsg
	scannedCount := 0
	startTime := time.Now()
	var err error

	for scannedCount < chunkSize && time.Since(startTime) < maxTimePerChunk {
		record, readErr := hs.store.Read()
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if hs.exitSeen {
					err = io.EOF
				} else {
					err = nil
				}
			} else {
				err = readErr
			}
			break
		}
		if record == nil {
			continue
		}
		scannedCount++

		// Handle exit record first to avoid double FileComplete.
		if exit, ok := record.RecordType.(*spb.Record_Exit); ok && exit.Exit != nil {
			hs.exitSeen = true
			hs.exitCode = exit.Exit.GetExitCode()
			break
		}

		if h, ok := record.RecordType.(*spb.Record_History); ok {
			history.addRecord(hs.runPath, h.History)
			continue
		}

		if msg := hs.recordToMsg(record); msg != nil {
			switch m := msg.(type) {
			case SummaryMsg:
				summaries = append(summaries, m)
			default:
				msgs = append(msgs, msg)
			}
		}
	}

	if msg, ok := history.toMsg(hs.runPath); ok {
		msgs = append(msgs, msg)
	}
	if len(summaries) > 0 {
		msgs = append(msgs, concatenateSummary(summaries, hs.runPath))
	}

	if hs.exitSeen && !hs.fileCompleteEmitted {
		msgs = append(msgs, FileCompleteMsg{ExitCode: hs.exitCode})
		hs.fileCompleteEmitted = true
	}

	// Determine if there's more to read,
	// i.e. whether we have records and didn't hit EOF, there might be more.
	hasMore := !hs.exitSeen && scannedCount > 0

	return ChunkedBatchMsg{
		Msgs:     msgs,
		HasMore:  hasMore,
		Progress: scannedCount,
	}, err
}

// recordToMsg converts a record to the appropriate message type.
func (hs *LevelDBHistorySource) recordToMsg(record *spb.Record) tea.Msg {
	switch rec := record.RecordType.(type) {
	case *spb.Record_Run:
		return runMsgFromRecord(hs.runPath, rec.Run)
	case *spb.Record_Metric:
		_ = hs.metricHandler.ProcessRecord(rec.Metric)
		return nil
	case *spb.Record_Stats:
		return ParseStats(hs.runPath, rec.Stats)
	case *spb.Record_Summary:
		return SummaryMsg{RunPath: hs.runPath, Summary: []*spb.SummaryRecord{rec.Summary}}
	case *spb.Record_Environment:
		return SystemInfoMsg{RunPath: hs.runPath, Record: rec.Environment}
	case *spb.Record_OutputRaw, *spb.Record_OutputLogger:
		return consoleLogMsg(hs.runPath, record)
	default:
		return nil
	}
}

// consoleLogMsg returns the console text of an output_raw record, terminal
// output, or of an output_logger record, the lines written with
// run.write_logs or by a captured logger.
func consoleLogMsg(runPath string, record *spb.Record) ConsoleLogMsg {
	if logger := record.GetOutputLogger(); logger != nil {
		return ConsoleLogMsg{RunPath: runPath, Text: logger.GetLine(), Logger: true}
	}
	msg, _ := parseOutputRaw(runPath, record.GetOutputRaw()).(ConsoleLogMsg)
	return msg
}

func runMsgFromRecord(runPath string, run *spb.RunRecord) RunMsg {
	msg := RunMsg{
		RunPath:     runPath,
		ID:          run.GetRunId(),
		Entity:      run.GetEntity(),
		DisplayName: run.GetDisplayName(),
		Project:     run.GetProject(),
		Notes:       run.GetNotes(),
		Tags:        slices.Clone(run.GetTags()),
		Config:      run.GetConfig(),
		Telemetry:   run.GetTelemetry(),
	}
	if ts := run.GetStartTime(); ts != nil {
		msg.StartTime = ts.AsTime()
	}
	return msg
}

func (hs *LevelDBHistorySource) NextLiveReadCmd(
	readCmd tea.Cmd,
	hasMore bool,
) tea.Cmd {
	if hasMore {
		return readCmd
	}

	return nil
}

func (hs *LevelDBHistorySource) Close() {
	hs.mu.Lock()
	defer hs.mu.Unlock()

	if hs.store != nil {
		hs.store.Close()
		hs.store = nil
	}
}

// historyAccumulator merges a chunk's history records into per-metric series.
type historyAccumulator struct {
	// metricHandler resolves custom x-axes and must be non-nil.
	metricHandler *runmetric.MetricHandler

	metrics   map[string]MetricData
	media     map[string][]MediaPoint
	stepTimes MetricData

	// values holds one record's numeric items and is reused across records.
	values map[string]float64
}

func (acc *historyAccumulator) addRecord(runPath string, history *spb.HistoryRecord) {
	if history == nil {
		return
	}

	if acc.values == nil {
		acc.values = make(map[string]float64)
	}
	s, _ := historyRowValues(history, acc.values)
	step := int(s)

	var mediaFieldsByKey map[string]map[string]string
	media := historyMediaKeys(history)
	for _, item := range history.GetItem() {
		mediaKey, field, ok := historyMediaField(item, media)
		if !ok {
			continue
		}
		if mediaFieldsByKey == nil {
			mediaFieldsByKey = make(map[string]map[string]string)
		}
		fields := mediaFieldsByKey[mediaKey]
		if fields == nil {
			fields = make(map[string]string)
			mediaFieldsByKey[mediaKey] = fields
		}
		fields[field] = historyItemString(item)
	}

	if ts, ok := acc.values["_timestamp"]; ok {
		acc.stepTimes.X = append(acc.stepTimes.X, float64(step))
		acc.stepTimes.Y = append(acc.stepTimes.Y, ts)
	}

	for key, val := range acc.values {
		// Internal keys get no chart but may serve as an x-axis (e.g. _runtime).
		if strings.HasPrefix(key, "_") {
			continue
		}
		x, xAxisMetric := float64(step), acc.metricHandler.StepMetric(key)
		switch xAxisMetric {
		case "", "_step":
			xAxisMetric = ""
		default:
			// Rows without a finite x value are not plotted, as in the UI.
			sx, ok := acc.values[xAxisMetric]
			if !ok || !isFinite(sx) {
				continue
			}
			x = sx
		}
		if acc.metrics == nil {
			acc.metrics = make(map[string]MetricData)
		}
		md := acc.metrics[key]
		// One x-axis per metric, as on its chart: a custom axis replaces
		// step-axis points, and rows on any other axis are skipped.
		if md.XAxisMetric != xAxisMetric {
			if md.XAxisMetric != "" {
				continue
			}
			md = MetricData{XAxisMetric: xAxisMetric}
		}
		md.X = append(md.X, x)
		md.Y = append(md.Y, val)
		acc.metrics[key] = md
	}

	for key, points := range parseHistoryMedia(runPath, step, mediaFieldsByKey) {
		if acc.media == nil {
			acc.media = make(map[string][]MediaPoint)
		}
		acc.media[key] = append(acc.media[key], points...)
	}
}

func (acc *historyAccumulator) toMsg(runPath string) (HistoryMsg, bool) {
	if len(acc.metrics) == 0 && len(acc.media) == 0 {
		return HistoryMsg{}, false
	}
	return HistoryMsg{
		RunPath:   runPath,
		Metrics:   acc.metrics,
		Media:     acc.media,
		StepTimes: acc.stepTimes,
	}, true
}

// historyRowValues clears values and fills it with the record's numeric
// items by key, including internal keys such as _runtime and leaving out
// the fields of media values. It returns the record's step, or false when
// the record has none.
func historyRowValues(history *spb.HistoryRecord, values map[string]float64) (int64, bool) {
	clear(values)
	media := historyMediaKeys(history)
	for _, item := range history.GetItem() {
		if item == nil {
			continue
		}
		if _, _, ok := historyMediaField(item, media); ok {
			continue
		}
		key := historyItemKey(item)
		if key == "" {
			continue
		}
		if val, ok := historyItemFloat(item); ok {
			values[key] = val
		}
	}
	return historyStep(history)
}

// historyItemKey returns the dotted nested key, or the flat key when there is none.
func historyItemKey(item *spb.HistoryItem) string {
	if key := strings.Join(item.GetNestedKey(), "."); key != "" {
		return key
	}
	return item.GetKey()
}

// ParseHistory extracts metrics and media from a history record.
//
// metricHandler resolves custom x-axes and must be non-nil.
func ParseHistory(
	runPath string,
	history *spb.HistoryRecord,
	metricHandler *runmetric.MetricHandler,
) tea.Msg {
	acc := historyAccumulator{metricHandler: metricHandler}
	acc.addRecord(runPath, history)
	msg, ok := acc.toMsg(runPath)
	if !ok {
		return nil
	}
	return msg
}

func trimJSONString(v string) string {
	if v == "" {
		return ""
	}
	if unquoted, err := strconv.Unquote(v); err == nil {
		return unquoted
	}
	return v
}

// parseHistoryMedia builds media series from the per-key media fields of a
// history record.
func parseHistoryMedia(
	runPath string,
	step int,
	mediaFieldsByKey map[string]map[string]string,
) map[string][]MediaPoint {
	if len(mediaFieldsByKey) == 0 {
		return nil
	}
	media := make(map[string][]MediaPoint)
	for mediaKey, fields := range mediaFieldsByKey {
		switch fields["_type"] {
		case "image-file":
			relPath := fields["path"]
			if relPath == "" {
				continue
			}
			media[mediaKey] = append(media[mediaKey], MediaPoint{
				X:            float64(step),
				FilePath:     resolveMediaPath(runPath, relPath),
				RelativePath: relPath,
				Caption:      fields["caption"],
				Format:       fields["format"],
				Width:        parseHistoryInt(fields["width"]),
				Height:       parseHistoryInt(fields["height"]),
				SHA256:       fields["sha256"],
			})
		case "images/separated":
			// A list of wandb.Image logged under one key: fan each image
			// out into its own "key[i]" series so every image gets a tile.
			captions := parseJSONStringArray(fields["captions"])
			for i, relPath := range parseJSONStringArray(fields["filenames"]) {
				if relPath == "" {
					continue
				}
				point := MediaPoint{
					X:            float64(step),
					FilePath:     resolveMediaPath(runPath, relPath),
					RelativePath: relPath,
					Format:       fields["format"],
					Width:        parseHistoryInt(fields["width"]),
					Height:       parseHistoryInt(fields["height"]),
				}
				if i < len(captions) {
					point.Caption = captions[i]
				}
				indexedKey := fmt.Sprintf("%s[%d]", mediaKey, i)
				media[indexedKey] = append(media[indexedKey], point)
			}
		}
	}
	return media
}

// parseJSONStringArray decodes a JSON array of strings, returning nil on
// malformed input.
func parseJSONStringArray(v string) []string {
	var out []string
	if json.Unmarshal([]byte(v), &out) != nil {
		return nil
	}
	return out
}

func parseHistoryInt(v string) int {
	i, err := strconv.Atoi(v)
	if err == nil {
		return i
	}
	return 0
}

// historyMediaKeys returns the keys of the record's media values: the
// nested keys that hold a _type field.
func historyMediaKeys(history *spb.HistoryRecord) map[string]bool {
	var keys map[string]bool
	for _, item := range history.GetItem() {
		parts := item.GetNestedKey()
		if len(parts) < 2 || parts[len(parts)-1] != "_type" {
			continue
		}
		if keys == nil {
			keys = make(map[string]bool)
		}
		keys[strings.Join(parts[:len(parts)-1], ".")] = true
	}
	return keys
}

// historyMediaField returns the key of the media value among media that
// item is a field of, and the field. A nested value such as {"count": 3}
// under a key that holds no media is a metric.
func historyMediaField(
	item *spb.HistoryItem,
	media map[string]bool,
) (mediaKey, field string, ok bool) {
	parts := item.GetNestedKey()
	if len(parts) < 2 {
		return "", "", false
	}
	field = parts[len(parts)-1]
	switch field {
	case "_type", "path", "caption", "format", "width", "height", "sha256", "size",
		"count", "filenames", "captions":
	default:
		return "", "", false
	}
	mediaKey = strings.Join(parts[:len(parts)-1], ".")
	if !media[mediaKey] {
		return "", "", false
	}
	return mediaKey, field, true
}

// ParseStats extracts metrics from a stats record.
func ParseStats(runPath string, stats *spb.StatsRecord) tea.Msg {
	if stats == nil {
		return nil
	}

	metrics := make(map[string]float64, len(stats.Item))
	var timestamp int64

	if stats.Timestamp != nil {
		timestamp = stats.Timestamp.Seconds
	}

	for _, item := range stats.Item {
		if item == nil {
			continue
		}

		v := item.ValueJson
		if n := len(v); n >= 2 && v[0] == '"' && v[n-1] == '"' {
			v = v[1 : n-1]
		}
		if value, err := strconv.ParseFloat(v, 64); err == nil {
			metrics[item.Key] = value
		}
	}

	if len(metrics) > 0 {
		return StatsMsg{RunPath: runPath, Timestamp: timestamp, Metrics: metrics}
	}
	return nil
}

// parseOutputRaw extracts a ConsoleLogMsg from an OutputRawRecord.
func parseOutputRaw(runPath string, rec *spb.OutputRawRecord) tea.Msg {
	if rec == nil {
		return nil
	}

	var ts time.Time
	if rec.Timestamp != nil {
		ts = time.Unix(rec.Timestamp.Seconds, int64(rec.Timestamp.Nanos))
	}

	return ConsoleLogMsg{
		RunPath:  runPath,
		Text:     rec.Line,
		IsStderr: rec.OutputType == spb.OutputRawRecord_STDERR,
		Time:     ts,
	}
}
