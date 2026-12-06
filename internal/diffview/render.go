package diffview

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Role is what a segment is, and so what colours it. The package knows no colour: the caller maps
// a role to a style.
type Role uint8

const (
	// RolePlain is a spacer: the cell that is left over at the right of a line.
	RolePlain Role = iota
	RoleContext
	RoleAdded
	RoleDeleted
	// RoleNote is a `\ No newline at end of file`.
	RoleNote
	// RoleHatch fills the cell that faces a line with no counterpart.
	RoleHatch
	// RoleSep is the line between the two columns.
	RoleSep
	// RoleFile, RoleHunk and RoleMeta are the lines that span both columns.
	RoleFile
	RoleHunk
	RoleMeta
)

// Seg is a stretch of one line drawn in one way. Its text is plain: no escape sequence, no control
// character, nothing a terminal would act on.
type Seg struct {
	Text string
	Role Role
	// Gutter is the line number (and its blanks) rather than the text of the line.
	Gutter bool
	// Changed marks the characters that differ from the line this one faces.
	Changed bool
	// Match marks an occurrence of the search.
	Match bool
}

// Line is one line of the layout. The widths of its segments add up to the Width asked for, to
// the cell.
type Line struct {
	Segs []Seg
	// Docs are the lines of the unified document the left and the right cell come from (0 when a
	// side is empty); a line that spans both columns names its document line twice.
	Docs [2]int
}

// Options are what a layout depends on.
type Options struct {
	// Width is the width of every line, in cells.
	Width int
	// Matches gives the occurrences of the search in a line of the document, as byte ranges of that
	// line. Nil means no search is running; otherwise only the rows that hold a matching line are
	// laid out.
	Matches func(doc int) []Span
	// Hatch fills an empty cell and Sep separates the columns; each must be one cell wide. Cut ends a
	// text that is cut, one or two cells wide. The caller picks them for the terminal: box drawing
	// and `…`, or ASCII where ambiguous characters are drawn on two cells. A value that does not fit
	// is replaced by an ASCII one.
	Hatch, Sep, Cut string
}

// Result is a layout.
type Result struct {
	Lines []Line
	// Kept is how many lines of the document appear in Lines, a line seen on both sides counted once.
	Kept int
}

// TabWidth is how far a tab advances: to the next multiple of it, counted from the start of the text.
const TabWidth = 4

// maxCutWidth is the widest mark a cut text may end in.
const maxCutWidth = 2

// minTextWidth is the narrowest column of text Render lays out.
const minTextWidth = 8

// minNumWidth is the narrowest gutter, so the columns do not move when a diff of a few lines
// reaches line 10.
const minNumWidth = 3

// MinWidth is the narrowest width Render lays this diff out in: two columns, each holding a gutter wide
// enough for the largest line number, a sign and at least minTextWidth cells of text.
func (d *Doc) MinWidth() int {
	return 2*(d.numWidth()+3+minTextWidth) + 1
}

// numWidth is the width of the gutter.
func (d *Doc) numWidth() int { return max(len(strconv.Itoa(d.MaxNum)), minNumWidth) }

// Render lays the rows out for one width. It reports false when the width cannot hold two columns of
// at least minTextWidth cells next to their numbers.
func Render(d *Doc, o Options) (Result, bool) {
	hatch, sep := oneCell(o.Hatch, "/"), oneCell(o.Sep, "|")
	cut := o.Cut
	if w := ansi.StringWidth(cut); cut == "" || w < 1 || w > maxCutWidth || hasBad(cut) {
		cut = ".."
	}
	numW := d.numWidth()
	colW := (o.Width - 1) / 2
	textW := colW - numW - 3 // the number, a space, the sign, a space
	if textW < minTextWidth {
		return Result{}, false
	}
	l := layout{o: o, numW: numW, colW: colW, textW: textW, hatch: strings.Repeat(hatch, colW), sep: sep, cut: cut, cutW: ansi.StringWidth(cut), seen: make([]bool, d.Lines+1)}
	res := Result{Lines: make([]Line, 0, len(d.Rows)+len(d.Rows)/4)}
	for i := range d.Rows {
		if line, ok := l.row(&d.Rows[i]); ok {
			res.Lines = append(res.Lines, line)
		}
	}
	for _, seen := range l.seen {
		if seen {
			res.Kept++
		}
	}
	return res, true
}

// oneCell returns s when it is exactly one cell wide, else the fallback.
func oneCell(s, fallback string) string {
	if s != "" && ansi.StringWidth(s) == 1 && !hasBad(s) {
		return s
	}
	return fallback
}

type layout struct {
	o                 Options
	numW, colW, textW int
	hatch, sep, cut   string
	cutW              int
	seen              []bool // by document line
}

// row lays out one row, or reports false when a search is running and nothing in it matches.
func (l *layout) row(r *Row) (Line, bool) {
	switch r.Kind {
	case RowCode:
		return l.code(r)
	default:
		return l.full(r)
	}
}

