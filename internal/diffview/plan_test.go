package diffview

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// GG-43: rows laid out once, drawn one at a time, with folded document lines.

func layoutOf(t *testing.T, d *Doc, o Options) *Plan {
	t.Helper()
	p, ok := Layout(d, o)
	if !ok {
		t.Fatalf("Layout refused width %d", o.Width)
	}
	return p
}

// docsOf is the document lines the rows of a plan stand for. Each side goes forward only and a line
// is in one row: a repeated or reordered row fails.
func docsOf(t *testing.T, p *Plan) []int {
	t.Helper()
	rows := map[int]int{}
	last, top := [2]int{}, 0
	for i := range p.Len() {
		docs := p.Docs(i)
		for side, doc := range docs {
			if doc == 0 {
				continue
			}
			if doc <= last[side] {
				t.Errorf("row %d side %d goes from line %d to %d", i, side, last[side], doc)
			}
			last[side], top = doc, max(top, doc)
			if side == 0 || doc != docs[0] {
				rows[doc]++
			}
		}
	}
	var out []int
	for doc := 1; doc <= top; doc++ {
		if rows[doc] > 1 {
			t.Errorf("line %d is in %d rows", doc, rows[doc])
		}
		if rows[doc] > 0 {
			out = append(out, doc)
		}
	}
	return out
}

