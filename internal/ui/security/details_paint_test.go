package security

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// DEVDESK-976: the frame of a finding's detail is painted whole. The text is one
// column of at most maxColumnWidth cells (DEVDESK-751, kept), but every cell of
// the frame the router leaves the view (its width less the two border cells, its
// height) is on ColorBackground: the right of each line, and the rows under a
// finding shorter than the viewport. These tests read the cells of Render(),
// never the router's repaint, which only covers lines made of spaces alone.

// paintSizes are the terminals of the grid (width x height). The router hands the
// view the terminal's width and twelve rows less.
var paintSizes = []struct{ width, height int }{
	{80, 24}, {100, 30}, {120, 35}, {175, 38}, {200, 50},
}

// paintViewHeight is the height of the view's viewport at terminal height h.
func paintViewHeight(h int) int { return h - 12 }

// paintBG is the background every cell of the frame must have.
func paintBG() string { return theme.Hex(theme.ColorBackground) }

// paintFindings are the three findings of the grid: a long one that is taller
// than the viewport at the small sizes, a short one that leaves rows under it at
// the large ones, and one with every section.
func paintFindings() map[string]scan.Finding {
	return map[string]scan.Finding{
		"long":     renderFailureFixture(),
		"short":    minimalFinding(),
		"complete": fullFinding(),
	}
}

// requirePainted checks the rendered detail of m is viewWidth-2 by m.height cells,
// all painted.
func requirePainted(t *testing.T, m Model) {
	t.Helper()
	testutil.AssertPainted(t, m.Render(), max(m.width-2, 1), m.height, paintBG())
}

func TestTheFindingDetailPaintsEveryCellOfItsFrame(t *testing.T) {
	for _, size := range paintSizes {
		for name, f := range paintFindings() {
			t.Run(fmt.Sprintf("%dx%d/%s", size.width, size.height, name), func(t *testing.T) {
				m := openDetail(t, f, size.width, paintViewHeight(size.height))
				if got := m.detailsViewport.Width(); got != size.width-2 {
					t.Fatalf("viewport width = %d, want %d", got, size.width-2)
				}
				requirePainted(t, m)
			})
		}
	}
}

// With no finding selected the detail says so, and the frame around that line
// is painted like any other (the nil branch of buildDetailsContent).
func TestTheNoFindingDetailIsPaintedToo(t *testing.T) {
	for _, size := range paintSizes {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := openDetail(t, minimalFinding(), size.width, paintViewHeight(size.height))
			m.selectedFinding = nil
			m.detailsViewport.SetContent(m.buildDetailsContent())
			requirePainted(t, m)
		})
	}
}

// A finding that fits leaves rows under its text: they are painted by the view,
// not left to whoever draws around it.
func TestAShortFindingPaintsTheRowsUnderIt(t *testing.T) {
	m := openDetail(t, minimalFinding(), 200, paintViewHeight(50))
	total := m.detailsViewport.TotalLineCount()
	if total >= m.height {
		t.Fatalf("the short finding is %d lines, not shorter than the %d-row viewport: the test proves nothing", total, m.height)
	}
	rows := testutil.Cells(m.Render())
	if len(rows) != m.height {
		t.Fatalf("frame has %d rows, want %d", len(rows), m.height)
	}
	for r := total; r < len(rows); r++ {
		if len(rows[r]) != 198 {
			t.Errorf("row %d (under the text) is %d cells wide, want 198", r, len(rows[r]))
		}
		for c, cell := range rows[r] {
			if cell.BG != paintBG() {
				t.Errorf("row %d, col %d (under the text) has background %q, want %q", r, c, cell.BG, paintBG())
				break
			}
		}
	}
}

// The detail opened from a grouped list is the same view, the same viewport.
func TestTheDetailOpenedFromAGroupIsPaintedToo(t *testing.T) {
	m := groupedModel(t, 160)
	m = feed(t, m, testutil.Resize(175, paintViewHeight(38)))
	m = openedGroup(t, m, "openssl")
	m = cursorOnMember(t, m, "CVE-2")
	m = feed(t, m, testutil.Key("enter"))
	if m.state != StateDetails || m.detailsParent != StateGroup {
		t.Fatalf("state %v, parent %v: want the detail under its group", m.state, m.detailsParent)
	}
	if m.selectedFinding == nil || m.selectedFinding.ID != "CVE-2" {
		t.Fatalf("selected finding = %+v, want CVE-2", m.selectedFinding)
	}
	requirePainted(t, m)
}

