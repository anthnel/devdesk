package app

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/forge/auth"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-33b (DEVDESK-938, D244; the user's answers Q1 a and Q2 a), step 5, at the router. The commit of the git view can be
// stopped, and so is what ends the view that runs it: a context switch, a saved configuration, a logout of the forge and a `J`
// on another repository drop the view (dropGitView), which now ends the commit as esc does. The result of the stopped commit
// settles the run and frees the repository whatever view is on screen; no view says it (the view that could is gone, and a
// view built again numbers its operations apart); and what a write that cannot be stopped does at the same moment is the
// old behavior (TestDroppingTheViewDoesNotMarkAnUninterruptibleWrite in git_write_routing_test.go), which this file does not
// repeat. Hooks are shell scripts that block with `sleep 5` in their group: the stop ends them within milliseconds, and a hook
// the stop did not reach ends by itself, so a failing test leaves no process of its own behind. Global state (the registry,
// the seams of the bench), so no t.Parallel.

// blockingBody is what a hook runs to block: its own pid, a sleeping child of its group, then wait.
const blockingBody = "echo $$ > .git/hook.pid\nsleep 5 &\necho $! > .git/hook-child.pid\nwait"

// pidOf waits for a hook to have written a pid under the repository.
func pidOf(t *testing.T, r *gitrepo.Repo, rel string) int {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(r.Path(rel))
		if err != nil {
			continue
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
			return pid
		}
	}
	t.Fatalf("the hook never wrote %s: the commit did not reach it", rel)
	return 0
}

// gone says the process is gone, or only a zombie nobody reaped (Linux).
func gone(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	s := string(b)
	i := strings.LastIndex(s, ")")
	return i >= 0 && len(s) > i+2 && s[i+2] == 'Z'
}

// assertGone waits (at most 5 s) for the processes of a hook to be gone.
func assertGone(t *testing.T, r *gitrepo.Repo, files ...string) {
	t.Helper()
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc: the processes of the hook cannot be looked at")
	}
	for _, f := range files {
		pid := pidOf(t, r, f)
		ok := false
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if gone(pid) {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("the process of %s (pid %d) is still alive: stopping the commit left a process behind", f, pid)
		}
	}
}

// stoppableCommit is a commit the router admitted, held in a hook.
type stoppableCommit struct {
	b      *writeBench
	answer chan tea.Msg
	// before is the number of commits before enter was pressed, and taken says the test read the result itself.
	before string
	taken  bool
}

// commitHeldInAHook installs the hook, types a commit through the router and waits until the hook says it runs.
func commitHeldInAHook(t *testing.T, b *writeBench, hook string) *stoppableCommit {
	t.Helper()
	skipWithoutProc(t)
	committableBench(t, b)
	b.r.WriteHook(hook, hookScript(blockingBody))
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the field (footer %q)", gitFooter(b.view(t)))
	}
	b.text(t, "msg")
	before := commitsOf(b)
	_, cmd := b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	c := &stoppableCommit{b: b, answer: make(chan tea.Msg, 1), before: before}
	go func() {
		for _, msg := range testutil.Msgs(work) {
			if _, ok := msg.(gitview.GitOpResultMsg); ok {
				c.answer <- msg
			}
		}
	}()
	t.Cleanup(func() {
		if c.taken {
			return
		}
		// a commit the test left running is stopped by esc, so that no hook outlives its test
		if v, ok := b.a.views[command.ViewGit].(gitview.Model); ok && v.Running() {
			b.a.Update(testutil.Key("esc"))
		}
		select {
		case <-c.answer:
		case <-time.After(15 * time.Second):
		}
	})
	pidOf(t, b.r, ".git/hook-child.pid")
	return c
}

func skipWithoutProc(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc: the processes of the hook cannot be looked at")
	}
}

// result waits for the result of the write, as the router would receive it.
func (c *stoppableCommit) result(t *testing.T) tea.Msg {
	t.Helper()
	select {
	case msg := <-c.answer:
		c.taken = true
		return msg
	case <-time.After(15 * time.Second):
		t.Fatal("the commit did not end: the stop did not reach git or its hooks")
	}
	return nil
}

// settles hands the result to the router, which settles the run before any view sees it, and runs what it returns.
func (c *stoppableCommit) settles(t *testing.T, msg tea.Msg) {
	t.Helper()
	_, cmd := c.b.a.Update(msg)
	settleKeys(t, c.b.a, cmd)
}

