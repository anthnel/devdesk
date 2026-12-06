package viewer

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// A diff in two columns (GG-40): the unified text laid out by internal/diffview, chosen by the width
// and by `d`. The document stays the unified text, so the search and the copy keep reading it.

const sideBySide = "diff --git a/f.go b/f.go\nindex 1..2 100644\n--- a/f.go\n+++ b/f.go\n" +
	"@@ -1,5 +1,6 @@ func main\n one\n-timeout := 30\n-gone\n+timeout := 60\n+extra line\n+more\n four\n five\n"

// diffModel opens a diff in a pane of the given width.
func diffModel(t *testing.T, text string, width int) Model {
	t.Helper()
	src := fakeSource{name: "f.go (working tree)", kind: viewerpkg.KindDiff, content: viewerpkg.Visible(text)}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: width, Height: 20})
	return feed(t, m, resolve(t, m.Init())...)
}

func bodyOf(m Model) string { return ansi.Strip(m.Render()) }

func warnOf(m Model) string { return m.footer.Text() }

// ── Criterion 1: the width decides, `d` overrides ────────────────────────────

func TestADiffOpensInTwoColumnsFromOneHundredAndTwentyCells(t *testing.T) {
	for _, tc := range []struct {
		width int
		split bool
	}{{119, false}, {120, true}, {200, true}, {80, false}} {
		m := diffModel(t, sideBySide, tc.width)
		body := bodyOf(m)
		if got := strings.Contains(body, "│"); got != tc.split {
			t.Errorf("width %d: two columns = %v, want %v\n%s", tc.width, got, tc.split, body)
		}
		if got := strings.Contains(m.GetHeaderInfo("ctx")[1].Value, "two columns"); got != tc.split {
			t.Errorf("width %d: the header says %q", tc.width, m.formatLabel())
		}
	}
}

func TestDChoosesTheLayoutAndTheChoiceSurvivesAResize(t *testing.T) {
	m := diffModel(t, sideBySide, 100) // one column by the width
	if m.split() {
		t.Fatal("setup: 100 cells opened in two columns")
	}
	m = feed(t, m, testutil.Key("d"))
	if !m.split() || !strings.Contains(bodyOf(m), "│") {
		t.Fatal("d did not show two columns")
	}
	m = feed(t, m, tea.WindowSizeMsg{Width: 140, Height: 20}, tea.WindowSizeMsg{Width: 90, Height: 20})
	if !m.split() {
		t.Error("a resize dropped the user's choice")
	}
	m = feed(t, m, testutil.Key("d"))
	if m.split() || strings.Contains(bodyOf(m), "│") {
		t.Error("d did not go back to one column")
	}
	// the choice of one column is the user's too: a wide window does not take it back
	m = feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 20})
	if m.split() {
		t.Error("a wide window overrode the choice of one column")
	}
}

func TestDOnAWideDiffGoesToOneColumn(t *testing.T) {
	m := diffModel(t, sideBySide, 150)
	if !m.split() {
		t.Fatal("setup")
	}
	m = feed(t, m, testutil.Key("d"))
	if m.split() {
		t.Error("d kept the two columns")
	}
}

// ── Rule 130: one availability, said at the header and at the key ────────────

func TestDIsGreyedWithItsReasonWhenTheWidthCannotHoldTwoColumns(t *testing.T) {
	m := diffModel(t, sideBySide, 70)
	if testutil.ShortcutEnabled(m.GetShortcuts(), "d") {
		t.Error("d is lit at 70 cells")
	}
	if !testutil.HasShortcut(m.GetShortcuts(), "d") {
		t.Error("d is gone from the header: Rule 130 greys it")
	}
	m, _ = step(t, m, testutil.Key("d"))
	want := "Two columns need 80 columns or more"
	if warnOf(m) != want {
		t.Errorf("footer says %q, want %q", warnOf(m), want)
	}
	if m.split() {
		t.Error("d changed the layout while refused")
	}
}

func TestDIsHiddenForADocumentThatIsNotADiffAndSaysWhyWhenPressed(t *testing.T) {
	m := open(t, fakeSource{name: "a.txt", kind: viewerpkg.KindPlain, content: "hello\n"})
	if testutil.HasShortcut(m.GetShortcuts(), "d") {
		t.Error("d is offered on a plain text")
	}
	m, _ = step(t, m, testutil.Key("d"))
	if warnOf(m) != "Only a diff can be shown in two columns" {
		t.Errorf("footer says %q", warnOf(m))
	}
}

