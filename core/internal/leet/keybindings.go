package leet

import (
	tea "charm.land/bubbletea/v2"
)

// KeyBinding defines a key binding for a particular target type.
//
// If Handler is nil, the binding is shown in the help screen but is not dispatched
// through the key map (useful for documentation-only bindings handled by a child
// component or a parent model).
type KeyBinding[T any] struct {
	Keys        []string
	Description string
	Handler     func(*T, tea.KeyPressMsg) tea.Cmd
}

// BindingCategory groups related key bindings (primarily for help display).
type BindingCategory[T any] struct {
	Name     string
	Bindings []KeyBinding[T]
}

// RunKeyBindings returns key bindings relevant to the single-run view.
func RunKeyBindings() []BindingCategory[Run] {
	return []BindingCategory[Run]{
		{
			Name: "General",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"h", "?"},
					Description: "Toggle this help screen",
				},
				{
					Keys:        []string{"q", "ctrl+c"},
					Description: "Quit",
					Handler:     (*Run).handleQuit,
				},
				{
					Keys:        []string{"alt+r"},
					Description: "Restart",
				},
				{
					Keys:        []string{"esc"},
					Description: "Unfocus pane, then back to workspace",
					Handler:     (*Run).handleEscape,
				},
				{
					Keys:        []string{"i"},
					Description: "Inspect the raw records in the run's .wandb file",
				},
			},
		},
		{
			Name: "Panels",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"1"},
					Description: "Toggle metrics grid",
					Handler:     (*Run).handleToggleMetricsGrid,
				},
				{
					Keys:        []string{"["},
					Description: "Toggle left sidebar with run overview",
					Handler:     (*Run).handleToggleLeftSidebar,
				},
				{
					Keys:        []string{"]", "2"},
					Description: "Toggle right sidebar with system metrics",
					Handler:     (*Run).handleToggleRightSidebar,
				},
				{
					Keys:        []string{"3"},
					Description: "Toggle media pane",
					Handler:     (*Run).handleToggleMediaPane,
				},
				{
					Keys:        []string{"4"},
					Description: "Toggle console logs panel",
					Handler:     (*Run).handleToggleConsoleLogsPane,
				},
				{
					Keys:        []string{"drag border/separator"},
					Description: "Resize panes with the mouse",
				},
				{
					Keys:        []string{"0"},
					Description: "Reset pane sizes to defaults",
					Handler:     (*Run).handleResetLayout,
				},
			},
		},
		{
			Name: "Navigation (focused pane)",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"w/s/a/d", "↑/↓/←/→"},
					Description: "Move within focused pane (chart focus on grids, item nav on lists)",
				},
				{
					Keys:        NavKeysFor(NavIntentPageUp),
					Description: "Previous page / previous series page in media",
					Handler:     (*Run).handlePrevPage,
				},
				{
					Keys:        NavKeysFor(NavIntentPageDown),
					Description: "Next page / next series page in media",
					Handler:     (*Run).handleNextPage,
				},
				{
					Keys:        NavKeysFor(NavIntentHome),
					Description: "Jump to first item / first page / scrub to start",
					Handler:     (*Run).handleNavHome,
				},
				{
					Keys:        NavKeysFor(NavIntentEnd),
					Description: "Jump to last item / last page / scrub to end",
					Handler:     (*Run).handleNavEnd,
				},
			},
		},
		{
			Name: "Charts",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"y"},
					Description: "Cycle focused chart mode (log Y / heatmap)",
					Handler:     (*Run).handleCycleFocusedChartMode,
				},
				{
					Keys:        []string{"shift+up", "shift+down"},
					Description: "Scroll the rows of a heatmap chart with more series than fit",
					Handler:     (*Run).handleScrollFocusedChartRows,
				},
				{
					Keys:        []string{"g"},
					Description: "Cycle chart guides (off / dots / horizontal)",
					Handler:     (*Run).handleCycleChartGuides,
				},
				{
					Keys:        []string{"/"},
					Description: "Filter metrics by pattern (console logs when the logs pane is focused)",
					Handler:     (*Run).handleEnterMetricsFilter,
				},
				{
					Keys:        []string{"\\"},
					Description: "Filter system metrics by pattern",
					Handler:     (*Run).handleEnterSystemMetricsFilter,
				},
				{
					Keys:        []string{"ctrl+/", "ctrl+l"},
					Description: "Clear metrics filter (console filter when the logs pane is focused)",
					Handler:     (*Run).handleClearMetricsFilter,
				},
				{
					Keys:        []string{"ctrl+\\"},
					Description: "Clear system metrics filter",
					Handler:     (*Run).handleClearSystemMetricsFilter,
				},
			},
		},
		{
			Name: "Run Overview",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"o"},
					Description: "Filter overview items",
					Handler:     (*Run).handleEnterOverviewFilter,
				},
				{
					Keys:        []string{"ctrl+o"},
					Description: "Clear overview filter",
					Handler:     (*Run).handleClearOverviewFilter,
				},
			},
		},
		{
			Name: "Configuration",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"c"},
					Description: "Set grid columns (focused pane)",
					Handler:     (*Run).handleConfigFocusedCols,
				},
				{
					Keys:        []string{"r"},
					Description: "Set grid rows (focused pane)",
					Handler:     (*Run).handleConfigFocusedRows,
				},
			},
		},

		{
			Name: "Focusable panes (when open)",
			Bindings: []KeyBinding[Run]{
				{
					Keys:        []string{"tab", "shift+tab"},
					Description: "Cycle focus: overview ↔ metrics ↔ media ↔ logs ↔ system",
					Handler:     (*Run).handleSidebarTabNav,
				},
				{
					Keys:        NavKeysFor(NavIntentUp),
					Description: "Item up (list) / chart focus up (grid) / scrub -10 in media (arrow only)",
					Handler:     (*Run).handleSidebarVerticalNav,
				},
				{
					Keys:        NavKeysFor(NavIntentDown),
					Description: "Item down (list) / chart focus down (grid) / scrub +10 in media (arrow only)",
					Handler:     (*Run).handleSidebarVerticalNav,
				},
				{
					Keys:        NavKeysFor(NavIntentLeft),
					Description: "Page prev (list) / chart focus left (grid) / scrub -1 in media (arrow only)",
					Handler:     (*Run).handleSidebarPageNav,
				},
				{
					Keys:        NavKeysFor(NavIntentRight),
					Description: "Page next (list) / chart focus right (grid) / scrub +1 in media (arrow only)",
					Handler:     (*Run).handleSidebarPageNav,
				},
				{
					Keys:        []string{"l"},
					Description: "Link scrubbing: arrow keys scrub all media series in sync (media pane focused)",
				},
				{
					Keys: []string{"l"},
					Description: "Link console logs and charts: the selected line and the chart " +
						"crosshair follow each other (logs pane focused)",
				},
				{
					Keys:        []string{"k"},
					Description: "Toggle media image renderer: ANSI ↔ full-res (media pane focused)",
				},
			},
		},

		mouseCategory[Run](),
	}
}

