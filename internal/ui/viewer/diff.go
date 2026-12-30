package viewer

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/viewer"
)

// A diff can be shown in two columns, the old text on the left and the new on the right, with the
// lines aligned (internal/diffview). The document is still the unified text: the search, the copy
// and the line the `g` prompt would count read it, and only what is drawn is another layout of it.

const (
	// splitAutoWidth is the width from which a diff opens in two columns by itself: with 120 cells
	// each column holds a line of about 50 characters, the width of most code.
	splitAutoWidth = 120
	// splitMinWidth is the narrowest the two columns can be asked for with `d`: below it a column
	// holds under 30 characters and the cut text says nothing.
	splitMinWidth = 80
	// frameBorders are the two columns the router's frame takes off the width the view is given
	// (a border on each side): a line of the full width would be wrapped there. Both thresholds are
	// the terminal's, the layout is drawn in what is left.
	frameBorders = 2
)

// diffLayout is how a diff is laid out. Auto follows the width; the other two are the user's choice
// and last for as long as the viewer is open.
type diffLayout uint8

const (
	diffAuto diffLayout = iota
	diffUnified
	diffSplit
)

// The reasons a key of the layout is refused. One computation (splitRefusal, layoutKey) says them to
// the header, which greys the key, and to the handler, which says it in the footer (Rule 130).
const (
	reasonNotADiff       = "Only a diff can be shown in two columns"
	reasonSplitNoWrap    = "Lines are cut in two columns — d shows one column"
	reasonSplitNumbers   = "Two columns always show the line numbers — d shows one column"
	reasonSplitNoGoto    = "Go to line counts the lines of one column — d shows one column"
	reasonTooNarrowSplit = "Two columns need %d columns or more"
	// reasonNotWholeable is what `a` says on a document that is not a diff.
	reasonNotWholeable = "Only a diff read from the repository can show its whole file"
	// reasonWholeReading is what `a` says while the diff is being read: a second read started now could
	// answer before the first and leave a diff on screen that is not the one the header names.
	reasonWholeReading = "Wait for the diff to be read — esc cancels it"
	// reasonNoWholeFile is what `a` says on a diff whose source has no whole-file reading.
	reasonNoWholeFile = "Whole file view is not available for this diff"
)

// isDiff reports whether the document is a diff, which is what has a layout.
func (m Model) isDiff() bool { return m.doc.Kind == viewer.KindDiff }

// split reports whether the diff is drawn in two columns right now: the layout the user chose or the
// width gives, where the width allows it at all.
func (m Model) split() bool {
	if !m.isDiff() || m.diff == nil || m.display != displayText {
		return false
	}
	width := m.textViewport.Width()
	switch m.diffLayout {
	case diffSplit:
		return width >= splitMinWidth
	case diffAuto:
		return width >= splitAutoWidth
	}
	return false
}

// layoutKey is the availability of `d`: the document must be a diff, and a diff in one column needs
// the width for two. Going back to one column is always possible.
func (m Model) layoutKey() shortcut.Availability {
	switch {
	case !m.isDiff():
		return shortcut.Unavailable(reasonNotADiff)
	case m.split():
		return shortcut.Availability{}
	case m.textViewport.Width() < splitMinWidth:
		return shortcut.Unavailable(fmt.Sprintf(reasonTooNarrowSplit, splitMinWidth))
	}
	return shortcut.Availability{}
}

// splitRefusal is the availability of a key of the text pane that has no meaning in two columns: the
// wrap (a line is cut), the line numbers (always shown, and the file's own) and the jump to a line.
func (m Model) splitRefusal(reason string) shortcut.Availability {
	if m.split() {
		return shortcut.Unavailable(reason)
	}
	return shortcut.Availability{}
}

// toggleWrap is `w`, refused in two columns, where a line is cut.
func (m Model) toggleWrap() (tea.Model, tea.Cmd) {
	if a := m.splitRefusal(reasonSplitNoWrap); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	m.wrap = !m.wrap
	m.rebuildText()
	return m, nil
}

// toggleNumbers is `n`, refused in two columns, where the file's own numbers are always shown.
func (m Model) toggleNumbers() (tea.Model, tea.Cmd) {
	if a := m.splitRefusal(reasonSplitNumbers); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	m.toggleLineNumbers()
	return m, nil
}

