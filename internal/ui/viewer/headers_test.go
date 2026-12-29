package viewer

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// GG-43 (DEVDESK-1046): the technical header of each file of a diff is folded when the source says how.

// foldSource is a diff of the repository that says how its headers fold.
type foldSource struct {
	fakeSource
	mode  viewerpkg.FileHeaderMode
	notes []string
}

func (s foldSource) FileHeaders() viewerpkg.FileHeaderMode { return s.mode }
func (s foldSource) LoadAnnotated() ([]byte, []string, error) {
	return []byte(s.content), s.notes, s.err
}

const (
	oneFile = viewerpkg.FileHeadersOneFile
	perFile = viewerpkg.FileHeadersPerFile
)

func gitHead(path string) string { return "diff --git a/" + path + " b/" + path + "\n" }

func modified(path, hunks string) string {
	return gitHead(path) + "index 1111111..2222222 100644\n--- a/" + path + "\n+++ b/" + path + "\n" + hunks
}

const oneChange = "@@ -1,2 +1,2 @@\n one\n-old\n+new\n"

var (
	newFileDiff = gitHead("n.go") + "new file mode 100644\nindex 0000000..3333333\n--- /dev/null\n+++ b/n.go\n@@ -0,0 +1,2 @@\n+a\n+b\n"
	goneDiff    = gitHead("g.go") + "deleted file mode 100644\nindex 3333333..0000000\n--- a/g.go\n+++ /dev/null\n@@ -1,2 +0,0 @@\n-a\n-b\n"
	newEmpty    = gitHead("e.go") + "new file mode 100644\nindex 0000000..e69de29\n"
	goneEmpty   = gitHead("e.go") + "deleted file mode 100644\nindex e69de29..0000000\n"
	modeOnly    = gitHead("m.sh") + "old mode 100644\nnew mode 100755\n"
	modeAndText = gitHead("m.sh") + "old mode 100644\nnew mode 100755\nindex 1111111..2222222\n--- a/m.sh\n+++ b/m.sh\n" + oneChange
	binaryDiff  = gitHead("b.dat") + "index 1111111..2222222 100644\nBinary files a/b.dat and b/b.dat differ\n"
	submodule   = modified("libs/sub", "@@ -1 +1 @@\n-Subproject commit 1111111\n+Subproject commit 2222222\n")
)

func foldModel(t *testing.T, src foldSource, width int) Model {
	t.Helper()
	narrowGlyphs(t)
	src.name, src.kind = "f.go (working tree)", viewerpkg.KindDiff
	src.content = viewerpkg.Visible(src.content)
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: width, Height: 30})
	return feed(t, m, resolve(t, m.Init())...)
}

func folded(t *testing.T, mode viewerpkg.FileHeaderMode, text string, width int) Model {
	t.Helper()
	return foldModel(t, foldSource{fakeSource: fakeSource{content: text}, mode: mode}, width)
}

