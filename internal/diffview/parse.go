// Package diffview lays a unified diff out in two aligned columns.
//
// It is pure: text in, rows and lines of plain segments out. It imports nothing of the UI, of git
// or of the terminal, so what it does can be tested with strings alone. The text it is given is
// the document the viewer shows, already made drawable (viewer.Visible); the package still never
// lets a control character, a format character or a line separator reach a segment, so a caller
// that forgot is not the end of the defence.
//
// Two steps, split on what depends on the width:
//
//   - Parse reads the unified text once per document: hunks, aligned rows, and the characters
//     that changed inside a modified line. Nothing in it depends on the width.
//   - Layout places the rows for one width and a Plan draws them one at a time: numbers, signs,
//     tabs, cuts. It is what runs again when the window changes or a search is typed; Render draws
//     every row of it.
package diffview

import (
	"strconv"
	"strings"
)

// RowKind says what a row is made of.
type RowKind uint8

const (
	// RowCode has two cells, the old side on the left and the new one on the right.
	RowCode RowKind = iota
	// RowFile is the `diff --git` line that opens a file: it spans both columns.
	RowFile
	// RowHunk is an `@@ -a,b +c,d @@` line.
	RowHunk
	// RowMeta is any other line outside a hunk: `index`, `---`, `+++`, a mode, `Binary files ... differ`.
	RowMeta
	// RowNote is a `\ No newline at end of file` that follows a context line.
	RowNote
)

// CellKind says what one side of a code row holds.
type CellKind uint8

const (
	// CellEmpty faces an added or a removed line that has no counterpart.
	CellEmpty CellKind = iota
	CellContext
	CellDeleted
	CellAdded
	// CellNote is the `\ No newline at end of file` of the line above it, on its own side.
	CellNote
)

// Span is a half-open range of bytes inside a string.
type Span struct{ Start, End int }

// Cell is one side of a code row.
type Cell struct {
	Kind CellKind
	// Num is the line number in the file this side stands for; 0 for an empty cell and a note.
	Num int
	// Doc is the 1-based line of the unified document this cell was read from; 0 when empty.
	Doc int
	// Text is the line without its `+`, `-` or space; a note holds its whole line.
	Text string
	// Prefix is how many bytes of the document line come before Text (1, or 0 for a note), so a
	// range found in the document line can be moved into the cell.
	Prefix int
	// Changed are the ranges of Text that differ from the line it faces, found by the
	// grapheme-level comparison. Empty when the sides are not both lines, when they are too
	// different to say, or when the comparison was skipped for its cost.
	Changed []Span
}

// Row is one row of the two-column layout.
type Row struct {
	Kind RowKind
	// Doc and Text are the document line of a row that spans both columns.
	Doc  int
	Text string
	// Old and New are the two cells of a RowCode.
	Old, New Cell
}

// Doc is a parsed unified diff.
type Doc struct {
	Rows []Row
	// Lines is how many lines the document has, counted as the viewer counts them (a trailing line
	// feed does not make one more).
	Lines int
	// MaxNum is the largest line number a cell shows, which sets the width of the gutter.
	MaxNum int
}

// Parse reads a unified diff, as `git diff` and `git show` print it, into aligned rows.
//
// Every line of the text lands in the rows: a line it cannot place (a header it does not know,
// a hunk whose counts do not add up, a combined diff) is a full-width RowMeta, never dropped. The
// counts of a hunk header decide where the hunk ends, which is what keeps a removed line that
// reads `-- x` (shown `--- x`) from being taken for the header of the next file.
//
// Inside a hunk a run of removed and added lines is one block: removed line n faces added line n,
// and the lines in surplus face an empty cell. A `\ No newline at end of file` stays with the line
// it follows, on that line's side.
func Parse(text string) *Doc {
	lines := splitLines(strings.ToValidUTF8(text, "�"))
	p := &parser{doc: &Doc{Lines: len(lines)}, budget: intraBudget}
	for i, line := range lines {
		p.line(line, i+1)
	}
	p.endHunk()
	return p.doc
}

