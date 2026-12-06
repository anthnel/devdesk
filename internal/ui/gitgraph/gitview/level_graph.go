package gitview

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/lanedraw"
	"github.com/anthnel/devdesk/internal/ui/keymap"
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

// setCommits puts the first page in the table and starts the paging from it: the lanes the page
// leaves open and the cursor of the page after it are what the next read starts from. The cursor
// stays on the commit it was on when it is still there, else it goes to the first row.
func (m *Model) setCommits(page gitread.CommitPage) {
	keep := ""
	if row, ok := m.graph.Selected(); ok {
		keep = row.Commit.Hash
	}
	layout, lanes := layoutRows(page.Commits, gitgraph.LaneState{})
	m.page = pageInfo{More: page.More, Capped: page.Capped, Truncated: page.Truncated}
	m.paging.lanes, m.paging.next, m.paging.hitEnd = lanes, page.Next, false
	m.putCommits(page.Commits, layout)
	if keep != "" && !m.graphShows(keep) {
		m.graph.GotoTop()
	}
}

// appendCommits adds the page that follows the rows shown. It is laid out from the lanes the pages
// before it left open, so the lanes join across the page boundary as they would in one read, and
// the rows already there are not touched: the cursor stays on its commit and the window where it
// was.
func (m *Model) appendCommits(page gitread.CommitPage) {
	layout, lanes := layoutRows(page.Commits, m.paging.lanes)
	m.page = pageInfo{More: page.More, Capped: page.Capped, Truncated: page.Truncated}
	m.paging.lanes = lanes
	if len(page.Commits) == 0 {
		// nothing to add: the cursor stays where the rows shown end, so no later read starts over
		return
	}
	m.paging.next = page.Next
	d := m.decorator()
	glyphs := lanedraw.Auto()
	items := m.graph.Items()
	rows := make([]commitRow, len(items), len(items)+len(page.Commits))
	copy(rows, items)
	for i, c := range page.Commits {
		rows = append(rows, newCommitRow(c, d.names(c.Hash), layout[i], newLaneRuns(layout[i], glyphs, m.graphCells)))
	}
	m.replaceRows(rows)
}

// graphShows reports whether the commit is on a row of the table.
func (m *Model) graphShows(hash string) bool {
	for _, r := range m.graph.Visible() {
		if r.Commit.Hash == hash {
			return true
		}
	}
	return false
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

// paging is what the Graph level keeps between its pages. lanes and next come from the rows
// shown and from gitread, never from a row of the table: next is the cursor of the last page
// read, and a page asked from any other cursor would repeat or skip commits.
type paging struct {
	// lanes is what the rows shown leave open: the state the next page is laid out from.
	lanes gitgraph.LaneState
	next  gitread.Cursor
	// seq numbers the requests of the view, moved in Update; reading says the last one has not
	// answered.
	seq     int
	reading bool
	// hitEnd says the cursor tried to go past the last row of a history that has no more.
	hitEnd bool
	// reloaded says the first page that comes is the one read again after a page found the history
	// changed.
	reloaded bool
}

// reset forgets the lanes and the cursor of the rows shown, for a new generation of reads. The
// number of the requests goes on, so an answer of an older one is never taken for a newer.
func (p *paging) reset() { *p = paging{seq: p.seq} }

const (
	// noteReadingMore is what the footer says, with the activity dot, while a page is read.
	noteReadingMore = "Reading more commits..."
	// noteHistoryEnd is what the footer says when the user goes past the last commit.
	noteHistoryEnd = "End of history"
	// noteHistoryCapped is what the footer says when the table holds as many commits as it will.
	noteHistoryCapped = "History truncated: use a terminal for older commits"
	// noteFilterLoaded is what the footer says while a filter is on and the history goes on.
	noteFilterLoaded = "The filter only covers the commits loaded so far — clear it to load more"
	// noteHistoryChanged is what the footer says when a reference moved between two pages and the
	// list was read again from the start.
	noteHistoryChanged = "History changed — reloaded"
)

// filterActive says the filter of the Graph level is typed in or applied.
func (m *Model) filterActive() bool {
	bar := m.graph.FilterBar()
	return bar.InEditMode() || bar.SearchQuery() != ""
}

// onLastCommit says the cursor is on the last row shown.
func (m *Model) onLastCommit() bool {
	rows := m.graph.Visible()
	return len(rows) > 0 && m.graph.Cursor() == len(rows)-1
}

// canLoadMore says the history goes on and nothing stops the next page from being read now: the
// first page has answered, no page is being read, and no filter is on (a filter would hide the
// rows the user is waiting for, and says so instead).
func (m *Model) canLoadMore() bool {
	return m.page.More && !m.paging.reading && m.pending&m.levelParts() == 0 && m.repoFail == nil && !m.filterActive()
}

// loadMore starts the read of the next page when the cursor is on the last row and the history goes
// on. It runs in Update: it numbers the request and marks it in flight, and the Cmd it returns
// reads (Rule 110).
func (m *Model) loadMore() tea.Cmd {
	if m.level != keymap.GitGraph || !m.onLastCommit() || !m.canLoadMore() {
		return nil
	}
	m.paging.seq++
	m.paging.reading = true
	return readMoreCommitsCmd(m.ctx, m.gen, m.paging.seq, m.repo, m.reads, m.paging.next)
}

// graphNote is what the Graph level says of the history beyond the rows shown.
func (m Model) graphNote() string {
	switch {
	case m.page.Capped:
		return noteHistoryCapped
	case m.page.More && m.filterActive():
		return noteFilterLoaded
	case m.paging.hitEnd && !m.page.More:
		return noteHistoryEnd
	}
	return ""
}
