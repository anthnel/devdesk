package viewer

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// GG-43 (DEVDESK-1046): ← → scroll a diff sideways, with shift by half the text.

const (
	sideWrapReason   = "Wrap is on — w turns it off to scroll sideways"
	sideNarrowReason = "Window too narrow to scroll sideways"
	sideFitsReason   = "Every line fits — nothing to scroll"
)

// ruler is n cells of text in blocks of eight that name their own column, so a window says where it starts.
func ruler(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i += 8 {
		fmt.Fprintf(&b, "%07d.", i)
	}
	return b.String()[:n]
}

const sideHead = "diff --git a/f.go b/f.go\nindex 1..2 100644\n--- a/f.go\n+++ b/f.go\n"

// longDiff holds one removed and one added line of n cells among short context lines.
func longDiff(n int) string {
	return sideHead + "@@ -1,3 +1,3 @@\n one\n-" + ruler(n) + "\n+" + ruler(n) + "\n two\n"
}

// narrowGlyphs makes the cut mark `…` whatever the locale of the machine.
func narrowGlyphs(t testing.TB) {
	t.Helper()
	was := eastAsianWidth
	eastAsianWidth = func() bool { return false }
	t.Cleanup(func() { eastAsianWidth = was })
}

// sideModel opens a diff in a pane of the given width.
func sideModel(t *testing.T, text string, width int) Model {
	t.Helper()
	narrowGlyphs(t)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	return diffModel(t, text, width)
}

func press(t *testing.T, m Model, keys ...string) Model {
	t.Helper()
	return feed(t, m, testutil.Keys(keys...)...)
}

func times(key string, n int) []string { return slices.Repeat([]string{key}, n) }

// rowsWith are the rows of the frame that hold s, escape sequences taken out.
func rowsWith(m Model, s string) []string {
	var out []string
	for _, l := range strings.Split(bodyOf(m), "\n") {
		if strings.Contains(l, s) {
			out = append(out, l)
		}
	}
	return out
}

// addedRow is the only row of the frame that starts with the sign of an added line of the ruler.
func addedRow(t *testing.T, m Model) string {
	t.Helper()
	for _, l := range strings.Split(bodyOf(m), "\n") {
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
			return strings.TrimRight(l, " ")
		}
	}
	t.Fatalf("no added line on screen:\n%s", bodyOf(m))
	return ""
}

func wantNote(t *testing.T, m Model, note string) {
	t.Helper()
	if got := footerOf(m); !strings.Contains(got, note) {
		t.Errorf("footer %q does not say %q", got, note)
	}
}

// ── Criterion: the keys move by 8 cells and by half the text, within bounds ──

func TestSidewaysKeysStepAndStayInBounds(t *testing.T) {
	// 100 cells, no gutter: two cells for the frame, one for the sign, 97 of text, 300 of line: 203 is the last offset.
	start := sideModel(t, longDiff(300), 100)
	for _, tc := range []struct {
		name string
		keys []string
		note string
	}{
		{"at the start", nil, "columns 1-97 of 300"},
		{"right", []string{"right"}, "columns 9-105 of 300"},
		{"right twice", []string{"right", "right"}, "columns 17-113 of 300"},
		{"right then left", []string{"right", "right", "left"}, "columns 9-105 of 300"},
		{"left at the start", []string{"left"}, "columns 1-97 of 300"},
		{"shift right", []string{"shift+right"}, "columns 49-145 of 300"},
		{"shift right and left", []string{"shift+right", "shift+right", "shift+left"}, "columns 49-145 of 300"},
		{"stops at the end", times("right", 40), "columns 204-300 of 300"},
		{"comes back from the end at once", append(times("right", 40), "left"), "columns 196-292 of 300"},
		{"shift stops at the end", times("shift+right", 10), "columns 204-300 of 300"},
		{"shift stops at the start", []string{"right", "shift+left"}, "columns 1-97 of 300"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantNote(t, press(t, start, tc.keys...), tc.note)
		})
	}
}

// ── Criterion: a mark on each side that continues ────────────────────────────

