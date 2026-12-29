package diffview

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// GG-43: Clip is the one horizontal cut.

func joined(ps []Piece) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Text)
	}
	return b.String()
}

// marksOf says which sides of the pieces carry a mark: "", "L", "R" or "LR".
func marksOf(ps []Piece) string {
	out, col, total := "", 0, ansi.StringWidth(joined(ps))
	for _, p := range ps {
		w := ansi.StringWidth(p.Text)
		if p.Mark {
			switch {
			case col == 0:
				out += "L"
			case col+w == total:
				out += "R"
			default:
				out += "?"
			}
		}
		col += w
	}
	return out
}

func TestClipCutsTheWindowAndMarksTheSidesThatContinue(t *testing.T) {
	for _, tc := range []struct {
		name, text    string
		offset, width int
		max           int
		cut           string
		want, marks   string
	}{
		{"ascii from the start", "abcdefghij", 0, 5, MaxCells, "…", "abcd…", "R"},
		{"ascii in the middle", "abcdefghij", 2, 5, MaxCells, "…", "…def…", "LR"},
		{"ascii at the end", "abcdefghij", 5, 5, MaxCells, "…", "…ghij", "L"},
		{"a two cell mark", "abcdefghij", 2, 6, MaxCells, "..", "..ef..", "LR"},
		{"a short line is padded", "abc", 0, 5, MaxCells, "…", "abc  ", ""},
		{"an empty text", "", 5, 4, MaxCells, "…", "    ", ""},
		{"a line as wide as the window", "abcde", 0, 5, MaxCells, "…", "abcde", ""},
		{"a line one cell wider", "abcdef", 0, 5, MaxCells, "…", "abcd…", "R"},
		{"a line one cell wider, scrolled", "abcdef", 1, 5, MaxCells, "…", "…cdef", "L"},
		{"an offset at the end of the line", "abc", 3, 5, MaxCells, "…", "…    ", "L"},
		{"an offset beyond the line", "abc", 10, 5, MaxCells, "…", "…    ", "L"},
		{"a tab, offset 2", "a\tbcdefghij", 2, 5, MaxCells, "…", "… bc…", "LR"},
		{"a tab, offset 3", "a\tbcdefghij", 3, 5, MaxCells, "…", "…bcd…", "LR"},
		{"a tab, offset 4", "a\tbcdefghij", 4, 5, MaxCells, "…", "…cde…", "LR"},
		{"a tab, offset 5", "a\tbcdefghij", 5, 5, MaxCells, "…", "…def…", "LR"},
		{"tab stops count from the start of the text", "ab\tc\td", 0, 9, MaxCells, "…", "ab  c   d", ""},
		{"a wide character on the left edge", "a世世bc", 2, 6, MaxCells, "…", "…世bc ", "L"},
		{"a wide character after the left mark", "a世bcdef", 1, 4, MaxCells, "…", "… b…", "LR"},
		{"a wide character on the right edge", "abc世def", 0, 5, MaxCells, "…", "abc …", "R"},
		{"an emoji joined by ZWJ is replaced", "ab\U0001F468\u200d\U0001F469cd", 0, 5, MaxCells, "…", "ab�cd", ""},
		{"a combining mark stays with its letter", "ae\u0301bcdef", 0, 3, MaxCells, "…", "ae\u0301…", "R"},
		{"a control character", "a\x1bb", 0, 3, MaxCells, "…", "a�b", ""},
		{"capped, the window holds it all", "abcdefghijklmnopqrst", 0, 20, 10, "…", "abcdefghi…          ", "?"},
		{"capped, the window is narrower", "abcdefghijklmnopqrst", 0, 6, 10, "…", "abcde…", "R"},
		{"capped, scrolled to the cap", "abcdefghijklmnopqrst", 5, 5, 10, "…", "…ghi…", "LR"},
		{"exactly the cap is not cut", "abcdefghij", 0, 12, 10, "…", "abcdefghij  ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := Clip(tc.text, Window{Offset: tc.offset, Width: tc.width, MaxCells: tc.max, Cut: tc.cut})
			if got := joined(ps); got != tc.want {
				t.Errorf("Clip = %q, want %q", got, tc.want)
			}
			got := marksOf(ps)
			// a cap mark in a window wider than the cap is followed by padding: it is neither edge
			if got != tc.marks {
				t.Errorf("marks = %q, want %q", got, tc.marks)
			}
		})
	}
}

// The byte ranges of a piece point into the source text, so a caller can colour what it draws.
func TestClipPiecesPointIntoTheSourceText(t *testing.T) {
	text := "abcdefghij"
	ps := Clip(text, Window{Offset: 2, Width: 5, MaxCells: MaxCells, Cut: "…"})
	seen := ""
	for _, p := range ps {
		if p.Mark || p.End == p.Start {
			continue
		}
		if p.Start < 0 || p.End > len(text) || p.Start > p.End {
			t.Fatalf("piece %+v is out of the text", p)
		}
		if p.Text != text[p.Start:p.End] {
			t.Errorf("piece %+v does not draw bytes %d-%d", p, p.Start, p.End)
		}
		seen += p.Text
	}
	if seen != "def" {
		t.Errorf("the text pieces are %q, want def", seen)
	}
}

