package gitview

import (
	"slices"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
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

// changeRow is one change of one area, with its text made drawable. The first row of the level is not a change: it is
// `All changes (n)`, the one `space` stages the lot from (GG-31), and it has no file.
type changeRow struct {
	File gitread.StatusFile
	Area area
	what string
	path string
	// all marks the row `All changes (n)`: always the first row of the level, even with n = 0. count is the n.
	all   bool
	count int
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
	rows := append(staged, others...)
	return append([]changeRow{allChangesRow(rows)}, rows...)
}

// allChangesRow is the row that stands for every change a "stage all" would stage: the distinct paths of the unstaged
// and untracked rows (a folder is one), without the rows `space` refuses (a conflict, a submodule whose folder is gone).
func allChangesRow(rows []changeRow) changeRow {
	n := stageAllCount(rows)
	return changeRow{all: true, count: n, path: "All changes (" + strconv.Itoa(n) + ")"}
}

// stageAllCount is how many distinct paths a "stage all" of these rows stages.
func stageAllCount(rows []changeRow) int {
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Area != areaUnstaged && r.Area != areaUntracked {
			continue
		}
		sr := r.stageRow()
		if _, refused := gitgraph.StageRefusal(sr, gitgraph.StageFacts{}); refused {
			continue
		}
		for _, p := range gitgraph.StagePaths(sr) {
			seen[p] = true
		}
	}
	return len(seen)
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
			Cell:   func(r changeRow) string { return r.areaText() },
			Search: func(r changeRow) string { return r.areaText() },
		},
		{
			Title: "Change", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 36,
			Cell:   func(r changeRow) string { return r.what },
			Search: func(r changeRow) string { return r.what },
		},
		{
			Title: "Path", Sizing: datatable.SizingContent, MinWidth: 16, Flex: 1, TruncateHead: true,
			Cell: func(r changeRow) string { return r.path },
			// a filter is about the files: it hides the row that stands for all of them
			Search: func(r changeRow) string {
				if r.all {
					return ""
				}
				return r.path
			},
		},
	}
}

// areaText is the Area cell: empty for `All changes`, which is in none.
func (r changeRow) areaText() string {
	if r.all {
		return ""
	}
	return r.Area.String()
}

func newChangesTable() datatable.Model[changeRow] {
	return datatable.New(datatable.Config[changeRow]{Columns: changeColumns(), SortColumn: -1})
}

// setStatus puts a status in the table, the cursor staying on the row it was on (area and path)
// when it is still there.
func (m *Model) setStatus(st gitread.Status) {
	m.statusInfo = statusInfo{Hidden: st.Hidden(), Truncated: st.Truncated, Branch: st.Branch, Digest: DigestOf(st), Read: true,
		Unreadable: slices.Clone(st.Unreadable)}
	keep := ""
	if row, ok := m.changes.Selected(); ok {
		keep = rowKey(row)
	}
	m.changes.SetItems(changeRows(st.Files))
	m.changes.Remeasure()
	followCursor(&m.changes, keep, rowKey)
	m.applyStageCursor()
}

func rowKey(r changeRow) string {
	if r.all {
		return "all"
	}
	return strconv.Itoa(int(r.Area)) + "\x00" + r.File.Path
}

// changeFileCount is how many rows of the level are changes: every row but `All changes`.
func (m *Model) changeFileCount() int {
	n := len(m.changes.Items())
	if n > 0 && m.changes.Items()[0].all {
		n--
	}
	return n
}

// statusInfo is what the last status says about the files it does not list.
type statusInfo struct {
	Hidden    int
	Truncated bool
	Branch    gitread.BranchStatus
	// Digest is the summary of the entries the status listed (the basis of a write, GG-10) and Read
	// says a status answered: both are the zero value until one does.
	Digest StatusDigest
	Read   bool
	// Unreadable are the first folders git could not open (gitread.Status.Unreadable); their number is
	// Digest.Unreadable.
	Unreadable []string
}

// noteStderrCut says git's warnings were too long to keep, so a folder it could not read may be unnamed.
const noteStderrCut = "Not every change may be listed: git's warnings were cut short"

// note says what the table does not list. A folder git could not read comes first: it is a change the
// table may be missing with nothing else to show it, where the other two say how many are past the cap.
func (s statusInfo) note() string {
	switch {
	case s.Digest.Unreadable > 0:
		return gitgraph.StatusUnreadableNote(s.Unreadable, s.Digest.Unreadable)
	case s.Digest.StderrCut:
		return noteStderrCut
	case s.Hidden > 0:
		return "and " + strconv.Itoa(s.Hidden) + " more files not shown"
	case s.Truncated:
		return "The status is incomplete: too many files"
	}
	return ""
}