// splitLines cuts a document as the viewer does: on the line feed, a trailing one not making an
// empty line of its own.
func splitLines(text string) []string {
	lines := strings.Split(text, "\n")
	if n := len(lines); n > 1 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

// maxCount bounds a line count read from a header, so a hostile one cannot overflow a number.
const maxCount = 1 << 30

type parser struct {
	doc *Doc

	inHunk           bool
	oldNo, newNo     int
	oldLeft, newLeft int
	dels, adds       []item
	last             side
	budget           int
	scratch          scratch
}

type side uint8

const (
	sideNone side = iota
	sideOld
	sideNew
)

// item is a removed or an added line with the note that follows it, if any.
type item struct {
	cell Cell
	note *Cell
}

func (p *parser) line(line string, doc int) {
	if p.inHunk {
		if p.hunkLine(line, doc) {
			return
		}
		p.endHunk()
	}
	switch {
	case strings.HasPrefix(line, "@@ "):
		if h, ok := parseHunkHeader(line); ok {
			p.startHunk(h)
			p.doc.Rows = append(p.doc.Rows, Row{Kind: RowHunk, Doc: doc, Text: line})
			return
		}
		p.meta(RowMeta, line, doc)
	case strings.HasPrefix(line, "diff "):
		p.meta(RowFile, line, doc)
	default:
		p.meta(RowMeta, line, doc)
	}
}

func (p *parser) meta(kind RowKind, line string, doc int) {
	p.doc.Rows = append(p.doc.Rows, Row{Kind: kind, Doc: doc, Text: line})
}

func (p *parser) startHunk(h hunkHeader) {
	p.inHunk = true
	p.oldNo, p.oldLeft = h.oldStart, h.oldCount
	p.newNo, p.newLeft = h.newStart, h.newCount
	p.last = sideNone
}

// hunkLine takes one line of a hunk and says whether it belonged to it.
func (p *parser) hunkLine(line string, doc int) bool {
	if line == "" {
		return false
	}
	switch line[0] {
	case ' ':
		if p.oldLeft <= 0 || p.newLeft <= 0 {
			return false
		}
		p.flushBlock()
		p.context(line[1:], doc)
	case '-':
		if p.oldLeft <= 0 {
			return false
		}
		p.dels = append(p.dels, item{cell: Cell{Kind: CellDeleted, Num: p.oldNo, Doc: doc, Text: line[1:], Prefix: 1}})
		p.track(p.oldNo)
		p.oldNo++
		p.oldLeft--
		p.last = sideOld
	case '+':
		if p.newLeft <= 0 {
			return false
		}
		p.adds = append(p.adds, item{cell: Cell{Kind: CellAdded, Num: p.newNo, Doc: doc, Text: line[1:], Prefix: 1}})
		p.track(p.newNo)
		p.newNo++
		p.newLeft--
		p.last = sideNew
	case '\\':
		return p.noNewline(line, doc)
	default:
		return false
	}
	return true
}

// track keeps MaxNum up to date.
func (p *parser) track(n int) { p.doc.MaxNum = max(p.doc.MaxNum, n) }

func (p *parser) context(text string, doc int) {
	p.track(p.oldNo)
	p.track(p.newNo)
	p.doc.Rows = append(p.doc.Rows, Row{
		Kind: RowCode,
		Old:  Cell{Kind: CellContext, Num: p.oldNo, Doc: doc, Text: text, Prefix: 1},
		New:  Cell{Kind: CellContext, Num: p.newNo, Doc: doc, Text: text, Prefix: 1},
	})
	p.oldNo++
	p.newNo++
	p.oldLeft--
	p.newLeft--
}

// noNewline places a `\ No newline at end of file`: under the removed or added line it follows,
// or across both columns after a context line. It reports false for a `\` line it cannot place.
func (p *parser) noNewline(line string, doc int) bool {
	cell := Cell{Kind: CellNote, Doc: doc, Text: line}
	switch p.last {
	case sideOld:
		if it := &p.dels[len(p.dels)-1]; it.note == nil {
			it.note = &cell
			return true
		}
		return false
	case sideNew:
		if it := &p.adds[len(p.adds)-1]; it.note == nil {
			it.note = &cell
			return true
		}
		return false
	}
	p.flushBlock()
	p.doc.Rows = append(p.doc.Rows, Row{Kind: RowNote, Doc: doc, Text: line})
	return true
}

func (p *parser) endHunk() {
	p.flushBlock()
	p.inHunk = false
}

// flushBlock turns the removed and added lines gathered so far into rows.
func (p *parser) flushBlock() {
	p.last = sideNone
	if len(p.dels) == 0 && len(p.adds) == 0 {
		return
	}
	paired := min(len(p.dels), len(p.adds))
	for i := range paired {
		p.dels[i].cell.Changed, p.adds[i].cell.Changed = p.changed(p.dels[i].cell.Text, p.adds[i].cell.Text)
	}
	for i := range max(len(p.dels), len(p.adds)) {
		var l, r item
		if i < len(p.dels) {
			l = p.dels[i]
		}
		if i < len(p.adds) {
			r = p.adds[i]
		}
		p.doc.Rows = append(p.doc.Rows, Row{Kind: RowCode, Old: l.cell, New: r.cell})
		if l.note != nil || r.note != nil {
			row := Row{Kind: RowCode}
			if l.note != nil {
				row.Old = *l.note
			}
			if r.note != nil {
				row.New = *r.note
			}
			p.doc.Rows = append(p.doc.Rows, row)
		}
	}
	p.dels, p.adds = p.dels[:0], p.adds[:0]
}

// hunkHeader is what `@@ -a,b +c,d @@` says.
type hunkHeader struct{ oldStart, oldCount, newStart, newCount int }

// parseHunkHeader reads `@@ -a[,b] +c[,d] @@ ...`. A count that is left out is 1, as in git. Anything
// that does not fit (a combined diff's `@@@`, a number that is not one) is refused.
func parseHunkHeader(line string) (hunkHeader, bool) {
	rest := strings.TrimPrefix(line, "@@ ")
	fields := strings.SplitN(rest, " ", 3)
	if len(fields) < 3 || fields[2] != "@@" && !strings.HasPrefix(fields[2], "@@ ") {
		return hunkHeader{}, false
	}
	oldStart, oldCount, ok := parseRange(fields[0], '-')
	if !ok {
		return hunkHeader{}, false
	}
	newStart, newCount, ok := parseRange(fields[1], '+')
	if !ok {
		return hunkHeader{}, false
	}
	return hunkHeader{oldStart, oldCount, newStart, newCount}, true
}

func parseRange(s string, sign byte) (start, count int, ok bool) {
	if len(s) < 2 || s[0] != sign {
		return 0, 0, false
	}
	first, second, hasCount := strings.Cut(s[1:], ",")
	start, ok = parseCount(first)
	if !ok {
		return 0, 0, false
	}
	if !hasCount {
		return start, 1, true
	}
	count, ok = parseCount(second)
	return start, count, ok
}

func parseCount(s string) (int, bool) {
	if s == "" || len(s) > 10 || s[0] == '+' || s[0] == '-' {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > maxCount {
		return 0, false
	}
	return n, true
}