// textColumnEnd is the column of the last cell holding a visible glyph on any row
// of the frame (zero when none), and widest is the largest such column of a row.
func textColumnEnd(frame string) (widest int) {
	for _, row := range testutil.Cells(frame) {
		for c, cell := range row {
			if strings.TrimSpace(cell.Glyph) != "" {
				widest = max(widest, c)
			}
		}
	}
	return widest
}

// Painting the frame does not widen the text: it stays in the column of
// maxColumnWidth cells after one cell of padding (DEVDESK-751).
func TestTheTextKeepsItsColumnOf110Cells(t *testing.T) {
	for _, width := range []int{175, 200} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := openDetail(t, fullFinding(), width, 60)
			widest := textColumnEnd(m.Render())
			if widest > maxColumnWidth {
				t.Errorf("text reaches column %d, want at most %d (one padding cell, %d of text)", widest, maxColumnWidth, maxColumnWidth)
			}
			if widest < 100 {
				t.Errorf("the widest text line ends at column %d, want at least 100: the column is no longer used", widest)
			}
		})
	}
}

// rawDetailLines is how many lines the text builders emit for the finding m has
// open, sections joined by one blank line, and the one-cell padding above and
// below. It is computed from the builders, never from the rendered block, so a
// block that re-wraps its lines cannot hide behind itself. The list of builders
// mirrors buildDetailsContent, in the same order: a section added there is added
// here too, or this count falls short.
func rawDetailLines(m Model) int {
	f := *m.selectedFinding
	tx := newDetailsText(m.detailsTextWidth())
	n, sections := 0, 0
	for _, section := range [][]string{
		m.detailsHeader(f, tx), m.detailsFix(f, tx), m.detailsChange(f, tx),
		m.detailsWhy(f, tx), m.detailsOutput(f, tx), m.detailsReferences(f, tx),
	} {
		if len(section) == 0 {
			continue
		}
		for _, line := range section {
			n += strings.Count(line, "\n") + 1
		}
		sections++
	}
	return n + max(sections-1, 0) + 2
}

// Painting adds columns, never lines: a block rendered narrower than its text
// would wrap it, and the scroll range would change with it.
func TestPaintingAddsNoLine(t *testing.T) {
	for _, size := range paintSizes {
		for name, f := range paintFindings() {
			t.Run(fmt.Sprintf("%dx%d/%s", size.width, size.height, name), func(t *testing.T) {
				m := openDetail(t, f, size.width, paintViewHeight(size.height))
				want := rawDetailLines(m)
				if got := len(plainLines(m)); got != want {
					t.Errorf("the content is %d lines, the text builders emit %d: a line was wrapped", got, want)
				}
				if got := m.detailsViewport.TotalLineCount(); got != want {
					t.Errorf("the viewport holds %d lines, want %d", got, want)
				}
				for i, line := range plainLines(m) {
					if w := ansi.StringWidth(strings.TrimRight(line, " ")); w > 1+m.detailsTextWidth() {
						t.Errorf("line %d is %d cells of text, more than 1+%d", i, w, m.detailsTextWidth())
					}
				}
			})
		}
	}
}

// filling is a finding with an unbreakable word, so a line of its text is cut at
// the text width and a block rendered without a width is exactly as wide as the
// frame at the sizes where the text width is the viewport's (no cap yet).
func filling() scan.Finding {
	f := ksv0001(strings.Repeat("a", 400))
	f.References = nil
	return f
}

// Where the text already spans the frame, it is painted today: this is the case
// that held at 80 and 100 columns and must keep holding (the cap of 110 cells
// only shows from 114 columns).
func TestATextAsWideAsTheFrameIsPaintedAtSmallSizes(t *testing.T) {
	for _, size := range []struct{ width, height int }{{80, 24}, {100, 30}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := openDetail(t, filling(), size.width, paintViewHeight(size.height))
			if got := textColumnEnd(m.Render()); got < size.width-8 {
				t.Fatalf("the text ends at column %d: the fixture does not fill the frame", got)
			}
			requirePainted(t, m)
		})
	}
}