func TestAScrolledLineIsMarkedOnTheSidesThatContinue(t *testing.T) {
	line := ruler(300)
	start := sideModel(t, longDiff(300), 100)
	for _, tc := range []struct {
		name string
		keys []string
		want string
	}{
		{"start: right only", nil, "+" + line[:96] + "…"},
		{"middle: both", []string{"right"}, "+…" + line[9:104] + "…"},
		{"end: left only", times("right", 40), "+…" + line[204:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := press(t, start, tc.keys...)
			if got := addedRow(t, m); got != tc.want {
				t.Errorf("row =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
	// a short line has no mark on the right, and only the left one once it is scrolled past
	short := press(t, start, "right")
	if rows := rowsWith(short, "two"); len(rows) != 0 {
		t.Errorf("a short line scrolled past still shows its text: %q", rows)
	}
	if !slices.ContainsFunc(strings.Split(bodyOf(short), "\n"), func(l string) bool { return strings.TrimRight(l, " ") == " …" }) {
		t.Errorf("a short context line shows no left mark:\n%s", bodyOf(short))
	}
}

// ── Criterion: the gutter and the sign do not scroll ─────────────────────────

func TestTheNumbersAndTheSignStayWhileTheTextScrolls(t *testing.T) {
	m := press(t, sideModel(t, longDiff(300), 100), "n", "right", "right")
	// 9 lines of document: a gutter of 2 cells, 1 of sign, 95 of text
	for _, want := range []string{"7 -…" + ruler(300)[17:40], "8 +…" + ruler(300)[17:40], "6  …"} {
		if len(rowsWith(m, want)) != 1 {
			t.Errorf("no row holds %q:\n%s", want, bodyOf(m))
		}
	}
	wantNote(t, m, "columns 17-111 of 300")
}

// ── Criterion: the footer note ───────────────────────────────────────────────

func TestADiffThatFitsHasNoColumnsNote(t *testing.T) {
	cut := sideModel(t, longDiff(300), 100)
	wantNote(t, cut, "columns 1-97 of 300")
	fits := sideModel(t, longDiff(60), 100)
	if got := footerOf(fits); strings.Contains(got, "columns") {
		t.Errorf("nothing is cut and the footer says %q", got)
	}
}

func TestTheLongestLineCountsWhenItSpansTheRow(t *testing.T) {
	head := "@@ -1 +1 @@ " + ruler(188)
	text := sideHead + head + "\n-a\n+b\n"
	for _, tc := range []struct {
		width      int
		start, end string
	}{
		{100, "columns 1-97 of 200", "columns 103-200 of 200"},
		{150, "columns 1-67 of 200", "columns 53-200 of 200"},
	} {
		m := sideModel(t, text, tc.width)
		wantNote(t, m, tc.start)
		m = press(t, m, times("right", 40)...)
		wantNote(t, m, tc.end)
		if len(rowsWith(m, head[len(head)-20:])) != 1 {
			t.Errorf("width %d: the end of the line is not on screen:\n%s", tc.width, bodyOf(m))
		}
	}
}

// ── Rule 130: greyed with its reason, said when pressed ──────────────────────

func TestSidewaysIsGreyedWithItsReason(t *testing.T) {
	for _, tc := range []struct {
		name   string
		model  func(t *testing.T) Model
		reason string
	}{
		{"wrap", func(t *testing.T) Model { return press(t, sideModel(t, longDiff(300), 100), "w") }, sideWrapReason},
		{"narrow", func(t *testing.T) Model { return sideModel(t, longDiff(300), 20) }, sideNarrowReason},
		{"everything fits", func(t *testing.T) Model { return sideModel(t, longDiff(60), 100) }, sideFitsReason},
		{"everything fits in two columns", func(t *testing.T) Model { return sideModel(t, sideBySide, 150) }, sideFitsReason},
		{"wrap comes first", func(t *testing.T) Model { return press(t, sideModel(t, longDiff(300), 20), "w") }, sideWrapReason},
		{"narrow comes before fits", func(t *testing.T) Model { return sideModel(t, sideBySide, 20) }, sideNarrowReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.model(t)
			if !testutil.ShortcutDisabled(m.GetShortcuts(), "←/→") {
				t.Errorf("←/→ is not greyed: %v", testutil.ShortcutKeys(m.GetShortcuts()))
			}
			for _, key := range []string{"right", "left", "shift+right", "shift+left"} {
				after, _ := step(t, m, testutil.Key(key))
				if warnOf(after) != tc.reason {
					t.Errorf("%s says %q, want %q", key, warnOf(after), tc.reason)
				}
				if after.Render() != m.Render() {
					t.Errorf("%s moved the pane although refused", key)
				}
			}
		})
	}
}

func TestSidewaysIsLitOnAScrollableDiffAndTheHeaderDoesNotMove(t *testing.T) {
	m := sideModel(t, longDiff(300), 100)
	if !testutil.ShortcutEnabled(m.GetShortcuts(), "←/→") {
		t.Fatalf("←/→ is not offered: %v", testutil.ShortcutKeys(m.GetShortcuts()))
	}
	if d := descriptionOf(m.GetShortcuts(), "←/→"); d != "Scroll sideways" {
		t.Errorf("description = %q", d)
	}
	keys := testutil.ShortcutKeys(m.GetShortcuts())
	for name, other := range map[string]Model{
		"wrapped":     press(t, m, "w"),
		"two columns": press(t, m, "d"),
		"fits":        sideModel(t, longDiff(60), 100),
		"scrolled":    press(t, m, "right"),
	} {
		if got := testutil.ShortcutKeys(other.GetShortcuts()); !slices.Equal(got, keys) {
			t.Errorf("%s: keys %v, want %v", name, got, keys)
		}
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Errorf("the header names %q twice", k)
		}
		seen[k] = true
	}
}

// Only a diff scrolls sideways: another text keeps its header and ignores the keys.
func TestOnlyADiffScrollsSideways(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	m := open(t, fakeSource{name: "a.txt", kind: viewerpkg.KindPlain, content: ruler(300) + "\n"})
	if testutil.HasShortcut(m.GetShortcuts(), "←/→") {
		t.Error("←/→ is offered on a plain text")
	}
	if after := press(t, m, "right"); after.Render() != m.Render() || warnOf(after) != "" {
		t.Error("right acted on a plain text")
	}
	if !testutil.HasShortcut(sideModel(t, longDiff(300), 100).GetShortcuts(), "←/→") {
		t.Error("←/→ is not offered on a diff")
	}
}

// ── Criterion: what keeps the offset, what bounds it, what resets it ─────────

func TestWrapResetsTheOffset(t *testing.T) {
	m := sideModel(t, longDiff(300), 100)
	before := m.Render()
	scrolled := press(t, m, "right", "right")
	wantNote(t, scrolled, "columns 17-113 of 300")
	back := press(t, scrolled, "w", "w")
	wantNote(t, back, "columns 1-97 of 300")
	if back.Render() != before {
		t.Errorf("w twice did not come back to the first column:\n%s", bodyOf(back))
	}
}

func TestTheOffsetSurvivesTheLayoutAndAResize(t *testing.T) {
	// two columns at 100 cells: 42 cells of text each, so the last offset is 258
	m := press(t, sideModel(t, longDiff(300), 100), "right", "right", "d")
	wantNote(t, m, "columns 17-58 of 300")
	m = press(t, m, "d")
	wantNote(t, m, "columns 17-113 of 300")
	m = feed(t, m, tea.WindowSizeMsg{Width: 115, Height: 20})
	wantNote(t, m, "columns 17-128 of 300")
}

func TestTheOffsetIsBoundedByTheNewLayout(t *testing.T) {
	m := press(t, sideModel(t, longDiff(300), 100), "d")
	m = press(t, m, times("right", 40)...)
	wantNote(t, m, "columns 259-300 of 300")
	m = press(t, m, "d")
	wantNote(t, m, "columns 204-300 of 300")
	m = feed(t, m, tea.WindowSizeMsg{Width: 115, Height: 20})
	wantNote(t, m, "columns 189-300 of 300")
	// and the text on screen is the one the note names
	if got, want := addedRow(t, m), "+…"+ruler(300)[189:]; got != want {
		t.Errorf("row =\n%q\nwant\n%q", got, want)
	}
}

func TestTheOffsetSurvivesAAndIsBoundedByTheOtherReading(t *testing.T) {
	narrowGlyphs(t)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	reads := new(int)
	src := wholeSource{name: "f.go (working tree)", hunks: longDiff(150), whole: longDiff(300), on: true, reads: reads}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 20})
	m = feed(t, m, resolve(t, m.Init())...)
	toggle := func(m Model) Model {
		m, cmd := step(t, m, testutil.Key("a"))
		return feed(t, m, resolve(t, cmd)...)
	}
	m = press(t, m, "right", "right")
	wantNote(t, m, "columns 17-113 of 300")
	m = toggle(m)
	wantNote(t, m, "columns 17-113 of 150")
	m = toggle(m)
	m = press(t, m, times("right", 40)...)
	wantNote(t, m, "columns 204-300 of 300")
	wantNote(t, toggle(m), "columns 54-150 of 150")
}

type changingSource struct {
	fakeSource
	text *string
}

func (s changingSource) Load() ([]byte, error) { return []byte(*s.text), nil }

func TestReloadKeepsTheOffsetAndBoundsIt(t *testing.T) {
	narrowGlyphs(t)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	text := longDiff(300)
	src := changingSource{fakeSource{name: "f.go", kind: viewerpkg.KindDiff}, &text}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 20})
	m = feed(t, m, resolve(t, m.Init())...)
	reload := func(m Model) Model {
		m, cmd := step(t, m, testutil.Key("ctrl+r"))
		return feed(t, m, resolve(t, cmd)...)
	}
	m = press(t, m, "right", "right")
	m = reload(m)
	wantNote(t, m, "columns 17-113 of 300")
	text = longDiff(110)
	m = reload(m)
	wantNote(t, m, "columns 14-110 of 110")
	text = longDiff(60)
	m = reload(m)
	if got := footerOf(m); strings.Contains(got, "columns") || len(rowsWith(m, ruler(60))) != 2 {
		t.Errorf("a diff that now fits stayed scrolled: %q\n%s", got, bodyOf(m))
	}
}