// gotoKey is `g`, refused in two columns, where the lines of one column are not on screen.
func (m Model) gotoKey() (tea.Model, tea.Cmd) {
	if a := m.splitRefusal(reasonSplitNoGoto); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	return m, m.activateGoto()
}

// wholeable is the source of a diff that reads both ways, which is what `a` needs.
func (m Model) wholeable() (viewer.Expandable, bool) {
	src, ok := m.source.(viewer.Expandable)
	return src, ok && m.isDiff()
}

// wholeKey is the availability of `a`, one computation for the header and for the handler (Rule 130).
func (m Model) wholeKey() shortcut.Availability {
	switch _, ok := m.wholeable(); {
	case !m.isDiff():
		return shortcut.Unavailable(reasonNotWholeable)
	case !ok:
		return shortcut.Unavailable(reasonNoWholeFile)
	case m.loading:
		return shortcut.Unavailable(reasonWholeReading)
	}
	return shortcut.Availability{}
}

// toggleWholeFile is `a`. The other reading is another read of the repository, so the source that reads the
// other way is loaded again, in a Cmd like every read the viewer does (Rule 110). It is only a candidate until
// its text arrives (m.pending): the source, the header and the wording of the key keep saying what is on screen,
// so a read that fails or is cancelled leaves the old diff and the old words, and a success replaces both.
func (m Model) toggleWholeFile() (tea.Model, tea.Cmd) {
	if a := m.wholeKey(); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	src, _ := m.wholeable()
	m.pending = src.WithWholeFile(!src.WholeFile())
	m.loading = true
	return m, loadCmd(m.pending)
}

// settlePending ends the candidate of `a` when its read answers: it becomes the source on success and is
// dropped on a failure or a cancellation.
func (m *Model) settlePending(err error) {
	if m.pending != nil && err == nil {
		m.source = m.pending
	}
	m.pending = nil
}

// cancelReads ends the reads a source of this viewer may have running: the source's own and the candidate's.
func (m Model) cancelReads() {
	if src, ok := m.source.(viewer.Cancellable); ok {
		src.Cancel()
	}
	if src, ok := m.pending.(viewer.Cancellable); ok {
		src.Cancel()
	}
}

// wholeLanding is how many lines of the file stay above the first changed line when a whole file opens
// there, the context git itself shows by default.
const wholeLanding = 3

// landAfterLoad places the pane on a document that has just arrived: back on the line a reload left,
// otherwise where a first reading of it opens. A line the new text no longer has leaves the top.
func (m *Model) landAfterLoad(anchor int) {
	if anchor != 0 {
		m.restoreTop(anchor)
		return
	}
	m.landOnFirstChange()
}

// landOnFirstChange scrolls a whole-file diff to its first changed line, with a few lines above it: a file
// that opens at its first line would leave the change screens away, which is the one place the reader
// came to look at. A change that the first page already shows leaves the diff at its top, header
// included; so does a diff with nothing changed or whose line is not on screen.
func (m *Model) landOnFirstChange() {
	if src, ok := m.wholeable(); !ok || !src.WholeFile() || m.diff == nil {
		return
	}
	first := 0
	for _, row := range m.diff.Rows {
		if row.Kind != diffview.RowCode {
			continue
		}
		if row.Old.Kind == diffview.CellDeleted {
			first = row.Old.Doc
		}
		if row.New.Kind == diffview.CellAdded && (first == 0 || row.New.Doc < first) {
			first = row.New.Doc
		}
		if first != 0 {
			break
		}
	}
	// in rows of the pane: folded and wrapped lines make them differ from the document's
	if row, ok := m.rowOfLine[first]; ok && first != 0 && row+1+wholeLanding > m.textViewport.Height() {
		m.scroll(func(v *viewport.Model) { v.SetYOffset(row - wholeLanding) })
	}
}

// toggleDiffLayout is `d`. It keeps the reader on the same line of the document.
func (m Model) toggleDiffLayout() (tea.Model, tea.Cmd) {
	if a := m.layoutKey(); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	anchor := m.topDocLine()
	if m.split() {
		m.diffLayout = diffUnified
	} else {
		m.diffLayout = diffSplit
	}
	m.rebuildText()
	m.restoreTop(anchor)
	return m, nil
}

// topDocLine is the line of the document at the top of the pane, 0 when the pane is empty.
func (m Model) topDocLine() int {
	if row := m.textViewport.YOffset(); row >= 0 && row < len(m.docOfRow) {
		return m.docOfRow[row]
	}
	return 0
}

