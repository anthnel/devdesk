// Package lanedraw turns the rows of internal/gitgraph into the text of the Graph column and says
// which lane each stretch of that text belongs to.
//
// The text is plain: no escape sequence, one rune and one cell per glyph, so the table can measure
// and cut it before it is coloured (Rule 122). The colour is not here either: a Drawing says
// "these 3 cells are lane 7" and the caller maps a lane to a style, so the same lane keeps the same
// colour from the row that opens it to the row that ends it.
//
// Two glyph sets exist. Unicode draws the strokes with box-drawing characters and the commit as a
// dot; ASCII draws them with `* | / \ - +`. The box-drawing characters and the dot have an
// ambiguous East Asian width: a terminal in that condition draws them on two cells while the table
// counts one, which shifts every column that follows. Auto picks the set from the width condition
// the table's own measure follows, and neither set holds an emoji or a variation selector.
package lanedraw

import (
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"

	"github.com/anthnel/devdesk/internal/gitgraph"
)

// CellsPerLane is the width of one column of the graph: its glyph and the stroke that joins it to
// the next column.
const CellsPerLane = 2

// markerCells is the room the grouping marker takes: the "…" (".." in ASCII) that stands for the
// columns a row does not draw. The Unicode one is a single cell, but a commit hidden in the group
// is drawn in front of it, and both sets budget the two cells so that a row never changes width
// with the set.
const markerCells = 2

// MinCells is the narrowest graph that can say anything: one lane, a stroke and the marker.
const MinCells = CellsPerLane + markerCells

// MaxCells is the widest graph: MaxLanes columns, the last without its stroke.
const MaxCells = gitgraph.MaxLanes*CellsPerLane - 1

// Glyphs is a set of glyphs. Every glyph is one rune and one cell; Group and GroupAfterNode are one cell in Unicode, two in ASCII, and a group slot is two cells either way.
type Glyphs struct {
	// Name says which set it is, for tests and logs.
	Name string
	// Node is the commit.
	Node string
	// Vertical is a lane that goes through the row; Horizontal is a stroke between two columns.
	Vertical, Horizontal string
	// Corners and tees of the strokes a commit makes to the lanes it opens (Down, no Up) or joins
	// (Up and Down). The names say which arms the glyph has.
	DownLeft, DownRight, DownLeftRight string
	UpLeft, UpRight, UpLeftRight       string
	VerticalLeft, VerticalRight, Cross string
	// Group stands for the columns a row does not draw. GroupAfterNode is what follows the commit
	// in that slot when the commit sits in one of those columns.
	Group, GroupAfterNode string
	// ascii says the set is the ASCII one, whose glyphs follow another rule (see cell).
	ascii bool
}

// Unicode is the set of box-drawing characters and the dot.
var Unicode = Glyphs{
	Name: "unicode", Node: "●", Vertical: "│", Horizontal: "─",
	DownLeft: "╮", DownRight: "╭", DownLeftRight: "┬",
	UpLeft: "╯", UpRight: "╰", UpLeftRight: "┴",
	VerticalLeft: "┤", VerticalRight: "├", Cross: "┼",
	Group: "…", GroupAfterNode: "…",
}