// ── Criterion: any character keeps the width, the colour stays ───────────────

const wideLines = "世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界 " +
	"\U0001F468\u200d\U0001F469\u200d\U0001F467 \U0001F44D\U0001F3FD é́é́é́ ünï©ödé\tt\ta\tb\t\tc \x1b[2J \x1b]0;x\x07 " +
	"世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界世界 end"

func TestEveryRowHasTheWidthOfThePaneAtEveryOffset(t *testing.T) {
	text := sideHead + "@@ -1,2 +1,2 @@\n-" + wideLines + "\n+x" + wideLines + "\n ctx\n"
	for _, width := range []int{80, 101, 150} {
		m := sideModel(t, text, width)
		scrolled := false
		for i := range 25 {
			m = press(t, m, "right")
			scrolled = scrolled || strings.Contains(footerOf(m), "columns 9-")
			for _, l := range strings.Split(m.Render(), "\n") {
				if w := ansi.StringWidth(l); w != width {
					t.Fatalf("width %d, press %d: a row of %d cells: %q", width, i+1, w, ansi.Strip(l))
				}
			}
			for _, r := range sgrOnly.ReplaceAllString(m.Render(), "") {
				if r != '\n' && r != '\u200d' && unicode.IsControl(r) {
					t.Fatalf("width %d: the frame holds %U", width, r)
				}
			}
		}
		if !scrolled {
			t.Errorf("width %d: right never scrolled", width)
		}
	}
}