func TestTextWidthStopsAtTheCap(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		max, cells int
		capped     bool
	}{
		{"empty", "", 10, 0, false},
		{"ascii", "abc", 10, 3, false},
		{"a tab", "a\tb", 10, 5, false},
		{"wide", "世界", 10, 4, false},
		{"a control is one cell", "a\x1bb", 10, 3, false},
		{"exactly the cap", "abcde", 5, 5, false},
		{"one past the cap", "abcdef", 5, 5, true},
		{"a megabyte", strings.Repeat("x", 1<<20), MaxCells, MaxCells, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cells, capped := TextWidth(tc.text, tc.max)
			if cells != tc.cells || capped != tc.capped {
				t.Errorf("TextWidth = %d, %v, want %d, %v", cells, capped, tc.cells, tc.capped)
			}
		})
	}
}

func TestAMaxCellsOfZeroIsTheDefaultCap(t *testing.T) {
	long := strings.Repeat("x", MaxCells+5)
	if cells, capped := TextWidth(long, 0); cells != MaxCells || !capped {
		t.Errorf("TextWidth = %d, %v, want the default cap", cells, capped)
	}
	w := Window{Offset: MaxCells - 4, Width: 8, Cut: "…"}
	if got := joined(Clip(long, w)); got != "…xx…    " {
		t.Errorf("Clip = %q", got)
	}
	d := Parse("@@ -1 +1 @@\n " + long + "\n")
	if cells, _, capped := d.Longest(nil, 0); cells != MaxCells || !capped {
		t.Errorf("Longest = %d, %v", cells, capped)
	}
	o := opts41
	o.Offset = MaxCells - 4
	res, _ := Render(d, o)
	if got := plain(res.Lines[1]); !strings.Contains(got, "…xx…") {
		t.Errorf("line = %q", got)
	}
}

func TestRenderScrollsBothCellsAndLeavesTheGuttersFixed(t *testing.T) {
	o := opts41
	o.Offset = 3
	res, ok := Render(Parse("@@ -1 +1 @@\n abcdefghijklmnopqrstuvwxyz\n"), o)
	if !ok {
		t.Fatal("refused")
	}
	cell := "  1   …efghijklmnop…"
	if got, want := plain(res.Lines[1]), cell+"│"+cell; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestEveryLineHasExactlyTheWidthAskedAtAnyOffset(t *testing.T) {
	text := modified + "@@ -20,3 +21,3 @@\n-wide 世界世界世界世界世界世界世界世界世界 end\n+tab\there\ttab\t\tx\t\t\t\t\ty\n ünï©ödé éééééééééééé \U0001F44D\U0001F3FD\n"
	d := Parse(text)
	for _, width := range []int{29, 41, 80} {
		for offset := range 60 {
			res, ok := Render(d, Options{Width: width, Offset: offset, Hatch: "╱", Sep: "│", Cut: "…"})
			if !ok {
				t.Fatalf("width %d refused", width)
			}
			for i, l := range res.Lines {
				if w := ansi.StringWidth(plain(l)); w != width {
					t.Fatalf("width %d offset %d: line %d is %d cells: %q", width, offset, i, w, plain(l))
				}
			}
			assertClean(t, res)
		}
	}
}

// Dropping a variation selector must not let two Hangul jamo join: the width drawn would not be the
// width counted.
func TestHangulJamoNeverJoinOnceASelectorIsDropped(t *testing.T) {
	jamo := []string{"a", "\u1100", "\u115f", "\u1160", "\u1161", "\u11a8", "\uac00", "\uac01", "\ua960", "\ud7b0", "\ud7cb", "\ufe0f", "\x04"}
	for _, a := range jamo {
		for _, b := range jamo {
			for _, c := range jamo {
				if got := joined(Clip(a+b+c, Window{Width: 12})); ansi.StringWidth(got) != 12 {
					t.Errorf("Clip(%+q) = %+q, %d cells", a+b+c, got, ansi.StringWidth(got))
				}
			}
		}
	}
	// text that is not broken up is drawn as it is
	for _, s := range []string{"한글", "\u1112\u1161\u11ab"} {
		if got := strings.TrimRight(joined(Clip(s, Window{Width: 12})), " "); got != s {
			t.Errorf("Clip(%+q) = %+q", s, got)
		}
	}
}

// A run of combining marks is one cluster of any size: it is not drawn whole.
func TestAHugeGraphemeClusterIsNotEmitted(t *testing.T) {
	text := "a" + strings.Repeat("\u0301", 1<<19) + "b"
	got := joined(Clip(text, Window{Width: 8}))
	if len(got) > 100 || ansi.StringWidth(got) != 8 || !strings.HasPrefix(got, "\ufffdb") {
		t.Errorf("Clip draws %d bytes: %.40q", len(got), got)
	}
	if cells, _ := TextWidth(text, 0); cells != 2 {
		t.Errorf("TextWidth = %d, want 2", cells)
	}
}

func FuzzClip(f *testing.F) {
	for _, s := range []string{"", "abc", "a\t世b", "e\u0301\x1b[2J\u202e", "\U0001F468\u200d\U0001F469", "\U0001F1EB\ufe0f"} {
		f.Add(s, 3, 8)
	}
	f.Fuzz(func(t *testing.T, text string, offset, width int) {
		offset, width = (offset%200+200)%200, 8+(width%200+200)%200
		ps := Clip(text, Window{Offset: offset, Width: width, MaxCells: MaxCells, Cut: "…"})
		got := joined(ps)
		if w := ansi.StringWidth(got); w != width {
			t.Fatalf("Clip(%q, %d, %d) is %d cells: %q", text, offset, width, w, got)
		}
		if !utf8.ValidString(got) || hasBad(got) {
			t.Fatalf("Clip(%q) draws %q", text, got)
		}
		for _, p := range ps {
			if p.Start < 0 || p.End < p.Start || p.End > len(text) {
				t.Fatalf("piece %+v is out of %d bytes", p, len(text))
			}
		}
	})
}