func TestTheHeaderWordsSayWhichWayDGoes(t *testing.T) {
	wide := diffModel(t, sideBySide, 150)
	if d := descriptionOf(wide.GetShortcuts(), "d"); d != "Show in one column" {
		t.Errorf("on two columns d says %q", d)
	}
	narrow := diffModel(t, sideBySide, 100)
	if d := descriptionOf(narrow.GetShortcuts(), "d"); d != "Show in two columns" {
		t.Errorf("on one column d says %q", d)
	}
}

func descriptionOf(s shortcut.Shortcuts, key string) string {
	for _, e := range s {
		if e.Key == key {
			return e.Description
		}
	}
	return ""
}

// The wrap, the numbers and the jump have no meaning in two columns: greyed with a reason, never
// silent, and they work again in one.
func TestTheKeysOfOneColumnAreGreyedInTwoWithTheirReason(t *testing.T) {
	m := diffModel(t, sideBySide, 150)
	for key, reason := range map[string]string{
		"w": reasonSplitNoWrap, "n": reasonSplitNumbers, "g": reasonSplitNoGoto,
	} {
		if testutil.ShortcutEnabled(m.GetShortcuts(), key) {
			t.Errorf("%s is lit in two columns", key)
		}
		after, _ := step(t, m, testutil.Key(key))
		if warnOf(after) != reason {
			t.Errorf("%s says %q, want %q", key, warnOf(after), reason)
		}
		if after.wrap != m.wrap || after.showLineNumbers != m.showLineNumbers || after.gotoActive {
			t.Errorf("%s acted although it was refused", key)
		}
	}
	m = feed(t, m, testutil.Key("d"))
	for _, key := range []string{"w", "n", "g"} {
		if !testutil.ShortcutEnabled(m.GetShortcuts(), key) {
			t.Errorf("%s is greyed in one column", key)
		}
	}
}

func TestTheKeysOfTheHeaderDoNotChangeFromOneLayoutToTheOther(t *testing.T) {
	one := testutil.ShortcutKeys(diffModel(t, sideBySide, 100).GetShortcuts())
	two := testutil.ShortcutKeys(diffModel(t, sideBySide, 150).GetShortcuts())
	if strings.Join(one, " ") != strings.Join(two, " ") {
		t.Errorf("one column %v, two columns %v", one, two)
	}
}

// ── Criterion 2 and 3: aligned, signed, tinted, the changed characters stronger ──

func TestTheColumnsAreAlignedWithAnEmptyCellOppositeASurplusLine(t *testing.T) {
	body := bodyOf(diffModel(t, sideBySide, 120))
	lines := strings.Split(body, "\n")
	find := func(prefix string) string {
		for _, l := range lines {
			if strings.Contains(l, prefix) {
				return l
			}
		}
		t.Fatalf("no line holds %q in\n%s", prefix, body)
		return ""
	}
	// the removed and the added line of a pair sit on one row, each with its sign and its number
	row := find("timeout := 30")
	if !strings.Contains(row, "-") || !strings.Contains(row, "+ timeout := 60") {
		t.Errorf("the pair is not on one row: %q", row)
	}
	// the second removed line faces the second added one, the third added line faces nothing
	if !strings.Contains(find("more"), "╱") {
		t.Errorf("the surplus added line has no hatched cell: %q", find("more"))
	}
	// every row has the same cell for the separator
	idx := -1
	for _, l := range lines[5:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		i := strings.IndexRune(l, '│')
		if i < 0 {
			continue
		}
		at := ansi.StringWidth(l[:i])
		if idx >= 0 && at != idx {
			t.Errorf("the separator moves: %d then %d in %q", idx, at, l)
		}
		idx = at
	}
}