func TestAScrolledLineKeepsItsColourAndC(t *testing.T) {
	m := sideModel(t, longDiff(300), 100)
	raw := func(m Model) string {
		for _, l := range strings.Split(m.Render(), "\n") {
			if s := ansi.Strip(l); strings.HasPrefix(s, "+") && !strings.HasPrefix(s, "+++") {
				return l
			}
		}
		t.Fatal("no added line")
		return ""
	}
	colour := raw(m)[:strings.Index(raw(m), "+")]
	after := press(t, m, "right")
	if !strings.Contains(ansi.Strip(raw(after)), "+…"+ruler(300)[9:30]) {
		t.Fatalf("not scrolled: %q", ansi.Strip(raw(after)))
	}
	if colour == "" || !strings.Contains(raw(after), colour) {
		t.Errorf("the scrolled line lost the colour of an added line: %q", raw(after))
	}
	plain := press(t, after, "c")
	if ansi.Strip(plain.Render()) != ansi.Strip(after.Render()) {
		t.Error("c changed the text of a scrolled diff")
	}
}

// ── Criterion: two columns share one offset ──────────────────────────────────

func TestTwoColumnsScrollTogether(t *testing.T) {
	text := sideHead + "@@ -1,2 +1,2 @@\n-" + ruler(300) + "\n+" + ruler(200) + "\n one\n"
	m := sideModel(t, text, 150) // 67 cells of text in each column
	wantNote(t, m, "columns 1-67 of 300")
	m = press(t, m, "right")
	wantNote(t, m, "columns 9-75 of 300")
	rows := rowsWith(m, ruler(300)[9:30])
	if len(rows) != 1 || strings.Count(rows[0], "…"+ruler(300)[9:74]+"…") != 2 {
		t.Errorf("both columns do not start at the same column with their marks: %q", rows)
	}
	sep := -1
	for _, l := range strings.Split(bodyOf(m), "\n") {
		if w := ansi.StringWidth(l); w != 150 {
			t.Errorf("a row of %d cells: %q", w, l)
		}
		if i := strings.Index(l, "│"); i >= 0 {
			at := ansi.StringWidth(l[:i])
			if sep >= 0 && at != sep {
				t.Errorf("the separator moves: %d then %d", sep, at)
			}
			sep = at
		}
	}
}

