package viewer

import (
	"strings"

	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/viewer"
)

// The technical header of each file of a diff is folded when the source says how: hidden for the
// diff of one file, one separator row per file otherwise. The document keeps every line, so `Y`
// copies what git wrote; only what is drawn, numbered and searched leaves the folded lines out.

// folding is what is folded in the document on screen.
type folding struct {
	folds []diffview.Fold
	// hidden says, by document line, which lines are folded; count is how many.
	hidden []bool
	count  int
	// note is what the hidden header of the only file said.
	note string
}

// foldHeaders folds the headers of d. A section Headers does not recognise is left as it is.
func foldHeaders(d *diffview.Doc, headers []diffview.FileHeader, mode viewer.FileHeaderMode) folding {
	f := folding{}
	if mode == viewer.FileHeadersShown {
		return f
	}
	sections := 0
	for _, row := range d.Rows {
		if row.Kind == diffview.RowFile {
			sections++
		}
	}
	oneFile := mode == viewer.FileHeadersOneFile && sections == 1
	for _, h := range headers {
		if empty := h.FirstHunk == 0 && h.Binary == 0; empty && !h.Empty && h.Status != diffview.StatusMode {
			continue // a rename or a copy alone: its header is all there is to read
		}
		fold := diffview.Fold{First: h.First, Last: h.Last}
		if oneFile {
			fold.Text, f.note = oneFileText(h)
		} else {
			fold.Text, fold.Suffix = separatorText(h)
		}
		f.folds = append(f.folds, fold)
		if oneFile && h.FirstHunkAtTop {
			f.folds = append(f.folds, diffview.Fold{First: h.FirstHunk, Last: h.FirstHunk})
		}
	}
	f.hidden = make([]bool, d.Lines+1)
	for _, fold := range f.folds {
		for doc := fold.First; doc <= min(fold.Last, d.Lines); doc++ {
			f.hidden[doc] = true
			f.count++
		}
	}
	return f
}

// oneFileText is what stands for the hidden header of the only file: a row when nothing else would
// be left, else a note.
func oneFileText(h diffview.FileHeader) (row, note string) {
	change := drawablePath(h.OldMode) + " → " + drawablePath(h.NewMode)
	switch {
	case h.Empty && h.Status == diffview.StatusNew:
		return "New empty file", ""
	case h.Empty && h.Status == diffview.StatusDeleted:
		return "Deleted empty file", ""
	case h.Status == diffview.StatusMode:
		return "Mode changed " + change, ""
	case h.Status == diffview.StatusNew:
		return "", "New file"
	case h.Status == diffview.StatusDeleted:
		return "", "Deleted file"
	case h.OldMode != "":
		return "", "Mode " + change
	}
	return "", ""
}

// separatorText is the row that stands for the header of one file among several: its path, and what
// happened to it.
func separatorText(h diffview.FileHeader) (path, suffix string) {
	switch {
	case h.Empty && h.Status == diffview.StatusNew:
		suffix = "new empty file"
	case h.Empty && h.Status == diffview.StatusDeleted:
		suffix = "deleted empty file"
	case h.Status == diffview.StatusNew:
		suffix = "new file"
	case h.Status == diffview.StatusDeleted:
		suffix = "deleted file"
	case h.OldMode != "":
		suffix = "mode " + drawablePath(h.OldMode) + " → " + drawablePath(h.NewMode)
	}
	if suffix != "" {
		suffix = " — " + suffix
	}
	return drawablePath(h.Path), suffix
}

// drawablePath makes a text read from a header safe on one row: unquoting a name can bring back
// what viewer.Visible had never seen.
func drawablePath(s string) string {
	return components.Printable(strings.NewReplacer("\n", "␊", "\t", "␉").Replace(viewer.Visible(s)))
}

// foldDocument settles what is folded in the document just parsed.
func (m *Model) foldDocument() {
	m.fold = folding{}
	if src, ok := m.source.(viewer.HeaderFoldable); ok && m.diff != nil {
		m.fold = foldHeaders(m.diff, diffview.Headers(m.diff), src.FileHeaders())
	}
	m.numberLines()
}

// numberLines gives each line that is not folded its number on screen.
func (m *Model) numberLines() {
	if m.fold.count == 0 {
		return // buildLines numbered every line
	}
	shown := 0
	for i := range m.lines {
		line := &m.lines[i]
		line.Hidden = line.Num < len(m.fold.hidden) && m.fold.hidden[line.Num]
		line.Shown = 0
		if !line.Hidden {
			shown++
			line.Shown = shown
		}
	}
}

// shownLines is how many lines of the document are not folded.
func (m Model) shownLines() int { return len(m.lines) - m.fold.count }

// lineShownAs is the document line that bears a number on screen.
func (m Model) lineShownAs(shown int) int {
	for _, line := range m.lines {
		if line.Shown == shown {
			return line.Num
		}
	}
	return 0
}
