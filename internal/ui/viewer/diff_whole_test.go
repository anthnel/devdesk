package viewer

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// A diff that reads the whole file or only the changed lines (GG-42): `a` asks the source for the other
// reading and the viewer loads it again.

// wholeSource is a diff source with a text for each reading. reads counts the loads, shared by the copies
// the way a repository would be.
type wholeSource struct {
	name         string
	hunks, whole string
	on           bool
	reads        *int
	// failWhole makes the whole-file reading fail, as a repository that cannot be read would.
	failWhole *bool
}

func (s wholeSource) Name() string         { return s.name }
func (s wholeSource) Kind() viewerpkg.Kind { return viewerpkg.KindDiff }
func (s wholeSource) WholeFile() bool      { return s.on }
func (s wholeSource) Load() ([]byte, error) {
	*s.reads++
	if s.on && s.failWhole != nil && *s.failWhole {
		return nil, errors.New("the repository could not be read")
	}
	if s.on {
		return []byte(s.whole), nil
	}
	return []byte(s.hunks), nil
}
func (s wholeSource) WithWholeFile(on bool) viewerpkg.Source {
	s.on = on
	return s
}

// A file of 120 lines whose line 80 changed: the whole file is one hunk of 120 lines, the changed lines
// are the ones around line 80.
func wholeDiffTexts() (hunks, whole string) {
	head := "diff --git a/f.go b/f.go\nindex 1..2 100644\n--- a/f.go\n+++ b/f.go\n"
	var h, w strings.Builder
	h.WriteString(head + "@@ -77,7 +77,7 @@\n")
	w.WriteString(head + "@@ -1,120 +1,120 @@\n")
	for i := 1; i <= 120; i++ {
		if i == 80 {
			w.WriteString("-old line 80\n+new line 80\n")
			h.WriteString("-old line 80\n+new line 80\n")
			continue
		}
		fmt.Fprintf(&w, " line %d\n", i)
		if i >= 77 && i <= 83 {
			fmt.Fprintf(&h, " line %d\n", i)
		}
	}
	return h.String(), w.String()
}

func wholeModel(t *testing.T, on bool, width int) (Model, *int) {
	t.Helper()
	hunks, whole := wholeDiffTexts()
	reads := new(int)
	src := wholeSource{name: "f.go (working tree)", hunks: viewerpkg.Visible(hunks), whole: viewerpkg.Visible(whole), on: on, reads: reads}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: width, Height: 20})
	return feed(t, m, resolve(t, m.Init())...), reads
}

func TestAShowsTheOtherReadingAndReadsAgain(t *testing.T) {
	m, reads := wholeModel(t, false, 100)
	if *reads != 1 || strings.Contains(m.doc.Text, "line 1\n") {
		t.Fatalf("setup: %d reads, changed lines expected:\n%s", *reads, m.doc.Text)
	}
	m, cmd := step(t, m, testutil.Key("a"))
	if !m.loading || cmd == nil {
		t.Fatal("a started no read")
	}
	if got := m.status().Text; !strings.HasPrefix(got, "Loading") {
		t.Errorf("the footer says %q while the diff is read", got)
	}
	m = feed(t, m, resolve(t, cmd)...)
	if *reads != 2 || m.loading || !strings.Contains(m.doc.Text, " line 1\n") || !strings.Contains(m.doc.Text, " line 120\n") {
		t.Fatalf("whole file: %d reads, loading=%v", *reads, m.loading)
	}
	if label := m.formatLabel(); label != "diff · whole file" {
		t.Errorf("the header says %q", label)
	}
	m, cmd = step(t, m, testutil.Key("a"))
	m = feed(t, m, resolve(t, cmd)...)
	if *reads != 3 || strings.Contains(m.doc.Text, " line 1\n") || m.formatLabel() != "diff" {
		t.Errorf("back to the changed lines: %d reads, label %q", *reads, m.formatLabel())
	}
}