// see records that a line of the document is on screen.
func (l *layout) see(doc int) {
	if doc > 0 && doc < len(l.seen) {
		l.seen[doc] = true
	}
}

func (l *layout) matches(doc int) []Span {
	if l.o.Matches == nil || doc == 0 {
		return nil
	}
	return l.o.Matches(doc)
}

// full lays out a line that spans both columns.
func (l *layout) full(r *Row) (Line, bool) {
	m := l.matches(r.Doc)
	if l.o.Matches != nil && len(m) == 0 {
		return Line{}, false
	}
	l.see(r.Doc)
	role := RoleMeta
	switch r.Kind {
	case RowFile:
		role = RoleFile
	case RowHunk:
		role = RoleHunk
	case RowNote:
		role = RoleNote
	}
	segs := drawText(nil, r.Text, nil, m, l.o.Width, role, l.cut, l.cutW)
	return Line{Segs: segs, Docs: [2]int{r.Doc, r.Doc}}, true
}

// code lays out two cells and the separator between them.
func (l *layout) code(r *Row) (Line, bool) {
	lm, rm := l.matches(r.Old.Doc), l.matches(r.New.Doc)
	if l.o.Matches != nil && len(lm) == 0 && len(rm) == 0 {
		return Line{}, false
	}
	l.see(r.Old.Doc)
	l.see(r.New.Doc)
	segs := make([]Seg, 0, 12)
	segs = l.cell(segs, &r.Old, lm)
	segs = append(segs, Seg{Text: l.sep, Role: RoleSep})
	segs = l.cell(segs, &r.New, rm)
	if pad := l.o.Width - 2*l.colW - 1; pad > 0 {
		segs = append(segs, Seg{Text: strings.Repeat(" ", pad), Role: RolePlain})
	}
	return Line{Segs: segs, Docs: [2]int{r.Old.Doc, r.New.Doc}}, true
}

// cell appends the segments of one side: the number, the sign, the text cut or padded to the
// column.
func (l *layout) cell(segs []Seg, c *Cell, match []Span) []Seg {
	if c.Kind == CellEmpty {
		return append(segs, Seg{Text: l.hatch, Role: RoleHatch})
	}
	role, sign := roleOf(c.Kind)
	num := ""
	if c.Num > 0 {
		num = strconv.Itoa(c.Num)
	}
	segs = append(segs,
		Seg{Text: strings.Repeat(" ", max(l.numW-len(num), 0)) + num + " ", Role: role, Gutter: true},
		Seg{Text: sign + " ", Role: role},
	)
	return drawText(segs, c.Text, c.Changed, shift(match, c.Prefix, len(c.Text)), l.textW, role, l.cut, l.cutW)
}

func roleOf(k CellKind) (Role, string) {
	switch k {
	case CellAdded:
		return RoleAdded, "+"
	case CellDeleted:
		return RoleDeleted, "-"
	case CellNote:
		return RoleNote, " "
	}
	return RoleContext, " "
}

// shift moves ranges found in a document line into the text of a cell that starts prefix bytes into
// it, dropping what falls outside.
func shift(spans []Span, prefix, size int) []Span {
	if len(spans) == 0 {
		return nil
	}
	out := make([]Span, 0, len(spans))
	for _, s := range spans {
		s.Start, s.End = max(s.Start-prefix, 0), min(s.End-prefix, size)
		if s.Start < s.End {
			out = append(out, s)
		}
	}
	return out
}

// drawText appends text as segments exactly width cells wide: tabs expanded, anything a terminal
// could act on replaced, cut with the cut mark when it is wider, padded when it is narrower. The
// cut falls between grapheme clusters, never inside one.
//
// changed and match are byte ranges of text, in order and apart; a segment is split wherever
// either begins or ends, and a tab or a replaced cluster carries the flags of the cluster it stands
// for. A text narrower than the width is padded, so every cell and every line has the same width.
func drawText(segs []Seg, text string, changed, match []Span, width int, role Role, cutMark string, cutW int) []Seg {
	limit := width
	cut := overflows(text, width)
	if cut {
		limit = width - cutW
	}

	var cur strings.Builder
	var flags flagState
	started := false
	flush := func() {
		if cur.Len() > 0 {
			segs = append(segs, Seg{Text: cur.String(), Role: role, Changed: flags.changed, Match: flags.match})
			cur.Reset()
		}
	}

	col := 0
	for off := 0; off < len(text); {
		cluster, w := nextCluster(text, off)
		s, sw := unit(cluster, w, col)
		if col+sw > limit {
			break
		}
		f := flagsAt(changed, match, off)
		if !started || f != flags {
			flush()
			flags, started = f, true
		}
		cur.WriteString(s)
		col += sw
		off += len(cluster)
	}
	flush()
	if pad := limit - col; pad > 0 {
		segs = append(segs, Seg{Text: strings.Repeat(" ", pad), Role: role})
	}
	if cut {
		segs = append(segs, Seg{Text: cutMark, Role: role})
	}
	return segs
}

