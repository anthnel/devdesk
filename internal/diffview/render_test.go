package diffview

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

var opts41 = Options{Width: 41, Hatch: "╱", Sep: "│"}

func plain(l Line) string {
	var b strings.Builder
	for _, s := range l.Segs {
		b.WriteString(s.Text)
	}
	return b.String()
}

func plainLines(r Result) string {
	var out []string
	for _, l := range r.Lines {
		out = append(out, plain(l)+"|")
	}
	return strings.Join(out, "\n")
}

func TestTheTwoColumnsAreAlignedAndNumbered(t *testing.T) {
	d := Parse(modified + "@@ -20 +21 @@\n-a\tb the quick brown fox jumps over\n\\ No newline at end of file\n+a\tc the quick brown fox jumps over\n")
	res, ok := Render(d, opts41)
	if !ok {
		t.Fatal("refused 41 cells")
	}
	want := `diff --git a/f.txt b/f.txt               |
index 1..2 100644                        |
--- a/f.txt                              |
+++ b/f.txt                              |
@@ -1,5 +1,6 @@ func main                |
  1   one           │  1   one           |
  2 - two           │  2 + TWO           |
  3 - three         │  3 + three!        |
╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱│  4 + extra         |
  4   four          │  5   four          |
  5   five          │  6   five          |
@@ -20 +21 @@                            |
 20 - a   b the qui…│ 21 + a   c the qui…|
      \ No newline …│╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱╱|`
	if got := plainLines(res); got != want {
		t.Errorf("layout =\n%s\nwant\n%s", got, want)
	}
	if res.Kept != d.Lines {
		t.Errorf("Kept = %d, want %d", res.Kept, d.Lines)
	}
}

// What marks a line as added or removed is a sign in its own cell and a role, so colour is never the
// only thing that says it.
func TestAnAddedAndARemovedLineCarryASignAndARole(t *testing.T) {
	res, _ := Render(Parse("@@ -1 +1 @@\n-old\n+new\n"), opts41)
	line := res.Lines[1]
	var del, add []Seg
	right := false
	for _, s := range line.Segs {
		if s.Role == RoleSep {
			right = true
		}
		if s.Role == RoleDeleted || s.Role == RoleAdded {
			if right {
				add = append(add, s)
			} else {
				del = append(del, s)
			}
		}
	}
	if len(del) == 0 || len(add) == 0 || del[0].Role != RoleDeleted || add[0].Role != RoleAdded {
		t.Fatalf("segments: %v", line.Segs)
	}
	text := plain(line)
	if !strings.Contains(text, "- old") || !strings.Contains(text, "+ new") {
		t.Errorf("signs missing: %q", text)
	}
}

func TestTheChangedCharactersAreFlaggedInBothColumns(t *testing.T) {
	res, _ := Render(Parse("@@ -1 +1 @@\n-timeout := 30\n+timeout := 60\n"), opts41)
	var left, right []string
	side := &left
	for _, s := range res.Lines[1].Segs {
		if s.Role == RoleSep {
			side = &right
		}
		if s.Changed {
			*side = append(*side, s.Text)
		}
	}
	if strings.Join(left, "") != "3" || strings.Join(right, "") != "6" {
		t.Errorf("changed: left %q right %q", left, right)
	}
}

func TestEveryLineHasExactlyTheWidthAsked(t *testing.T) {
	text := modified + "@@ -20,3 +21,3 @@\n-wide 世界世界世界世界世界世界世界世界世界 end\n+tab\there\ttab\t\tx\t\t\t\t\ty\n ünï©ödé éééééééééééé \U0001F44D\U0001F3FD\U0001F44D\U0001F3FD\U0001F44D\U0001F3FD\U0001F44D\U0001F3FD\n"
	d := Parse(text)
	for width := 29; width <= 130; width++ {
		res, ok := Render(d, Options{Width: width, Hatch: "╱", Sep: "│"})
		if !ok {
			t.Fatalf("width %d refused", width)
		}
		for i, l := range res.Lines {
			if w := ansi.StringWidth(plain(l)); w != width {
				t.Fatalf("width %d: line %d is %d cells: %q", width, i, w, plain(l))
			}
		}
	}
}

