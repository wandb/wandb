package leet

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

const (
	symonRunsHeader      = "Runs"
	symonRunsHeaderLines = 1

	// symonRunsPaneMinHeight is the header and one run.
	symonRunsPaneMinHeight = symonRunsHeaderLines + 1

	// symonRunsPaneDefaultRows caps how many runs the pane shows before it
	// pages, unless the user drags it taller.
	symonRunsPaneDefaultRows = 6
)

// symonRunsPane lists the W&B runs live on this machine below the charts.
type symonRunsPane struct {
	visible bool
	runs    PagedList[SymonRun]
}

func (p *symonRunsPane) setRuns(runs []SymonRun) {
	p.runs.Items = runs
	p.runs.FilteredItems = runs
	p.runs.SetItemsPerPage(p.runs.ItemsPerPage())
}

// defaultHeight is the pane height without a drag override: the header
// plus one row per run, up to symonRunsPaneDefaultRows.
func (p *symonRunsPane) defaultHeight() int {
	return symonRunsHeaderLines + min(len(p.runs.Items), symonRunsPaneDefaultRows)
}

// View renders the header and the current page of runs, highlighting the
// cursor row while the pane has focus.
func (p *symonRunsPane) View(width, height int) string {
	contentW := max(width-ContentPaddingCols, 0)
	rows := max(height-symonRunsHeaderLines, 0)
	p.runs.SetItemsPerPage(rows)

	title := consoleLogsPaneHeaderStyle.Render(symonRunsHeader)
	start, end := p.runs.PageBounds()
	navInfo := fmt.Sprintf(" [%d-%d of %d]", start+1, end, len(p.runs.Items))
	lines := []string{title + navInfoStyle.Render(navInfo)}

	for i := start; i < end; i++ {
		run := p.runs.FilteredItems[i]
		line := run.row(contentW)
		if p.runs.Active && i-start == p.runs.CurrentLine() {
			lines = append(lines, runOverviewSidebarHighlightedItem.Width(contentW).Render(line))
		} else {
			lines = append(lines, runOverviewSidebarValueStyle.Render(line))
		}
	}
	return symonContainerStyle.Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
}

// Keep the name, step and metric together even when the terminal is too
// narrow to show the project and process tree.
func (run *SymonRun) row(width int) string {
	age := "-"
	if !run.Since.IsZero() {
		age = formatUptime(max(time.Since(run.Since), 0))
	}
	cost := fmt.Sprintf("tree %-6d  CPU %4.0f%%  MEM %7s  up %s",
		run.TreePID, run.CPUPercent, formatBytesBinary(float64(run.RSS)), age)
	p := run.progress
	if p == nil {
		dir := filepath.Dir(run.Path)
		name := truncateValue(sanitizeRecordSummary(filepath.Base(dir)), 36)
		line := fmt.Sprintf("%-36s  %s  %s", name, cost, abbreviateHome(filepath.Dir(dir)))
		return truncateValue(line, width)
	}
	name := cmp.Or(p.Name, strings.TrimSuffix(filepath.Base(run.Path), ".wandb"))
	progress := "no history yet"
	switch {
	case p.Finished:
		progress = "finished"
	case p.Step >= 0:
		progress = fmt.Sprintf("step %-7d %5.1f/s", p.Step, p.StepRate)
	}
	metric := ""
	if n := len(p.Values); n > 0 {
		metric = fmt.Sprintf("%-12s %7s %s", truncateValue(sanitizeRecordSummary(p.Metric), 12),
			formatSigFigs(p.Values[n-1], 4), sparkline(p.Values))
	}
	line := fmt.Sprintf("%-20s  %-20s  %-33s  %-12s  %s",
		truncateValue(sanitizeRecordSummary(name), 20), progress, metric,
		truncateValue(sanitizeRecordSummary(p.Project), 12), cost)
	return truncateValue(line, width)
}

// sparkline maps the finite values in the visible window onto eight levels.
func sparkline(values []float64) string {
	lo, hi := slices.Min(values), slices.Max(values)
	// Opposite-sign finite extremes can overflow when subtracted.
	scale := 1.0
	if math.IsInf(hi-lo, 1) {
		scale = 0.5
	}
	var b strings.Builder
	for _, value := range values {
		level := 0
		if hi > lo {
			fraction := (value*scale - lo*scale) / (hi*scale - lo*scale)
			level = clamp(int(fraction*8), 0, 7)
		}
		b.WriteRune('▁' + rune(level))
	}
	return b.String()
}

// selectAt moves the cursor to the run rendered at the given row of the
// pane, if there is one.
func (p *symonRunsPane) selectAt(row int) {
	p.runs.SetPageAndLine(p.runs.CurrentPage(), row-symonRunsHeaderLines)
}

// abbreviateHome shortens a path under the home directory to ~/...
func abbreviateHome(path string) string {
	path = singleLineText(path)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	rest, ok := strings.CutPrefix(path, home)
	if ok && (rest == "" || strings.HasPrefix(rest, string(filepath.Separator))) {
		return "~" + rest
	}
	return path
}
