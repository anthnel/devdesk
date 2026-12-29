package viewer

import (
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/viewport"

	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/viewer"
)

// The pane of a diff is windowed: rebuildText only says what each row is, the viewport is handed as
// many lines as there are rows, and the rows on screen are the only ones drawn (paint). Every move
// of the vertical or horizontal offset therefore paints again; the vertical ones go through scroll.

// paneRow is a row of the one-column layout: an index in m.lines and, wrapped, which piece of it; or
// ^i for the row that replaces fold i.
type paneRow struct{ line, seg int }

// diffPane is what the rows of a diff are drawn from.
type diffPane struct {
	rows []paneRow      // one column
	plan *diffview.Plan // two columns
	// found are the occurrences of the search by document line, nil when no search is running.
	found map[int][]viewer.Range
	code  []bool // one column: the lines of a hunk, by document line
	// rowWidth is the cells a row has for text, sign included; textWidth is what scrolls.
	rowWidth, textWidth int
	styles              map[diffStyleKey]styledRun
	// the last wrapped line, whose rows follow each other
	wrappedLine int
	wrapped     [][]viewer.Token
}

func (p *diffPane) len() int {
	if p.plan != nil {
		return p.plan.Len()
	}
	return len(p.rows)
}

// scrollTop and scrollBottom are the moves of scroll that have no argument.
func scrollTop(v *viewport.Model)    { v.GotoTop() }
func scrollBottom(v *viewport.Model) { v.GotoBottom() }

// scroll is the one way the pane moves up or down: a row that comes on screen has to be drawn.
func (m *Model) scroll(move func(*viewport.Model)) {
	move(&m.textViewport)
	m.paint()
}

// rebuildDiff lays the diff out, in two columns where they are asked for and fit, and draws the screen.
func (m *Model) rebuildDiff() {
	p := &diffPane{found: m.foundLines(), styles: make(map[diffStyleKey]styledRun, 16)}
	if !m.split() || !m.layoutSplit(p) {
		m.layoutUnified(p)
	}
	m.pane = p
	m.side = min(m.side, m.maxSideOffset())
	m.paint()
}

// foundLines are the occurrences of the search, nil when none is running.
func (m Model) foundLines() map[int][]viewer.Range {
	query := strings.TrimSpace(m.bar.SearchQuery())
	if query == "" {
		return nil
	}
	found := make(map[int][]viewer.Range)
	for _, line := range m.lines {
		if line.Hidden {
			continue
		}
		if ranges := viewer.MatchRanges(line.Plain, query, m.caseSensitive); len(ranges) > 0 {
			found[line.Num] = ranges
		}
	}
	return found
}

// layoutUnified places one row per line, or per piece of a wrapped line.
func (m *Model) layoutUnified(p *diffPane) {
	p.code = m.diff.CodeLines()
	p.rowWidth = max(m.textViewport.Width()-frameBorders-m.gutterWidth(), 0)
	p.textWidth = max(p.rowWidth-1, 0) // the sign stays

	p.rows = make([]paneRow, 0, len(m.lines))
	m.matchedLines = 0
	m.rowOfLine = make(map[int]int, len(m.lines))
	m.docOfRow = make([]int, 0, len(m.lines))
	replaced := m.replacedLines(p)
	for i, line := range m.lines {
		if f, ok := replaced[line.Num]; ok {
			m.rowOfLine[line.Num] = len(p.rows)
			p.rows = append(p.rows, paneRow{line: ^f})
			m.docOfRow = append(m.docOfRow, line.Num)
		}
		if line.Hidden || p.found != nil && p.found[line.Num] == nil {
			continue
		}
		m.matchedLines++
		m.rowOfLine[line.Num] = len(p.rows)
		pieces := 1
		if m.wrap && p.rowWidth > 0 { // the count wrapTokens makes
			pieces = max((utf8.RuneCountInString(line.Plain)+p.rowWidth-1)/p.rowWidth, 1)
		}
		for seg := range pieces {
			p.rows = append(p.rows, paneRow{line: i, seg: seg})
			m.docOfRow = append(m.docOfRow, line.Num)
		}
	}
}

// replacedLines are the folds that have a row of their own, by their first line; a search has none.
func (m Model) replacedLines(p *diffPane) map[int]int {
	if p.found != nil {
		return nil
	}
	out := make(map[int]int, len(m.fold.folds))
	for i, fold := range m.fold.folds {
		if fold.Text != "" {
			out[fold.First] = i
		}
	}
	return out
}

