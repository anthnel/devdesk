package diffview

import (
	"fmt"
	"strings"
	"testing"
)

const modified = "diff --git a/f.txt b/f.txt\nindex 1..2 100644\n--- a/f.txt\n+++ b/f.txt\n" +
	"@@ -1,5 +1,6 @@ func main\n one\n-two\n-three\n+TWO\n+three!\n+extra\n four\n five\n"

// rowsOf describes rows compactly: kind letters and the line numbers each side carries.
func rowsOf(d *Doc) []string {
	var out []string
	for _, r := range d.Rows {
		switch r.Kind {
		case RowCode:
			out = append(out, fmt.Sprintf("%s|%s", cellOf(r.Old), cellOf(r.New)))
		case RowFile:
			out = append(out, "file")
		case RowHunk:
			out = append(out, "hunk")
		case RowMeta:
			out = append(out, "meta:"+r.Text)
		case RowNote:
			out = append(out, "note")
		}
	}
	return out
}

func cellOf(c Cell) string {
	switch c.Kind {
	case CellEmpty:
		return "."
	case CellContext:
		return fmt.Sprintf("=%d", c.Num)
	case CellDeleted:
		return fmt.Sprintf("-%d", c.Num)
	case CellAdded:
		return fmt.Sprintf("+%d", c.Num)
	}
	return "~"
}

func TestAModifiedHunkIsAlignedRowByRow(t *testing.T) {
	d := Parse(modified)
	want := []string{"file", "meta:index 1..2 100644", "meta:--- a/f.txt", "meta:+++ b/f.txt", "hunk",
		"=1|=1", "-2|+2", "-3|+3", ".|+4", "=4|=5", "=5|=6"}
	if got := rowsOf(d); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if d.MaxNum != 6 || d.Lines != 13 {
		t.Errorf("MaxNum %d, Lines %d; want 6 and 13", d.MaxNum, d.Lines)
	}
}

func TestAnAdditionAndADeletionFaceAnEmptyCell(t *testing.T) {
	d := Parse("@@ -1,2 +1,1 @@\n-gone\n-kept\n+kept\n@@ -10,0 +9,2 @@\n+a\n+b\n")
	want := "hunk,-1|+1,-2|.,hunk,.|+9,.|+10"
	if got := strings.Join(rowsOf(d), ","); got != want {
		t.Errorf("rows = %s, want %s", got, want)
	}
}

// A removed line that reads `-- x` is `--- x` in the diff, and an added `++ x` is `+++ x`: the
// counts of the hunk, not the look of the line, say they are content.
func TestTheCountsOfAHunkTellContentFromAHeader(t *testing.T) {
	d := Parse("@@ -1,2 +1,2 @@\n--- x\n context\n+++ y\n context2\n")
	// old side: "-- x" then context; new side: "++ y" is not reachable: counts end the hunk.
	got := rowsOf(d)
	if got[1] != "-1|." {
		t.Errorf("row 1 = %q, want a removed line 1 facing nothing (%v)", got[1], got)
	}
	d = Parse("diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n--- x\n+++ y\n")
	var removed, added int
	for _, r := range d.Rows {
		if r.Kind == RowCode && r.Old.Kind == CellDeleted && r.Old.Text == "-- x" {
			removed++
		}
		if r.Kind == RowCode && r.New.Kind == CellAdded && r.New.Text == "++ y" {
			added++
		}
	}
	if removed != 1 || added != 1 {
		t.Errorf("content lines found: %d removed, %d added (%v)", removed, added, rowsOf(d))
	}
}

func TestNoNewlineStaysWithItsSide(t *testing.T) {
	d := Parse("@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n")
	got := rowsOf(d)
	if strings.Join(got, ",") != "hunk,-1|+1,~|." {
		t.Errorf("rows = %v", got)
	}
	d = Parse("@@ -1,2 +1,2 @@\n x\n-a\n+b\n\\ No newline at end of file\n")
	if got := strings.Join(rowsOf(d), ","); got != "hunk,=1|=1,-2|+2,.|~" {
		t.Errorf("rows = %s", got)
	}
	d = Parse("@@ -1 +1 @@\n x\n\\ No newline at end of file\n")
	if got := strings.Join(rowsOf(d), ","); got != "hunk,=1|=1,note" {
		t.Errorf("rows = %s", got)
	}
}