// noViewSays says no git view the router holds shows any of the texts: the result of a commit nobody is watching is said by
// nobody.
func noViewSays(t *testing.T, b *writeBench, texts ...string) {
	t.Helper()
	v, ok := b.a.views[command.ViewGit].(gitview.Model)
	if !ok {
		return // no view at all: nothing says it
	}
	footer := gitFooter(v)
	for _, text := range texts {
		if strings.Contains(footer, text) {
			t.Errorf("a git view says %q about a commit it did not start:\n%s", text, footer)
		}
	}
}

// ── Dropping the view stops the commit as esc does (Q2 a) ──────────────────────────────────────────────────

var viewDrops = map[string]func(t *testing.T, b *writeBench){
	"a logout": func(t *testing.T, b *writeBench) {
		b.a.views[command.ViewStatus], b.a.currentView = &bareView{}, command.ViewStatus // the user went elsewhere
		b.a.Update(auth.LogoutCompleteMsg{})
	},
	"a saved settings": func(t *testing.T, b *writeBench) {
		b.a.views[command.ViewStatus], b.a.currentView = &bareView{}, command.ViewStatus
		b.a.rebuildViews()
	},
	"a context switch": func(t *testing.T, b *writeBench) {
		b.a.views[command.ViewStatus], b.a.currentView = &bareView{}, command.ViewStatus
		b.a.reinitializeViews()
	},
	"another repository": func(t *testing.T, b *writeBench) {
		other := gitrepo.New(t)
		_, cmd := b.a.Update(workspaces.OpenGitGraphMsg{Repo: other.Root})
		settleKeys(t, b.a, cmd)
	},
}

// A commit that runs a hook is stopped when the view that holds it is dropped: the run reads stopping at once (`:jobs`, MCP),
// the hook and its child are ended, nothing is committed, and the result settles the run as cancelled and frees the
// repository. The view of another repository, or the one a rebuild makes, says nothing of it.
func TestDroppingTheViewDuringACommitHookStopsItAndSettlesTheRun(t *testing.T) {
	for name, drop := range viewDrops {
		t.Run(name, func(t *testing.T) {
			b := newWriteBench(t)
			c := commitHeldInAHook(t, b, "pre-commit")
			before := c.before
			if b.view(t).Uninterruptible() {
				t.Fatal("the view says the commit cannot be stopped: dropping it would leave it running")
			}

			drop(t, b)
			if run := b.writes()[0]; !run.Cancelled() || run.Finished() {
				t.Errorf("dropping the view left the run cancelled=%v finished=%v: `:jobs` and MCP must read it stopping", run.Cancelled(), run.Finished())
			}
			if len(b.held()) != 1 {
				t.Error("the repository was freed before the result came")
			}

			msg := c.result(t)
			res, ok := msg.(gitview.GitOpResultMsg)
			if !ok || res.Outcome != gitview.OutcomeCancelled {
				t.Fatalf("the result is %+v, want a cancelled commit: the stop ended the hook and nothing was committed", msg)
			}
			c.settles(t, msg)

			if len(b.held()) != 0 {
				t.Errorf("the result of a stopped commit did not free the repository: %+v", b.held())
			}
			if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunCancelled {
				t.Errorf("runs = %+v, want one cancelled run", runs)
			}
			if got := commitsOf(b); got != before {
				t.Errorf("commits %s -> %s: nothing was to be committed", before, got)
			}
			assertGone(t, b.r, ".git/hook.pid", ".git/hook-child.pid")
			noViewSays(t, b, "Commit stopped", "Committed", "Cancelled")
			if v, ok := b.a.views[command.ViewGit].(gitview.Model); ok && v.Running() {
				t.Error("a view still holds the place of a commit that ended")
			}
		})
	}
}

// A commit that was made when the view was dropped (the hook that is stopped is post-commit): the stop does not undo it, the
// run is settled, the repository is free, and no view says it was made either.
func TestDroppingTheViewAfterTheCommitWasMadeSettlesTheRunAndSaysNothing(t *testing.T) {
	b := newWriteBench(t)
	c := commitHeldInAHook(t, b, "post-commit")
	before := c.before

	b.a.dropGitView()
	if run := b.writes()[0]; !run.Cancelled() || run.Finished() {
		t.Errorf("the run reads cancelled=%v finished=%v while the hook is stopped", run.Cancelled(), run.Finished())
	}
	msg := c.result(t)
	res, ok := msg.(gitview.GitOpResultMsg)
	if !ok || res.Outcome != gitview.OutcomeDone {
		t.Fatalf("the result is %+v, want the commit that HEAD says was made", msg)
	}
	c.settles(t, msg)

	if len(b.held()) != 0 {
		t.Errorf("the repository is still held: %+v", b.held())
	}
	if runs := b.writes(); len(runs) != 1 || !runs[0].Finished() {
		t.Errorf("runs = %+v, want the run settled", runs)
	}
	if got := commitsOf(b); got == before || lastSubject(b) != "msg" {
		t.Errorf("commits %s -> %s, last subject %q: the commit was made before the stop reached post-commit", before, got, lastSubject(b))
	}
	if _, held := b.a.views[command.ViewGit]; held {
		t.Error("the result brought the dropped view back")
	}
	assertGone(t, b.r, ".git/hook.pid", ".git/hook-child.pid")
}