// WorkspaceKeyBindings returns key bindings relevant to the workspace view.
func WorkspaceKeyBindings() []BindingCategory[Workspace] {
	return []BindingCategory[Workspace]{
		{
			Name: "General",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"h", "?"},
					Description: "Toggle this help screen",
				},
				{
					Keys:        []string{"q", "ctrl+c"},
					Description: "Quit",
					Handler:     (*Workspace).handleQuit,
				},
				{
					Keys:        []string{"alt+r"},
					Description: "Restart LEET",
				},
				{
					Keys:        []string{"esc"},
					Description: "Focus runs list",
					Handler:     (*Workspace).handleFocusRuns,
				},
				{
					Keys:        []string{"enter"},
					Description: "View selected run (when not filtering/configuring)",
				},
			},
		},
		{
			Name: "Panels",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"1"},
					Description: "Toggle metrics grid",
					Handler:     (*Workspace).handleToggleMetricsGrid,
				},
				{
					Keys:        []string{"["},
					Description: "Toggle runs sidebar",
					Handler:     (*Workspace).handleToggleRunsSidebar,
				},
				{
					Keys:        []string{"2"},
					Description: "Toggle system metrics panel",
					Handler:     (*Workspace).handleToggleSystemMetricsPane,
				},
				{
					Keys:        []string{"]"},
					Description: "Toggle run overview sidebar",
					Handler:     (*Workspace).handleToggleOverviewSidebar,
				},
				{
					Keys:        []string{"3"},
					Description: "Toggle media pane",
					Handler:     (*Workspace).handleToggleMediaPane,
				},
				{
					Keys:        []string{"4"},
					Description: "Toggle console logs panel",
					Handler:     (*Workspace).handleToggleConsoleLogsPane,
				},
				{
					Keys:        []string{"drag border/separator"},
					Description: "Resize panes with the mouse",
				},
				{
					Keys:        []string{"0"},
					Description: "Reset pane sizes to defaults",
					Handler:     (*Workspace).handleResetLayout,
				},
			},
		},
		{
			Name: "Navigation (focused pane)",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"w/s/a/d", "↑/↓/←/→"},
					Description: "Move within focused pane (chart focus on grids, item nav on lists)",
				},
				{
					Keys:        NavKeysFor(NavIntentPageUp),
					Description: "Previous page / previous series page in media",
					Handler:     (*Workspace).handlePrevPage,
				},
				{
					Keys:        NavKeysFor(NavIntentPageDown),
					Description: "Next page / next series page in media",
					Handler:     (*Workspace).handleNextPage,
				},
				{
					Keys:        NavKeysFor(NavIntentHome),
					Description: "Jump to first item / first page / scrub to start",
					Handler:     (*Workspace).handleNavHome,
				},
				{
					Keys:        NavKeysFor(NavIntentEnd),
					Description: "Jump to last item / last page / scrub to end",
					Handler:     (*Workspace).handleNavEnd,
				},
			},
		},
		{
			Name: "Runs",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"f"},
					Description: "Filter runs by name / metadata",
					Handler:     (*Workspace).handleEnterRunsFilter,
				},
				{
					Keys:        []string{"ctrl+f"},
					Description: "Clear runs filter",
					Handler:     (*Workspace).handleClearRunsFilter,
				},
			},
		},
		{
			Name: "Charts",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"y"},
					Description: "Cycle focused chart mode (log Y / heatmap)",
					Handler:     (*Workspace).handleCycleFocusedChartMode,
				},
				{
					Keys:        []string{"shift+up", "shift+down"},
					Description: "Scroll the rows of a heatmap chart with more series than fit",
					Handler:     (*Workspace).handleScrollFocusedChartRows,
				},
				{
					Keys:        []string{"g"},
					Description: "Cycle chart guides (off / dots / horizontal)",
					Handler:     (*Workspace).handleCycleChartGuides,
				},
				{
					Keys:        []string{"/"},
					Description: "Filter metrics by pattern (console logs when the logs pane is focused)",
					Handler:     (*Workspace).handleEnterMetricsFilter,
				},
				{
					Keys:        []string{"\\"},
					Description: "Filter system metrics by pattern",
					Handler:     (*Workspace).handleEnterSystemMetricsFilter,
				},
				{
					// TODO: remove ctrl+l.
					Keys:        []string{"ctrl+/", "ctrl+l"},
					Description: "Clear metrics filter (console filter when the logs pane is focused)",
					Handler:     (*Workspace).handleClearMetricsFilter,
				},
				{
					Keys:        []string{"ctrl+\\"},
					Description: "Clear system metrics filter",
					Handler:     (*Workspace).handleClearSystemMetricsFilter,
				},
			},
		},
		{
			Name: "Run Overview",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"o"},
					Description: "Filter overview items",
					Handler:     (*Workspace).handleEnterOverviewFilter,
				},
				{
					Keys:        []string{"ctrl+o"},
					Description: "Clear overview filter",
					Handler:     (*Workspace).handleClearOverviewFilter,
				},
			},
		},
		{
			Name: "Configuration",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"c"},
					Description: "Set grid columns (focused pane)",
					Handler:     (*Workspace).handleConfigFocusedCols,
				},
				{
					Keys:        []string{"r"},
					Description: "Set grid rows (focused pane)",
					Handler:     (*Workspace).handleConfigFocusedRows,
				},
			},
		},
		{
			Name: "Focusable panes (when open)",
			Bindings: []KeyBinding[Workspace]{
				{
					Keys:        []string{"tab", "shift+tab"},
					Description: "Cycle focus: runs ↔ metrics ↔ system ↔ media ↔ logs ↔ overview",
					Handler:     (*Workspace).handleSidebarTabNav,
				},
				{
					Keys:        NavKeysFor(NavIntentUp),
					Description: "Item up (list) / chart focus up (grid) / scrub -10 in media (arrow only)",
					Handler:     (*Workspace).handleRunsVerticalNav,
				},
				{
					Keys:        NavKeysFor(NavIntentDown),
					Description: "Item down (list) / chart focus down (grid) / scrub +10 in media (arrow only)",
					Handler:     (*Workspace).handleRunsVerticalNav,
				},
				{
					Keys:        NavKeysFor(NavIntentLeft),
					Description: "Page prev (list) / chart focus left (grid) / scrub -1 in media (arrow only)",
					Handler:     (*Workspace).handleRunsPageNav,
				},
				{
					Keys:        NavKeysFor(NavIntentRight),
					Description: "Page next (list) / chart focus right (grid) / scrub +1 in media (arrow only)",
					Handler:     (*Workspace).handleRunsPageNav,
				},
				{
					Keys:        []string{"space"},
					Description: "Select/deselect run",
					Handler:     (*Workspace).handleToggleRunSelectedKey,
				},
				{
					Keys:        []string{"p"},
					Description: "Pin/unpin selected run",
					Handler:     (*Workspace).handlePinRunKey,
				},
				{
					Keys:        []string{"ctrl+a"},
					Description: "Select all runs matching the runs filter (y to confirm)",
					Handler:     (*Workspace).handleSelectAllRunsKey,
				},
				{
					Keys:        []string{"x"},
					Description: "Deselect all runs except the pinned one",
					Handler:     (*Workspace).handleDeselectAllRunsKey,
				},
				{
					Keys:        []string{"l"},
					Description: "Link scrubbing: arrow keys scrub all media series in sync (media pane focused)",
				},
				{
					Keys:        []string{"k"},
					Description: "Toggle media image renderer: ANSI ↔ full-res (media pane focused)",
				},
			},
		},

		mouseCategory[Workspace](),
	}
}

