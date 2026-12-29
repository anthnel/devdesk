package diffview

import (
	"slices"
	"strings"
	"testing"
)

// GG-43: the technical header of a file is recognised, or the section is shown raw.

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

var (
	hdrModified = []string{"diff --git a/f.txt b/f.txt", "index 1111111..2222222 100644", "--- a/f.txt", "+++ b/f.txt", "@@ -1 +1 @@", "-a", "+b"}
	hdrNew      = []string{"diff --git a/n.txt b/n.txt", "new file mode 100644", "index 0000000..2222222", "--- /dev/null", "+++ b/n.txt", "@@ -0,0 +1 @@", "+a"}
)

func TestEachFormOfFileHeaderIsRecognised(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want FileHeader
	}{
		{"modified", lines(hdrModified...), FileHeader{First: 1, Last: 4, Path: "f.txt", FirstHunk: 5, FirstHunkAtTop: true}},
		{"new", lines(hdrNew...), FileHeader{First: 1, Last: 5, Path: "n.txt", Status: StatusNew, FirstHunk: 6, FirstHunkAtTop: true}},
		{"deleted", lines("diff --git a/d.txt b/d.txt", "deleted file mode 100644", "index 2222222..0000000", "--- a/d.txt", "+++ /dev/null", "@@ -1,2 +0,0 @@", "-a", "-b"),
			FileHeader{First: 1, Last: 5, Path: "d.txt", Status: StatusDeleted, FirstHunk: 6, FirstHunkAtTop: true}},
		{"new empty", lines("diff --git a/e b/e", "new file mode 100644", "index 0000000..e69de29"),
			FileHeader{First: 1, Last: 3, Path: "e", Status: StatusNew, Empty: true}},
		{"new empty, sha256", lines("diff --git a/e b/e", "new file mode 100644", "index 0000000..473a0f4"),
			FileHeader{First: 1, Last: 3, Path: "e", Status: StatusNew, Empty: true}},
		{"deleted empty", lines("diff --git a/e b/e", "deleted file mode 100644", "index e69de29..0000000"),
			FileHeader{First: 1, Last: 3, Path: "e", Status: StatusDeleted, Empty: true}},
		{"mode only", lines("diff --git a/x.sh b/x.sh", "old mode 100644", "new mode 100755"),
			FileHeader{First: 1, Last: 3, Path: "x.sh", Status: StatusMode, OldMode: "100644", NewMode: "100755"}},
		{"binary", lines("diff --git a/b.bin b/b.bin", "index 1111111..2222222 100644", "Binary files a/b.bin and b/b.bin differ"),
			FileHeader{First: 1, Last: 2, Path: "b.bin", Binary: 3}},
		{"new binary", lines("diff --git a/b.bin b/b.bin", "new file mode 100644", "index 0000000..2222222", "Binary files /dev/null and b/b.bin differ"),
			FileHeader{First: 1, Last: 3, Path: "b.bin", Status: StatusNew, Binary: 4}},
		{"rename with a change", lines("diff --git a/old.txt b/new.txt", "similarity index 90%", "rename from old.txt", "rename to new.txt", "index 1111111..2222222 100644", "--- a/old.txt", "+++ b/new.txt", "@@ -1 +1 @@", "-a", "+b"),
			FileHeader{First: 1, Last: 7, Path: "new.txt", FirstHunk: 8, FirstHunkAtTop: true}},
		{"copy", lines("diff --git a/old.txt b/new.txt", "similarity index 100%", "copy from old.txt", "copy to new.txt"),
			FileHeader{First: 1, Last: 4, Path: "new.txt"}},
		{"submodule", lines("diff --git a/libs/sub b/libs/sub", "index 1111111..2222222 160000", "--- a/libs/sub", "+++ b/libs/sub", "@@ -1 +1 @@", "-Subproject commit 1111111", "+Subproject commit 2222222"),
			FileHeader{First: 1, Last: 4, Path: "libs/sub", FirstHunk: 5, FirstHunkAtTop: true}},
		{"a first hunk lower in the file", lines("diff --git a/f b/f", "index 1111111..2222222 100644", "--- a/f", "+++ b/f", "@@ -9 +9 @@", "-a", "+b", "@@ -30 +30 @@", "-c", "+d"),
			FileHeader{First: 1, Last: 4, Path: "f", FirstHunk: 5}},
		{"a first hunk with a section", lines("diff --git a/f b/f", "index 1111111..2222222 100644", "--- a/f", "+++ b/f", "@@ -1 +1 @@ func main", "-a", "+b"),
			FileHeader{First: 1, Last: 4, Path: "f", FirstHunk: 5}},
		{"removed and added lines that look like a header", lines("diff --git a/f b/f", "index 1111111..2222222 100644", "--- a/f", "+++ b/f", "@@ -1 +1 @@", "--- x", "+++ y"),
			FileHeader{First: 1, Last: 4, Path: "f", FirstHunk: 5, FirstHunkAtTop: true}},
		{"a path with a space", lines("diff --git a/a b.txt b/a b.txt", "index 1111111..2222222 100644", "--- a/a b.txt\t", "+++ b/a b.txt\t", "@@ -1 +1 @@", "-a", "+b"),
			FileHeader{First: 1, Last: 4, Path: "a b.txt", FirstHunk: 5, FirstHunkAtTop: true}},
		{"a quoted path with an escape", lines(`diff --git "a/a\033b" "b/a\033b"`, "index 1111111..2222222 100644", `--- "a/a\033b"`, `+++ "b/a\033b"`, "@@ -1 +1 @@", "-a", "+b"),
			FileHeader{First: 1, Last: 4, Path: "a\x1bb", FirstHunk: 5, FirstHunkAtTop: true}},
		{"a quoted path in octal UTF-8", lines(`diff --git "a/\303\251.txt" "b/\303\251.txt"`, "old mode 100644", "new mode 100755"),
			FileHeader{First: 1, Last: 3, Path: "é.txt", Status: StatusMode, OldMode: "100644", NewMode: "100755"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Headers(Parse(tc.text))
			if len(got) != 1 || got[0] != tc.want {
				t.Errorf("Headers = %+v, want [%+v]", got, tc.want)
			}
		})
	}
}

