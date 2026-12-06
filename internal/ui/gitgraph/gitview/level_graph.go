package gitview

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/lanedraw"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The Graph level: the commits of the history, newest first, as one page of gitread.ReadCommits,
// each with the references that end at it (graph_refs.go) and the lanes that join it to its
// parents (graph_lanes.go).

const (
	// shortHashCells is the width of a short commit hash.
	shortHashCells = 8
	// maxSubjectCells cuts a commit subject: a longer one ends in an ellipsis.
	maxSubjectCells = 200
	// graphColumnCells is the width of the Graph column before anything is drawn: the width of its
	// title.
	graphColumnCells = graphTitleCells
)

// commitRow is one commit with its text already made drawable: a subject, an author name and a
// hash are whatever the author of the repository wrote.
type commitRow struct {
	Commit  gitread.Commit
	short   string
	subject string
	author  string
	when    string
	// refs is the cell of the references: plain text, capped at maxRefsCells with the number of
	// names left out. refNames is every name, for the filter.
	refs     string
	refNames string
	// layout is what gitgraph.Layout gave for the commit and lanes what lanedraw drew from it:
	// the layout does not move with the window, the drawing does.
	layout gitgraph.Row
	lanes  laneRuns
}

func newCommitRow(c gitread.Commit, names []string, layout gitgraph.Row, lanes laneRuns) commitRow {
	return commitRow{
		layout:   layout,
		lanes:    lanes,
		Commit:   c,
		short:    shortHash(c.Hash),
		subject:  cutCells(components.Printable(c.Subject), maxSubjectCells),
		author:   components.Printable(c.Author),
		when:     theme.TimeAgo(c.Time),
		refs:     refsLabel(names, maxRefsCells),
		refNames: strings.Join(names, " "),
	}
}

// shortHash is the first cells of a hash. A hash gitread returns is hexadecimal, so a cut by
// bytes is a cut by characters.
func shortHash(h string) string {
	if len(h) > shortHashCells {
		return h[:shortHashCells]
	}
	return h
}

// graphColumns describes the table of the commits. None has a comparison: the order of the
// history is the data, so `.` has nothing to sort by here and the key is not bound.
func graphColumns() []datatable.Column[commitRow] {
	return []datatable.Column[commitRow]{
		{
			Title: "Graph", Sizing: datatable.SizingFixed, MinWidth: graphColumnCells,
			Cell:  func(r commitRow) string { return r.lanes.text },
			Spans: graphSpans,
		},
		{
			Title: "Commit", Sizing: datatable.SizingFixed, MinWidth: shortHashCells,
			Cell:   func(r commitRow) string { return r.short },
			Search: func(r commitRow) string { return r.Commit.Hash },
		},
		{
			Title: "Refs", Sizing: datatable.SizingContent, MinWidth: 16, MaxWidth: maxRefsCells, Optional: true,
			Cell:   func(r commitRow) string { return r.refs },
			Search: func(r commitRow) string { return r.refNames },
			Style:  func(commitRow) lipgloss.Style { return refsStyle },
		},
		{
			Title: "Subject", Sizing: datatable.SizingContent, MinWidth: 16, MaxWidth: maxSubjectCells, Flex: 3,
			Cell:   func(r commitRow) string { return r.subject },
			Search: func(r commitRow) string { return r.subject },
		},
		{
			Title: "Author", Sizing: datatable.SizingContent, MinWidth: 10, MaxWidth: 24, Optional: true, Flex: 1,
			Cell:   func(r commitRow) string { return r.author },
			Search: func(r commitRow) string { return r.author },
		},
		{
			Title: "Date", Sizing: datatable.SizingFixed, MinWidth: 11, Optional: true,
			Cell: func(r commitRow) string { return r.when },
		},
	}
}

func newGraphTable() datatable.Model[commitRow] {
	return datatable.New(datatable.Config[commitRow]{Columns: graphColumns(), SortColumn: -1})
}

// setCommits puts a page in the table. The cursor stays on the commit it was on when it is
// still there, else on the first row.
func (m *Model) setCommits(page gitread.CommitPage) {
	m.page = pageInfo{More: page.More, Capped: page.Capped, Truncated: page.Truncated}
	// The lanes the page leaves open are what the page after it starts from; only the first page
	// is read for now, so they are not kept.
	layout, _ := layoutRows(page.Commits, gitgraph.LaneState{})
	m.putCommits(page.Commits, layout)
}

// relabelCommits builds the rows again from the commits the table holds, for a reference or HEAD
// that answered after them: the reads answer one by one, in no fixed order.
func (m *Model) relabelCommits() {
	items := m.graph.Items()
	if len(items) == 0 {
		return
	}
	commits := make([]gitread.Commit, len(items))
	layout := make([]gitgraph.Row, len(items))
	for i, r := range items {
		commits[i], layout[i] = r.Commit, r.layout
	}
	m.putCommits(commits, layout)
}

// putCommits puts the commits in the table with the references known now and the lanes the layout
// gave them.
func (m *Model) putCommits(commits []gitread.Commit, layout []gitgraph.Row) {
	d := m.decorator()
	glyphs := lanedraw.Auto()
	rows := make([]commitRow, len(commits))
	for i, c := range commits {
		rows[i] = newCommitRow(c, d.names(c.Hash), layout[i], newLaneRuns(layout[i], glyphs, m.graphCells))
	}
	m.replaceRows(rows)
}

// replaceRows puts the rows in the table, sizes the Graph column to what they draw, and keeps the
// cursor on the commit it was on.
func (m *Model) replaceRows(rows []commitRow) {
	keep := ""
	if row, ok := m.graph.Selected(); ok {
		keep = row.Commit.Hash
	}
	m.graph.SetItems(rows)
	m.graph.Remeasure()
	m.graph.SetColumnWidth(0, laneColumnWidth(rows))
	followCursor(&m.graph, keep, func(r commitRow) string { return r.Commit.Hash })
}

// pageInfo is what the last page of the history says about the rest of it.
type pageInfo struct {
	More      bool
	Capped    bool
	Truncated bool
}

// followCursor puts the cursor of t back on the row whose key is name, when it is shown.
func followCursor[T any](t *datatable.Model[T], name string, key func(T) string) {
	if name == "" {
		return
	}
	for i, row := range t.Visible() {
		if key(row) == name {
			t.SetCursor(i)
			return
		}
	}
}

// noteHistoryCut is what the Graph level says while the history goes on past the page it shows.
const noteHistoryCut = "History truncated: older commits are not shown"

// note is what the Graph level says of the history beyond the rows shown.
func (p pageInfo) note() string {
	switch {
	case p.Capped:
		return "History truncated: use a terminal for older commits"
	case p.More:
		return noteHistoryCut
	}
	return ""
}
