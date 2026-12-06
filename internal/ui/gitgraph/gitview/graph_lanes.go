package gitview

import (
	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/lanedraw"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The lanes of the Graph level: gitgraph.Layout over the commits of the page, drawn by lanedraw
// into the plain text of the Graph cell, with the colour of each lane given as spans of the
// column (Rule 122: the text is measured and cut before it is coloured).
//
// The layout is pure and runs where the page arrives, in Update (Rule 110), never in a render. The
// drawing depends on two things the layout does not: the glyph set (the width condition of the
// terminal) and how many cells the column may take (the width of the window), so it is made again
// when the window changes, from the rows the layout already gave.

const (
	// graphTitleCells is the width of the title of the column, which it never goes under.
	graphTitleCells = 5
	// subjectFloorCells is the least the table leaves the Subject: the floor of its column.
	subjectFloorCells = 16
	// graphReservedCells is what the other columns that are never dropped take beside the Graph
	// column: the two borders of the frame, the padding of three columns (two cells each), the
	// short hash and the floor of the subject. What is left of the window is the most the lanes
	// may take, so the Commit and Subject columns keep their place at every width.
	graphReservedCells = 2 + 3*2 + shortHashCells + subjectFloorCells
)

// graphBudget is the most cells the lanes may take in a window of this width: what the reserved
// columns leave, never under what one lane and its group marker need and never over what the
// layout draws.
func graphBudget(windowWidth int) int {
	return min(max(windowWidth-graphReservedCells, lanedraw.MinCells), lanedraw.MaxCells)
}

// layoutRows lays out the commits of a page on the lanes the pages before it left open. The state
// it returns is the one the next page starts from.
func layoutRows(commits []gitread.Commit, state gitgraph.LaneState) ([]gitgraph.Row, gitgraph.LaneState) {
	in := make([]gitgraph.Commit, len(commits))
	for i, c := range commits {
		in[i] = gitgraph.Commit{Hash: c.Hash, Parents: c.Parents}
	}
	return gitgraph.Layout(in, state)
}

// laneRuns is what a row draws in the Graph column: its text and which lane each stretch of it
// belongs to.
type laneRuns struct {
	text  string
	cells int
	runs  []lanedraw.Run
}

func newLaneRuns(row gitgraph.Row, glyphs lanedraw.Glyphs, budget int) laneRuns {
	d := lanedraw.Draw(row, glyphs, budget)
	return laneRuns{text: d.Text, cells: d.Cells, runs: d.Runs}
}

// graphSpans paints the lanes of a row: one span a run, in the colour of its lane, so a lane has
// the same colour on every row it crosses. What the spans do not cover (the padding the table adds
// to reach the column's width) takes the column's own style.
func graphSpans(r commitRow) []datatable.Span {
	spans := make([]datatable.Span, len(r.lanes.runs))
	for i, run := range r.lanes.runs {
		spans[i] = datatable.Span{Width: run.Cells, Style: theme.LaneStyle(run.Lane)}
	}
	return spans
}

// laneColumnWidth is the width the Graph column takes for these rows: the widest drawing, and at
// least its title.
func laneColumnWidth(rows []commitRow) int {
	w := graphTitleCells
	for _, r := range rows {
		w = max(w, r.lanes.cells)
	}
	return w
}

// redrawLanes draws the rows again from the layout they hold, for a new glyph set or a new
// budget. The cursor stays where it was.
func (m *Model) redrawLanes() {
	items := m.graph.Items()
	if len(items) == 0 {
		return
	}
	rows := make([]commitRow, len(items))
	copy(rows, items)
	glyphs := lanedraw.Auto()
	for i := range rows {
		rows[i].lanes = newLaneRuns(rows[i].layout, glyphs, m.graphCells)
	}
	m.replaceRows(rows)
}
