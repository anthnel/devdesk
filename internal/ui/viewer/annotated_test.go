package viewer

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// annotatedSource is a diff-like source: it says something about each reading, and its
// reading can be stopped.
type annotatedSource struct {
	fakeSource
	notes     []string
	cancelled *atomic.Int32
}

func (s annotatedSource) LoadAnnotated() ([]byte, []string, error) {
	data, err := s.Load()
	return data, s.notes, err
}

func (s annotatedSource) Cancel() { s.cancelled.Add(1) }

func diffSource(notes ...string) annotatedSource {
	return annotatedSource{
		fakeSource: fakeSource{name: "README.md (staged)", kind: viewerpkg.KindDiff, content: "diff --git a/x b/x\n-old\n+new\n"},
		notes:      notes, cancelled: new(atomic.Int32),
	}
}

func footerOf(m Model) string { return ansi.Strip(m.RenderFooter(80)) }

// What the source says about its reading is a state of the document: it is in the footer for
// as long as the document is open, with no timer, and it is replaced by the next reading's.
func TestTheNotesOfASourceStayInTheFooterWhileTheDocumentIsOpen(t *testing.T) {
	src := diffSource("diff truncated at 20 lines", "External diff and textconv are disabled")
	m := open(t, src)
	want := "diff truncated at 20 lines · External diff and textconv are disabled"
	if !strings.Contains(footerOf(m), want) {
		t.Errorf("footer %q does not say %q", footerOf(m), want)
	}
	if m.footer.Text() != "" {
		t.Errorf("the notes were posted as a message that expires: %q", m.footer.Text())
	}

	m = feed(t, m, resolve(t, loadCmd(src))...)
	if !strings.Contains(footerOf(m), want) {
		t.Error("a reload dropped the notes")
	}

	quiet := diffSource()
	m = feed(t, m, resolve(t, loadCmd(quiet))...)
	if strings.Contains(footerOf(m), "External") {
		t.Errorf("a reading with no note kept the older one: %q", footerOf(m))
	}
	if m.WantsBlink() {
		t.Error("a note is a state, not an activity")
	}
}

// A source that is not Annotated reads as it always did.
func TestASourceThatIsNotAnnotatedHasNoNotes(t *testing.T) {
	m := open(t, fakeSource{name: "a.txt", content: "x"})
	if m.notes != nil || strings.TrimSpace(footerOf(m)) != "" {
		t.Errorf("notes %q footer %q", m.notes, footerOf(m))
	}
}

// esc ends a read that has not answered, and the answer of a read that was stopped says nothing.
func TestEscStopsACancellableSourceAndItsAnswerSaysNothing(t *testing.T) {
	src := diffSource("a note")
	m := NewWithSource(nil, src)
	m.OriginView = command.ViewGit
	m = feed(t, m, resolve(t, m.Init())...)

	m, cmd := step(t, m, testutil.Key("esc"))
	if src.cancelled.Load() != 1 {
		t.Fatalf("Cancel was called %d times", src.cancelled.Load())
	}
	if back, ok := testutil.MsgOf[BackToOriginMsg](cmd); !ok || back.Origin != command.ViewGit {
		t.Errorf("esc went to %+v", back)
	}

	late := DocumentLoadedMsg{Name: src.Name(), Kind: src.Kind(), Err: context.Canceled}
	m, cmd = step(t, m, late)
	if cmd != nil || strings.Contains(footerOf(m), "Failed") || m.loading || m.footer.Text() != "" {
		t.Errorf("a stopped read said %q (cmd %v, loading %v)", footerOf(m), cmd != nil, m.loading)
	}

	// a real failure still says so
	m, _ = step(t, m, DocumentLoadedMsg{Name: src.Name(), Err: context.DeadlineExceeded})
	if !strings.Contains(footerOf(m), "Failed to open") {
		t.Errorf("a failure said %q", footerOf(m))
	}
}

// Only a source the viewer can stop has its cancellation taken for a stop: for any other it is an error.
func TestACancellationOfASourceThatCannotBeStoppedIsAnError(t *testing.T) {
	m := open(t, fakeSource{name: "a.txt", content: "x"})
	m, _ = step(t, m, DocumentLoadedMsg{Name: "a.txt", Err: context.Canceled})
	if !strings.Contains(footerOf(m), "Failed to open") {
		t.Errorf("footer %q", footerOf(m))
	}
}

// A source that cannot be stopped is left as it was.
func TestEscLeavesASourceThatCannotBeStoppedAlone(t *testing.T) {
	m := open(t, fakeSource{name: "a.txt", content: "x"})
	m.OriginView = command.ViewWorkspaces
	if _, cmd := step(t, m, testutil.Key("esc")); cmd == nil {
		t.Error("esc did nothing")
	}
}

// Y copies the text as it is shown, never the bytes a source printed: a diff whose content holds an
// escape sequence and a CRLF line puts their pictures on the clipboard, not the sequence.
func TestYCopiesTheDiffAsItIsShown(t *testing.T) {
	var copied string
	orig := writeClipboard
	writeClipboard = func(text string) error { copied = text; return nil }
	t.Cleanup(func() { writeClipboard = orig })

	src := diffSource("a note")
	src.content = viewerpkg.Visible("+clear \x1b[2J\r\n+bidi \u202e\n")
	m := open(t, src)
	_, cmd := step(t, m, testutil.Key("Y"))
	for _, msg := range resolve(t, cmd) {
		step(t, m, msg)
	}
	if copied != "+clear ␛[2J␍\n+bidi <U+202E>\n" {
		t.Errorf("copied %q", copied)
	}
	if strings.ContainsAny(copied, "\x1b\r\u202e") {
		t.Errorf("the clipboard holds a control: %q", copied)
	}
}