// ASCII is the set of `* | / \ - +`, which every terminal draws on one cell.
var ASCII = Glyphs{
	Name: "ascii", Node: "*", Vertical: "|", Horizontal: "-",
	DownLeft: `\`, DownRight: "/", DownLeftRight: `\`,
	UpLeft: `\`, UpRight: "/", UpLeftRight: `\`,
	VerticalLeft: "+", VerticalRight: "+", Cross: "+",
	Group: "..", GroupAfterNode: ".",
	ascii: true,
}

// For is the set to draw with when the terminal measures ambiguous-width characters as wide
// (eastAsian) or not.
func For(eastAsian bool) Glyphs {
	if eastAsian {
		return ASCII
	}
	return Unicode
}

// Auto is the set for the width condition the table measures with (go-runewidth, which reads the
// locale and RUNEWIDTH_EASTASIAN): the one signal the application has about how the terminal draws
// an ambiguous character.
func Auto() Glyphs { return For(runewidth.DefaultCondition.EastAsianWidth) }

// Run is a stretch of the drawing that belongs to one lane. Lane 0 is no lane: the grouping marker
// and the cells of a lane the layout did not keep.
type Run struct {
	Cells int
	Lane  uint32
}

// Drawing is one row of the graph: its text and, left to right, the lane of every cell of it. The
// runs add up to Cells, and Cells is the width of Text (no run is wider than the glyphs under it).
type Drawing struct {
	Text  string
	Cells int
	Runs  []Run
}

// Draw draws a row in at most maxCells cells (clamped to MinCells..MaxCells). A row that spans
// more columns than fit, or that the layout grouped because it spans more than MaxLanes, shows the
// first columns that do fit and a marker for the rest, so that the columns after the graph never
// move; the commit of a row whose column is in that group is drawn in front of the marker.
func Draw(row gitgraph.Row, g Glyphs, maxCells int) Drawing {
	maxCells = min(max(maxCells, MinCells), MaxCells)
	visible := len(row.Cells)
	hidden := row.Width - visible
	keep := visible
	if hidden > 0 || visible*CellsPerLane-1 > maxCells {
		// Every column but the group keeps its two cells; the group takes markerCells.
		keep = min(visible, (maxCells-markerCells)/CellsPerLane)
	}
	grouped := keep < row.Width

	var d drawer
	for j := 0; j < keep; j++ {
		c := row.Cells[j]
		d.add(g.cell(c), laneOf(c))
		if j < keep-1 || grouped || c.Flags&gitgraph.Right != 0 {
			d.add(g.spacer(row.Cells[j]), spacerLane(row.Cells, j, row.Column))
		}
	}
	if grouped {
		switch {
		case row.Column >= keep:
			lane := uint32(0)
			if row.Column < visible {
				lane = row.Cells[row.Column].Lane
			}
			d.add(g.Node, lane)
			d.add(g.GroupAfterNode, 0)
		default:
			d.add(g.Group, 0)
		}
	}
	return d.done()
}

// drawer builds a Drawing, merging neighbouring stretches of one lane into one run.
type drawer struct {
	text  strings.Builder
	cells int
	runs  []Run
}

func (d *drawer) add(glyph string, lane uint32) {
	n := utf8.RuneCountInString(glyph)
	d.text.WriteString(glyph)
	d.cells += n
	if last := len(d.runs) - 1; last >= 0 && d.runs[last].Lane == lane {
		d.runs[last].Cells += n
		return
	}
	d.runs = append(d.runs, Run{Cells: n, Lane: lane})
}

func (d *drawer) done() Drawing {
	return Drawing{Text: d.text.String(), Cells: d.cells, Runs: d.runs}
}

// laneOf is the lane a cell is drawn in: the lane that runs through it or that the commit belongs
// to, else (a bare horizontal stroke) the lane the connector goes to.
func laneOf(c gitgraph.Cell) uint32 {
	if c.Lane != 0 {
		return c.Lane
	}
	return c.Link
}

// spacerLane is the lane of the stroke between column j and the next: the lane the connector of
// the commit reaches, which is what the cell farthest from the commit holds in Link.
func spacerLane(cells []gitgraph.Cell, j, col int) uint32 {
	c := cells[j]
	if j >= col && j+1 < len(cells) {
		c = cells[j+1]
	}
	if c.Link != 0 {
		return c.Link
	}
	return c.Lane
}

// spacer is the stroke between column j and the next one, or a blank.
func (g Glyphs) spacer(c gitgraph.Cell) string {
	if c.Flags&gitgraph.Right != 0 {
		return g.Horizontal
	}
	return " "
}

// cell is the glyph of one column.
//
// The ASCII set follows the order the layout's own tests draw in: the commit, then a join onto a
// lane that is already open (`+`), then a join that opens a lane (`\` when the connector comes from
// the left, `/` when from the right), then a lane (`|`), then a bare stroke (`-`). A stroke that
// crosses a lane is the lane's glyph, flanked by the strokes either side.
//
// The Unicode set picks by the four arms of the cell. A crossing is a vertical lane between two
// horizontal strokes and a join onto an open lane with a stroke on both sides is the cross: the
// two are told apart by the glyph and not by the colour.
func (g Glyphs) cell(c gitgraph.Cell) string {
	f := c.Flags
	if f&gitgraph.Node != 0 {
		return g.Node
	}
	up, down := f&gitgraph.Up != 0, f&gitgraph.Down != 0
	left, right := f&gitgraph.Left != 0, f&gitgraph.Right != 0
	join := f&gitgraph.Join != 0
	if g.ascii {
		switch {
		case join && up:
			return g.Cross
		case join && left:
			return g.DownLeft
		case join && right:
			return g.DownRight
		case up || down:
			return g.Vertical
		case left || right:
			return g.Horizontal
		}
		return " "
	}
	switch {
	case up && down && left && right:
		if join {
			return g.Cross
		}
		return g.Vertical // a lane crossing a connector
	case up && down && left:
		return g.VerticalLeft
	case up && down && right:
		return g.VerticalRight
	case up && down, up && !left && !right, down && !left && !right:
		return g.Vertical
	case down && left && right:
		return g.DownLeftRight
	case down && left:
		return g.DownLeft
	case down && right:
		return g.DownRight
	case up && left && right:
		return g.UpLeftRight
	case up && left:
		return g.UpLeft
	case up && right:
		return g.UpRight
	case left || right:
		return g.Horizontal
	}
	return " "
}