func TestAnAddedAndARemovedLineAreTintedAndTheChangedCharactersMore(t *testing.T) {
	m := diffModel(t, sideBySide, 120)
	frame := m.Render()
	sgr := func(k diffStyleKey) string {
		rendered := diffStyle(k, true).Render("x")
		return rendered[:strings.Index(rendered, "x")]
	}
	line, changed := sgr(diffStyleKey{role: diffview.RoleAdded}), sgr(diffStyleKey{role: diffview.RoleAdded, changed: true})
	if line == changed {
		t.Fatal("the line and its changed characters have one style")
	}
	if !strings.Contains(frame, line) || !strings.Contains(frame, changed) {
		t.Errorf("the frame lacks the tint of an added line (%v) or of its changed characters (%v)",
			strings.Contains(frame, line), strings.Contains(frame, changed))
	}
	removed := sgr(diffStyleKey{role: diffview.RoleDeleted, changed: true})
	if !strings.Contains(frame, removed) {
		t.Error("the removed side has no changed characters")
	}
	// the colouring off takes the tints away and keeps the signs
	m = feed(t, m, testutil.Key("c"))
	plain := m.Render()
	if strings.Contains(plain, line) || strings.Contains(plain, changed) {
		t.Error("c left the tints")
	}
	if !strings.Contains(ansi.Strip(plain), "+ timeout := 60") || !strings.Contains(ansi.Strip(plain), "-") {
		t.Errorf("c took the signs away: %s", ansi.Strip(plain))
	}
}

// ── Criterion 4: the width is exact, the text is neutralised ─────────────────

func TestEveryRowOfTheFrameHasTheWidthOfThePane(t *testing.T) {
	text := sideBySide + "@@ -20,2 +21,2 @@\n-wide 世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界 end\n" +
		"+tab\there\ttab\t\tx\t\t\t\t\ty " + strings.Repeat("long ", 80) + "\n ünï©ödé ééé \U0001F44D\U0001F3FD\n"
	for _, width := range []int{80, 99, 120, 121, 163, 200} {
		m := diffModel(t, text, width)
		if width < splitAutoWidth {
			m = feed(t, m, testutil.Key("d"))
		}
		if !m.split() {
			t.Fatalf("width %d is not in two columns", width)
		}
		for i, line := range strings.Split(m.Render(), "\n") {
			if w := ansi.StringWidth(line); w != width {
				t.Fatalf("width %d: row %d is %d cells: %q", width, i, w, ansi.Strip(line))
			}
		}
	}
}

var sgrOnly = regexp.MustCompile("\x1b\\[[0-9;:]*m")

// hostile is what a repository can hold and a terminal would act on, in a removed and in an added line.
const hostile = "clear \x1b[2J title \x1b]0;pwned\x07 clipboard \x1b]52;c;AAAA\x1b\\ csi \u009b31m osc \u009d0;x\u009c " +
	"bidi \u202eevil\u2066 zero\u200bwidth \ufeff sep\u2028x del\x7f nul\x00 cr\r bad\xff\xfe"

func TestNothingATerminalActsOnReachesEitherColumn(t *testing.T) {
	text := "@@ -1,2 +1,2 @@\n-" + hostile + "\n+" + hostile + "!\n ctx " + hostile + "\n"
	for _, name := range []string{"shown", "raw"} {
		src := fakeSource{name: "x", kind: viewerpkg.KindDiff, content: text}
		if name == "shown" {
			src.content = viewerpkg.Visible(text)
		}
		m := NewWithSource(config.Default(), src)
		m = feed(t, m, tea.WindowSizeMsg{Width: 140, Height: 20})
		m = feed(t, m, resolve(t, m.Init())...)
		if !m.split() {
			t.Fatalf("%s: not in two columns", name)
		}
		frame := sgrOnly.ReplaceAllString(m.Render(), "")
		for _, r := range frame {
			if r == '\n' {
				continue
			}
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
				t.Errorf("%s: the frame holds %U", name, r)
			}
		}
	}
}

// The text the viewer shows for a hostile diff is the pictures of its controls in both columns.
func TestTheControlPicturesAreInBothColumns(t *testing.T) {
	m := diffModel(t, "@@ -1 +1 @@\n-a\x1b[2Jb\n+a\x1b]0;x\x07b\n", 140)
	body := bodyOf(m)
	if !strings.Contains(body, "a␛[2Jb") || !strings.Contains(body, "a␛]0;x␇b") {
		t.Errorf("the pictures are not in the columns:\n%s", body)
	}
}

// ── Criterion 5: the notes, the search, the copy, the scroll ─────────────────

func TestTheNotesOfADiffAreInTheFooterInTwoColumnsToo(t *testing.T) {
	src := annotatedSource{
		fakeSource: fakeSource{name: "x", kind: viewerpkg.KindDiff, content: sideBySide},
		notes:      []string{"diff truncated at 20000 lines", "External diff and textconv are disabled"},
	}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: 150, Height: 20})
	m = feed(t, m, resolve(t, m.Init())...)
	if !m.split() {
		t.Fatal("not in two columns")
	}
	want := "diff truncated at 20000 lines · External diff and textconv are disabled"
	if !strings.Contains(footerOf(m), want) {
		t.Errorf("footer %q does not say %q", footerOf(m), want)
	}
}

