package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// LaneColorCount is the number of lane colours a theme declares. A history with more lanes than
// that reuses them in order, so the colour is a help to tell neighbouring lanes apart and never
// what identifies one: the shape of the stroke does (internal/ui/gitgraph/lanedraw).
const LaneColorCount = 8

// LaneColor is the colour of a lane of the commit graph. Lane identities start at 1 and go up
// along the history, so lane n takes colour (n-1) mod LaneColorCount: the same lane keeps its
// colour from the row that opens it to the row that ends it. Lane 0 is no lane (a "…" that
// groups columns, a cell the layout left out) and is dim, like any text that stands for nothing.
func LaneColor(lane uint32) color.Color {
	if lane == 0 {
		return ColorDim
	}
	return ColorLanes[(lane-1)%LaneColorCount]
}

// LaneStyle is the foreground-only style of a lane; datatable supplies the background itself
// (Rule 122), which is also what keeps the lane readable on the selected row.
func LaneStyle(lane uint32) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(LaneColor(lane))
}