// paint draws the rows on screen; the others stay empty, which the viewport measures for nothing.
func (m *Model) paint() {
	p := m.pane
	if p == nil {
		return
	}
	if p.len() == 0 {
		message := theme.DimStyle.Render(m.emptyTextMessage())
		m.docOfRow = []int{0}
		m.textViewport.SetContent(theme.PadWithBg(message, m.textViewport.Width()))
		return
	}
	lines := make([]string, p.len())
	m.textViewport.SetContentLines(lines) // clamps the offset before the window is read
	top := m.textViewport.YOffset()
	for row := top; row < min(top+m.textViewport.Height(), len(lines)); row++ {
		composeRow()
		if p.plan != nil {
			lines[row] = m.splitRow(p, row)
		} else {
			lines[row] = m.unifiedRow(p, row)
		}
	}
	m.textViewport.SetContentLines(lines)
}

// unifiedRow draws one row of the one-column layout.
func (m Model) unifiedRow(p *diffPane, row int) string {
	r := p.rows[row]
	if r.line < 0 {
		return m.foldRow(p, m.fold.folds[^r.line])
	}
	line := m.lines[r.line]
	gutter := m.renderGutter(line.Shown, r.seg == 0)
	if !m.wrap || p.rowWidth == 0 {
		// completed to the pane like splitRow: the frame's two columns are the router's (Rule 115)
		return theme.PadWithBg(gutter+m.cutLine(p, line), m.textViewport.Width())
	}
	if p.wrapped == nil || p.wrappedLine != line.Num {
		p.wrappedLine = line.Num
		p.wrapped = wrapTokens(viewer.MarkMatches(line.Tokens, p.found[line.Num]), p.rowWidth)
	}
	body := renderSegment(p.wrapped[r.seg], line.Level, false)
	return theme.PadWithBg(gutter+body, m.textViewport.Width())
}

// foldRow draws the row that replaces a header, over the gutter and the text, cut and never scrolled.
func (m Model) foldRow(p *diffPane, fold diffview.Fold) string {
	_, _, cut := diffGlyphs()
	width := m.gutterWidth() + p.rowWidth
	var b strings.Builder
	for _, piece := range diffview.Clip(fold.Row(width, cut), diffview.Window{Width: width, Cut: cut}) {
		b.WriteString(piece.Text)
	}
	style := diffStyle(diffStyleKey{role: diffview.RoleFile}, m.highlight)
	return theme.PadWithBg(style.Render(b.String()), m.textViewport.Width())
}

// cutLine draws the window of a line that is not wrapped, exactly rowWidth cells: the sign of a line
// of a hunk stays in front, the rest moves with the sideways offset.
func (m Model) cutLine(p *diffPane, line docLine) string {
	tokens := viewer.MarkMatches(line.Tokens, p.found[line.Num])
	text, sign, width := line.Plain, 0, p.rowWidth
	if width > 0 && text != "" && line.Num < len(p.code) && p.code[line.Num] {
		sign, width = 1, width-1
	}

	// the colour of the line, for its marks and blanks
	base := viewer.Token{Class: viewer.ClassText}
	if len(line.Tokens) > 0 {
		base.Class = line.Tokens[0].Class
	}
	var out, run strings.Builder
	current := base
	flush := func() {
		if run.Len() > 0 {
			out.WriteString(runStyle(current, line.Level, false).Render(run.String()))
			run.Reset()
		}
	}
	add := func(s string, t viewer.Token) {
		if t.Class != current.Class || t.Match != current.Match {
			flush()
			current = t
		}
		run.WriteString(s)
	}
	next, end := 0, 0 // the tokens read so far and the byte where the last one ends
	at := func(off int) viewer.Token {
		for next < len(tokens) && off >= end {
			end += len(tokens[next].Text)
			next++
		}
		if next == 0 {
			return base
		}
		return tokens[next-1]
	}

	if sign > 0 {
		add(text[:sign], at(0))
	}
	_, _, cut := diffGlyphs()
	for _, piece := range diffview.Clip(text[sign:], diffview.Window{Offset: m.side, Width: width, Cut: cut}) {
		if piece.Start == piece.End {
			add(piece.Text, base)
			continue
		}
		add(piece.Text, at(sign+piece.Start))
	}
	flush()
	return out.String()
}