func TestWhatItCannotPlaceIsKeptAsAFullRow(t *testing.T) {
	for name, text := range map[string]string{
		"binary":       "diff --git a/x b/x\nBinary files a/x and b/x differ\n",
		"submodule":    "diff --git a/s b/s\n@@ -1 +1 @@\n-Subproject commit aaa\n+Subproject commit bbb\n",
		"combined":     "diff --cc f\n@@@ -1,2 -1,2 +1,2 @@@\n  a\n- b\n++ c\n",
		"bad counts":   "@@ -1,9 +1,9 @@\n a\n@@ -3 +3 @@\n-x\n+y\n",
		"empty":        "",
		"no hunk":      "just text\n\nmore\n",
		"huge counts":  "@@ -1,99999999999 +1 @@\n-a\n+b\n",
		"not a header": "@@ nothing @@\n-a\n",
	} {
		d := Parse(text)
		if d.Lines == 0 {
			t.Errorf("%s: no lines", name)
		}
		assertEveryLineOnceInOrder(t, name, text, d)
	}
}

func TestAnEmptyDocumentHasOneLine(t *testing.T) {
	if d := Parse(""); d.Lines != 1 || len(d.Rows) != 1 {
		t.Errorf("lines %d rows %d, want 1 and 1", d.Lines, len(d.Rows))
	}
	if d := Parse("a\n"); d.Lines != 1 {
		t.Errorf("a trailing line feed made %d lines", d.Lines)
	}
}

// assertEveryLineOnceInOrder holds the invariant the layout rests on: every line of the document is
// in a row, and in each column the lines come in the order of the document.
func assertEveryLineOnceInOrder(t *testing.T, name, text string, d *Doc) {
	t.Helper()
	seen := make([]int, d.Lines+1)
	last := [2]int{}
	for i, r := range d.Rows {
		docs := [2]int{r.Doc, r.Doc}
		if r.Kind == RowCode {
			docs = [2]int{r.Old.Doc, r.New.Doc}
		}
		for side, doc := range docs {
			if doc == 0 {
				continue
			}
			if doc < 1 || doc > d.Lines {
				t.Errorf("%s: row %d names line %d of %d", name, i, doc, d.Lines)
				continue
			}
			if doc < last[side] {
				t.Errorf("%s: row %d side %d goes back from line %d to %d", name, i, side, last[side], doc)
			}
			last[side] = doc
		}
		switch {
		case r.Kind != RowCode:
			seen[r.Doc]++
		case r.Old.Doc != 0 && r.Old.Doc == r.New.Doc:
			seen[r.Old.Doc]++
		default:
			if r.Old.Doc != 0 {
				seen[r.Old.Doc]++
			}
			if r.New.Doc != 0 {
				seen[r.New.Doc]++
			}
		}
	}
	for doc := 1; doc <= d.Lines; doc++ {
		if seen[doc] != 1 {
			t.Errorf("%s: line %d appears %d times", name, doc, seen[doc])
		}
	}
	_ = text
}

func TestEveryLineOfARealisticDiffAppearsOnceInOrder(t *testing.T) {
	assertEveryLineOnceInOrder(t, "modified", modified, Parse(modified))
}

func TestHeaderCountsAreBounded(t *testing.T) {
	for _, h := range []string{"@@ -1,2 +1,2 @@", "@@ -1 +1 @@ x", "@@ -0,0 +1 @@"} {
		if _, ok := parseHunkHeader(h); !ok {
			t.Errorf("%q refused", h)
		}
	}
	for _, h := range []string{"@@ -1,2 +1,2", "@@ -a +1 @@", "@@ -1,x +1 @@", "@@ -1 +1 @@x", "@@ --1 +1 @@", "@@ -99999999999 +1 @@", "@@ -1,-2 +1 @@", "@@ +1 -1 @@"} {
		if _, ok := parseHunkHeader(h); ok {
			t.Errorf("%q accepted", h)
		}
	}
}
