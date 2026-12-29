package diffview

import "strings"

// Fold is a range of document lines that is not laid out; with a Text, one file row replaces it.
type Fold struct {
	First, Last int
	// The row reads Text then Suffix. A row too narrow loses the start of Text, never Suffix.
	Text, Suffix string
}

// Row is the text of the row that replaces the fold, in width cells. cut marks the missing start, as
// Options.Cut.
func (f Fold) Row(width int, cut string) string {
	suffix, _ := TextWidth(f.Suffix, MaxCells)
	text, _ := TextWidth(f.Text, MaxCells)
	room := width - suffix
	if text <= room || room <= maxCutWidth {
		return f.Text + f.Suffix // fits, or too narrow to keep both: the caller cuts the end
	}
	var b strings.Builder
	for _, p := range Clip(f.Text, Window{Offset: text - room, Width: room, Cut: cut}) {
		b.WriteString(p.Text)
	}
	return b.String() + f.Suffix
}

// Plan is the rows of a layout, drawn one at a time.
type Plan struct {
	doc *Doc
	l   layout
	// rows holds an index of doc.Rows, or ^i for the row that replaces fold i.
	rows []int
	fold []int // by document line: the index of its fold plus one, 0 when it is kept
	kept int
}

// Layout lays the rows out without drawing them. It reports false when the width cannot hold two
// columns of at least minTextWidth cells next to their numbers.
func Layout(d *Doc, o Options) (*Plan, bool) {
	numW := d.numWidth()
	colW := (o.Width - 1) / 2
	textW := colW - numW - 3 // the number, a space, the sign, a space
	if textW < minTextWidth {
		return nil, false
	}
	p := &Plan{
		doc: d,
		l: layout{
			o: o, numW: numW, colW: colW, textW: textW,
			hatch: strings.Repeat(oneCell(o.Hatch, "/"), colW), sep: oneCell(o.Sep, "|"), cut: cutMark(o.Cut),
		},
		rows: make([]int, 0, len(d.Rows)),
		fold: foldedLines(d, o.Folds),
	}
	seen := make([]bool, d.Lines+1)
	placed := make([]bool, len(o.Folds))
	for i := range d.Rows {
		r := &d.Rows[i]
		// a fold's own row goes where its first line was, and a search has no use for it
		for _, doc := range [...]int{r.Doc, r.Old.Doc, r.New.Doc} {
			if f := p.fold[doc] - 1; f >= 0 && !placed[f] {
				placed[f] = true
				if o.Folds[f].Text != "" && o.Matches == nil {
					p.rows = append(p.rows, ^f)
				}
			}
		}
		row, ok := p.visible(i)
		if !ok || !p.l.wanted(&row) {
			continue
		}
		p.rows = append(p.rows, i)
		seen[row.Doc], seen[row.Old.Doc], seen[row.New.Doc] = true, true, true
	}
	for _, s := range seen[1:] {
		if s {
			p.kept++
		}
	}
	return p, true
}

// foldedLines maps each document line to the fold that drops it.
func foldedLines(d *Doc, folds []Fold) []int {
	out := make([]int, d.Lines+1)
	for i, f := range folds {
		for doc := max(f.First, 1); doc <= min(f.Last, d.Lines); doc++ {
			out[doc] = i + 1
		}
	}
	return out
}

// visible is row i without its folded lines, or false when nothing of it is left.
func (p *Plan) visible(i int) (Row, bool) {
	r := p.doc.Rows[i]
	if r.Kind != RowCode {
		return r, p.fold[r.Doc] == 0
	}
	if p.fold[r.Old.Doc] != 0 {
		r.Old = Cell{}
	}
	if p.fold[r.New.Doc] != 0 {
		r.New = Cell{}
	}
	return r, r.Old.Doc != 0 || r.New.Doc != 0
}

// Len is the number of rows.
func (p *Plan) Len() int { return len(p.rows) }

// Docs are the document lines of row i: 0 for an empty side, {0, 0} for the row of a fold.
func (p *Plan) Docs(i int) [2]int {
	if p.rows[i] < 0 {
		return [2]int{}
	}
	r, _ := p.visible(p.rows[i])
	if r.Kind != RowCode {
		return [2]int{r.Doc, r.Doc}
	}
	return [2]int{r.Old.Doc, r.New.Doc}
}

// FoldAt is the fold row i replaces, false for a row of the document.
func (p *Plan) FoldAt(i int) (Fold, bool) {
	if n := p.rows[i]; n < 0 {
		return p.l.o.Folds[^n], true
	}
	return Fold{}, false
}

// Kept is how many document lines appear in the rows, a line seen on both sides counted once.
func (p *Plan) Kept() int { return p.kept }

// TextWidth is the cells of text of one column.
func (p *Plan) TextWidth() int { return p.l.textW }

// Line draws row i scrolled by offset cells. The row of a fold does not scroll.
func (p *Plan) Line(i, offset int) Line {
	n := p.rows[i]
	if n < 0 {
		return Line{Segs: drawText(nil, p.l.o.Folds[^n].Row(p.l.o.Width, p.l.o.Cut), nil, nil, p.l.window(0, p.l.o.Width), RoleFile)}
	}
	r, _ := p.visible(n)
	if r.Kind == RowCode {
		return p.l.code(&r, offset)
	}
	return p.l.full(&r, offset)
}

// Longest is the width of the longest text that is not folded, stopping at maxCells: of the cells,
// which have a column, and of the full rows, which have the whole width.
func (d *Doc) Longest(folds []Fold, maxCells int) (cell, full int, capped bool) {
	fold := foldedLines(d, folds)
	measure := func(longest *int, doc int, text string) {
		if fold[doc] != 0 {
			return
		}
		w, over := TextWidth(text, maxCells)
		*longest, capped = max(*longest, w), capped || over
	}
	for i := range d.Rows {
		r := &d.Rows[i]
		measure(&full, r.Doc, r.Text)
		measure(&cell, r.Old.Doc, r.Old.Text)
		measure(&cell, r.New.Doc, r.New.Text)
	}
	return cell, full, capped
}
