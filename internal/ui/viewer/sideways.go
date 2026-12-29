package viewer

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/viewer"
)

// ← and → move the text of a diff sideways, by sideStep cells and with shift by half the text. One
// offset serves both columns; the numbers and the sign stay.

const (
	sideStep = 8
	// sideMinText is the narrowest text that is worth scrolling.
	sideMinText = 20
)

// The reasons the keys are refused, read by the header and by the handler (Rule 130).
const (
	reasonSideWrap   = "Wrap is on — w turns it off to scroll sideways"
	reasonSideNarrow = "Window too narrow to scroll sideways"
	reasonSideFits   = "Every line fits — nothing to scroll"
)

// Seams a test replaces to count the work a key does.
var (
	// composeRow is called for every row of a diff the windowed pane composes.
	composeRow = func() {}
	parseDiff  = diffview.Parse
	tokenize   = viewer.Tokenize
)

// wrapping reports whether the lines of the pane are wrapped, which two columns never are.
func (m Model) wrapping() bool { return m.wrap && (m.pane == nil || m.pane.plan == nil) }

// longest is the width of the longest line, a line that spans the row included.
func (m Model) longest() int { return max(m.longCell, m.longFull) }

// sideRange is how far the offset can go: a line that spans the row has more room than a cell, so
// it only needs what it has beyond the row.
func (m Model) sideRange() int {
	return max(m.longCell-m.pane.textWidth, m.longFull-m.pane.rowWidth, 0)
}

// sideKey is the availability of ← and → on a diff.
func (m Model) sideKey() shortcut.Availability {
	switch {
	case m.wrapping():
		return shortcut.Unavailable(reasonSideWrap)
	case m.pane == nil || m.pane.textWidth < sideMinText:
		return shortcut.Unavailable(reasonSideNarrow)
	case m.sideRange() == 0:
		return shortcut.Unavailable(reasonSideFits)
	}
	return shortcut.Availability{}
}

func (m Model) maxSideOffset() int {
	if !m.sideKey().Enabled() {
		return 0
	}
	return m.sideRange()
}

// scrollSideways handles the four keys. Only a diff has them: any other text ignores them.
func (m Model) scrollSideways(key string) (tea.Model, tea.Cmd) {
	if !m.isDiff() {
		return m, nil
	}
	if a := m.sideKey(); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	step := sideStep
	if key == "shift+left" || key == "shift+right" {
		step = max(m.pane.textWidth/2, 1)
	}
	if key == "left" || key == "shift+left" {
		step = -step
	}
	m.side = min(max(m.side+step, 0), m.maxSideOffset())
	m.paint()
	return m, nil
}

// columnsNote says which columns are on screen while some are not.
func (m Model) columnsNote() string {
	if m.pane == nil || m.wrapping() || m.pane.textWidth == 0 {
		return ""
	}
	total, width, limit := m.longest(), m.pane.textWidth, m.sideRange()
	if m.side == 0 && limit == 0 {
		return ""
	}
	// at the end of the range the last column of the longest line is on screen
	last := min(m.side+width, total)
	if m.side == limit {
		last = total
	}
	note := fmt.Sprintf("columns %d-%d of %d", m.side+1, last, total)
	if m.lineCapped {
		note += fmt.Sprintf(" · line cut at %d cells", diffview.MaxCells)
	}
	return note
}
