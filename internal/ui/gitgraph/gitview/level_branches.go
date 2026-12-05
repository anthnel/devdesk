package gitview

import (
	"strconv"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
)

// The Branches level: the local branches, the remote branches and the tags, in that order, each
// with the commit it points at. A tag is shown, never acted on.

// refRow is one reference with its text made drawable.
type refRow struct {
	Ref      gitread.Ref
	typeName string
	name     string
	commit   string
	upstream string
}

// currentMark is the cell of the branch that is checked out.
const currentMark = "*"

func newRefRow(r gitread.Ref) refRow {
	row := refRow{
		Ref:      r,
		name:     components.Printable(r.Name),
		upstream: components.Printable(r.Upstream),
	}
	switch r.Kind {
	case gitread.RefBranch:
		row.typeName = "branch"
	case gitread.RefRemote:
		row.typeName = "remote"
	default:
		row.typeName = "tag"
	}
	if r.Commit != "" {
		row.commit = shortHash(r.Commit)
	} else {
		row.commit = shortHash(r.Target)
	}
	return row
}

func refColumns() []datatable.Column[refRow] {
	return []datatable.Column[refRow]{
		{
			Title: "", Sizing: datatable.SizingFixed, MinWidth: datatable.IconColumnWidth,
			Cell: func(r refRow) string {
				if r.Ref.Current {
					return currentMark
				}
				return ""
			},
		},
		{
			Title: "Type", Sizing: datatable.SizingFixed, MinWidth: 6,
			Cell:   func(r refRow) string { return r.typeName },
			Search: func(r refRow) string { return r.typeName },
		},
		{
			Title: "Name", Sizing: datatable.SizingContent, MinWidth: 12, Flex: 2,
			Cell:   func(r refRow) string { return r.name },
			Search: func(r refRow) string { return r.name },
		},
		{
			Title: "Commit", Sizing: datatable.SizingFixed, MinWidth: shortHashCells,
			Cell:   func(r refRow) string { return r.commit },
			Search: func(r refRow) string { return r.commit },
		},
		{
			Title: "Upstream", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 40, Optional: true, Flex: 1,
			Cell: func(r refRow) string { return r.upstream },
		},
	}
}

func newBranchesTable() datatable.Model[refRow] {
	return datatable.New(datatable.Config[refRow]{Columns: refColumns(), SortColumn: -1})
}

// setRefs puts the references in the table, the cursor staying on the reference it was on.
func (m *Model) setRefs(l gitread.RefList) {
	var rows []refRow
	for _, group := range [][]gitread.Ref{l.Branches, l.Remotes, l.Tags} {
		for _, r := range group {
			rows = append(rows, newRefRow(r))
		}
	}
	m.refs = l
	keep := ""
	if row, ok := m.branches.Selected(); ok {
		keep = row.Ref.Full
	}
	m.branches.SetItems(rows)
	m.branches.Remeasure()
	followCursor(&m.branches, keep, func(r refRow) string { return r.Ref.Full })
}

// refsNote says how many references of a kind the list does not show.
func refsNote(l gitread.RefList) string {
	b, r, t := l.Hidden()
	hidden := b + r + t
	if hidden <= 0 {
		return ""
	}
	return "and " + strconv.Itoa(hidden) + " more references not shown"
}

// currentUpstream is the upstream of the checked out branch, "" when there is none or the
// references were not read.
func (m Model) currentUpstream() (upstream string, known bool) {
	if !m.refsRead {
		return "", false
	}
	for _, r := range m.refs.Branches {
		if r.Current {
			return r.Upstream, true
		}
	}
	return "", true
}
