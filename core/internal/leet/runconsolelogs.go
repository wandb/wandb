package leet

import (
	"sort"
	"strings"
	"time"

	"github.com/wandb/wandb/core/internal/terminalemulator"
)

// Console log assembly constants.
const (
	// maxConsoleTermLines is the terminal emulator window size.
	//
	// This bounds memory for cursor-addressable output. Lines that scroll
	// out of the terminal window are preserved in the assembled slice.
	maxConsoleTermLines = 64

	// maxConsoleLineLength is the maximum rune length per assembled line.
	maxConsoleLineLength = 4096

	// consoleTimestampFormat is the display format for timestamps.
	//
	// Adapted from the structured format used by the filestreamWriter
	// (rfc3339Micro), but shortened for compact TUI display.
	consoleTimestampFormat = "15:04:05"
)

// ConsoleLogLine is an assembled, display-ready line of console output.
type ConsoleLogLine struct {
	Timestamp time.Time
	Content   string
	IsStderr  bool

	// Logger marks a line written with run.write_logs or by a captured
	// logger, which is complete once written.
	Logger bool
}

// RunConsoleLogs assembles raw output_raw records into display-ready lines.
//
// Raw terminal output may contain ANSI escape codes, partial lines, and
// carriage returns. This mirrors the approach used by the
// runconsolelogs.Sender in the core library: each stream (stdout/stderr)
// gets its own [terminalemulator.Terminal] that correctly handles cursor
// movements, overwrites, and newline assembly.
//
// Like [RunOverview], this is a data-model component; the [ConsoleLogsPane]
// handles presentation.
type RunConsoleLogs struct {
	stdoutTerm *terminalemulator.Terminal
	stderrTerm *terminalemulator.Terminal

	// currentTimestamp is set before each Write call so that newly
	// created lines inherit the record's proto timestamp.
	currentTimestamp time.Time

	// lines is the assembled, ordered log output. Lines from both
	// streams are interleaved in arrival order.
	lines []ConsoleLogLine

	// items mirrors lines in the KeyValuePair shape expected by ConsoleLogsPane.
	// It is updated incrementally so View does not need to reformat every line on
	// every render.
	items []KeyValuePair

	// dirtyFrom is the first line changed since the pane took an update.
	dirtyFrom int
}

// NewRunConsoleLogs creates an empty console log store with terminal
// emulators for stdout and stderr.
func NewRunConsoleLogs() *RunConsoleLogs {
	cl := &RunConsoleLogs{}

	cl.stdoutTerm = terminalemulator.NewTerminal(
		&consoleLineSupplier{owner: cl, isStderr: false},
		maxConsoleTermLines,
	)
	cl.stderrTerm = terminalemulator.NewTerminal(
		&consoleLineSupplier{owner: cl, isStderr: true},
		maxConsoleTermLines,
	)

	return cl
}

// ProcessRaw feeds a raw output record through the terminal emulator.
//
// The text may contain newlines, ANSI escape codes (e.g. cursor-up),
// and partial lines. The emulator handles all of this and calls back
// into the line supplier to create assembled lines — eliminating the
// extra-newline problem that occurs with naive line splitting.
func (cl *RunConsoleLogs) ProcessRaw(text string, isStderr bool, ts time.Time) {
	cl.currentTimestamp = ts

	if isStderr {
		cl.stderrTerm.Write(text)
	} else {
		cl.stdoutTerm.Write(text)
	}
}

// Process assembles the text of a console message into lines: terminal
// output through the emulator of its stream, logger lines as they are.
// A logger line has no time of its own and takes that of the output
// before it.
func (cl *RunConsoleLogs) Process(msg ConsoleLogMsg) {
	if !msg.Logger {
		cl.ProcessRaw(msg.Text, msg.IsStderr, msg.Time)
		return
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(msg.Text, "\n"), "\n") {
		content := []rune(line)
		idx := cl.appendLine(false)
		cl.lines[idx].Logger = true
		cl.onLineChanged(idx, content[:min(len(content), maxConsoleLineLength)])
	}
}