func TestADiffWithNothingInItSaysSoInTwoColumns(t *testing.T) {
	// the sentence is the source's (the git view's DiffSource says it for an empty diff): in the footer
	// of the viewer in two columns as in one, and the pane is not the "Nothing open" screen
	src := annotatedSource{
		fakeSource: fakeSource{name: "f.go (working tree)", kind: viewerpkg.KindDiff, content: ""},
		notes:      []string{"No differences"},
	}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: 150, Height: 20})
	m = feed(t, m, resolve(t, m.Init())...)
	if !m.split() {
		t.Fatal("an empty diff is not laid out in two columns at 150 cells")
	}
	if !strings.Contains(footerOf(m), "No differences") {
		t.Errorf("the footer says %q", footerOf(m))
	}
	if body := bodyOf(m); strings.Contains(body, "Nothing open") {
		t.Errorf("an empty diff shows the empty viewer: %q", body)
	}
}

func TestSearchKeepsTheRowsThatMatchAndMarksTheOccurrence(t *testing.T) {
	m := diffModel(t, sideBySide, 150)
	m = searchFor(t, m, "extra")
	body := bodyOf(m)
	if !strings.Contains(body, "extra line") {
		t.Fatalf("the row of the match is gone:\n%s", body)
	}
	if strings.Contains(body, "four") || strings.Contains(body, "diff --git") {
		t.Errorf("rows with no match stayed:\n%s", body)
	}
	hit := diffStyle(diffStyleKey{match: true}, true).Render("extra")
	if !strings.Contains(m.Render(), hit) {
		t.Error("the occurrence is not highlighted")
	}
	// the header counts the lines of the document on screen: the row pairs the added line with a
	// removed one, so two of the thirteen
	if got := m.GetHeaderInfo("ctx")[2].Value; got != "2/13" {
		t.Errorf("the header counts %q, want 2/13", got)
	}
	// and the case flag applies to the query already typed, as in one column
	m = feed(t, m, testutil.Key("s"))
	m = searchFor(t, m, "EXTRA")
	if !strings.Contains(bodyOf(m), "No line matches") {
		t.Errorf("a case-sensitive search for EXTRA found something:\n%s", bodyOf(m))
	}
}

// What is searched is the unified text, so the sign in front of a line is part of it.
func TestTheSearchReadsTheUnifiedText(t *testing.T) {
	m := diffModel(t, sideBySide, 150)
	m = searchFor(t, m, "+timeout")
	body := bodyOf(m)
	if !strings.Contains(body, "timeout := 60") || strings.Contains(body, "extra") {
		t.Errorf("a search for +timeout kept:\n%s", body)
	}
}

func TestYCopiesTheUnifiedTextInTwoColumnsToo(t *testing.T) {
	var copied string
	orig := writeClipboard
	writeClipboard = func(text string) error { copied = text; return nil }
	t.Cleanup(func() { writeClipboard = orig })

	m := diffModel(t, sideBySide, 150)
	if !m.split() {
		t.Fatal("not in two columns")
	}
	_, cmd := step(t, m, testutil.Key("Y"))
	for _, msg := range resolve(t, cmd) {
		step(t, m, msg)
	}
	if copied != sideBySide {
		t.Errorf("copied %q, want the unified text", copied)
	}
	if strings.Contains(copied, "│") || strings.Contains(copied, "╱") {
		t.Error("the layout reached the clipboard")
	}
}

// The reader stays on the line they were reading when the layout changes.
func TestTheReaderKeepsTheirLineWhenTheLayoutChanges(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/f b/f\n@@ -1,60 +1,60 @@\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, " line %d\n", i)
	}
	m := diffModel(t, b.String(), 100)
	m = feed(t, m, testutil.Key("pgdown"), testutil.Key("pgdown"), testutil.Key("down"))
	before := m.topDocLine()
	if before < 10 {
		t.Fatalf("setup: the top line is %d", before)
	}
	m = feed(t, m, testutil.Key("d"))
	if got := m.topDocLine(); got != before {
		t.Errorf("two columns: the top is line %d, was %d", got, before)
	}
	m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 20}) // a resize that changes nothing
	m = feed(t, m, testutil.Key("d"))
	if got := m.topDocLine(); got != before {
		t.Errorf("one column again: the top is line %d, was %d", got, before)
	}
}