func TestAWholeFileOpensOnItsFirstChangedLine(t *testing.T) {
	for _, width := range []int{100, 150} { // one column and two
		m, _ := wholeModel(t, true, width)
		body := bodyOf(m)
		if !strings.Contains(body, "old line 80") || !strings.Contains(body, "new line 80") {
			t.Errorf("width %d: the change is not on screen:\n%s", width, body)
		}
		if !strings.Contains(body, "line 77") || strings.Contains(body, "line 60") {
			t.Errorf("width %d: three lines above the change were expected:\n%s", width, body)
		}
		// the changed lines alone start at the top, as before
		m, _ = wholeModel(t, false, width)
		if body := bodyOf(m); !strings.Contains(body, "diff --git") {
			t.Errorf("width %d: the changed lines do not open at the top:\n%s", width, body)
		}
	}
	// a file that changes in its first lines opens at the top
	m, _ := wholeModel(t, true, 100)
	m = feed(t, m, testutil.Key("home"))
	if !strings.Contains(bodyOf(m), "diff --git") {
		t.Error("home does not reach the top of the whole file")
	}
}

func TestAKeepsTheLayoutTheUserChose(t *testing.T) {
	m, _ := wholeModel(t, false, 150)
	if !m.split() {
		t.Fatal("setup: not in two columns")
	}
	m, cmd := step(t, m, testutil.Key("a"))
	m = feed(t, m, resolve(t, cmd)...)
	if !m.split() || !strings.Contains(m.formatLabel(), "whole file · two columns") {
		t.Errorf("after a: split=%v label=%q", m.split(), m.formatLabel())
	}
}

// ── Rule 130: one availability, said at the header and at the key ────────────

func TestAIsGreyedWhileTheDiffIsRead(t *testing.T) {
	m, reads := wholeModel(t, false, 100)
	m, _ = step(t, m, testutil.Key("a")) // the read is not delivered
	if testutil.ShortcutEnabled(m.GetShortcuts(), "a") {
		t.Error("a is lit while a read runs")
	}
	if !testutil.HasShortcut(m.GetShortcuts(), "a") {
		t.Error("a is gone from the header: Rule 130 greys it")
	}
	before := *reads
	m, cmd := step(t, m, testutil.Key("a"))
	if cmd != nil && len(resolve(t, cmd)) > 0 && *reads != before {
		t.Error("a second a started a second read")
	}
	if warnOf(m) != reasonWholeReading {
		t.Errorf("footer says %q, want %q", warnOf(m), reasonWholeReading)
	}
}

func TestAIsNotOfferedToADocumentThatIsNotADiff(t *testing.T) {
	m := open(t, fakeSource{name: "a.txt", kind: viewerpkg.KindPlain, content: "hello\n"})
	if testutil.HasShortcut(m.GetShortcuts(), "a") {
		t.Error("a is in the header of a plain text")
	}
	m, _ = step(t, m, testutil.Key("a"))
	if warnOf(m) != reasonNotWholeable {
		t.Errorf("footer says %q, want %q", warnOf(m), reasonNotWholeable)
	}
}

// DEVDESK-1045: a diff that was not read from a repository keeps the keys of a diff; `a` is greyed
// with its reason (Rule 130) and starts no read.
func TestAIsGreyedOnADiffThatHasNoWholeFile(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	for _, width := range []int{100, 150} { // one column and two
		m := diffModel(t, sideBySide, width)
		if !testutil.HasShortcut(m.GetShortcuts(), "a") {
			t.Errorf("width %d: a is not in the header", width)
		}
		if testutil.ShortcutEnabled(m.GetShortcuts(), "a") {
			t.Errorf("width %d: a is lit", width)
		}
		if d := descriptionOf(m.GetShortcuts(), "a"); d != "Show the whole file" {
			t.Errorf("width %d: a says %q", width, d)
		}
		before := m.doc.Text
		m, cmd := step(t, m, testutil.Key("a"))
		if warnOf(m) != reasonNoWholeFile {
			t.Errorf("width %d: footer says %q, want %q", width, warnOf(m), reasonNoWholeFile)
		}
		if m.loading || m.pending != nil || m.doc.Text != before {
			t.Errorf("width %d: a started something: loading=%v pending=%v", width, m.loading, m.pending != nil)
		}
		for _, msg := range resolve(t, cmd) {
			if _, read := msg.(DocumentLoadedMsg); read {
				t.Errorf("width %d: a read the source again", width)
			}
		}
	}
}

