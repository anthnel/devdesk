package gitview

import (
	"strconv"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The Stash level: the entries of the stash list, newest first. DevDesk has made none yet, so
// every entry is another's and the keys that act on one are greyed on it.

// stashRow is one stash entry with its text made drawable.
type stashRow struct {
	Entry   gitread.StashEntry
	name    string
	message string
	when    string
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
	m.stashes.SetItems(rows)
	m.stashes.Remeasure()
	followCursor(&m.stashes, keep, func(r stashRow) string { return r.Entry.Commit })
}