func TestATooNarrowWidthIsRefused(t *testing.T) {
	d := Parse(modified)
	if _, ok := Render(d, Options{Width: 20}); ok {
		t.Error("20 cells were laid out in two columns")
	}
	if _, ok := Render(d, Options{Width: 0}); ok {
		t.Error("0 cells were laid out")
	}
}

func TestAWideCharacterThatDoesNotFitIsNotSplit(t *testing.T) {
	// 14 cells of text: 13 for the content before the ellipsis. "xy" and five wide characters are 12
	// cells, the sixth would need 14 > 13, so the cell holds them, a space and the ellipsis.
	res, _ := Render(Parse("@@ -1 +1 @@\n xy世世世世世世世世世\n"), opts41)
	line := plain(res.Lines[1])
	if !strings.Contains(line, "xy世世世世世 …") {
		t.Errorf("line = %q", line)
	}
	if ansi.StringWidth(line) != 41 {
		t.Errorf("width %d", ansi.StringWidth(line))
	}
}

// A search keeps the rows that hold a matching line and marks the occurrence inside the cell,
// whatever the prefix and the cut did to its place.
func TestASearchKeepsTheRowsItMatchesAndMarksTheOccurrence(t *testing.T) {
	d := Parse(modified)
	matches := func(doc int) []Span {
		// "three" in line 8 (` -three`): the document line is "-three", the match starts at 1
		if doc == 8 {
			return []Span{{Start: 1, End: 6}}
		}
		return nil
	}
	res, _ := Render(d, Options{Width: 41, Hatch: "╱", Sep: "│", Matches: matches})
	if len(res.Lines) != 1 {
		t.Fatalf("%d lines kept: %q", len(res.Lines), plainLines(res))
	}
	var hit string
	for _, s := range res.Lines[0].Segs {
		if s.Match {
			hit += s.Text
		}
	}
	if hit != "three" {
		t.Errorf("marked %q, want three", hit)
	}
	if res.Lines[0].Docs != [2]int{8, 10} || res.Kept != 2 {
		t.Errorf("docs %v kept %d: the paired row stands for lines 8 and 10", res.Lines[0].Docs, res.Kept)
	}
}

func TestASearchWithNoMatchKeepsNothing(t *testing.T) {
	res, ok := Render(Parse(modified), Options{Width: 41, Matches: func(int) []Span { return nil }})
	if !ok || len(res.Lines) != 0 || res.Kept != 0 {
		t.Errorf("ok %v lines %d kept %d", ok, len(res.Lines), res.Kept)
	}
}

// What a terminal would act on or what draws nothing never reaches a segment, even from text the
// viewer did not make drawable first.
func TestNothingATerminalActsOnReachesASegment(t *testing.T) {
	hostile := "ok \x1b[31mred\x1b]0;title\x07 \u009b2J \u202eevil\u202c \u200bzero \u2028sep \x7f del \x00 nul ́ lone\r\n"
	d := Parse("@@ -1 +1 @@\n-" + hostile + "\n+" + hostile + "x\n " + hostile + "\n" + hostile + "\n")
	res, ok := Render(d, opts41)
	if !ok {
		t.Fatal("refused")
	}
	assertClean(t, res)
}

func assertClean(t *testing.T, res Result) {
	t.Helper()
	for i, l := range res.Lines {
		for _, s := range l.Segs {
			if !utf8.ValidString(s.Text) {
				t.Errorf("line %d holds invalid UTF-8: %q", i, s.Text)
			}
			for _, r := range s.Text {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
					t.Errorf("line %d holds %U in %q", i, r, s.Text)
				}
			}
		}
	}
}

