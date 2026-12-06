package workspaces

import (
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

// The rows already read, kept per directory.
//
// A listing is expensive: every repository in it costs a git.ReadStatus, which
// is 13 to 15 git processes (the executor checks the repository before each of
// the six commands, and lists its configuration for the status and the describe
// only). Going into a directory and back up used to read the parent again in
// full, and on Windows, where a git process was measured at about 81 ms (66 to 92
// depending on the command), that is more than a second per repository while
// the table still showed the rows of the directory just left.
//
// So a directory read once is shown again from memory when the user comes
// back, in the same Update, with no Cmd. The rows are as fresh as the last
// read, like the rows of the directory the user stays in: nothing in this view
// polls. What reads again:
//
//   - ctrl+r, which forgets every directory, not only the one on screen;
//   - the return from a terminal opened in place, which may have changed
//     anything under the root;
//   - a create, a rename or a delete, which read the directory they act in
//     (the new rows replace the kept ones);
//   - a new view: the router builds one at a context switch, so a context
//     never sees another's rows.
//
// A sync (F) does not empty it: it patches the repository's row in every kept
// listing (rememberGitStatus), so going back shows what the sync read.

// listingKey is the directory a listing was read from, as an absolute path:
// the root is "" in currentPath and the expanded workspaces directory here.
func (m Model) listingKey(path string) string {
	if path == "" {
		path = m.getExpandedWorkspacesDir()
	}
	return filepath.Clean(path)
}

// rememberListing keeps entries as the rows of the directory path.
func (m *Model) rememberListing(path string, entries []Entry) {
	if m.listings == nil {
		m.listings = make(map[string][]Entry)
	}
	m.listings[m.listingKey(path)] = append([]Entry(nil), entries...)
}

// rememberShown keeps the rows on screen before the view leaves their
// directory, so what a sync or a scan changed on them since the read is what
// comes back. Only rows that are a read of the current directory are kept:
// not those of another directory while a load is in flight, and not the empty
// table of a view that has read nothing yet (listingPath is "" then, like the
// root's) or of one whose kept rows ctrl+r has just forgotten.
func (m *Model) rememberShown() {
	if m.listingPath != m.currentPath {
		return
	}
	if _, read := m.listings[m.listingKey(m.currentPath)]; !read {
		return
	}
	m.rememberListing(m.currentPath, m.entries())
}

// forgetListings drops every kept directory: the next visit of each reads it.
func (m *Model) forgetListings() {
	m.listings = nil
}

// rememberGitStatus copies a repository's re-read git fields onto its row in
// every kept listing; applyGitStatus does the rows on screen.
func (m *Model) rememberGitStatus(repoPath string, status Entry) {
	if !status.IsGitRepo {
		return
	}
	for _, entries := range m.listings {
		for i := range entries {
			if entries[i].Path == repoPath {
				entries[i].copyGitFrom(status)
			}
		}
	}
}

// showCurrent puts the rows of the directory the view just moved to on screen:
// the kept ones at once, with no read, or a read when there are none.
func (m Model) showCurrent() (tea.Model, tea.Cmd) {
	entries, ok := m.listings[m.listingKey(m.currentPath)]
	if !ok {
		return m, m.loadEntries()
	}
	return m, m.showEntries(append([]Entry(nil), entries...))
}

// showEntries makes entries the rows of the current directory: the table, the
// cursor the navigation asked for, and what an agent waited for (§3.61).
func (m *Model) showEntries(entries []Entry) tea.Cmd {
	m.listingPath = m.currentPath
	m.setEntries(entries)
	m.error = ""
	m.refreshRows()
	if m.pendingCursor >= 0 {
		m.table.SetCursor(m.pendingCursor)
		m.pendingCursor = -1
	}
	if m.pendingSelectPath != "" {
		if idx, ok := m.indexOfPath(m.pendingSelectPath); ok {
			m.table.SetCursor(idx)
		}
		m.pendingSelectPath = ""
	}
	// Anything an agent asked for before this view had read the directory
	// waited for exactly this (§3.61) — see deferUntilLoaded.
	return m.drainPendingRequests()
}