// textRows are the rows of the pane that hold something, their padding removed.
func textRows(m Model) []string {
	var out []string
	for _, l := range strings.Split(bodyOf(m), "\n") {
		if l = strings.TrimRight(l, " "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func headerOf(m Model, key string) string {
	for _, h := range m.GetHeaderInfo("ctx") {
		if h.Key == key {
			return h.Value
		}
	}
	return ""
}

var technical = []string{"diff --git", "index ", "--- a/", "+++ b/", "/dev/null", "file mode", "old mode", "new mode"}

func wantNoTechnical(t *testing.T, m Model) {
	t.Helper()
	for _, s := range technical {
		if strings.Contains(bodyOf(m), s) {
			t.Errorf("the pane still shows %q:\n%s", s, bodyOf(m))
			return
		}
	}
}

// ── One file: the header goes, what it said is a note or a row ───────────────

func TestTheHeaderOfTheOnlyFileIsHidden(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		rows       []string
		note       string
	}{
		{"modified", modified("f.go", oneChange), []string{" one", "-old", "+new"}, ""},
		{"new", newFileDiff, []string{"+a", "+b"}, "New file"},
		{"deleted", goneDiff, []string{"-a", "-b"}, "Deleted file"},
		{"mode and content", modeAndText, []string{" one", "-old", "+new"}, "Mode 100644 → 100755"},
		{"new empty", newEmpty, []string{"New empty file"}, ""},
		{"deleted empty", goneEmpty, []string{"Deleted empty file"}, ""},
		{"mode only", modeOnly, []string{"Mode changed 100644 → 100755"}, ""},
		{"binary", binaryDiff, []string{"Binary files a/b.dat and b/b.dat differ"}, ""},
		{"submodule", submodule, []string{"-Subproject commit 1111111", "+Subproject commit 2222222"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := folded(t, oneFile, tc.text, 100)
			if got := textRows(m); !slices.Equal(got, tc.rows) {
				t.Errorf("rows = %q, want %q", got, tc.rows)
			}
			if tc.note != "" {
				wantNote(t, m, tc.note)
			}
		})
	}
}

func TestOnlyAFirstHunkAtTheTopWithNoSectionIsHidden(t *testing.T) {
	for _, tc := range []struct {
		name, hunks string
		want        []string
	}{
		{"section text", "@@ -1,2 +1,2 @@ func main\n one\n-old\n+new\n", []string{"@@ -1,2 +1,2 @@ func main", " one", "-old", "+new"}},
		{"further down", "@@ -40 +40 @@\n-old\n+new\n", []string{"@@ -40 +40 @@", "-old", "+new"}},
		{"second hunk", "@@ -1 +1 @@\n-old\n+new\n@@ -30 +30 @@\n-x\n+y\n", []string{"-old", "+new", "@@ -30 +30 @@", "-x", "+y"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := textRows(folded(t, oneFile, modified("f.go", tc.hunks), 100)); !slices.Equal(got, tc.want) {
				t.Errorf("rows = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── Several files: one separator each ────────────────────────────────────────

func TestEachHeaderOfSeveralFilesIsOneSeparator(t *testing.T) {
	text := modified("f.go", oneChange) + newFileDiff + goneDiff + newEmpty + modeOnly
	for _, width := range []int{100, 150} {
		m := folded(t, perFile, text, width)
		wantNoTechnical(t, m)
		for _, want := range []string{
			"f.go", "n.go — new file", "g.go — deleted file", "e.go — new empty file", "m.sh — mode 100644 → 100755",
		} {
			if len(rowsWith(m, want)) != 1 {
				t.Errorf("width %d: want one row %q:\n%s", width, want, bodyOf(m))
			}
		}
		if len(rowsWith(m, "@@")) != 3 {
			t.Errorf("width %d: the hunk lines of several files stay:\n%s", width, bodyOf(m))
		}
	}
}

// A source that says one file but reads two does not lose which line is whose.
func TestOneFileModeWithTwoSectionsKeepsSeparators(t *testing.T) {
	m := folded(t, oneFile, modified("f.go", oneChange)+newFileDiff, 100)
	wantNoTechnical(t, m)
	if len(rowsWith(m, "f.go")) != 1 || len(rowsWith(m, "n.go — new file")) != 1 {
		t.Errorf("no separators:\n%s", bodyOf(m))
	}
}

// A separator too long for the row loses the start of its path, never the file name or what happened.
func TestALongSeparatorIsCutAtTheStartOfItsPath(t *testing.T) {
	dir := strings.Repeat("some/long/directory/", 10)
	newFile := gitHead(dir+"n.go") + "new file mode 100644\nindex 0000000..3333333\n--- /dev/null\n+++ b/" + dir + "n.go\n@@ -0,0 +1 @@\n+a\n"
	text := newFile + modified(dir+"f.go", oneChange)
	for _, width := range []int{80, 150} {
		m := folded(t, perFile, text, width)
		for _, suffix := range []string{"directory/n.go — new file", "directory/f.go"} {
			rows := rowsWith(m, suffix)
			if len(rows) != 1 {
				t.Errorf("width %d: no separator ending in %q:\n%s", width, suffix, bodyOf(m))
				continue
			}
			if row := strings.TrimRight(rows[0], " "); !strings.HasPrefix(row, "…") || !strings.HasSuffix(row, suffix) {
				t.Errorf("width %d: separator = %q", width, row)
			}
		}
	}
}

// The first change is measured on the rows of the pane, which the hidden header does not take.
func TestAWholeFileLandsByRowsOnceItsHeaderIsHidden(t *testing.T) {
	narrowGlyphs(t)
	open := func(before func(height int) int) (Model, int) {
		probe := folded(t, oneFile, modified("f.go", oneChange), 100)
		context := before(probe.textViewport.Height())
		whole := modified("f.go", "@@ -1,200 +1,200 @@\n"+strings.Repeat(" same\n", context)+"-old\n+new\n"+strings.Repeat(" after\n", 60))
		reads := 0
		m := NewWithSource(config.Default(), foldingWhole{wholeSource{name: "f.go", whole: whole, on: true, reads: &reads}})
		m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
		return feed(t, m, resolve(t, m.Init())...), context
	}
	// the change and its three lines of context are on the first page
	if m, _ := open(func(h int) int { return h - 4 }); m.textViewport.YOffset() != 0 {
		t.Errorf("a change on the first page scrolled to row %d", m.textViewport.YOffset())
	}
	if m, context := open(func(h int) int { return h + 10 }); m.textViewport.YOffset() != context-wholeLanding {
		t.Errorf("offset = %d, want %d", m.textViewport.YOffset(), context-wholeLanding)
	}
}

type foldingWhole struct{ wholeSource }

func (foldingWhole) FileHeaders() viewerpkg.FileHeaderMode { return viewerpkg.FileHeadersOneFile }

func TestTheHelpSaysHowTheHeadersFold(t *testing.T) {
	for _, s := range jsonModel(t).GetHelpContent().Sections {
		if s.Title != "Diffs" {
			continue
		}
		for _, want := range []string{"header of a single file is hidden", "one separator", "count the lines shown"} {
			if !strings.Contains(s.Body, want) {
				t.Errorf("help does not say %q", want)
			}
		}
		return
	}
	t.Error("no Diffs section")
}

// ── What is not recognised is shown as git wrote it ──────────────────────────

func TestAnUnrecognisedSectionIsShownRaw(t *testing.T) {
	for name, text := range map[string]string{
		"combined":     "diff --cc f.go\nindex 1111111,2222222..3333333\n--- a/f.go\n+++ b/f.go\n@@@ -1 -1 +1 @@@\n- a\n -b\n++c\n",
		"unknown line": gitHead("f.go") + "dissimilarity index 90%\nindex 1111111..2222222 100644\n--- a/f.go\n+++ b/f.go\n" + oneChange,
		"cut header":   gitHead("f.go") + "index 1111111..2222222 100644\n--- a/f.go\n",
	} {
		t.Run(name, func(t *testing.T) {
			m := folded(t, oneFile, text, 100)
			want := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			if got := textRows(m); !slices.Equal(got, want) {
				t.Errorf("rows = %q, want %q", got, want)
			}
		})
	}
}

// ── Numbers, search, copy ────────────────────────────────────────────────────

func TestTheCountAndTheNumbersAreOfTheShownLines(t *testing.T) {
	for _, width := range []int{100, 150} {
		m := folded(t, oneFile, modified("f.go", oneChange), width)
		if got := headerOf(m, "Lines"); got != "3" {
			t.Errorf("width %d: Lines = %q, want 3", width, got)
		}
		if width == 150 {
			// two columns show the numbers of the file, not of the document
			if len(rowsWith(m, "1   one")) != 1 || len(rowsWith(m, "new")) != 1 || !strings.Contains(rowsWith(m, "new")[0], "2 -") {
				t.Errorf("two columns:\n%s", bodyOf(m))
			}
			continue
		}
		m = press(t, m, "n")
		if got, want := textRows(m), []string{"1  one", "2 -old", "3 +new"}; !slices.Equal(got, want) {
			t.Errorf("rows = %q, want %q", got, want)
		}
	}
}

func TestGotoCountsTheShownLines(t *testing.T) {
	var hunk strings.Builder
	hunk.WriteString("@@ -1,60 +1,60 @@\n")
	for i := 1; i <= 60; i++ {
		hunk.WriteString(" line " + strconv.Itoa(i) + ".\n")
	}
	testutil.FastTimers(t, &components.FooterMsgDuration)
	m := folded(t, oneFile, modified("f.go", hunk.String()), 100)

	far, _ := goTo(t, m, "20")
	if rows := textRows(far); len(rows) == 0 || rows[0] != " line 20." {
		t.Errorf("g 20 lands on:\n%s", bodyOf(far))
	}
	past, _ := goTo(t, m, "61")
	if got := warnOf(past); got != "Document has 60 lines" {
		t.Errorf("g 61 says %q", got)
	}
	open := feed(t, m, testutil.Key("g"))
	if got := footerOf(open); !strings.Contains(got, "1-60") {
		t.Errorf("the prompt offers %q", got)
	}
}

func TestTheNumbersRunAcrossTheSeparators(t *testing.T) {
	m := press(t, folded(t, perFile, modified("f.go", oneChange)+modified("g.go", oneChange), 100), "n")
	wantNoTechnical(t, m)
	last := 0
	for _, row := range textRows(m) {
		fields := strings.Fields(row)
		n, err := strconv.Atoi(fields[0])
		if err != nil {
			// only a separator carries no number
			if row != "f.go" && row != "g.go" {
				t.Errorf("row without a number: %q", row)
			}
			continue
		}
		if n != last+1 {
			t.Errorf("number %d after %d:\n%s", n, last, bodyOf(m))
		}
		last = n
	}
	if got := headerOf(m, "Lines"); got != strconv.Itoa(last) {
		t.Errorf("Lines = %q, the last number is %d", got, last)
	}
}

func TestTheSearchNeverMatchesAHiddenLine(t *testing.T) {
	for _, width := range []int{100, 150} {
		for _, query := range []string{"index", "diff --git", "f.go"} {
			m := searchFor(t, folded(t, oneFile, modified("f.go", oneChange), width), query)
			if len(rowsWith(m, "No line matches "+query)) != 1 {
				t.Errorf("width %d: %q found a hidden line:\n%s", width, query, bodyOf(m))
			}
			if got := headerOf(m, "Lines"); got != "0/3" {
				t.Errorf("width %d, %q: Lines = %q, want 0/3", width, query, got)
			}
		}
		m := searchFor(t, folded(t, oneFile, modified("f.go", oneChange), width), "old")
		want := "1/3"
		if width == 150 {
			want = "2/3" // two columns show the line that faces the match too
		}
		if got := headerOf(m, "Lines"); got != want {
			t.Errorf("width %d: Lines = %q, want %s", width, got, want)
		}
	}
}

func TestYCopiesTheHiddenHeaderToo(t *testing.T) {
	var copied string
	orig := writeClipboard
	writeClipboard = func(text string) error { copied = text; return nil }
	t.Cleanup(func() { writeClipboard = orig })

	text := modified("f.go", oneChange) + newEmpty
	for _, mode := range []viewerpkg.FileHeaderMode{oneFile, perFile} {
		m := folded(t, mode, text, 100)
		wantNoTechnical(t, m)
		_, cmd := step(t, m, testutil.Key("Y"))
		for _, msg := range resolve(t, cmd) {
			step(t, m, msg)
		}
		if copied != text {
			t.Errorf("mode %d: copied %q", mode, copied)
		}
	}
}

func TestAReplacementRowIsNeitherNumberedCountedNorSearched(t *testing.T) {
	for _, width := range []int{100, 150} {
		for _, tc := range []struct {
			mode      viewerpkg.FileHeaderMode
			text, row string
		}{
			{oneFile, newEmpty, "New empty file"},
			{perFile, newEmpty, "e.go — new empty file"},
		} {
			m := folded(t, tc.mode, tc.text, width)
			if got := headerOf(m, "Lines"); got != "0" {
				t.Errorf("width %d: Lines = %q, want 0", width, got)
			}
			if got := textRows(m); !slices.Equal(got, []string{tc.row}) {
				t.Errorf("width %d: rows = %q", width, got)
			}
			found := searchFor(t, m, "empty")
			if len(rowsWith(found, "No line matches empty")) != 1 {
				t.Errorf("width %d: the replacement row was found:\n%s", width, bodyOf(found))
			}
		}
	}
}

// ── What is hidden does not scroll ───────────────────────────────────────────

func TestAHiddenLineDoesNotMakeTheDiffScrollSideways(t *testing.T) {
	path := strings.Repeat("deep/", 40) + "f.go"
	for _, mode := range []viewerpkg.FileHeaderMode{oneFile, perFile} {
		for _, width := range []int{100, 150} {
			m := folded(t, mode, modified(path, oneChange), width)
			if got := footerOf(m); strings.Contains(got, "columns") {
				t.Errorf("mode %d width %d: %q", mode, width, got)
			}
			if testutil.ShortcutEnabled(m.GetShortcuts(), "←/→") {
				t.Errorf("mode %d width %d: ←/→ is lit", mode, width)
			}
		}
	}
}

// ── Hostile names ────────────────────────────────────────────────────────────

func TestAHostileNameIsDrawnAsTextInItsSeparator(t *testing.T) {
	name := `x\033[2Jy\342\200\256z\n.txt`
	hostileSection := "diff --git \"a/" + name + "\" \"b/" + name + "\"\nindex 1111111..2222222 100644\n" +
		"--- \"a/" + name + "\"\n+++ \"b/" + name + "\"\n" + oneChange
	for _, width := range []int{100, 150} {
		m := folded(t, perFile, hostileSection+newEmpty, width)
		wantNoTechnical(t, m)
		if len(rowsWith(m, ".txt")) != 1 {
			t.Errorf("width %d: no separator for the file:\n%s", width, bodyOf(m))
		}
		for _, r := range sgrOnly.ReplaceAllString(m.Render()+m.RenderFooter(width), "") {
			if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
				t.Errorf("width %d: the screen holds %U", width, r)
			}
		}
	}
}

// ── Notes, and the diffs that are left alone ─────────────────────────────────

func TestTheNotesOfTheReadingStayNextToTheNoteOfTheFile(t *testing.T) {
	m := foldModel(t, foldSource{fakeSource: fakeSource{content: newFileDiff}, mode: oneFile,
		notes: []string{"diff truncated at 2 lines"}}, 100)
	wantNote(t, m, "diff truncated at 2 lines")
	wantNote(t, m, "New file")

	empty := foldModel(t, foldSource{mode: oneFile, notes: []string{"No differences"}}, 100)
	wantNote(t, empty, "No differences")
}

// A diff that no source vouches for (a .patch of :files, a fake) is shown whole, like one told to.
func TestADiffThatDoesNotSayHowItFoldsIsUnchanged(t *testing.T) {
	text := modified("f.go", oneChange)
	want := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if got := textRows(diffModel(t, text, 100)); !slices.Equal(got, want) {
		t.Errorf("rows = %q", got)
	}
	if got := textRows(folded(t, viewerpkg.FileHeadersShown, text, 100)); !slices.Equal(got, want) {
		t.Errorf("shown mode: rows = %q", got)
	}
}