// ── Criterion: search and copy read the whole text ───────────────────────────

func TestASearchKeepsTheOffsetAndItsHighlight(t *testing.T) {
	m := press(t, sideModel(t, longDiff(300), 100), "right")
	m = searchFor(t, m, "0000048.")
	wantNote(t, m, "columns 9-105 of 300")
	prefix := matchStyle().Render("x")
	prefix = prefix[:strings.Index(prefix, "x")]
	if !strings.Contains(m.Render(), prefix+"0000048.") {
		t.Errorf("the occurrence is not highlighted in a scrolled line:\n%q", m.Render())
	}
}

func TestYCopiesTheWholeLinesOfAScrolledDiff(t *testing.T) {
	var copied string
	was := writeClipboard
	writeClipboard = func(s string) error { copied = s; return nil }
	t.Cleanup(func() { writeClipboard = was })

	m := press(t, sideModel(t, longDiff(300), 100), "right", "right")
	wantNote(t, m, "columns 17-113 of 300")
	m, cmd := step(t, m, testutil.Key(keymap.Copy))
	feed(t, m, resolve(t, cmd)...)
	if copied != longDiff(300) {
		t.Errorf("Y copied %q", copied)
	}
}

// ── Criterion: a line of a megabyte is cut ───────────────────────────────────

func TestAMegabyteLineIsCutAtTenThousandCellsAndSaysSo(t *testing.T) {
	text := sideHead + "@@ -0,0 +1 @@\n+" + strings.Repeat("x", 1<<20) + "\n"
	m := sideModel(t, text, 100)
	wantNote(t, m, "line cut at 10000 cells")
	wantNote(t, m, "columns 1-97 of 10000")
	m = press(t, m, times("shift+right", 210)...)
	wantNote(t, m, "columns 9904-10000 of 10000")
	if got, want := addedRow(t, m), "+…"+strings.Repeat("x", 95)+"…"; got != want {
		t.Errorf("last window =\n%q\nwant\n%q", got, want)
	}
}

// ── Criterion: the other keys do not change ──────────────────────────────────

func manyLongLines() string {
	var b strings.Builder
	b.WriteString(sideHead + "@@ -1,100 +1,100 @@\n")
	for i := range 100 {
		fmt.Fprintf(&b, " %03d %s\n", i, ruler(300))
	}
	return b.String()
}

func TestTheVerticalKeysKeepTheirEffectAndTheOffset(t *testing.T) {
	start := sideModel(t, manyLongLines(), 100)
	still, scrolled := start, press(t, start, "right")
	for _, key := range []string{"down", "down", "pgdown", "up", "pgup", "end", "home"} {
		still, scrolled = press(t, still, key), press(t, scrolled, key)
		if still.textViewport.YOffset() != scrolled.textViewport.YOffset() {
			t.Errorf("%s: row %d scrolled sideways, %d without", key, scrolled.textViewport.YOffset(), still.textViewport.YOffset())
		}
		wantNote(t, scrolled, "columns 9-105 of")
	}
}

func TestHAndLDoNotScroll(t *testing.T) {
	m := press(t, sideModel(t, longDiff(300), 100), "right")
	wantNote(t, m, "columns 9-105 of 300")
	for _, key := range []string{"h", "l"} {
		after, cmd := step(t, m, testutil.Key(key))
		if cmd != nil || after.Render() != m.Render() {
			t.Errorf("%s acts on a diff", key)
		}
	}
}

// ── Criterion: the help ──────────────────────────────────────────────────────

func TestTheHelpListsTheSidewaysKeys(t *testing.T) {
	bindings := sideModel(t, longDiff(300), 100).GetHelpContent().KeyBindings
	has := func(key, word string) bool {
		for _, kb := range bindings {
			if kb.Key == key && strings.Contains(strings.ToLower(kb.Description), word) {
				return true
			}
		}
		return false
	}
	if !has("←/→", "sideways") {
		t.Error("the help has no ←/→ binding that says it scrolls sideways")
	}
	if !has("shift+←/→", "half") {
		t.Error("the help has no shift+←/→ binding that says it scrolls by half")
	}
}

// ── Cost: a sideways key composes one screen and reads nothing again ─────────