// SymonKeyBindings returns key bindings for the standalone system monitor view.
func SymonKeyBindings() []BindingCategory[Symon] {
	return []BindingCategory[Symon]{
		{
			Name: "General",
			Bindings: []KeyBinding[Symon]{
				{
					Keys:        []string{"h", "?"},
					Description: "Toggle this help screen",
				},
				{
					Keys:        []string{"q", "ctrl+c"},
					Description: "Quit",
					Handler:     (*Symon).handleQuit,
				},
				{
					Keys:        []string{"alt+r"},
					Description: "Restart",
				},
			},
		},
		{
			Name: "Panels",
			Bindings: []KeyBinding[Symon]{
				{
					Keys:        []string{"["},
					Description: "Toggle the vitals sidebar",
					Handler:     (*Symon).handleToggleSidebar,
				},
				{
					Keys:        []string{"1"},
					Description: "Toggle the live runs pane",
					Handler:     (*Symon).handleToggleRunsPane,
				},
				{
					Keys:        []string{"t"},
					Description: "Sort the processes by CPU or by memory",
					Handler:     (*Symon).handleToggleProcessSort,
				},
				{
					Keys:        []string{"drag border"},
					Description: "Resize the sidebar or runs pane with the mouse",
				},
				{
					Keys:        []string{"0"},
					Description: "Reset the pane sizes to their defaults",
					Handler:     (*Symon).handleResetLayout,
				},
				{
					Keys:        []string{"f"},
					Description: "Filter the processes by name or PID",
					Handler:     (*Symon).handleEnterProcessFilter,
				},
				{
					Keys:        []string{"ctrl+f"},
					Description: "Clear the processes filter",
					Handler:     (*Symon).handleClearProcessFilter,
				},
			},
		},
		{
			Name: "Navigation",
			Bindings: []KeyBinding[Symon]{
				{
					Keys:        []string{"tab", "shift+tab"},
					Description: "Cycle focus: processes ↔ charts ↔ runs",
					Handler:     (*Symon).handleTab,
				},
				{
					Keys: concatKeys(
						NavKeysFor(NavIntentUp), NavKeysFor(NavIntentDown),
						NavKeysFor(NavIntentLeft), NavKeysFor(NavIntentRight),
					),
					Description: "Move the chart focus, or the cursor of the focused list",
					Handler:     (*Symon).handleGridNav,
				},
				{
					Keys:        NavKeysFor(NavIntentPageUp),
					Description: "Previous page of charts, processes or runs",
					Handler:     (*Symon).handlePrevPage,
				},
				{
					Keys:        NavKeysFor(NavIntentPageDown),
					Description: "Next page of charts, processes or runs",
					Handler:     (*Symon).handleNextPage,
				},
				{
					Keys:        NavKeysFor(NavIntentHome),
					Description: "Jump to the first page",
					Handler:     (*Symon).handleNavHome,
				},
				{
					Keys:        NavKeysFor(NavIntentEnd),
					Description: "Jump to the last page",
					Handler:     (*Symon).handleNavEnd,
				},
			},
		},
		{
			Name: "Charts",
			Bindings: []KeyBinding[Symon]{
				{
					Keys:        []string{"y"},
					Description: "Toggle log Y on focused chart",
					Handler:     (*Symon).handleToggleFocusedChartLogY,
				},
				{
					Keys:        []string{"shift+up", "shift+down"},
					Description: "Scroll the rows of a heatmap chart with more series than fit",
					Handler:     (*Symon).handleScrollFocusedChartRows,
				},
				{
					Keys:        []string{"g"},
					Description: "Cycle chart guides (off / dots / horizontal)",
					Handler:     (*Symon).handleCycleChartGuides,
				},
				{
					Keys:        []string{"\\"},
					Description: "Filter system metrics by pattern",
					Handler:     (*Symon).handleEnterSystemMetricsFilter,
				},
				{
					Keys:        []string{"ctrl+\\"},
					Description: "Clear system metrics filter",
					Handler:     (*Symon).handleClearSystemMetricsFilter,
				},
			},
		},
		{
			Name: "Configuration",
			Bindings: []KeyBinding[Symon]{
				{
					Keys:        []string{"c", "C"},
					Description: "Set grid columns",
					Handler:     (*Symon).handleConfigSystemCols,
				},
				{
					Keys:        []string{"r", "R"},
					Description: "Set grid rows",
					Handler:     (*Symon).handleConfigSystemRows,
				},
			},
		},

		mouseCategory[Symon](),
	}
}