func TestATabAdvancesToTheNextStop(t *testing.T) {
	res, _ := Render(Parse("@@ -1 +1 @@\n \ta\tb\n"), opts41)
	if got := plain(res.Lines[1]); !strings.HasPrefix(got, "  1       a   b") {
		t.Errorf("line = %q", got)
	}
}

func TestTheSeparatorAndTheHatchMustBeOneCell(t *testing.T) {
	res, _ := Render(Parse("@@ -1 +1 @@\n+x\n"), Options{Width: 41, Hatch: "世", Sep: "ab"})
	line := plain(res.Lines[1])
	if !strings.HasPrefix(line, strings.Repeat("/", 20)+"|") || ansi.StringWidth(line) != 41 {
		t.Errorf("line = %q", line)
	}
}

func FuzzRender(f *testing.F) {
	for _, seed := range []string{
		modified, "", "@@ -1 +1 @@\n-a\n+b\n\\ No newline at end of file\n", "\x1b]52;c;AAAA\x07\n@@ -1 +1 @@\n-\x1b[2J\n",
		"@@ -1,3 +1,3 @@\n \u202e\n-\u200b\n+世界\t́\n", "@@@ -1 -1 +1 @@@\n  a\n", "@@ -0,0 +1,2 @@\n+a\n+b\n",
	} {
		f.Add(seed, 41)
	}
	f.Fuzz(func(t *testing.T, text string, width int) {
		d := Parse(text)
		assertEveryLineOnceInOrder(t, "fuzz", text, d)
		assertSpansAreSound(t, d)
		width = 29 + (width%200+200)%200
		res, ok := Render(d, Options{Width: width, Hatch: "╱", Sep: "│"})
		// the narrowest width that holds a gutter for the largest number and a text of minTextWidth cells
		need := d.MinWidth()
		if !ok {
			if width >= need {
				t.Fatalf("width %d refused, %d is enough", width, need)
			}
			return
		}
		if width < need {
			t.Fatalf("width %d was laid out, %d is the least", width, need)
		}
		assertClean(t, res)
		for i, l := range res.Lines {
			if w := ansi.StringWidth(plain(l)); w != width {
				t.Fatalf("line %d is %d cells, want %d: %q", i, w, width, plain(l))
			}
		}
		// every document line is on screen when nothing is searched
		if res.Kept != d.Lines {
			t.Fatalf("Kept %d of %d lines", res.Kept, d.Lines)
		}
	})
}

// assertSpansAreSound holds the inner highlights to what Render relies on: in range, in order, apart,
// and on rune boundaries.
func assertSpansAreSound(t *testing.T, d *Doc) {
	t.Helper()
	for i, r := range d.Rows {
		for _, c := range []Cell{r.Old, r.New} {
			end := 0
			for _, sp := range c.Changed {
				if sp.Start < end || sp.End <= sp.Start || sp.End > len(c.Text) {
					t.Fatalf("row %d: span %v in a text of %d bytes after %d", i, sp, len(c.Text), end)
				}
				if !utf8.RuneStart(c.Text[sp.Start]) || (sp.End < len(c.Text) && !utf8.RuneStart(c.Text[sp.End])) {
					t.Fatalf("row %d: span %v cuts a rune of %q", i, sp, c.Text)
				}
				end = sp.End
			}
		}
	}
}

func TestMinWidthIsTheNarrowestWidthThatIsLaidOut(t *testing.T) {
	for _, text := range []string{modified, "@@ -1000000 +1 @@\n-a\n+b\n", ""} {
		d := Parse(text)
		if _, ok := Render(d, Options{Width: d.MinWidth()}); !ok {
			t.Errorf("%q: refused its own minimum, %d", text, d.MinWidth())
		}
		if _, ok := Render(d, Options{Width: d.MinWidth() - 1}); ok {
			t.Errorf("%q: laid out one cell under its minimum, %d", text, d.MinWidth())
		}
	}
}