// Items returns the assembled lines in [KeyValuePair] form.
//
// Callers must treat the returned slice as read-only.
func (cl *RunConsoleLogs) Items() []KeyValuePair {
	if len(cl.items) == len(cl.lines) {
		return cl.items
	}

	// Defensive rebuild for any future code path that
	// mutates lines without going through appendLine/onLineChanged.
	items := make([]KeyValuePair, len(cl.lines))
	for i, line := range cl.lines {
		items[i] = KeyValuePair{
			Key:   line.Timestamp.Format(consoleTimestampFormat),
			Value: line.Content,
		}
	}
	cl.items = items
	return cl.items
}

// takeChanges returns the entries and the first one that needs rematching.
// The owning console pane is the sole consumer of these updates.
func (cl *RunConsoleLogs) takeChanges() ([]KeyValuePair, int) {
	items := cl.Items()
	dirtyFrom := cl.dirtyFrom
	cl.dirtyFrom = len(items)
	return items, dirtyFrom
}

// TimeAt returns when line i was logged.
func (cl *RunConsoleLogs) TimeAt(i int) (time.Time, bool) {
	if i < 0 || i >= len(cl.lines) {
		return time.Time{}, false
	}
	return cl.lines[i].Timestamp, true
}

// IndexNear returns the index of the line logged nearest to t, or -1 when
// there are no lines. Lines are appended in logging order, so their
// timestamps are sorted.
func (cl *RunConsoleLogs) IndexNear(t time.Time) int {
	n := len(cl.lines)
	if n == 0 {
		return -1
	}
	i := sort.Search(n, func(i int) bool { return !cl.lines[i].Timestamp.Before(t) })
	if i == n {
		return n - 1
	}
	if i > 0 && t.Sub(cl.lines[i-1].Timestamp) < cl.lines[i].Timestamp.Sub(t) {
		return i - 1
	}
	return i
}

// appendLine is called by the line supplier when a new terminal line is
// created. Returns the index for future PutChar callbacks.
func (cl *RunConsoleLogs) appendLine(isStderr bool) int {
	idx := len(cl.lines)
	cl.lines = append(cl.lines, ConsoleLogLine{
		Timestamp: cl.currentTimestamp,
		IsStderr:  isStderr,
	})
	cl.items = append(cl.items, KeyValuePair{
		Key: cl.currentTimestamp.Format(consoleTimestampFormat),
	})
	return idx
}

// onLineChanged is called when the terminal emulator modifies a
// character on an existing line via PutChar.
func (cl *RunConsoleLogs) onLineChanged(idx int, content []rune) {
	if idx < 0 || idx >= len(cl.lines) {
		return
	}
	value := strings.TrimRight(string(content), " \t")
	cl.lines[idx].Content = value
	cl.dirtyFrom = min(cl.dirtyFrom, idx)
	if idx < len(cl.items) {
		cl.items[idx].Value = value
	}
}

// ---- Terminal emulator integration ----

// consoleLineSupplier implements [terminalemulator.LineSupplier].
type consoleLineSupplier struct {
	owner    *RunConsoleLogs
	isStderr bool
}

func (s *consoleLineSupplier) NextLine() terminalemulator.Line {
	idx := s.owner.appendLine(s.isStderr)
	return &consoleLine{
		content:  terminalemulator.LineContent{MaxLength: maxConsoleLineLength},
		owner:    s.owner,
		index:    idx,
		isStderr: s.isStderr,
	}
}

// consoleLine implements [terminalemulator.Line] for a single assembled line.
type consoleLine struct {
	content  terminalemulator.LineContent
	owner    *RunConsoleLogs
	index    int
	isStderr bool
}

func (l *consoleLine) PutChar(c rune, offset int) {
	if l.content.PutChar(c, offset) {
		l.owner.onLineChanged(l.index, l.content.Content)
	}
}