func TestAModeChangeWithContentKeepsBothModes(t *testing.T) {
	got := Headers(Parse(lines("diff --git a/x b/x", "old mode 100644", "new mode 100755", "index 1111111..2222222", "--- a/x", "+++ b/x", "@@ -1 +1 @@", "-a", "+b")))
	if len(got) != 1 {
		t.Fatalf("Headers = %+v, want one", got)
	}
	h := got[0]
	if h.First != 1 || h.Last != 6 || h.OldMode != "100644" || h.NewMode != "100755" || h.FirstHunk != 7 ||
		h.Status == StatusNew || h.Status == StatusDeleted {
		t.Errorf("header = %+v", h)
	}
}

func TestEverySectionHasItsOwnHeader(t *testing.T) {
	text := lines(slices.Concat(hdrModified, hdrNew)...)
	got := Headers(Parse(text))
	if len(got) != 2 || got[0].Path != "f.txt" || got[1].Path != "n.txt" || got[1].First != 8 || got[1].Last != 12 {
		t.Errorf("Headers = %+v", got)
	}
}

func TestASectionThatIsNotFullyUnderstoodIsNotReturned(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"combined", lines("diff --cc f", "index 1111111,2222222..3333333", "--- a/f", "+++ b/f", "@@@ -1 -1 +1 @@@", "  a")},
		{"dissimilarity", lines("diff --git a/f b/f", "dissimilarity index 90%", "index 1111111..2222222 100644", "--- a/f", "+++ b/f", "@@ -1 +1 @@", "-a", "+b")},
		{"an unknown line", lines("diff --git a/f b/f", "something new in git", "index 1111111..2222222 100644", "--- a/f", "+++ b/f", "@@ -1 +1 @@", "-a", "+b")},
		{"the diff line alone", lines(hdrModified[:1]...)},
		{"--- without +++", lines(hdrModified[:3]...)},
		{"new file mode without index", lines(hdrNew[:2]...)},
		{"old mode without new mode", lines("diff --git a/x b/x", "old mode 100644")},
		{"rename from without rename to", lines("diff --git a/a b/b", "similarity index 100%", "rename from a")},
		{"no path", lines("diff --git", "index 1111111..2222222 100644")},
		{"no diff line", lines("--- a/f", "+++ b/f", "@@ -1 +1 @@", "-a", "+b")},
		{"nothing", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Headers(Parse(tc.text)); len(got) != 0 {
				t.Errorf("Headers = %+v, want none", got)
			}
		})
	}
}

// The unknown section does not hide its neighbour.
func TestAnUnknownSectionLeavesTheOthersRecognised(t *testing.T) {
	text := lines(slices.Concat([]string{"diff --git a/u b/u", "mystery", "@@ -1 +1 @@", "-a", "+b"}, hdrModified)...)
	got := Headers(Parse(text))
	if len(got) != 1 || got[0].Path != "f.txt" || got[0].First != 6 {
		t.Errorf("Headers = %+v, want the second file only", got)
	}
}

func TestCodeLinesAreTheLinesOfAHunk(t *testing.T) {
	d := Parse(lines("diff --git a/f b/f", "index 1111111..2222222 100644", "--- a/f", "+++ b/f", "@@ -1,2 +1,2 @@", " one", "-two", "\\ No newline at end of file", "+TWO", "Binary files a and b differ"))
	want := []bool{false, false, false, false, false, false, true, true, false, true, false}
	if got := d.CodeLines(); !slices.Equal(got, want) {
		t.Errorf("CodeLines = %v, want %v (by document line, 0 unused)", got, want)
	}
}

// An object name can start like the empty blob's; a hunk says the file has content.
func TestAFileWithAHunkIsNotEmpty(t *testing.T) {
	got := Headers(Parse(lines("diff --git a/n b/n", "new file mode 100644", "index 0000000..e69de29", "--- /dev/null", "+++ b/n", "@@ -0,0 +1 @@", "+a")))
	if len(got) != 1 || got[0].Empty {
		t.Errorf("Headers = %+v, want one that is not empty", got)
	}
}