func span(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

func TestAPlanDrawsTheLinesRenderDraws(t *testing.T) {
	d := Parse(modified)
	p := layoutOf(t, d, opts41)
	res, _ := Render(d, opts41)
	if p.Len() != len(res.Lines) || p.Kept() != res.Kept {
		t.Fatalf("Len %d Kept %d, want %d and %d", p.Len(), p.Kept(), len(res.Lines), res.Kept)
	}
	for i, want := range res.Lines {
		if got := p.Line(i, 0); plain(got) != plain(want) || got.Docs != want.Docs || p.Docs(i) != want.Docs {
			t.Errorf("row %d = %q %v, want %q %v", i, plain(got), got.Docs, plain(want), want.Docs)
		}
	}
	if p.TextWidth() != 14 {
		t.Errorf("TextWidth = %d, want 14 in 41 cells", p.TextWidth())
	}
}

func TestAFoldedRangeIsNeverLaidOut(t *testing.T) {
	d := Parse(modified)
	o := opts41
	o.Folds = []Fold{{First: 1, Last: 4}, {First: 5, Last: 5}}
	p := layoutOf(t, d, o)
	if got, want := docsOf(t, p), span(6, d.Lines); !slices.Equal(got, want) {
		t.Errorf("lines laid out = %v, want %v", got, want)
	}
	if p.Kept() != d.Lines-5 {
		t.Errorf("Kept = %d, want %d", p.Kept(), d.Lines-5)
	}
}

func TestAFoldWithATextIsOneFileRow(t *testing.T) {
	d := Parse(modified)
	o := opts41
	o.Folds = []Fold{{First: 1, Last: 4, Text: "f.txt — new file"}}
	p := layoutOf(t, d, o)
	first := p.Line(0, 0)
	if p.Docs(0) != [2]int{} || !strings.HasPrefix(plain(first), "f.txt — new file") || first.Segs[0].Role != RoleFile {
		t.Errorf("fold row = %q docs %v segs %+v", plain(first), p.Docs(0), first.Segs)
	}
	if got, want := docsOf(t, p), span(5, d.Lines); !slices.Equal(got, want) {
		t.Errorf("lines laid out = %v, want %v", got, want)
	}
	if w := ansi.StringWidth(plain(first)); w != 41 {
		t.Errorf("fold row is %d cells", w)
	}
}

func TestASearchDropsTheFoldRowAndNeverMatchesAFoldedLine(t *testing.T) {
	d := Parse(modified)
	o := opts41
	o.Folds = []Fold{{First: 1, Last: 4, Text: "f.txt"}}
	// line 3 is folded, line 6 is not: both "match"
	o.Matches = func(doc int) []Span {
		if doc == 3 || doc == 6 {
			return []Span{{Start: 0, End: 1}}
		}
		return nil
	}
	p := layoutOf(t, d, o)
	if p.Len() != 1 || p.Docs(0) != [2]int{6, 6} || p.Kept() != 1 {
		t.Errorf("Len %d Kept %d docs %v, want the row of line 6 only", p.Len(), p.Kept(), docsOf(t, p))
	}
}

func TestEveryPlanLineHasExactlyTheWidthAtAnyOffsetAndOneOffsetForBothCells(t *testing.T) {
	long := "abcdefghijklmnopqrstuvwxyz世界世界\tend"
	d := Parse(modified + "@@ -20 +21 @@\n " + long + "\n")
	p := layoutOf(t, d, opts41)
	last := p.Len() - 1
	for offset := range 45 {
		for i := range p.Len() {
			if w := ansi.StringWidth(plain(p.Line(i, offset))); w != 41 {
				t.Fatalf("offset %d row %d is %d cells", offset, i, w)
			}
		}
		left, right, ok := strings.Cut(plain(p.Line(last, offset)), "│")
		if !ok {
			t.Fatalf("offset %d: no separator", offset)
		}
		// the gutter is fixed, what follows it is the same on both sides of a context line
		if !strings.HasPrefix(left, " 20   ") || !strings.HasPrefix(right, " 21   ") || left[6:] != right[6:] {
			t.Fatalf("offset %d: %q | %q", offset, left, right)
		}
		text := left[6:]
		if got := strings.HasPrefix(text, "…"); got != (offset > 0) {
			t.Errorf("offset %d: left mark %v in %q", offset, got, text)
		}
		width, _ := TextWidth(long, MaxCells)
		if got := strings.HasSuffix(text, "…"); got != (width > offset+14) {
			t.Errorf("offset %d: right mark %v in %q (line of %d cells)", offset, got, text, width)
		}
	}
}

func TestLongestIsTheWidestTextThatIsNotFolded(t *testing.T) {
	text := "diff --git a/" + strings.Repeat("h", 80) + " b/h\n@@ -1 +1 @@\n-short\n+" + strings.Repeat("x", 50) + "\n"
	d := Parse(text)
	for _, tc := range []struct {
		name       string
		folds      []Fold
		max        int
		cell, full int
		capped     bool
	}{
		// a long full row has the whole width of the pane: it is not measured with the cells
		{"cells and full rows apart", nil, MaxCells, 50, 13 + 80 + 4, false},
		{"a folded line does not count", []Fold{{First: 1, Last: 1}}, MaxCells, 50, len("@@ -1 +1 @@"), false},
		{"the cap", []Fold{{First: 1, Last: 1}}, 20, 20, len("@@ -1 +1 @@"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cell, full, capped := d.Longest(tc.folds, tc.max)
			if cell != tc.cell || full != tc.full || capped != tc.capped {
				t.Errorf("Longest = %d, %d, %v, want %d, %d, %v", cell, full, capped, tc.cell, tc.full, tc.capped)
			}
		})
	}
}

func FuzzPlan(f *testing.F) {
	for _, seed := range []string{modified, "", "@@ -1 +1 @@\n-世界\t\x1b\n+b\n"} {
		f.Add(seed, 41, 3, 1, 3)
	}
	f.Fuzz(func(t *testing.T, text string, width, offset, first, n int) {
		d := Parse(text)
		width = 29 + (width%200+200)%200
		offset = (offset%200 + 200) % 200
		first = 1 + (first%d.Lines+d.Lines)%d.Lines
		last := min(first+(n%8+8)%8, d.Lines)
		if width < d.MinWidth() {
			return
		}
		p := layoutOf(t, d, Options{Width: width, Folds: []Fold{{First: first, Last: last}}, Hatch: "╱", Sep: "│", Cut: "…"})
		var want []int
		for doc := 1; doc <= d.Lines; doc++ {
			if doc < first || doc > last {
				want = append(want, doc)
			}
		}
		if got := docsOf(t, p); !slices.Equal(got, want) {
			t.Fatalf("lines laid out %v, want %v", got, want)
		}
		for i := range p.Len() {
			if w := ansi.StringWidth(plain(p.Line(i, offset))); w != width {
				t.Fatalf("row %d is %d cells, want %d", i, w, width)
			}
		}
	})
}