// A view built again on the same repository numbers its operations apart: the result of the commit its predecessor was
// stopped in is dropped by it, whatever it says, while the registry still holds the repository until that result arrives
// (the new view refuses N with the registry's sentence), and it is free as soon as it did.
func TestTheStoppedCommitResultIsDroppedByARebuiltView(t *testing.T) {
	b := newWriteBench(t)
	c := commitHeldInAHook(t, b, "pre-commit")

	b.a.dropGitView()
	_, cmd := b.a.Update(workspaces.OpenGitGraphMsg{Repo: b.r.Root})
	settleKeys(t, b.a, cmd)
	b.key(t, "tab") // Changes
	if b.view(t).Running() {
		t.Fatal("a view built again holds an operation it never began")
	}
	b.a.Update(testutil.Key("N"))
	if b.view(t).InEditMode() {
		t.Error("a field opened over a commit that is still being stopped")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q, want the registry's sentence", got)
	}

	msg := c.result(t)
	c.settles(t, msg)
	noViewSays(t, b, "Commit stopped", "Committed", "Cancelled")
	if b.view(t).Running() {
		t.Error("the result of the old commit took the place of the new view")
	}
	if len(b.held()) != 0 {
		t.Errorf("the repository is still held: %+v", b.held())
	}
	// and the new view can commit again
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Errorf("N did not open the field once the stopped commit had ended (footer %q)", gitFooter(b.view(t)))
	}
	assertGone(t, b.r, ".git/hook.pid", ".git/hook-child.pid")
}

// ── esc through the router ─────────────────────────────────────────────────────────────────────────────────

// esc in the view during a hook: the router marks the run stopping at once, the hook is ended, and the result says the
// commit was stopped and settles the run as cancelled. The commit is no longer one that `esc` refuses.
func TestEscThroughTheRouterStopsTheCommitAndTheRunReadsStoppingThenCancelled(t *testing.T) {
	b := newWriteBench(t)
	c := commitHeldInAHook(t, b, "pre-commit")
	before := c.before

	_, cmd := b.a.Update(testutil.Key("esc"))
	settleKeys(t, b.a, cmd)
	if got := gitFooter(b.view(t)); strings.Contains(got, "can't be interrupted") {
		t.Errorf("esc says %q: a commit can be stopped", got)
	}
	run := b.writes()[0]
	if !run.Cancelled() || run.Finished() || run.Stoppable() {
		t.Errorf("cancelled %v, finished %v, stoppable %v: the run must read stopping, and `:jobs` cannot stop it a second way", run.Cancelled(), run.Finished(), run.Stoppable())
	}
	if len(b.held()) != 1 {
		t.Error("the repository was freed before the result came")
	}

	c.settles(t, c.result(t))
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Commit stopped — nothing was committed") {
		t.Errorf("footer = %q, want the stop said", got)
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunCancelled {
		t.Errorf("runs = %+v, want one cancelled", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := commitsOf(b); got != before {
		t.Errorf("commits %s -> %s", before, got)
	}
	assertGone(t, b.r, ".git/hook.pid", ".git/hook-child.pid")
}

// esc during the hook that follows the commit: the router's run still ends settled, the commit is said as made (Warn), and
// the stop is not read as `Done before the cancellation arrived`.
func TestEscThroughTheRouterAfterTheCommitWasMadeSaysItWasMade(t *testing.T) {
	b := newWriteBench(t)
	c := commitHeldInAHook(t, b, "post-commit")
	_, cmd := b.a.Update(testutil.Key("esc"))
	settleKeys(t, b.a, cmd)
	c.settles(t, c.result(t))

	got := gitFooter(b.view(t))
	if !strings.Contains(got, "Committed ") || !strings.Contains(got, "post-commit hook was stopped") {
		t.Errorf("footer = %q, want the commit said as made and the hook as stopped", got)
	}
	if strings.Contains(got, "Done before the cancellation arrived") {
		t.Errorf("footer = %q: the commit words its own stop", got)
	}
	if lastSubject(b) != "msg" {
		t.Errorf("the commit is missing: last subject %q", lastSubject(b))
	}
	if runs := b.writes(); len(runs) != 1 || !runs[0].Finished() || len(b.held()) != 0 {
		t.Errorf("runs = %+v, held %v", runs, b.held())
	}
}