func TestASidewaysKeyRecolorsNothingAndParsesNothing(t *testing.T) {
	for _, width := range []int{100, 200} {
		m := sideModel(t, manyLongLines(), width)
		composed, parsed, coloured := 0, 0, 0
		wasCompose, wasParse, wasTokenize := composeRow, parseDiff, tokenize
		t.Cleanup(func() { composeRow, parseDiff, tokenize = wasCompose, wasParse, wasTokenize })
		composeRow = func() { composed++ }
		parseDiff = func(s string) *diffview.Doc { parsed++; return wasParse(s) }
		tokenize = func(k viewerpkg.Kind, s string) []viewerpkg.Token { coloured++; return wasTokenize(k, s) }

		for _, key := range []string{"right", "shift+right", "left", "down", "pgdown"} {
			composed = 0
			m = press(t, m, key)
			if composed == 0 || composed > m.textViewport.Height() {
				t.Errorf("width %d, %s composed %d rows, want 1 to %d", width, key, composed, m.textViewport.Height())
			}
		}
		if parsed != 0 || coloured != 0 {
			t.Errorf("width %d: %d parses and %d colourings for keys that only move", width, parsed, coloured)
		}
		composeRow, parseDiff, tokenize = wasCompose, wasParse, wasTokenize
	}
}

// ── The windowed pane shows what the whole pane would ────────────────────────

// resizeMsg is a new width in the oracle's script: each pane keeps its own height.
type resizeMsg int

// The oracle is the same model in a pane tall enough to hold every row: whatever the keys do, the
// small pane is the slice of the tall one that starts at its row.
func TestTheWindowedPaneShowsWhatTheWholePaneShowed(t *testing.T) {
	var b strings.Builder
	b.WriteString(sideHead + "@@ -1,80 +1,80 @@\n")
	for i := range 80 {
		switch i % 7 {
		case 3:
			fmt.Fprintf(&b, "-%03d old %s\n+%03d new %s\n", i, ruler(40+i*4), i, ruler(300-i*3))
		case 5:
			fmt.Fprintf(&b, " %03d %s\n", i, wideLines)
		default:
			fmt.Fprintf(&b, " %03d %s\n", i, ruler(20+i*3))
		}
	}
	for _, width := range []int{100, 150} {
		small := sideModel(t, b.String(), width)
		tall := feed(t, small, tea.WindowSizeMsg{Width: width, Height: 2000})
		script := []string{
			"down", "pgdown", "right", "right", "down", "shift+right", "pgdown", "end", "left", "up", "pgup",
			"d", "pgdown", "right", "shift+left", "end", "d", "home", "pgdown", "c", "right", "c",
		}
		if width < splitAutoWidth {
			script = append(script, "w", "pgdown", "pgdown", "end", "w", "n", "right", "pgdown")
		}
		msgs := testutil.Keys(script...)
		msgs = append(msgs, testutil.Key("/"))
		msgs = append(msgs, testutil.Type("new")...)
		msgs = append(msgs, testutil.Keys("enter", "pgdown", "right", "end")...)
		msgs = append(msgs, resizeMsg(width+13), testutil.Key("pgdown"), testutil.Key("right"))
		msgs = append(msgs, resizeMsg(width-9), testutil.Key("end"), testutil.Key("home"))
		if width < splitAutoWidth {
			msgs = append(msgs, testutil.Key("g"))
			msgs = append(msgs, testutil.Type("40")...)
			msgs = append(msgs, testutil.Keys("enter", "down", "right")...)
		}
		moved := false
		for i, msg := range msgs {
			smallMsg, tallMsg := msg, msg
			if w, resized := msg.(resizeMsg); resized {
				smallMsg = tea.WindowSizeMsg{Width: int(w), Height: 20}
				tallMsg = tea.WindowSizeMsg{Width: int(w), Height: 2000}
			}
			small, tall = feed(t, small, smallMsg), feed(t, tall, tallMsg)
			moved = moved || strings.Contains(footerOf(small), "columns 9-")
			all := strings.Split(tall.Render(), "\n")
			y := small.textViewport.YOffset()
			got := strings.Split(small.Render(), "\n")
			if y+len(got) > len(all) || !slices.Equal(got, all[y:y+len(got)]) {
				t.Fatalf("width %d: after message %d (%v) at row %d the window is not the rows of the whole pane:\n%s",
					width, i, msg, y, bodyOf(small))
			}
		}
		if !moved {
			t.Errorf("width %d: the script never scrolled sideways, so the oracle did not test it", width)
		}
	}
}
