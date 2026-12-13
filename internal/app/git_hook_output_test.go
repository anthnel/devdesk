package app

import (
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// GG-33a (DEVDESK-935, D243), step 8, at the router: what the hooks of a commit printed opens in the viewer the router keeps,
// `esc` there comes back to the Changes level of the same view with nothing read, a failed hook opens it by itself ONLY while
// the git view is on screen (Q4 a), and a request made while the user is elsewhere never takes the screen.
//
// The key that shows the output is the vocabulary's Pager, `V` (the story asked for `L`, which is the fallback entry key of ws
// and is held free of the view by TestOneEntryKeyAndOneFallback); hookKey is the one line to change.

const hookKey = keymap.Pager

func hookScript(body string) string { return "#!/bin/sh\n" + body + "\n" }

// hookCommit presses N, types the message, presses enter and returns the Cmd of the write the router admitted.
func hookCommit(t *testing.T, b *writeBench, message string) tea.Cmd {
	t.Helper()
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the field (footer %q)", gitFooter(b.view(t)))
	}
	b.text(t, message)
	_, cmd := b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	return work
}

// hookBench is a router with the git view on the Changes level of a repository with one staged file and the hook.
func hookBench(t *testing.T, hook, body string) *writeBench {
	t.Helper()
	b := newWriteBench(t)
	committableBench(t, b)
	b.r.WriteHook(hook, hookScript(body))
	return b
}

func viewerOnScreen(t *testing.T, b *writeBench) uiviewer.Model {
	t.Helper()
	if b.a.currentView != command.ViewViewer {
		t.Fatalf("current view = %q, want the viewer", b.a.currentView)
	}
	v, ok := b.a.views[command.ViewViewer].(uiviewer.Model)
	if !ok {
		t.Fatalf("the router holds %T as the viewer", b.a.views[command.ViewViewer])
	}
	if v.OriginView != command.ViewGit {
		t.Fatalf("esc in the viewer goes to %q, want the git view", v.OriginView)
	}
	return v
}

// A hook that printed and succeeded does not take the screen; the key shows its output in the viewer, and esc comes back to
// the Changes level of the same view, reading nothing.
func TestTheHookOutputOpensInTheViewerAndEscComesBack(t *testing.T) {
	b := hookBench(t, "post-commit", `echo "post-commit says hi" >&2`)
	settleKeys(t, b.a, hookCommit(t, b, "msg"))

	if b.a.currentView != command.ViewGit {
		t.Fatalf("a hook that succeeded took the screen: current view %q", b.a.currentView)
	}
	if _, held := b.a.views[command.ViewViewer]; held {
		t.Fatal("the viewer is open for a commit whose hook succeeded")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, hookKey+" shows the hook output") {
		t.Errorf("the footer does not say how to see the output:\n%s", got)
	}

	b.key(t, hookKey)
	v := viewerOnScreen(t, b)
	if !strings.HasPrefix(v.Name(), "Hook output — commit ") {
		t.Errorf("the document is named %q", v.Name())
	}
	if screen := ansi.Strip(v.Render()); !strings.Contains(screen, "post-commit says hi") {
		t.Errorf("the output is not on screen:\n%s", screen)
	}

	var reads atomic.Int64
	stop := gitread.Observe(func(gitread.Event) { reads.Add(1) })
	defer stop()
	b.key(t, "esc")
	if b.a.currentView != command.ViewGit {
		t.Fatalf("current view = %q, want the git view", b.a.currentView)
	}
	if reads.Load() != 0 {
		t.Errorf("coming back from the output made %d reads", reads.Load())
	}
	held := b.view(t)
	if held.Level() != keymap.GitChanges {
		t.Errorf("back at %s, want the Changes level", held.Level())
	}
	// and the key still shows it
	b.key(t, hookKey)
	viewerOnScreen(t, b)
}