func TestTheLayoutFollowsTheWidthWhenItIsLeftToTheWidth(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/f b/f\n@@ -1,60 +1,60 @@\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, " line %d\n", i)
	}
	m := diffModel(t, b.String(), 100)
	m = feed(t, m, testutil.Key("pgdown"), testutil.Key("pgdown"))
	before := m.topDocLine()
	m = feed(t, m, tea.WindowSizeMsg{Width: 160, Height: 20})
	if !m.split() {
		t.Fatal("160 cells did not open two columns")
	}
	if got := m.topDocLine(); got != before {
		t.Errorf("the top moved from line %d to %d across the threshold", before, got)
	}
}

// Both counts of lines are the same one, so a search of the unified text lands on the rows that hold it.
func TestTheUnifiedLinesAndTheParsedLinesAreCountedAlike(t *testing.T) {
	for _, text := range []string{sideBySide, "", "no newline", "a\n\nb\n", "@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n", "x\r\ny\n"} {
		m := diffModel(t, text, 150)
		if m.diff == nil {
			t.Fatalf("%q: no parsed diff", text)
		}
		if len(m.lines) != m.diff.Lines {
			t.Errorf("%q: %d lines to search, %d parsed", text, len(m.lines), m.diff.Lines)
		}
	}
}

// A document that is not a diff is untouched: no parsed rows, no layout, the same pane as before.
func TestADocumentThatIsNotADiffHasNoLayout(t *testing.T) {
	m := open(t, fakeSource{name: "a.go", kind: viewerpkg.KindPlain, content: "x\n"})
	if m.diff != nil || m.split() {
		t.Error("a plain text has a diff layout")
	}
}

func TestTheTintsAreTheThemesOwn(t *testing.T) {
	added := diffStyle(diffStyleKey{role: diffview.RoleAdded}, true)
	if got := theme.Hex(added.GetBackground()); got != theme.Hex(theme.ColorDiffAdded) {
		t.Errorf("an added line is painted %s, the theme says %s", got, theme.Hex(theme.ColorDiffAdded))
	}
	if got := theme.Hex(added.GetForeground()); got != theme.Hex(theme.ColorText) {
		t.Errorf("its text is %s, want the text colour", got)
	}
}

// Where ambiguous-width characters are drawn on two cells the pane uses ASCII for what it adds: the
// bar between the columns, the hatch and the mark of a cut line. The rows keep their width.
func TestTheAsciiSetIsUsedWhereAmbiguousCharactersAreWide(t *testing.T) {
	orig := eastAsianWidth
	eastAsianWidth = func() bool { return true }
	t.Cleanup(func() { eastAsianWidth = orig })

	text := sideBySide + "@@ -20 +21 @@\n-" + strings.Repeat("a", 200) + "\n+" + strings.Repeat("b", 200) + "\n"
	m := diffModel(t, text, 150)
	if !m.split() {
		t.Fatal("not in two columns")
	}
	body := bodyOf(m)
	for _, want := range []string{"|", "/////", "aaaa..", "bbbb.."} {
		if !strings.Contains(body, want) {
			t.Errorf("the ASCII set lacks %q:\n%s", want, body)
		}
	}
	for _, r := range []string{"│", "╱", "…"} {
		if strings.Contains(body, r) {
			t.Errorf("the pane drew %q although ambiguous characters are wide", r)
		}
	}
	for i, line := range strings.Split(m.Render(), "\n") {
		if w := ansi.StringWidth(line); w != 150 {
			t.Fatalf("row %d is %d cells", i, w)
		}
	}
}

// splitMinWidth must hold the two columns of any diff the parser accepts. A hunk header can name a
// line number of ten digits (the parser refuses more), which makes the widest gutter; if the layout
// ever needed more than the least width `d` accepts, the pane would say two columns and draw one.
func TestTheLeastWidthOfTwoColumnsHoldsTheWidestGutterTheParserAccepts(t *testing.T) {
	m := diffModel(t, "@@ -1073741824 +1073741824 @@\n-a\n+b\n", splitMinWidth)
	if need := m.diff.MinWidth() + frameBorders; need > splitMinWidth {
		t.Fatalf("the widest gutter needs %d cells, splitMinWidth is %d", need, splitMinWidth)
	}
	m = feed(t, m, testutil.Key("d"))
	if !m.split() || !strings.Contains(bodyOf(m), "│") {
		t.Errorf("%d cells did not hold the two columns of a diff with ten-digit numbers:\n%s", splitMinWidth, bodyOf(m))
	}
}
