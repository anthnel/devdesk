package gitview

import (
	"strconv"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
)

// The Changes level: the files of the status of the work tree. A file changed in the index and
// in the work tree is two rows, one per area, so a later story that stages or unstages acts on
// the area of the row and never guesses it.

// area says where a change is.
type area int

const (
	areaStaged area = iota + 1
	areaUnstaged
	areaUntracked
	areaConflict
)

func (a area) String() string {
	switch a {
	case areaStaged:
		return "Staged"
	case areaUnstaged:
		return "Unstaged"
	case areaUntracked:
		return "Untracked"
	}
	return "Conflict"
}

// changeRow is one change of one area, with its text made drawable.
type changeRow struct {
	File gitread.StatusFile
	Area area
	what string
	path string
}

// letterWords says in words what the letter of a status is.
var letterWords = map[byte]string{
	'M': "modified", 'T': "type changed", 'A': "added", 'D': "deleted", 'R': "renamed", 'C': "copied",
}

func changeRows(files []gitread.StatusFile) []changeRow {
	var staged, others []changeRow
	for _, f := range files {
		path := components.Printable(f.Path)
		if f.From != "" {
			path = components.Printable(f.From) + " → " + path
		}
		switch {
		case f.Conflicted():
			others = append(others, changeRow{File: f, Area: areaConflict, what: "conflict", path: path})
		case f.Kind == gitread.FileUntracked:
			others = append(others, changeRow{File: f, Area: areaUntracked, what: "new file", path: path})
		default:
			if f.Staged() {
				staged = append(staged, changeRow{File: f, Area: areaStaged, what: wordOf(f.Index), path: path})
			}
			if f.Unstaged() {
				others = append(others, changeRow{File: f, Area: areaUnstaged, what: wordOf(f.Worktree), path: path})
			}
		}
	}
	return append(staged, others...)
}

func wordOf(letter byte) string {
	if w, ok := letterWords[letter]; ok {
		return w
	}
	return "changed"
}

func changeColumns() []datatable.Column[changeRow] {
	return []datatable.Column[changeRow]{
		{
			Title: "Area", Sizing: datatable.SizingFixed, MinWidth: 9,
			Cell:   func(r changeRow) string { return r.Area.String() },
			Search: func(r changeRow) string { return r.Area.String() },
		},
		{
			Title: "Change", Sizing: datatable.SizingFixed, MinWidth: 12,
			Cell:   func(r changeRow) string { return r.what },
			Search: func(r changeRow) string { return r.what },
		},
		{
			Title: "Path", Sizing: datatable.SizingContent, MinWidth: 16, Flex: 1, TruncateHead: true,
			Cell:   func(r changeRow) string { return r.path },
			Search: func(r changeRow) string { return r.path },
		},
	}
}

func newChangesTable() datatable.Model[changeRow] {
	return datatable.New(datatable.Config[changeRow]{Columns: changeColumns(), SortColumn: -1})
}

// setStatus puts a status in the table, the cursor staying on the row it was on (area and path)
// when it is still there.
func (m *Model) setStatus(st gitread.Status) {
	m.statusInfo = statusInfo{Hidden: st.Hidden(), Truncated: st.Truncated, Branch: st.Branch}
	keep := ""
	if row, ok := m.changes.Selected(); ok {
		keep = rowKey(row)
	}
	m.changes.SetItems(changeRows(st.Files))
	m.changes.Remeasure()
	followCursor(&m.changes, keep, rowKey)
}

func rowKey(r changeRow) string { return strconv.Itoa(int(r.Area)) + "\x00" + r.File.Path }

// statusInfo is what the last status says about the files it does not list.
type statusInfo struct {
	Hidden    int
	Truncated bool
	Branch    gitread.BranchStatus
}

func (s statusInfo) note() string {
	switch {
	case s.Hidden > 0:
		return "and " + strconv.Itoa(s.Hidden) + " more files not shown"
	case s.Truncated:
		return "The status is incomplete: too many files"
	}
	return ""
}