// InspectorKeyBindings returns key bindings for the record inspector view.
func InspectorKeyBindings() []BindingCategory[Inspector] {
	return []BindingCategory[Inspector]{
		{
			Name: "General",
			Bindings: []KeyBinding[Inspector]{
				{
					Keys:        []string{"h", "?"},
					Description: "Toggle this help screen",
				},
				{
					Keys:        []string{"q", "ctrl+c"},
					Description: "Quit",
					Handler:     (*Inspector).handleQuit,
				},
				{
					Keys:        []string{"esc"},
					Description: "Unfocus the detail pane",
					Handler:     (*Inspector).handleEscape,
				},
				{
					Keys:        []string{"drag border"},
					Description: "Resize the panes with the mouse",
				},
				{
					Keys:        []string{"0"},
					Description: "Reset pane sizes to defaults",
					Handler:     (*Inspector).handleResetLayout,
				},
			},
		},
		{
			Name: "Navigation",
			Bindings: []KeyBinding[Inspector]{
				{
					Keys:        []string{"tab", "shift+tab"},
					Description: "Switch focus: record list ↔ record detail",
					Handler:     (*Inspector).handleToggleFocus,
				},
				{
					Keys: concatKeys(
						NavKeysFor(NavIntentUp), NavKeysFor(NavIntentDown)),
					Description: "Previous/next record (list) / scroll (detail)",
					Handler:     (*Inspector).handleVerticalNav,
				},
				{
					Keys: concatKeys(
						NavKeysFor(NavIntentPageUp), NavKeysFor(NavIntentPageDown)),
					Description: "Page up / page down",
					Handler:     (*Inspector).handlePageNav,
				},
				{
					Keys:        NavKeysFor(NavIntentHome),
					Description: "Jump to the first record / top of the detail",
					Handler:     (*Inspector).handleNavHome,
				},
				{
					Keys:        NavKeysFor(NavIntentEnd),
					Description: "Jump to the last record; follows a live run",
					Handler:     (*Inspector).handleNavEnd,
				},
			},
		},
		{
			Name: "Filter",
			Bindings: []KeyBinding[Inspector]{
				{
					Keys:        []string{"/"},
					Description: "Filter records by type or summary",
					Handler:     (*Inspector).handleEnterFilter,
				},
				{
					Keys:        []string{"ctrl+/"},
					Description: "Clear the filter",
					Handler:     (*Inspector).handleClearFilter,
				},
			},
		},
	}
}