// Rule 130: the set of keys of a diff does not change while it is read again.
func TestTheKeysOfADiffAreTheSameWhileItIsReadAgain(t *testing.T) {
	for _, width := range []int{100, 150} {
		m := diffModel(t, sideBySide, width)
		loaded := testutil.ShortcutKeys(m.GetShortcuts())
		m, _ = step(t, m, testutil.Key("ctrl+r")) // the read is not delivered
		if !m.loading {
			t.Fatal("ctrl+r started no read")
		}
		reading := testutil.ShortcutKeys(m.GetShortcuts())
		if !slices.Equal(loaded, reading) {
			t.Errorf("width %d: keys %v while loaded, %v while read", width, loaded, reading)
		}
		if !slices.Contains(loaded, "a") || !slices.Contains(reading, "a") {
			t.Errorf("width %d: a is missing: %v, %v", width, loaded, reading)
		}
	}
}

func TestTheHeaderWordsSayWhichWayAGoes(t *testing.T) {
	whole, _ := wholeModel(t, true, 100)
	if d := descriptionOf(whole.GetShortcuts(), "a"); d != "Show the changed lines only" {
		t.Errorf("on a whole file a says %q", d)
	}
	hunks, _ := wholeModel(t, false, 100)
	if d := descriptionOf(hunks.GetShortcuts(), "a"); d != "Show the whole file" {
		t.Errorf("on the changed lines a says %q", d)
	}
}

// A reading that fails leaves the diff that was on screen and the words that go with it: the header and
// the key keep saying the old state until the new text has arrived.
func TestAFailedReadingKeepsTheOldDiffAndItsWords(t *testing.T) {
	hunks, whole := wholeDiffTexts()
	reads, fail := new(int), new(bool)
	src := wholeSource{name: "f.go (working tree)", hunks: viewerpkg.Visible(hunks), whole: viewerpkg.Visible(whole), reads: reads, failWhole: fail}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 20})
	m = feed(t, m, resolve(t, m.Init())...)
	before := m.doc.Text

	*fail = true
	m, cmd := step(t, m, testutil.Key("a"))
	if m.pending == nil {
		t.Fatal("a kept no candidate")
	}
	m = feed(t, m, resolve(t, cmd)...)
	if m.pending != nil || m.loading || m.doc.Text != before {
		t.Fatalf("pending %v, loading %v, the document changed", m.pending != nil, m.loading)
	}
	if label := m.formatLabel(); label != "diff" {
		t.Errorf("the header says %q after a failed reading", label)
	}
	if d := descriptionOf(m.GetShortcuts(), "a"); d != "Show the whole file" {
		t.Errorf("a says %q after a failed reading", d)
	}
	if !strings.Contains(warnOf(m), "Failed to open") && m.footer.Text() == "" {
		t.Error("the failure says nothing")
	}

	// the old source is still the one, and the key works again once the repository answers
	*fail = false
	m, cmd = step(t, m, testutil.Key("a"))
	m = feed(t, m, resolve(t, cmd)...)
	if m.formatLabel() != "diff · whole file" || !strings.Contains(m.doc.Text, " line 1\n") {
		t.Errorf("the second try: label %q", m.formatLabel())
	}
}

// stoppable counts the Cancel calls of every source it made, the way a DiffSource ends its read.
type stoppable struct {
	wholeSource
	cancels *int
}

func (s stoppable) Cancel() { *s.cancels++ }
func (s stoppable) WithWholeFile(on bool) viewerpkg.Source {
	s.wholeSource = s.wholeSource.WithWholeFile(on).(wholeSource)
	return s
}

// esc while the other reading is on its way ends that read, and the source's own.
func TestEscEndsTheCandidateReadToo(t *testing.T) {
	hunks, whole := wholeDiffTexts()
	cancels := new(int)
	src := stoppable{wholeSource{name: "f.go (working tree)", hunks: hunks, whole: whole, reads: new(int)}, cancels}
	m := NewWithSource(config.Default(), src)
	m.OriginView = "git"
	m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 20})
	m = feed(t, m, resolve(t, m.Init())...)
	m, _ = step(t, m, testutil.Key("a"))
	if m.pending == nil {
		t.Fatal("a kept no candidate")
	}
	step(t, m, testutil.Key("esc"))
	if *cancels != 2 {
		t.Errorf("esc cancelled %d sources, want the source and its candidate", *cancels)
	}
}
