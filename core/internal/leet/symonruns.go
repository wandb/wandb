package leet

import (
	"fmt"
	"os"
	"path/filepath"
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
		dir := filepath.Dir(run.Path)
		age := "-"
		if !run.Since.IsZero() {
			age = formatUptime(max(time.Since(run.Since), 0))
		}
		line := fmt.Sprintf("%-36s  up %-7s  tree %-6d  CPU %5.0f%%  MEM %8s  %s",
			truncateValue(sanitizeRecordSummary(filepath.Base(dir)), 36),
			age, run.TreePID, run.CPUPercent, formatBytesBinary(float64(run.RSS)),
			abbreviateHome(filepath.Dir(dir)),
		)
		line = truncateValue(line, contentW)
		if p.runs.Active && i-start == p.runs.CurrentLine() {
			lines = append(lines, runOverviewSidebarHighlightedItem.Width(contentW).Render(line))
		} else {
			lines = append(lines, runOverviewSidebarValueStyle.Render(line))
		}
	}
	return symonContainerStyle.Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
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