// A hook that failed with output opens it by itself: the commit was not made and the screen shows why.
func TestAFailedHookOpensItsOutputOnScreenThroughTheRouter(t *testing.T) {
	b := hookBench(t, "pre-commit", `echo "lint says no: foo.go:3" >&2; exit 3`)
	before := commitsOf(b)
	settleKeys(t, b.a, hookCommit(t, b, "msg"))

	if commitsOf(b) != before {
		t.Fatal("a commit was made: the hook failed")
	}
	v := viewerOnScreen(t, b)
	if got, want := v.Name(), "Hook output — pre-commit failed (exit 3)"; got != want {
		t.Errorf("the document is named %q, want %q", got, want)
	}
	if screen := ansi.Strip(v.Render()); !strings.Contains(screen, "lint says no: foo.go:3") {
		t.Errorf("the output is not on screen:\n%s", screen)
	}

	var reads atomic.Int64
	stop := gitread.Observe(func(gitread.Event) { reads.Add(1) })
	defer stop()
	b.key(t, "esc")
	if b.a.currentView != command.ViewGit || b.view(t).Level() != keymap.GitChanges {
		t.Fatalf("esc did not come back to the Changes level of the git view (view %q)", b.a.currentView)
	}
	if reads.Load() != 0 {
		t.Errorf("coming back made %d reads", reads.Load())
	}
	if screen := ansi.Strip(b.view(t).Render()); !strings.Contains(screen, "new.txt") {
		t.Errorf("the staged file is not listed any more:\n%s", screen)
	}
	if got := gitFooter(b.view(t)); strings.Contains(got, "lint says no") {
		t.Errorf("the words of the hook are in the footer:\n%s", got)
	}
}

// The result of a commit lands while the user is on another view: the viewer does not open and the user stays where they are.
// What the hook printed is kept by the git view, and shows when they come back.
func TestTheViewerDoesNotOpenWhenTheGitViewIsNotOnScreen(t *testing.T) {
	b := hookBench(t, "pre-commit", `echo "lint says no: foo.go:3" >&2; exit 3`)
	work := hookCommit(t, b, "msg")
	b.a.currentView = command.ViewStatus // the user went to another view while the hook ran
	settleKeys(t, b.a, work)

	if b.a.currentView != command.ViewStatus {
		t.Fatalf("the router took the user from %q to %q", command.ViewStatus, b.a.currentView)
	}
	if _, held := b.a.views[command.ViewViewer]; held {
		t.Fatal("the viewer was opened for a view that is not on screen")
	}
	if !strings.Contains(b.view(t).Output(), "lint says no") {
		t.Errorf("the git view lost the output while it was off screen (Output() = %q)", b.view(t).Output())
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, hookKey+" shows the hook output") {
		t.Errorf("the footer of the view does not say how to see the output:\n%s", got)
	}

	// back in the git view, the key shows it
	b.a.currentView = command.ViewGit
	b.key(t, hookKey)
	v := viewerOnScreen(t, b)
	if got, want := v.Name(), "Hook output — pre-commit failed (exit 3)"; got != want {
		t.Errorf("the document is named %q, want %q", got, want)
	}
	if screen := ansi.Strip(v.Render()); !strings.Contains(screen, "lint says no: foo.go:3") {
		t.Errorf("the output is not on screen:\n%s", screen)
	}
}

// A commit that printed nothing opens nothing, on screen or not, and the key says there is nothing to show.
func TestAHookThatPrintedNothingLeavesTheScreenAloneThroughTheRouter(t *testing.T) {
	b := hookBench(t, "pre-commit", `exit 3`)
	settleKeys(t, b.a, hookCommit(t, b, "msg"))
	if b.a.currentView != command.ViewGit {
		t.Fatalf("current view = %q", b.a.currentView)
	}
	if _, held := b.a.views[command.ViewViewer]; held {
		t.Fatal("the viewer opened with nothing to show")
	}
	b.key(t, hookKey)
	if b.a.currentView != command.ViewGit {
		t.Fatalf("the key left the git view with nothing to show (%q)", b.a.currentView)
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, keymap.GitReasonNoHookOutput) {
		t.Errorf("the footer does not say %q:\n%s", keymap.GitReasonNoHookOutput, got)
	}
}
