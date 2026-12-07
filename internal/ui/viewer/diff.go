package viewer

import (
	"fmt"
	"strings"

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
	// reasonNotWholeable is what `a` says on a document that has no other reading: a diff the viewer did not
	// ask the repository for, or anything that is not a diff.
	reasonNotWholeable = "Only a diff read from the repository can show its whole file"
	// reasonWholeReading is what `a` says while the diff is being read: a second read started now could
	// answer before the first and leave a diff on screen that is not the one the header names.
	reasonWholeReading = "Wait for the diff to be read — esc cancels it"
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
	case !ok:
		return shortcut.Unavailable(reasonNotWholeable)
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
	if first+wholeLanding > m.textViewport.Height() {
		m.restoreTop(first - wholeLanding)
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
		m.textViewport.SetYOffset(row)
		return
	}
	m.textViewport.GotoTop()
}

// parseDiff reads the unified text once per document, which is the part of the layout that does not
// depend on the width.
func (m *Model) parseDiff() {
	m.diff = nil
	if m.isDiff() {
		m.diff = diffview.Parse(m.doc.Text)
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

// rebuildSplit draws the diff in two columns and hands it to the viewport. It reports false when the
// layout cannot hold the width, in which case the caller draws the unified text.
//
// A search keeps the rows that hold a matching line of the document and marks the occurrence inside
// the cell: what is looked for is the unified text, as in one column, and the `+` or `-` in front of
// a line is part of that text.
func (m *Model) rebuildSplit() bool {
	width := max(m.textViewport.Width()-frameBorders, 0)
	hatch, sep, cut := diffGlyphs()
	opts := diffview.Options{Width: width, Hatch: hatch, Sep: sep, Cut: cut}

	query := strings.TrimSpace(m.bar.SearchQuery())
	if query != "" {
		found := make(map[int][]diffview.Span)
		for _, line := range m.lines {
			if ranges := viewer.MatchRanges(line.Plain, query, m.caseSensitive); len(ranges) > 0 {
				spans := make([]diffview.Span, len(ranges))
				for i, r := range ranges {
					spans[i] = diffview.Span(r)
				}
				found[line.Num] = spans
			}
		}
		opts.Matches = func(doc int) []diffview.Span { return found[doc] }
	}

	res, ok := diffview.Render(m.diff, opts)
	if !ok {
		return false
	}

	m.matchedLines = len(m.lines)
	if query != "" {
		m.matchedLines = res.Kept
	}
	m.rowOfLine = make(map[int]int, len(res.Lines))
	m.docOfRow = make([]int, 0, len(res.Lines))

	// A style is rendered once per kind of segment and its escape sequences are reused for every
	// row: rendering fifteen thousand rows segment by segment through lipgloss is what takes the
	// time, and the sequences of one style never change.
	styles := make(map[diffStyleKey]styledRun, 16)
	pad := theme.Bg(strings.Repeat(" ", max(m.textViewport.Width()-width, 0)))
	var b strings.Builder
	out := make([]string, 0, len(res.Lines))
	for row, line := range res.Lines {
		b.Reset()
		for _, seg := range line.Segs {
			key := diffStyleKey{role: seg.Role, gutter: seg.Gutter, changed: seg.Changed, match: seg.Match}
			run, ok := styles[key]
			if !ok {
				run = newStyledRun(diffStyle(key, m.highlight))
				styles[key] = run
			}
			b.WriteString(run.pre)
			b.WriteString(seg.Text)
			b.WriteString(run.post)
		}
		// Completed to the pane with the background, like every row of the one-column layout
		// (Rule 115): the frame's two columns are the router's to wrap or trim.
		b.WriteString(pad)
		out = append(out, b.String())

		first := line.Docs[0]
		if first == 0 {
			first = line.Docs[1]
		}
		m.docOfRow = append(m.docOfRow, first)
		for _, doc := range line.Docs {
			if _, seen := m.rowOfLine[doc]; !seen && doc != 0 {
				m.rowOfLine[doc] = row
			}
		}
	}

	if len(out) == 0 {
		out = append(out, theme.PadWithBg(theme.DimStyle.Render(m.emptyTextMessage()), width))
		m.docOfRow = append(m.docOfRow, 0)
	}
	m.textViewport.SetContent(strings.Join(out, "\n"))
	return true
}
