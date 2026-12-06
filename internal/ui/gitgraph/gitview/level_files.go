package gitview

import (
	"context"
	"errors"
	"log"
	"strconv"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The files of a commit: a sub-level of the Graph level that `enter` on a commit opens, and `esc`
// closes. It lists what the commit changed against its first parent (gitread.ReadCommitFiles: one
// command, read when `enter` is pressed and never at the opening of the view), the first row being
// "All files", which opens the diff of the whole commit as `enter` on a commit did before, and every
// other row the diff of that one file. The tab row stays on Graph: the list is part of it.
//
// A list is the files of one commit hash, which never changes, so a refresh of the repository does not
// touch it: its read has a context of its own, ended by `esc`, by `tab` and by leaving the view.

// noteReadingFiles is what the footer says, with the activity dot, while the list is read.
const noteReadingFiles = "Reading the files of the commit..."

// filesSeq numbers the reads of the files of a commit of the whole process, and is moved only in Update:
// the router builds the view again (a context switch) and a counter of the model, restarted at 0, could
// take a late answer of the old view for one of the new.
var filesSeq atomic.Int64

// fileRow is one row of the list: a file of the commit, or the "All files" entry.
type fileRow struct {
	File gitread.CommitFile
	// all is the entry that stands for the whole commit.
	all  bool
	what string
	path string
}

// fileWords says in words what the letter of a commit's status is.
var fileWords = map[byte]string{
	'A': "added", 'M': "modified", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type changed",
}

// allFilesLabel is the text of the entry that opens the diff of the whole commit.
const allFilesLabel = "All files"

func newFileRow(f gitread.CommitFile) fileRow {
	path := components.Printable(f.Path)
	if f.From != "" {
		path = components.Printable(f.From) + " → " + path
	}
	what := string(f.Status) + " " + fileWords[f.Status]
	if f.Score > 0 {
		what += " " + strconv.Itoa(f.Score) + "%"
	}
	return fileRow{File: f, what: what, path: path}
}

// fileColumns are two plain columns, with no colour of their own: the word says what happened to the file,
// as the Change column of the Changes level does, and a colour per status (green for an addition) is not
// one of the declared exceptions of the colour discipline of Rule 122.
func fileColumns() []datatable.Column[fileRow] {
	return []datatable.Column[fileRow]{
		{
			Title: "Status", Sizing: datatable.SizingContent, MinWidth: 14, MaxWidth: 20,
			Cell:   func(r fileRow) string { return r.what },
			Search: func(r fileRow) string { return r.what },
		},
		{
			Title: "Path", Sizing: datatable.SizingContent, MinWidth: 16, Flex: 1, TruncateHead: true,
			Cell:   func(r fileRow) string { return r.path },
			Search: func(r fileRow) string { return r.path },
		},
	}
}

func newFilesTable() datatable.Model[fileRow] {
	return datatable.New(datatable.Config[fileRow]{Columns: fileColumns(), SortColumn: -1})
}

// commitFiles is the sub-level on screen: the commit, its table and what the read of it said.
type commitFiles struct {
	// hash is the full hash the list is of, short the form the footer and the name of a diff say.
	hash, short string
	table       datatable.Model[fileRow]
	// seq numbers the read, reading says it has not answered, fail says it could not be done.
	seq     int
	reading bool
	fail    *gitgraph.Refusal
	// hidden and truncated are what the read says about the files it does not list.
	hidden    int
	truncated bool
	total     int
	// loaded says an answer was taken: what the list holds, an empty commit included, is then a fact.
	loaded bool
	cancel context.CancelFunc
}

// onFiles says the files of a commit are on screen.
func (m Model) onFiles() bool { return m.level == keymap.GitGraph && m.files != nil }

// CommitFiles says whether the files of a commit are on screen: the hash of the commit, and the path of the
// row under the cursor ("" for the entry that stands for the whole commit). The router's tests read it to
// see that the view came back from the viewer as it was left.
func (m Model) CommitFiles() (hash, selected string, ok bool) {
	if m.files == nil {
		return "", "", false
	}
	if row, has := m.files.table.Selected(); has && !row.all {
		selected = row.File.Path
	}
	return m.files.hash, selected, true
}

// opensFiles says `enter` at the level on screen opens the files of a commit; opensDiff says it opens a
// diff.
func (m Model) opensFiles() bool { return m.level == keymap.GitGraph && m.files == nil }

// openFiles opens the list for the commit under the cursor and starts its read. It runs in Update: it
// numbers the read and the Cmd it returns reads (Rule 110). The table is there at once and empty, so the
// body stays a table while the footer says the list is being read (Rule 139).
func (m Model) openFiles() (tea.Model, tea.Cmd) {
	row, ok := m.graph.Selected()
	if !ok {
		return m, reasonNothingSelected.Post(&m.footer)
	}
	v, known := m.gitVersion()
	risk := m.haveState && gitread.LazyFetchRisk(m.facts.State, versionOrZero(v, known))
	ctx, cancel := context.WithCancel(context.Background())
	f := &commitFiles{hash: row.Commit.Hash, short: row.short, table: newFilesTable(), seq: int(filesSeq.Add(1)), reading: true, cancel: cancel}
	f.table.Resize(m.width, max(m.height-1, 1))
	m.files = f
	return m, readCommitFilesCmd(ctx, f.seq, m.repo, m.reads, f.hash, risk)
}

// closeFiles goes back to the commits: the read under way ends and the rows of the Graph level are as they
// were left, the cursor on the commit that was opened.
func (m *Model) closeFiles() {
	if m.files != nil {
		m.files.cancel()
		m.files = nil
	}
}

// handleCommitFiles takes the answer of a read of the files. An answer that is not the one of the list on
// screen, because the list was closed or another was opened since, is dropped.
func (m Model) handleCommitFiles(msg CommitFilesReadMsg) (tea.Model, tea.Cmd) {
	f := m.files
	if f == nil || msg.seq != f.seq {
		return m, nil
	}
	f.reading = false
	switch {
	case errors.Is(msg.Err, context.Canceled):
		// the list is open and its own read was ended: nothing closed it, so it is not an empty commit
		r := reasonFilesInterrupted
		f.fail = &r
	case msg.Err != nil:
		log.Printf("ERROR [ui/gitgraph] read commit files: %s", gitgraph.Drawable(logText(msg.Err)))
		r := filesFailure(msg.Err)
		f.fail = &r
	default:
		f.set(msg.Files)
	}
	return m, nil
}

// reasonFilesInterrupted is what the list says when its read ended with no answer while the list was still
// open: never "changed no file", which is a fact about the commit.
var reasonFilesInterrupted = local("files-interrupted", components.LevelWarning,
	"Reading the files was interrupted — press esc, then enter to read them again")

// filesFailure is the refusal a failed read of the files becomes: the sentence of a partial clone that a
// read would make download an object, else git's first line, drawable and cut.
func filesFailure(err error) gitgraph.Refusal {
	if errors.Is(err, gitread.ErrWouldFetch) {
		return reasonDiffNeedsRemote
	}
	return local("cannot-read-files", components.LevelError, "Cannot read the files of this commit — "+causeOf(err))
}

// set puts the files in the table. The first row is the entry for the whole commit, and the cursor is on
// it: `enter` twice is what `enter` was on a commit before the list existed. A commit that changed no file
// keeps that row, so the diff, which says `No differences`, stays one key away.
func (f *commitFiles) set(c gitread.CommitFiles) {
	f.loaded = true
	f.total, f.hidden, f.truncated = c.Total, c.Hidden(), c.Truncated
	rows := []fileRow{{all: true, path: allFilesLabel}}
	for _, file := range c.Files {
		rows = append(rows, newFileRow(file))
	}
	f.table.SetItems(rows)
	f.table.Remeasure()
}

// shown is the number of files listed, the entry for the whole commit not counted.
func (f *commitFiles) shown() int {
	n := 0
	for _, r := range f.table.Visible() {
		if !r.all {
			n++
		}
	}
	return n
}

// note says what the list holds and, when it is cut, how much is left out. The numbers are the ones git
// printed; a list whose output was cut says so and gives a lower bound.
func (f *commitFiles) note() string {
	switch {
	case !f.loaded:
		return ""
	case f.truncated:
		return "Commit " + f.short + " changed more than " + strconv.Itoa(f.total) + " files — only the first " +
			strconv.Itoa(f.total-f.hidden) + " are listed"
	case f.hidden > 0:
		return "Commit " + f.short + " changed " + strconv.Itoa(f.total) + " files — " + strconv.Itoa(f.hidden) + " not shown"
	case f.total == 0:
		return "Commit " + f.short + " changed no file"
	case f.total == 1:
		return "Commit " + f.short + " changed 1 file"
	}
	return "Commit " + f.short + " changed " + strconv.Itoa(f.total) + " files"
}

// status is the derived line of the footer while the list is on screen, with no timer: the read, then why
// it failed. What the list holds is a note (note), said with the repository's own.
func (f *commitFiles) status() (components.Status, bool) {
	switch {
	case f.reading:
		return components.Status{Text: noteReadingFiles, Activity: true}, true
	case f.fail != nil:
		return f.fail.Status(), true
	}
	return components.Status{}, false
}