// restoreTop scrolls so that a line of the document is at the top of the pane again, after a change
// of layout moved every row. A line that is not on screen any more leaves the pane at the top.
func (m *Model) restoreTop(doc int) {
	if row, ok := m.rowOfLine[doc]; ok && doc != 0 {
		m.scroll(func(v *viewport.Model) { v.SetYOffset(row) })
		return
	}
	m.scroll(scrollTop)
}

// parseDiff reads the unified text once per document, which is the part of the layout that does not
// depend on the width.
func (m *Model) parseDiff() {
	m.diff, m.longCell, m.longFull, m.lineCapped = nil, 0, 0, false
	if m.isDiff() {
		m.diff = parseDiff(m.doc.Text)
	}
	m.foldDocument()
	if m.diff != nil {
		m.longCell, m.longFull, m.lineCapped = m.diff.Longest(m.fold.folds, 0)
	}
}

// diffGlyphs are the hatch of the cell that faces nothing, the line between the columns and the mark
// of a cut text: box drawing and `…`, or ASCII (`/`, `|` and two dots) where the terminal draws
// ambiguous-width characters on two cells, which would shift every cell after them (the lanes of
// the git view make the same choice).
func diffGlyphs() (hatch, sep, cut string) {
	if eastAsianWidth() {
		return "/", "|", ".."
	}
	return "╱", "│", "…"
}

// eastAsianWidth is the width condition the tables measure with, a variable so a test can set it.
var eastAsianWidth = func() bool { return runewidth.DefaultCondition.EastAsianWidth }

// layoutSplit places the rows of the two columns in the pane. It reports false when the layout cannot
// hold the width, in which case the caller lays the unified text out.
//
// A search keeps the rows that hold a matching line of the document and marks the occurrence inside
// the cell: what is looked for is the unified text, as in one column, and the `+` or `-` in front of
// a line is part of that text.
func (m *Model) layoutSplit(p *diffPane) bool {
	width := max(m.textViewport.Width()-frameBorders, 0)
	hatch, sep, cut := diffGlyphs()
	opts := diffview.Options{Width: width, Hatch: hatch, Sep: sep, Cut: cut, Folds: m.fold.folds}

	if p.found != nil {
		opts.Matches = func(doc int) []diffview.Span {
			var spans []diffview.Span
			for _, r := range p.found[doc] {
				spans = append(spans, diffview.Span(r))
			}
			return spans
		}
	}

	plan, ok := diffview.Layout(m.diff, opts)
	if !ok {
		return false
	}
	p.plan, p.rowWidth, p.textWidth = plan, width, plan.TextWidth()

	m.matchedLines = m.shownLines()
	if p.found != nil {
		m.matchedLines = plan.Kept()
	}
	m.rowOfLine = make(map[int]int, plan.Len())
	m.docOfRow = make([]int, 0, plan.Len())
	for row := range plan.Len() {
		docs := plan.Docs(row)
		first := docs[0]
		if first == 0 {
			first = docs[1]
		}
		if fold, ok := plan.FoldAt(row); ok {
			first, docs[0] = fold.First, fold.First
		}
		m.docOfRow = append(m.docOfRow, first)
		for _, doc := range docs {
			if _, seen := m.rowOfLine[doc]; !seen && doc != 0 {
				m.rowOfLine[doc] = row
			}
		}
	}
	return true
}

// splitRow draws one row of the two columns.
func (m Model) splitRow(p *diffPane, row int) string {
	var b strings.Builder
	for _, seg := range p.plan.Line(row, m.side).Segs {
		key := diffStyleKey{role: seg.Role, gutter: seg.Gutter, changed: seg.Changed, match: seg.Match}
		// A style is rendered once per kind of segment and its escape sequences are reused for every
		// row: lipgloss segment by segment is what takes the time.
		run, ok := p.styles[key]
		if !ok {
			run = newStyledRun(diffStyle(key, m.highlight))
			p.styles[key] = run
		}
		b.WriteString(run.pre)
		b.WriteString(seg.Text)
		b.WriteString(run.post)
	}
	// Completed to the pane with the background, like every row of the one-column layout
	// (Rule 115): the frame's two columns are the router's to wrap or trim.
	b.WriteString(theme.Bg(strings.Repeat(" ", max(m.textViewport.Width()-p.rowWidth, 0))))
	return b.String()
}
