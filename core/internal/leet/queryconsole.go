package leet

import (
	"github.com/charmbracelet/x/ansi"
)

// consoleLineJSON returns line, the number-th assembled console line of a
// run, in the line shape of leet.console/1.
func consoleLineJSON(number int, line ConsoleLogLine) map[string]any {
	level := ""
	if line.IsStderr {
		level = "error"
	}
	return map[string]any{
		"number":    number,
		"timestamp": rfc3339OrNil(line.Timestamp),
		"level":     level,
		"label":     "",
		"content":   ansi.Strip(line.Content),
	}
}
