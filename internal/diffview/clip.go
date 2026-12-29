package diffview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// MaxCells is the widest a line of text is laid out.
const MaxCells = 10000

// Window is the horizontal part of a text that is on screen.
type Window struct {
	// Offset and Width are in cells. A MaxCells of 0 means the MaxCells constant.
	Offset, Width, MaxCells int
	// Cut marks a side where text continues, one or two cells wide, as Options.Cut.
	Cut string
}

// Piece is a stretch of a clipped text. Start and End are bytes of the source text; they are equal
// for a mark and for blanks that draw no cluster.
type Piece struct {
	Text       string
	Start, End int
	Mark       bool
}

// Clip cuts text to the window: the pieces are exactly w.Width cells wide, one per drawn cluster
// plus the marks and the blanks. Tabs count from the start of the text, and the cut falls between
// grapheme clusters, never inside one.
func Clip(text string, w Window) []Piece {
	var out []Piece
	clip(text, w, func(p Piece) { out = append(out, p) })
	return out
}

// clip is Clip without the slice. Cells are counted from the start of the text.
func clip(text string, w Window, emit func(Piece)) {
	if w.Width <= 0 {
		return
	}
	offset := max(w.Offset, 0)
	end := offset + w.Width
	next, off := offset, 0 // the first cell not drawn yet, and the byte being read
	// The mark is read only when one is drawn: most texts of a diff are not cut.
	var mark string
	var markW int
	needMark := func() {
		if mark == "" {
			mark = cutMark(w.Cut)
			markW = ansi.StringWidth(mark)
		}
	}
	drawMark := func() {
		emit(Piece{Text: mark, Start: off, End: off, Mark: true})
		next += markW
	}
	padTo := func(cell int) {
		if cell > next {
			emit(Piece{Text: strings.Repeat(" ", cell-next), Start: off, End: off})
			next = cell
		}
	}
	if offset > 0 && text != "" {
		if needMark(); w.Width >= markW {
			drawMark()
		}
	}

	// The text stops at the right edge, or at the cap when that comes first.
	stop := min(end, capOf(w.MaxCells))
	limit, cutRight := end, false
	if _, over := widthUpTo(text, stop); over {
		needMark()
		limit, cutRight = max(stop-markW, next), stop-markW >= next
	}
	for col := 0; off < len(text) && col < limit; {
		cluster, cw := nextCluster(text, off)
		s, sw := unit(cluster, cw, col)
		if col+sw > limit {
			break
		}
		col += sw
		switch {
		case col-sw >= next:
			emit(Piece{Text: s, Start: off, End: off + len(cluster)})
			next = col
		case col > next: // straddles the left edge
			padTo(col)
		}
		off += len(cluster)
	}
	padTo(limit)
	if cutRight {
		drawMark()
	}
	padTo(end)
}

// TextWidth is how many cells text takes once drawn, stopping at maxCells (0 means MaxCells).
func TextWidth(text string, maxCells int) (cells int, capped bool) {
	return widthUpTo(text, capOf(maxCells))
}

// widthUpTo stops at the first cell past limit, so a line of a megabyte costs what is looked at.
func widthUpTo(text string, limit int) (cells int, over bool) {
	col := 0
	for off := 0; off < len(text); {
		cluster, w := nextCluster(text, off)
		_, sw := unit(cluster, w, col)
		col += sw
		if col > limit {
			return limit, true
		}
		off += len(cluster)
	}
	return col, false
}

func capOf(maxCells int) int {
	if maxCells <= 0 {
		return MaxCells
	}
	return maxCells
}

// cutMark returns s when it can end a cut text, else two dots.
func cutMark(s string) string {
	if w := ansi.StringWidth(s); s == "" || w < 1 || w > maxCutWidth || hasBad(s) {
		return ".."
	}
	return s
}