// The same finding where the cap applies: the frame is painted past the text.
func TestACappedTextIsPaintedToTheRightOfItsColumn(t *testing.T) {
	for _, size := range []struct{ width, height int }{{120, 35}, {175, 38}, {200, 50}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := openDetail(t, filling(), size.width, paintViewHeight(size.height))
			if got := textColumnEnd(m.Render()); got > maxColumnWidth {
				t.Fatalf("the text ends at column %d, past the cap of %d", got, maxColumnWidth)
			}
			requirePainted(t, m)
		})
	}
}

// The footer says which lines are on screen, from the same viewport: the range is
// right at the top, at the end, and after a page, and a finding that fits says
// nothing.
func TestTheScrollRangeIsRightOnAPaintedDetail(t *testing.T) {
	const viewH = 20
	m := openDetail(t, renderFailureFixture(), 175, viewH)
	n := rawDetailLines(m)
	if n <= viewH {
		t.Fatalf("the render failure is %d lines, not taller than %d: the test proves nothing", n, viewH)
	}
	if got, want := m.status().Text, fmt.Sprintf("Lines 1-%d of %d", viewH, n); got != want {
		t.Errorf("at the top: status = %q, want %q", got, want)
	}

	m = feed(t, m, testutil.Key("end"))
	if got, want := m.status().Text, fmt.Sprintf("Lines %d-%d of %d", n-viewH+1, n, n); got != want {
		t.Errorf("after end: status = %q, want %q", got, want)
	}

	m = feed(t, m, testutil.Key("home"))
	if got, want := m.status().Text, fmt.Sprintf("Lines 1-%d of %d", viewH, n); got != want {
		t.Errorf("after home: status = %q, want %q", got, want)
	}

	m = feed(t, m, testutil.Key("pgdown"))
	off := m.detailsViewport.YOffset()
	if off <= 0 {
		t.Fatalf("pgdown left the offset at %d", off)
	}
	if got, want := m.status().Text, scrollPosition(off, viewH, n); got != want {
		t.Errorf("after pgdown: status = %q, want %q", got, want)
	}

	short := openDetail(t, minimalFinding(), 175, viewH)
	if got := short.status().Text; got != "" {
		t.Errorf("a finding that fits says %q, want nothing", got)
	}
}

func TestTheDetailStaysPaintedAfterAResize(t *testing.T) {
	m := openDetail(t, renderFailureFixture(), 120, paintViewHeight(35))
	requirePainted(t, m)
	for _, size := range []struct{ width, height int }{{200, 50}, {80, 24}, {175, 38}} {
		m = feed(t, m, testutil.Resize(size.width, paintViewHeight(size.height)))
		if m.state != StateDetails {
			t.Fatalf("resize to %dx%d left the detail: state %v", size.width, size.height, m.state)
		}
		if got := m.detailsViewport.Width(); got != size.width-2 {
			t.Errorf("%dx%d: viewport width = %d, want %d", size.width, size.height, got, size.width-2)
		}
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) { requirePainted(t, m) })
	}

	// A finding that fits, then a taller terminal: the new rows are painted.
	s := openDetail(t, minimalFinding(), 100, paintViewHeight(30))
	requirePainted(t, s)
	s = feed(t, s, testutil.Resize(200, paintViewHeight(50)))
	requirePainted(t, s)
}

// A very small terminal: nothing panics and nothing overflows the frame.
func TestATinyTerminalDoesNotBreakTheDetail(t *testing.T) {
	for _, size := range []struct{ width, height int }{{1, 1}, {3, 2}, {10, 5}, {30, 12}} {
		for name, f := range paintFindings() {
			t.Run(fmt.Sprintf("%dx%d/%s", size.width, size.height, name), func(t *testing.T) {
				m := openDetail(t, f, size.width, size.height)
				frame := m.Render()
				limit := max(size.width-2, 1)
				for i, line := range strings.Split(frame, "\n") {
					if w := ansi.StringWidth(line); w > limit {
						t.Errorf("row %d is %d cells, more than %d", i, w, limit)
					}
				}
				if size.width >= 10 {
					testutil.AssertPainted(t, frame, limit, size.height, paintBG())
				}
			})
		}
	}
}
