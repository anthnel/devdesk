package gitview

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// `enter` on a commit of the Graph level or on a file of the Changes level shows its diff in the
// document viewer, and `esc` there comes back to the level it left, on the same row. The view reads
// nothing for it: Update builds the request from the row under the cursor and hands the viewer a
// DiffSource, which reads when the viewer loads it (diff_source.go).
//
// A diff of one file opens with every line of it, the changed ones marked (a conflicted file excepted);
// the diff of a commit or of "All files" opens with the changed lines and their context, and the
// viewer's key shows the other.
//
// What is compared is fixed by the row and never typed: a commit against its first parent (a root
// commit against nothing), a staged file as the index against HEAD, an unstaged or conflicted file as
// the work tree against the index. An untracked file has no diff (the key is greyed with that reason).

// What the viewer names the area a diff is read from.
const (
	fromWorktree = "(working tree)"
	fromStaged   = "(staged)"
)

// diffRequest is what the row under the cursor asks to be compared, with the name the viewer gives the
// document; false when there is no such row or the level has no diff.
func (m Model) diffRequest() (gitread.DiffRequest, string, bool) {
	var req gitread.DiffRequest
	var name string
	switch m.level {
	case keymap.GitGraph:
		if m.files != nil {
			var ok bool
			if req, name, ok = m.fileDiffRequest(); !ok {
				return req, "", false
			}
			break
		}
		row, ok := m.graph.Selected()
		if !ok {
			return req, "", false
		}
		req = gitread.DiffRequest{Target: gitread.DiffCommit, Commit: row.Commit.Hash}
		name = "commit " + row.short
	case keymap.GitChanges:
		row, ok := m.changes.Selected()
		if !ok {
			return req, "", false
		}
		req.Path = row.File.Path
		switch row.Area {
		case areaStaged:
			req.Target, req.From, req.WholeFile = gitread.DiffStaged, row.File.From, true
			name = diffName(row.File.Path, fromStaged)
		case areaUnstaged:
			req.Target, req.WholeFile = gitread.DiffWorktree, true
			name = diffName(row.File.Path, fromWorktree)
		case areaConflict:
			// git's combined diff of a conflict (`@@@`) is not a hunk the viewer lays out, and with the
			// whole file the markers would be screens below its top: the changed lines show them.
			req.Target = gitread.DiffWorktree
			name = diffName(row.File.Path, fromWorktree)
		default:
			return req, "", false
		}
	default:
		return req, "", false
	}
	v, ok := m.gitVersion()
	req.LazyFetchRisk = m.haveState && gitread.LazyFetchRisk(m.facts.State, versionOrZero(v, ok))
	return req, name, true
}

// fileDiffRequest is the diff of the row of the files of a commit: the whole commit for the "All files"
// entry, else the one file, as a file name. A renamed file also names its old path, so the diff shows both
// halves; a copy names only the new one, since the old file is not part of what the commit did.
func (m Model) fileDiffRequest() (gitread.DiffRequest, string, bool) {
	row, ok := m.files.table.Selected()
	if !ok {
		return gitread.DiffRequest{}, "", false
	}
	req := gitread.DiffRequest{Target: gitread.DiffCommit, Commit: m.files.hash}
	if row.all {
		return req, "commit " + m.files.short, true
	}
	// One file opens whole, as in an editor: its unchanged lines among the changed ones. A commit or the
	// whole tree keeps the changed lines, since every file of it whole would be most of the cap; the
	// viewer's toggle goes either way.
	req.Path, req.WholeFile = row.File.Path, true
	if row.File.Status == 'R' {
		req.From = row.File.From
	}
	return req, diffName(row.File.Path, "(commit "+m.files.short+")"), true
}

// opensDiff says whether `enter` at the level on screen means a diff: a file of the Changes level, a row of
// the files of a commit. On a commit of the Graph level it opens the files (opensFiles).
func (m Model) opensDiff() bool { return m.level == keymap.GitChanges || m.onFiles() }

// openDiff asks the router to open the diff of the row in the viewer. The router keeps this view
// while the viewer is on screen and enters it again on `esc`, which must read nothing (resuming).
//
// resuming is set here, before the router has taken the request, because Update cannot know
// whether it does. The router takes every request that carries a source (handleViewerOpenRequest),
// and a request it did not take would leave the flag set on a view that is still on screen: the
// next key of the view clears it (Update), so it can only swallow the entry that follows a viewer.
func (m Model) openDiff() (tea.Model, tea.Cmd) {
	req, name, ok := m.diffRequest()
	if !ok {
		return m, reasonNothingSelected.Post(&m.footer)
	}
	src := newDiffSource(m.repo, req, name, m.reads.diff)
	m.resuming = true
	return m, func() tea.Msg { return uiviewer.OpenRequestMsg{Source: src} }
}
