package viewer

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// DEVDESK-1045: ctrl+r on a diff keeps the line at the top of the pane when it still exists.

// rereadSource is a diff source whose next read can change or fail.
type rereadSource struct {
	text  *string
	err   *error
	reads *int
}

func (s rereadSource) Name() string         { return "diff" }
func (s rereadSource) Kind() viewerpkg.Kind { return viewerpkg.KindDiff }
func (s rereadSource) Load() ([]byte, error) {
	*s.reads++
	return []byte(*s.text), *s.err
}

// reloadDiffText is a diff of one hunk whose document has 4+n lines, the middle one of the hunk changed.
func reloadDiffText(n int, mark string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1,%d +1,%d @@\n", n-1, n-1)
	for i := 1; i <= n; i++ {
		switch i {
		case 30:
			b.WriteString("-old\n")
		case 31:
			fmt.Fprintf(&b, "+new %s\n", mark)
		default:
			fmt.Fprintf(&b, " line %d %s\n", i, mark)
		}
	}
	return b.String()
}

func rereadModel(t *testing.T, width int) (Model, rereadSource) {
	t.Helper()
	text, err, reads := reloadDiffText(196, "first"), error(nil), 0
	src := rereadSource{text: &text, err: &err, reads: &reads}
	m := NewWithSource(config.Default(), src)
	m = feed(t, m, tea.WindowSizeMsg{Width: width, Height: 20})
	return feed(t, m, resolve(t, m.Init())...), src
}

func reloadDiff(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := step(t, m, testutil.Key("ctrl+r"))
	if cmd == nil {
		t.Fatal("ctrl+r started no read")
	}
	return feed(t, m, resolve(t, cmd)...)
}

func TestAReloadOfADiffKeepsTheLineOnTop(t *testing.T) {
	for _, width := range []int{100, 150} { // one column and two
		m, src := rereadModel(t, width)
		m.restoreTop(120)
		if got := m.topDocLine(); got != 120 {
			t.Fatalf("width %d: setup: line %d on top", width, got)
		}
		*src.text = reloadDiffText(196, "second")
		m = reloadDiff(t, m)
		if *src.reads != 2 || !strings.Contains(m.doc.Text, "second") {
			t.Fatalf("width %d: not read again (%d reads)", width, *src.reads)
		}
		if got := m.topDocLine(); got != 120 {
			t.Errorf("width %d: line %d on top after ctrl+r, want 120", width, got)
		}
	}
}

// Both answers of two ctrl+r keep the line: the first must not use it up.
func TestTwoReloadsOfADiffBeforeTheAnswerKeepTheLineOnTop(t *testing.T) {
	m, src := rereadModel(t, 100)
	m.restoreTop(120)
	*src.text = reloadDiffText(196, "second")
	m, first := step(t, m, testutil.Key("ctrl+r"))
	m, second := step(t, m, testutil.Key("ctrl+r"))
	m = feed(t, m, resolve(t, first)...)
	m = feed(t, m, resolve(t, second)...)
	if got := m.topDocLine(); got != 120 {
		t.Errorf("line %d on top after two ctrl+r, want 120", got)
	}
}

// The answer of Init is not the one of ctrl+r: it must not use up what the reload asked for.
func TestACtrlRDuringTheFirstReadOfADiffKeepsTheLineOnTop(t *testing.T) {
	text, err, reads := reloadDiffText(196, "first"), error(nil), 0
	m := NewWithSource(config.Default(), rereadSource{text: &text, err: &err, reads: &reads})
	m = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 20})
	first := m.Init()
	m, second := step(t, m, testutil.Key("ctrl+r"))
	m = feed(t, m, resolve(t, first)...)
	m.restoreTop(120)
	m = feed(t, m, resolve(t, second)...)
	if got := m.topDocLine(); got != 120 {
		t.Errorf("line %d on top after ctrl+r, want 120", got)
	}
}

func TestAScrollDuringAReloadOfADiffIsKept(t *testing.T) {
	m, src := rereadModel(t, 100)
	m.restoreTop(120)
	*src.text = reloadDiffText(196, "second")
	m, cmd := step(t, m, testutil.Key("ctrl+r"))
	m.restoreTop(80)
	m = feed(t, m, resolve(t, cmd)...)
	if got := m.topDocLine(); got != 80 {
		t.Errorf("line %d on top, want 80 where the reader scrolled", got)
	}
}

// The git view's whole-file diff opens on its first change, but a reload stays where the reader is.
func TestAReloadOfAWholeFileDiffKeepsTheLineOnTop(t *testing.T) {
	for _, width := range []int{100, 150} {
		m, reads := wholeModel(t, true, width)
		m.restoreTop(100)
		if got := m.topDocLine(); got != 100 {
			t.Fatalf("width %d: setup: line %d on top", width, got)
		}
		m = reloadDiff(t, m)
		if *reads != 2 {
			t.Fatalf("width %d: %d reads", width, *reads)
		}
		if got := m.topDocLine(); got != 100 {
			t.Errorf("width %d: line %d on top after ctrl+r, want 100", width, got)
		}
	}
}

func TestAReloadOfADiffThatLostTheLineGoesToTheTop(t *testing.T) {
	for _, width := range []int{100, 150} {
		m, src := rereadModel(t, width)
		m.restoreTop(120)
		// longer than the pane, so only going to the top leaves offset 0
		*src.text = reloadDiffText(90, "second")
		m = reloadDiff(t, m)
		if got := m.textViewport.YOffset(); got != 0 {
			t.Errorf("width %d: offset %d, want 0", width, got)
		}
	}
}

func TestAFailedReloadOfADiffKeepsThePaneAndForgetsTheLine(t *testing.T) {
	m, src := rereadModel(t, 100)
	m.restoreTop(120)
	offset, before := m.textViewport.YOffset(), m.doc.Text

	*src.err = errors.New("unreadable")
	m = reloadDiff(t, m)
	if got := warnOf(m); got != "Failed to open — check logs" {
		t.Errorf("footer says %q", got)
	}
	if m.textViewport.YOffset() != offset || m.doc.Text != before {
		t.Errorf("a failed reload moved the pane: offset %d, want %d", m.textViewport.YOffset(), offset)
	}

	// a later load that no ctrl+r asked for does not inherit the line of the failed one
	m = feed(t, m, DocumentLoadedMsg{Name: "diff", Kind: viewerpkg.KindDiff, Content: []byte(reloadDiffText(196, "third"))})
	if got := m.textViewport.YOffset(); got != 0 {
		t.Errorf("offset %d after a later load, want 0", got)
	}
}
