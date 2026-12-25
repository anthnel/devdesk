package gitview

import (
	"log"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The Stash level: the entries of the stash list, newest first. An entry is the view's when DevDesk's record holds its
// commit and the stack holds it once; the keys that act on an entry are greyed on every other one.

// stashRow is one stash entry with its text made drawable.
type stashRow struct {
	Entry   gitread.StashEntry
	name    string
	message string
	when    string
	// branch is the branch the record holds for an entry of the view, never one read from the subject.
	branch string
}

func newStashRow(e gitread.StashEntry) stashRow {
	return stashRow{
		Entry:   e,
		name:    "stash@{" + strconv.Itoa(e.Index) + "}",
		message: components.Printable(e.Message),
		when:    theme.TimeAgo(e.Time),
	}
}

func stashColumns() []datatable.Column[stashRow] {
	return []datatable.Column[stashRow]{
		{
			Title: "Entry", Sizing: datatable.SizingFixed, MinWidth: 12,
			Cell:   func(r stashRow) string { return r.name },
			Search: func(r stashRow) string { return r.name },
		},
		{
			Title: "Message", Sizing: datatable.SizingContent, MinWidth: 16, MaxWidth: maxSubjectCells, Flex: 3,
			Cell:   func(r stashRow) string { return r.message },
			Search: func(r stashRow) string { return r.message },
		},
		{
			Title: "Date", Sizing: datatable.SizingFixed, MinWidth: 11, Optional: true,
			Cell: func(r stashRow) string { return r.when },
		},
		{
			Title: "Branch", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 32, Optional: true,
			Cell:   func(r stashRow) string { return r.branch },
			Search: func(r stashRow) string { return r.branch },
		},
		{
			Title: "SHA", Sizing: datatable.SizingFixed, MinWidth: 7, Optional: true,
			Cell:   func(r stashRow) string { return abbrev7(r.Entry.Commit) },
			Search: func(r stashRow) string { return r.Entry.Commit },
		},
	}
}

func newStashTable() datatable.Model[stashRow] {
	return datatable.New(datatable.Config[stashRow]{Columns: stashColumns(), SortColumn: -1})
}

// setStashes puts the list in the table, the cursor staying on the entry it was on.
func (m *Model) setStashes(l gitread.StashList) {
	rows := make([]stashRow, len(l.Entries))
	for i, e := range l.Entries {
		rows[i] = newStashRow(e)
	}
	m.stashTruncated = l.Truncated
	keep := ""
	if row, ok := m.stashes.Selected(); ok {
		keep = row.Entry.Commit
	}
	m.putStashes(rows, keep)
}

// putStashes labels the rows with what the record says of them and puts them in the table.
func (m *Model) putStashes(rows []stashRow, keep string) {
	own := gitgraph.OwnStashes(stashCommits(rows), m.recordedStashes())
	for i := range rows {
		rows[i].branch = ""
		if own[i] {
			rows[i].branch = components.Printable(m.stashRecord(rows[i].Entry.Commit).Branch)
		}
	}
	m.stashes.SetItems(rows)
	m.stashes.Remeasure()
	followCursor(&m.stashes, keep, func(r stashRow) string { return r.Entry.Commit })
}

func stashCommits(rows []stashRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Entry.Commit
	}
	return out
}

func (m Model) recordedStashes() []string {
	out := make([]string, len(m.stashOwned))
	for i, e := range m.stashOwned {
		out[i] = e.SHA
	}
	return out
}

// stashRecord is what the record holds for a commit, the zero Entry when it holds nothing.
func (m Model) stashRecord(sha string) stashmem.Entry {
	i := slices.IndexFunc(m.stashOwned, func(e stashmem.Entry) bool { return e.SHA == sha })
	if i < 0 {
		return stashmem.Entry{}
	}
	return m.stashOwned[i]
}

// ownsStash says the entry of the stack with this commit is the view's.
func (m Model) ownsStash(sha string) bool {
	stack := stashCommits(m.stashes.Items())
	i := slices.Index(stack, sha)
	return i >= 0 && gitgraph.OwnStashes(stack, m.recordedStashes())[i]
}

// handleStashMemory takes the record. An answer that came before the kind of the repository is not the one asked for.
func (m Model) handleStashMemory(msg StashMemoryReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) || !m.haveState {
		return m, nil
	}
	m.stashOwned, m.stashOwnedRead, m.stashOwnedErr = msg.Owned, true, msg.Err
	if msg.Err != nil {
		log.Printf("WARN [ui/gitgraph] stash: the record of the entries could not be read: %s", gitgraph.Drawable(logText(msg.Err)))
		m.stashOwned = nil
	}
	keep := ""
	if row, ok := m.stashes.Selected(); ok {
		keep = row.Entry.Commit
	}
	m.putStashes(slices.Clone(m.stashes.Items()), keep)
	return m, nil
}