// flagState is what a character is marked with.
type flagState struct{ changed, match bool }

// flagsAt reports whether byte off is inside a range of changed and of match. Ranges are few, so a
// scan beats keeping a cursor that every caller would have to advance in step.
func flagsAt(changed, match []Span, off int) flagState {
	return flagState{changed: inside(changed, off), match: inside(match, off)}
}

func inside(spans []Span, off int) bool {
	for _, s := range spans {
		if off < s.Start {
			return false
		}
		if off < s.End {
			return true
		}
	}
	return false
}

// nextCluster is the grapheme cluster of text at off and its width. Printable ASCII, which is
// nearly all a diff holds, skips the segmentation.
func nextCluster(text string, off int) (string, int) {
	if c := text[off]; c >= 0x20 && c < 0x7f && (off+1 == len(text) || text[off+1] < 0x80) {
		return text[off : off+1], 1
	}
	cluster, w := ansi.FirstGraphemeCluster(text[off:], ansi.GraphemeWidth)
	if cluster == "" {
		return text[off : off+1], 1
	}
	return cluster, w
}

// overflows reports whether text, once drawn, is wider than width. It stops at the first cell past it,
// so a line of a megabyte costs what the column costs.
func overflows(text string, width int) bool {
	col := 0
	for off := 0; off < len(text); {
		cluster, w := nextCluster(text, off)
		_, sw := unit(cluster, w, col)
		col += sw
		if col > width {
			return true
		}
		off += len(cluster)
	}
	return false
}

// spaces is where a tab's run of spaces is cut from, so expanding one allocates nothing.
const spaces = "                "

// replacement stands for what cannot be drawn: a control character, a format character, a line or
// paragraph separator, a cluster that takes no room and a combining mark with nothing to combine
// with (the segmentation breaks after a control character, so a mark that follows one starts a
// cluster of its own, and once the control is replaced the mark would join the replacement: the
// width of what is drawn would no longer be the width that was counted).
const replacement = "�"

// unit is what a cluster is drawn as, and how wide that is, at column col.
//
// A width has to be the one the terminal draws, or every cell after it moves. The width of a cluster
// is the grapheme cluster width of x/ansi, which is what the tables measure with, and it is the one
// a terminal that segments clusters (mode 2027) draws; a terminal that adds the width of each
// character does not agree on a few clusters, and the diff is drawn without them: a variation selector
// (U+FE0E, U+FE0F) is dropped, since x/ansi widens `a` + U+FE0F to two cells and the other terminals
// keep one (`a`, `/`, `1`, a heart, whatever the base), and a regional indicator that is not part of a
// flag pair is replaced.
func unit(cluster string, w, col int) (string, int) {
	if len(cluster) == 1 {
		// One byte is nearly every cluster of a diff: printable ASCII passes, a tab advances, the rest
		// is a control character.
		switch c := cluster[0]; {
		case c >= 0x20 && c < 0x7f:
			return cluster, 1
		case c == '\t':
			n := TabWidth - col%TabWidth
			return spaces[:n], n
		}
		return replacement, 1
	}
	if hasBad(cluster) {
		return replacement, 1
	}
	if strings.ContainsAny(cluster, selectors) {
		cluster = strings.Map(dropSelector, cluster)
		w = ansi.StringWidth(cluster)
	}
	if w <= 0 || startsWithMark(cluster) || loneRegional(cluster) {
		return replacement, 1
	}
	return cluster, w
}

// selectors are the variation selectors that ask for the text (U+FE0E) or the emoji (U+FE0F) form.
const selectors = "\uFE0E\uFE0F"

func dropSelector(r rune) rune {
	if r == '\uFE0E' || r == '\uFE0F' {
		return -1
	}
	return r
}

// loneRegional reports a cluster that is one regional indicator, half of a flag: x/ansi measures it as
// two cells and a terminal that adds the width of each character as one.
func loneRegional(cluster string) bool {
	r, n := utf8.DecodeRuneInString(cluster)
	return n == len(cluster) && r >= 0x1F1E6 && r <= 0x1F1FF
}

// startsWithMark reports a cluster that opens with a combining mark.
func startsWithMark(cluster string) bool {
	r, _ := utf8.DecodeRuneInString(cluster)
	return unicode.Is(unicode.M, r)
}

// hasBad reports a rune a terminal would act on or that draws nothing: any control character (the
// C1 range included), any format character (bidirectional marks, zero-width characters), a line or
// a paragraph separator. The viewer shows such a character as text before the diff gets here; this
// is the second line of defence.
func hasBad(s string) bool {
	for _, r := range s {
		if r >= 0xa0 && r < 0xad || r > 0xad && r < 0x600 {
			continue // no control, format or separator character lives in these ranges
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return true
		}
	}
	return false
}
