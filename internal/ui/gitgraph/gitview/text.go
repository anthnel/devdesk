package gitview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// cut shortens a line to a width, ending in an ellipsis.
func cut(s string, width int) string { return theme.TruncateWidth(s, width) }

// cutCells shortens s to at most width cells, ending in a single ellipsis character: the one the
// table draws when it cuts a cell, so a value cut here and a value cut there read the same.
func cutCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// cutTail shortens s to at most width cells, keeping its end and starting with an ellipsis: the
// end of a path is the file.
func cutTail(s string, width int) string { return theme.TruncateTailWidth(s, width) }

// versionOrZero is the version read, or the zero version when it could not be: gitread counts a
// version that could not be read as the old one.
func versionOrZero(v gitversion.Version, ok bool) gitversion.Version {
	if !ok {
		return gitversion.Version{}
	}
	return v
}

// baseName is the last element of a path, whatever separator it was written with.
func baseName(path string) string {
	path = strings.TrimRight(path, `/\`)
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}