// buildKeyMap builds a fast lookup map from key string to handler.
func buildKeyMap[T any](
	categories []BindingCategory[T]) map[string]func(*T, tea.KeyPressMsg) tea.Cmd {
	keyMap := make(map[string]func(*T, tea.KeyPressMsg) tea.Cmd)
	for _, category := range categories {
		for _, binding := range category.Bindings {
			if binding.Handler == nil {
				continue
			}
			handler := recordFeatureUsage(binding.Handler)
			for _, key := range binding.Keys {
				keyMap[normalizeKey(key)] = handler
			}
		}
	}
	return keyMap
}

// normalizeKey normalizes Bubble Tea's KeyPressMsg into a stable key used by our maps.
//
// Bubble Tea has historically reported space as " " in some situations; we want a
// help-friendly, explicit key name.
func normalizeKey(key string) string {
	switch key {
	case " ":
		return "space"
	case "alt+esc", "shift+esc", "ctrl+esc":
		// The terminal decoder coalesces a fast Esc-Esc mash into a single
		// alt+esc; any modified Esc still means Esc.
		return "esc"
	}
	return key
}

// chartRowScrollDelta maps the heatmap row-scroll keys to a row delta.
func chartRowScrollDelta(msg tea.KeyPressMsg) int {
	if msg.String() == "shift+up" {
		return -1
	}
	return 1
}

func mouseCategory[T any]() BindingCategory[T] {
	return BindingCategory[T]{
		Name: "Mouse",
		Bindings: []KeyBinding[T]{
			{
				Keys:        []string{"wheel"},
				Description: "Zoom in/out on focused chart",
			},
			{
				Keys:        []string{"right-click+drag"},
				Description: "Inspect: show (x, y) at nearest point on a chart",
			},
			{
				Keys:        []string{"alt+right-click+drag"},
				Description: "Inspect all visible charts in sync",
			},
			{
				Keys:        []string{"shift+drag"},
				Description: "Select text",
			},
		},
	}
}
