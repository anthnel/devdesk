package gitview

import (
	"strconv"
	"strings"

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
			others = append(others, changeRow{File: f, Area: areaConflict, what: conflictWord(f), path: path})
		case f.Kind == gitread.FileUntracked:
			others = append(others, changeRow{File: f, Area: areaUntracked, what: "new file", path: path})
		default:
			if f.Staged() {
				staged = append(staged, changeRow{File: f, Area: areaStaged, what: changeWord(f, areaStaged), path: path})
			}
			if f.Unstaged() {
				others = append(others, changeRow{File: f, Area: areaUnstaged, what: changeWord(f, areaUnstaged), path: path})
			}
		}
	}
	return append(staged, others...)
}

// conflictWords says in words what the two letters of an unmerged entry are.
var conflictWords = map[string]string{
	"DD": "both deleted", "AU": "added by us", "UD": "deleted by them", "UA": "added by them",
	"DU": "deleted by us", "AA": "both added", "UU": "both modified",
}

func conflictWord(f gitread.StatusFile) string {
	if w, ok := conflictWords[string([]byte{f.Index, f.Worktree})]; ok {
		return w
	}
	return "conflict"
}

// changeWord says what changed in the area of a row. A submodule is never said as a file: the word
// starts with "submodule" and then says what the status can tell of it. The status compares only the
// commit the submodule points at (`--ignore-submodules=dirty` is the executor's, so nothing inside it is
// read and its own configuration is never run), so a changed commit is "pointer modified", in the
// index or in the work tree, and the other states a status can print of a submodule (modified or
// untracked content) are said when a status carries them and never appear in the one DevDesk reads. A
// work tree folder that is gone is "folder missing"; an uninitialized submodule, whose folder is
// empty, is unchanged for git and has no row.
func changeWord(f gitread.StatusFile, a area) string {
	letter := f.Index
	if a == areaUnstaged {
		letter = f.Worktree
	}
	if !f.Submodule.Is {
		return wordOf(letter)
	}
	return "submodule: " + submoduleWord(f.Submodule, letter, a)
}

func submoduleWord(s gitread.Submodule, letter byte, a area) string {
	switch {
	case letter == 'D' && a == areaUnstaged:
		return "folder missing"
	case letter == 'D':
		return "deleted"
	case letter == 'A':
		return "added"
	case letter == 'T':
		return "type changed"
	case letter != 'M':
		return "changed"
	}
	if a == areaStaged {
		return "pointer modified"
	}
	var parts []string
	if s.CommitChanged {
		parts = append(parts, "pointer modified")
	}
	if s.ModifiedContent {
		parts = append(parts, "content modified")
	}
	if s.Untracked {
		parts = append(parts, "untracked content")
	}
	if len(parts) == 0 {
		return "modified"
	}
	return strings.Join(parts, ", ")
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
			Title: "Change", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 36,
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
	m.statusInfo = statusInfo{Hidden: st.Hidden(), Truncated: st.Truncated, Branch: st.Branch, Digest: DigestOf(st), Read: true}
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
	// Digest is the summary of the entries the status listed (the basis of a write, GG-10) and Read
	// says a status answered: both are the zero value until one does.
	Digest StatusDigest
	Read   bool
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
