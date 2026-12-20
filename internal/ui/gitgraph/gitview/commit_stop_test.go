package gitview

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// GG-33b (DEVDESK-938, D244), step 4: the commit of the view is no longer uninterruptible. esc cancels the context of the
// operation, the executor stops the process group of git and its hooks (SIGTERM, a grace of 2 s, SIGKILL: Q3 a, measured in
// docs/measurements/2026-12-19-commit-stop.md), and the view says what HEAD says: made or not made, never what the error of
// the executor says (it is context.Canceled for a commit that was made, with exit code 0 when git had already finished).
//
// The contract of production they hold (package gitview; red until the story's code exists):
//
//   - commitWrite is no longer Uninterruptible and has no Spec.Timeout: the one command runs under the context of the
//     operation (no context.WithoutCancel on it), with Timeout 0, and the minute of gitexec.WarnAfter(Commit) is a warning
//     of the derived line and stops nothing (commit_progress_test.go holds the line);
//   - what is read after the command (HEAD, the new commit, the status, the index digest, the locks) is read under a context
//     that the stop did not end (context.WithoutCancel of the operation's), each read keeping its own delay;
//   - every read of runCommit that fails while the context of the operation has ended is the cancellation, never
//     `check-failed`: a stop that arrives before git starts says the plain `Cancelled`, starts nothing and runs no hook;
//   - a command that ended with context.Canceled after it started is judged by HEAD (JudgeCommitRun with End EndedCancel):
//     not made is `commit-hooks-stopped` (OutcomeCancelled, `Commit stopped — nothing was committed`, through Write.OnCancel),
//     made is a success said with the Warn `committed-hooks-stopped` (`Committed 1a2b3c4 on main — post-commit hook was
//     stopped`), never `Done before the cancellation arrived` (Write.WordsItsStop);
//   - a lock the probe finds after a stop is `commit-stopped-lock-left`, on a line of the footer of its own, and DevDesk
//     never removes it;
//   - this holds for a commit that announced no hook too (H1).
//
// Global state (commitRun, the clock, the registry), so no t.Parallel. Every hook is a shell script of the repository the
// test made, writing only inside it; the hooks that block run `sleep 5` in the group of the hook, which the stop ends
// (processes of the test are never left behind: the cleanup presses esc again, and every case asserts the pids are gone).

func linuxOnly(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "the hooks are POSIX shell scripts and the stop is the process group of the executor")
}

const (
	textCommitStopped = "Commit stopped — nothing was committed"
	// blockHere is what a hook does to block: it records its own pid and the pid of a child of its group that sleeps, then
	// waits. The sleep is long against what a stop takes (a few milliseconds, 2 s for a hook that ignores SIGTERM) and short
	// enough that a hook the stop did not reach ends by itself, so a failing test leaves no process of its own behind. The files are under .git so that the work tree and the status are not touched by the test's own bookkeeping.
	blockHere = "echo $$ > .git/hook.pid\nsleep 5 &\necho $! > .git/hook-child.pid\nwait"
	// waitForRelease is a hook that blocks until the test writes .git/release: it needs no signal to end.
	waitForRelease = "echo $$ > .git/hook.pid\nwhile [ ! -e .git/release ]; do sleep 0.05; done"
)

// blockingHook is a hook script that does `before` and then blocks.
func blockingHook(before string) string { return shHook(before + "\n" + blockHere) }

// waitForPid waits for a hook to have written its pid under the repository, and returns it.
func waitForPid(t *testing.T, r *gitrepo.Repo, rel string) int {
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

// locksUnder lists the lock files under the git directory, relative to it.
func locksUnder(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(r.GitDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".lock") {
			rel, _ := filepath.Rel(r.GitDir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func indexDigestOf(t *testing.T, r *gitrepo.Repo) gitread.IndexDigest {
	t.Helper()
	d, err := gitread.ReadIndexDigest(context.Background(), r.Root)
	if err != nil || !d.Complete {
		t.Fatalf("the index could not be read: %v (complete %v)", err, d.Complete)
	}
	return d
}

// blockedCommit is a commit whose Cmd runs in a goroutine, held by a hook the test wrote.
type blockedCommit struct {
	t    *testing.T
	f    *flow
	r    *gitrepo.Repo
	out  chan GitOpResultMsg
	esc  tea.Cmd
	done bool
}

// commitBlockedIn types the message, presses enter and waits until the hook says it is running (the pid files). The
// repository must hold a hook that writes .git/hook-child.pid (blockingHook); waitFor says which file is the proof.
func commitBlockedIn(t *testing.T, r *gitrepo.Repo, waitFor string) *blockedCommit {
	t.Helper()
	f := typed(t, r, "msg")
	return pressEnterAndBlock(t, r, f, waitFor)
}

// pressEnterAndBlock presses enter on a field that is open and runs the Cmd of the write in a goroutine, until the hook says
// it is running.
func pressEnterAndBlock(t *testing.T, r *gitrepo.Repo, f *flow, waitFor string) *blockedCommit {
	t.Helper()
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	b := &blockedCommit{t: t, f: f, r: r, out: make(chan GitOpResultMsg, 1)}
	work := f.run.work
	go func() {
		res, _ := work().(GitOpResultMsg)
		b.out <- res
	}()
	t.Cleanup(b.cleanup)
	waitForPid(t, r, waitFor)
	return b
}

// cleanup ends a commit the test left running, so that no hook outlives its test.
func (b *blockedCommit) cleanup() {
	if b.done {
		return
	}
	b.f.m, _ = press(b.t, b.f.m, "esc")
	select {
	case res := <-b.out:
		b.out <- res
	case <-time.After(15 * time.Second):
	}
}

// pressEsc presses esc once and keeps the Cmd it returned.
func (b *blockedCommit) pressEsc() {
	b.t.Helper()
	b.f.m, b.esc = press(b.t, b.f.m, "esc")
}

// markedTheRun says the Cmd of the last esc asked the registry to mark the run (what the router turns into `stopping`).
func (b *blockedCommit) markedTheRun() bool {
	for _, msg := range msgsOf(b.esc) {
		if _, ok := msg.(jobs.CancelTargetMsg); ok {
			return true
		}
	}
	return false
}

// end waits for the result of the write and settles it as the router does (the registry first, the view second), keeping
// everything the view asked of the router.
func (b *blockedCommit) end() (GitOpResultMsg, []tea.Msg) {
	b.t.Helper()
	var res GitOpResultMsg
	select {
	case res = <-b.out:
	case <-time.After(15 * time.Second):
		b.t.Fatal("the commit did not end: the stop did not reach git or its hooks")
	}
	b.done = true
	b.f.run = nil
	return res, settleSeeing(b.t, b.f, res)
}

// settleSeeing feeds a result to the registry and the view as the router does, then the answers of the view, and returns
// every message the view returned (the requests to open a document are not fed back).
func settleSeeing(t *testing.T, f *flow, res GitOpResultMsg) []tea.Msg {
	t.Helper()
	f.g.reg.Apply(res.Transition())
	m := f.g.broadcast(f.m)
	m, cmd := feed(t, m, res)
	f.g.footer, f.g.level = footerNow(m), m.footer.Level()
	var seen []tea.Msg
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 200 {
			t.Fatal("the view keeps returning commands")
		}
		c := queue[0]
		queue = queue[1:]
		for _, msg := range leafMsgs(c) {
			seen = append(seen, msg)
			switch msg.(type) {
			case LeaveMsg, uiviewer.OpenRequestMsg:
				continue
			}
			var next tea.Cmd
			m, next = feed(t, m, msg)
			queue = append(queue, next)
		}
	}
	f.m = m
	return seen
}

// stopCase is one hook a commit can be stopped in.
type stopCase struct {
	name  string
	hook  string
	guard string // a shell line that lets the hook go on unless it is the call the test wants to block in
	made  bool   // HEAD has advanced when that hook runs
	tail  string // the end of the sentence of a commit that was made
}

var stopCases = []stopCase{
	{"post-index-change", "post-index-change", "", false, ""},
	{"pre-commit", "pre-commit", "", false, ""},
	{"prepare-commit-msg", "prepare-commit-msg", "", false, ""},
	{"commit-msg", "commit-msg", "", false, ""},
	{"reference-transaction prepared", "reference-transaction", `[ "$1" = prepared ] || exit 0`, false, ""},
	{"reference-transaction committed", "reference-transaction", `[ "$1" = committed ] || exit 0`, true, "a hook was stopped"},
	{"post-commit", "post-commit", "", true, "post-commit hook was stopped"},
}

// ── esc during a hook ───────────────────────────────────────────────────────────────────────────────────────

// The commit is stopped in each of the hooks git starts, the hook and its child die with the group, and HEAD says whether
// the commit was made: nothing was committed, or it was and the view says so. The index is the one from before (git wrote
// the real one before it ran any hook, and a stop rolls nothing back, so "unchanged" is what this hook left).
func TestEscDuringAHookStopsItAndItsChildrenAndHeadSaysWhatWasDone(t *testing.T) {
	linuxOnly(t)
	for _, tc := range stopCases {
		t.Run(tc.name, func(t *testing.T) {
			r := withHook(t, stagedOnly, tc.hook, blockingHook(tc.guard))
			headBefore, commits, digest := r.Head(), commitCount(r), indexDigestOf(t, r)
			b := commitBlockedIn(t, r, ".git/hook-child.pid")

			if b.f.m.Uninterruptible() {
				t.Fatal("the commit says it cannot be stopped")
			}
			b.pressEsc()
			if !b.f.m.op.stopping {
				t.Fatalf("esc did not ask the commit to stop (footer %q)", footerNow(b.f.m))
			}
			// the derived line says the stop (`Stopping the commit — Ns`), so no `Cancelling...` stands in front of it
			if got := footerNow(b.f.m); got != "" {
				t.Errorf("esc says %q: a commit has a derived line, which a message would hide", got)
			}
			if st := b.f.m.status(); !strings.HasPrefix(st.Text, "Stopping the commit — ") || !st.Activity {
				t.Errorf("the line after esc is %q", st.Text)
			}
			if !b.markedTheRun() {
				t.Error("the registry was not asked to mark the run: `:jobs` would not read it stopping")
			}
			if id, ok := b.f.g.reg.FindItem(jobs.KindGitWrite, r.Root); ok {
				b.f.g.reg.Cancel(id) // the router's answer to that message
			}
			if run := b.f.g.reg.Snapshot()[0]; !run.Cancelled() || run.Finished() {
				t.Errorf("the run reads cancelled=%v finished=%v while the commit stops, want stopping", run.Cancelled(), run.Finished())
			}

			res, _ := b.end()

			assertProcessEnds(t, r, ".git/hook.pid")
			assertProcessEnds(t, r, ".git/hook-child.pid")
			if left := locksUnder(t, r); len(left) != 0 {
				t.Errorf("a stop with the grace left %v: git removes its locks on SIGTERM", left)
			}
			if b.f.m.Running() {
				t.Error("the result of the stopped commit did not free the place")
			}
			if run := b.f.g.reg.Snapshot()[0]; !run.Finished() {
				t.Errorf("the run was not settled: %+v", run)
			}
			if strings.Contains(b.f.g.footer, DetailDoneBeforeCancel) {
				t.Errorf("footer %q: a commit that was stopped says its own words, never the plain ones of D220", b.f.g.footer)
			}

			if tc.made {
				want := "Committed " + short7(r.Head()) + " on main — " + tc.tail
				if res.Outcome != OutcomeDone || b.f.g.footer != want || b.f.g.level != components.LevelWarning {
					t.Errorf("outcome %v, footer %q at %v, want a success saying %q at Warn", res.Outcome, b.f.g.footer, b.f.g.level, want)
				}
				if got := commitCount(r); got != commits+1 || r.Head() == headBefore {
					t.Errorf("commits %d -> %d: HEAD says the commit was made", commits, got)
				}
				if b.f.m.commitDraft != "" {
					t.Errorf("the draft %q is kept for a commit that was made", b.f.m.commitDraft)
				}
				return
			}
			if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped || b.f.g.level != components.LevelInfo {
				t.Errorf("outcome %v, footer %q at %v, want a cancellation saying %q at Info", res.Outcome, b.f.g.footer, b.f.g.level, textCommitStopped)
			}
			if r.Head() != headBefore || commitCount(r) != commits {
				t.Errorf("HEAD moved or a commit appeared: the commit was not to be made")
			}
			if got := indexDigestOf(t, r); got != digest {
				t.Error("the digest of the index changed: a hook that did nothing to it left it alone")
			}
			if b.f.m.commitDraft != "msg" {
				t.Errorf("the message was lost: draft %q", b.f.m.commitDraft)
			}
			if effects := footerBlock(b.f.m); strings.Contains(effects, "The hook") {
				t.Errorf("the footer says a hook did something to the files:\n%s", effects)
			}
		})
	}
}

// A hook that staged a file and was stopped: git does not roll the index back and neither does the view, which says so (the
// criterion is "the index is unchanged, or the view says it changed").
func TestEscAfterAHookStagedAFileSaysTheIndexChanged(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, stagedOnly, "pre-commit", blockingHook("echo c > c\ngit add -- c"))
	headBefore, digest := r.Head(), indexDigestOf(t, r)
	b := commitBlockedIn(t, r, ".git/hook-child.pid")
	b.pressEsc()
	res, _ := b.end()

	if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped {
		t.Fatalf("outcome %v, footer %q", res.Outcome, b.f.g.footer)
	}
	if r.Head() != headBefore {
		t.Error("HEAD moved")
	}
	if got := indexDigestOf(t, r); got == digest {
		t.Fatal("the digest of the index did not change: the hook did not stage c, the case proves nothing")
	}
	if block := footerBlock(b.f.m); !strings.Contains(block, textIndexChanged) {
		t.Errorf("the footer does not say the staged files changed:\n%s", block)
	}
	if got := strings.Fields(r.Git("diff", "--cached", "--name-only")); len(got) != 2 {
		t.Errorf("the staged files are %v: nothing is rolled back", got)
	}
	// the Changes level reads the status again and lists what the hook staged
	staged := map[string]bool{}
	for _, row := range changeFiles(b.f.m) {
		if row.Area == areaStaged {
			staged[row.File.Path] = true
		}
	}
	if !staged["b.txt"] || !staged["c"] {
		t.Errorf("the Changes level lists %v as staged, want b.txt and c", staged)
	}
	assertProcessEnds(t, r, ".git/hook-child.pid")
}

// A hook that modified the work tree and was stopped: said by a count, on the line of its own (no timer).
func TestEscAfterAHookModifiedTheWorkTreeSaysHowManyFiles(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, committable, "pre-commit", blockingHook("echo formatted > b.txt\necho new > created.txt"))
	b := commitBlockedIn(t, r, ".git/hook-child.pid")
	b.pressEsc()
	res, _ := b.end()
	if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped {
		t.Fatalf("outcome %v, footer %q", res.Outcome, b.f.g.footer)
	}
	block := footerBlock(b.f.m)
	if !strings.Contains(block, "The hook modified 2 files in the working tree") {
		t.Errorf("the footer does not count the files of the hook:\n%s", block)
	}
	b.f.feedAll(components.ClearFooterMsg{ID: b.f.m.footer.ID()})
	if block := footerBlock(b.f.m); !strings.Contains(block, "The hook modified 2 files") {
		t.Errorf("the line went with the message: it has no timer:\n%s", block)
	}
	if got, want := len(footerLines(b.f.m)), b.f.m.GetFooterHeight(); got != want {
		t.Errorf("the footer renders %d lines and budgets %d (Rule 124)", got, want)
	}
}

// The stop of a hook that is stopped by the first SIGTERM costs no real wait; one that ignores it takes the grace and is
// ended by SIGKILL, and the line says the commit is being stopped while it lasts. A second esc says the same and neither
// marks the run again nor restarts the count.
func TestAHookThatIgnoresTheStopIsKilledAfterTheGraceAndTheLineCountsIt(t *testing.T) {
	linuxOnly(t)
	if testing.Short() {
		t.Skip("waits for the real grace of the executor (about 2 s)")
	}
	clock := useOpClock(t)
	r := withHook(t, stagedOnly, "pre-commit", blockingHook("trap '' TERM"))
	headBefore := r.Head()
	b := commitBlockedIn(t, r, ".git/hook-child.pid")

	clock.advance(7 * time.Second)
	b.pressEsc()
	if st := b.f.m.status(); st.Text != "Stopping the commit — 0s" || st.Level != components.LevelInfo || !st.Activity {
		t.Errorf("status %q at %v right after esc", st.Text, st.Level)
	}
	clock.advance(2 * time.Second)
	if st := b.f.m.status(); st.Text != "Stopping the commit — 2s" {
		t.Errorf("2 s after esc the line says %q", st.Text)
	}
	b.f.m, b.esc = press(t, b.f.m, "esc")
	if b.markedTheRun() {
		t.Error("the second esc marked the run again")
	}
	if got := footerNow(b.f.m); got != "" {
		t.Errorf("the second esc says %q", got)
	}
	if st := b.f.m.status(); st.Text != "Stopping the commit — 2s" {
		t.Errorf("after a second esc the line says %q: the count goes on from the first", st.Text)
	}

	res, _ := b.end()
	if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped || r.Head() != headBefore {
		t.Errorf("outcome %v, footer %q", res.Outcome, b.f.g.footer)
	}
	assertProcessEnds(t, r, ".git/hook.pid")
	assertProcessEnds(t, r, ".git/hook-child.pid")
}

// ── The verdict is HEAD's ───────────────────────────────────────────────────────────────────────────────────

// raceTheEndOfGit makes the executor's answer what it is when esc arrives as git finishes: git runs to its end, the commit is
// made, and Run still returns context.Canceled with the exit code 0 and a complete trace (measured, post-commit-esc-after-
// git-exited). The seam holds the command until proceed is called.
func raceTheEndOfGit(t *testing.T, runGit bool) (started chan struct{}, proceed func()) {
	t.Helper()
	started, free := make(chan struct{}), make(chan struct{})
	var once, freed sync.Once
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		once.Do(func() { close(started) })
		<-free
		if !runGit {
			// git exited 0 and nothing was committed: the executor still reports the end of the context first
			return gitexec.Result{CommandStarted: true, ExitCode: 0}, context.Canceled
		}
		res, err := old(context.WithoutCancel(ctx), s)
		if err != nil {
			return res, err
		}
		return res, context.Canceled
	}
	t.Cleanup(func() { commitRun = old })
	proceed = func() { freed.Do(func() { close(free) }) }
	t.Cleanup(proceed)
	return started, proceed
}

// esc that races the end of git: the commit exists, HEAD says it, and Run's context.Canceled with exit code 0 cannot say the
// opposite. With a hook announced or not.
func TestEscThatRacesTheEndOfGitIsJudgedByHeadAndSaysTheCommitWasMade(t *testing.T) {
	linuxOnly(t)
	for name, build := range map[string]func(*testing.T) *gitrepo.Repo{
		"no hook":                  stagedOnly,
		"a post-commit that ended": func(t *testing.T) *gitrepo.Repo { return withHook(t, stagedOnly, "post-commit", shHook("exit 0")) },
	} {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			commits := commitCount(r)
			started, proceed := raceTheEndOfGit(t, true)
			f := typed(t, r, "msg")
			f.key("enter")
			out := make(chan GitOpResultMsg, 1)
			work := f.run.work
			go func() { res, _ := work().(GitOpResultMsg); out <- res }()
			waitStarted(t, started)
			f.m, _ = press(t, f.m, "esc")
			proceed()
			res := <-out
			settleSeeing(t, f, res)

			want := "Committed " + short7(r.Head()) + " on main — the stop came after it was made"
			if res.Outcome != OutcomeDone || f.g.footer != want || f.g.level != components.LevelWarning {
				t.Errorf("outcome %v, footer %q at %v, want a success saying %q at Warn", res.Outcome, f.g.footer, f.g.level, want)
			}
			if got := commitCount(r); got != commits+1 {
				t.Errorf("commits %d -> %d", commits, got)
			}
			if strings.Contains(f.g.footer, DetailDoneBeforeCancel) {
				t.Errorf("footer %q: the commit words its own stop", f.g.footer)
			}
			if f.m.commitDraft != "" || f.m.Running() {
				t.Errorf("draft %q, running %v after a commit that was made", f.m.commitDraft, f.m.Running())
			}
		})
	}
}

// The other way round: git says exit 0 and Run says it was cancelled, but HEAD did not move. Nothing was committed, whatever
// the exit code looks like.
func TestAnExitCodeOfZeroIsNeverTakenForACommitThatWasMade(t *testing.T) {
	linuxOnly(t)
	for name, build := range map[string]func(*testing.T) *gitrepo.Repo{
		"no hook":      stagedOnly,
		"a pre-commit": func(t *testing.T) *gitrepo.Repo { return withHook(t, stagedOnly, "pre-commit", shHook("exit 0")) },
	} {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			headBefore, commits := r.Head(), commitCount(r)
			started, proceed := raceTheEndOfGit(t, false)
			f := typed(t, r, "msg")
			f.key("enter")
			out := make(chan GitOpResultMsg, 1)
			work := f.run.work
			go func() { res, _ := work().(GitOpResultMsg); out <- res }()
			waitStarted(t, started)
			f.m, _ = press(t, f.m, "esc")
			proceed()
			res := <-out
			settleSeeing(t, f, res)

			if res.Outcome != OutcomeCancelled || f.g.footer != textCommitStopped {
				t.Errorf("outcome %v, footer %q, want a cancellation saying %q", res.Outcome, f.g.footer, textCommitStopped)
			}
			if r.Head() != headBefore || commitCount(r) != commits {
				t.Error("a commit appeared")
			}
			if f.m.commitDraft != "msg" {
				t.Errorf("the message was lost: %q", f.m.commitDraft)
			}
		})
	}
}

// A commit that announced no hook is interruptible too (H1): the one command runs under the context esc ends, with no time
// limit, and what was read before git decides nothing about the stop.
func TestTheCommandOfACommitRunsUnderTheContextOfTheOperation(t *testing.T) {
	linuxOnly(t)
	for name, build := range map[string]func(*testing.T) *gitrepo.Repo{
		"no hook":            stagedOnly,
		"a pre-commit hook":  func(t *testing.T) *gitrepo.Repo { return withHook(t, stagedOnly, "pre-commit", shHook("exit 0")) },
		"a post-commit hook": func(t *testing.T) *gitrepo.Repo { return withHook(t, stagedOnly, "post-commit", shHook("exit 0")) },
	} {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			headBefore, commits := r.Head(), commitCount(r)
			started, seen := make(chan struct{}), make(chan error, 1)
			var specs []gitexec.Spec
			old := commitRun
			commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
				specs = append(specs, s)
				close(started)
				// git would run here: it ends when the context of the operation ends, which esc does, and never otherwise
				select {
				case <-ctx.Done():
					seen <- ctx.Err()
					return gitexec.Result{CommandStarted: true, ExitCode: -1}, ctx.Err()
				case <-time.After(5 * time.Second):
					seen <- nil
					return old(ctx, s)
				}
			}
			t.Cleanup(func() { commitRun = old })
			f := typed(t, r, "msg")
			f.key("enter")
			out := make(chan GitOpResultMsg, 1)
			work := f.run.work
			go func() { res, _ := work().(GitOpResultMsg); out <- res }()
			waitStarted(t, started)
			f.m, _ = press(t, f.m, "esc")
			res := <-out
			settleSeeing(t, f, res)

			if err := <-seen; !errors.Is(err, context.Canceled) {
				t.Fatalf("the context handed to the command is %v after esc: it must end with the stop (no context.WithoutCancel on the command)", err)
			}
			if len(specs) != 1 || specs[0].Timeout != 0 {
				t.Errorf("the command started with %+v, want one start with Timeout 0", specs)
			}
			if res.Outcome != OutcomeCancelled || f.g.footer != textCommitStopped {
				t.Errorf("outcome %v, footer %q, want a cancellation saying %q", res.Outcome, f.g.footer, textCommitStopped)
			}
			if r.Head() != headBefore || commitCount(r) != commits {
				t.Error("a commit appeared")
			}
		})
	}
}

// What is read after the command is read under a context the stop did not end: a read made under the cancelled one would
// fail at once, and a made commit could not be told from one that was not. Every read after the command is recorded with
// what its context said.
func TestWhatIsReadAfterAStopIsReadUnderAContextThatWasNotCancelled(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, stagedOnly, "post-commit", blockingHook(""))
	var after atomic.Bool
	var mu sync.Mutex
	called := map[string]bool{}
	cancelled := map[string]bool{}
	note := func(name string, ctx context.Context) {
		if !after.Load() {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		called[name] = true
		if ctx.Err() != nil {
			cancelled[name] = true
		}
	}
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := old(ctx, s)
		after.Store(true)
		return res, err
	}
	t.Cleanup(func() { commitRun = old })

	f := typed(t, r, "msg")
	rd := &f.m.reads
	head, headCommit, locks, status, digest := rd.head, rd.headCommit, rd.locks, rd.status, rd.indexDigest
	rd.head = func(ctx context.Context, repo string) (gitread.HeadInfo, error) {
		note("head", ctx)
		return head(ctx, repo)
	}
	rd.headCommit = func(ctx context.Context, repo string) (gitread.HeadCommit, error) {
		note("headCommit", ctx)
		return headCommit(ctx, repo)
	}
	rd.locks = func(ctx context.Context, repo string, refs []string) (gitlock.Held, bool, error) {
		note("locks", ctx)
		return locks(ctx, repo, refs)
	}
	rd.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		note("status", ctx)
		return status(ctx, repo, req)
	}
	rd.indexDigest = func(ctx context.Context, repo string) (gitread.IndexDigest, error) {
		note("indexDigest", ctx)
		return digest(ctx, repo)
	}
	b := pressEnterAndBlock(t, r, f, ".git/hook-child.pid")
	b.pressEsc()
	res, _ := b.end()

	for _, name := range []string{"head", "headCommit", "status", "locks"} {
		if !called[name] {
			t.Errorf("%s was not read after the command: the verdict has nothing to stand on", name)
		}
		if cancelled[name] {
			t.Errorf("%s was read under the context of the stop: it would fail and hide that the commit was made", name)
		}
	}
	if len(cancelled) != 0 {
		t.Errorf("a read after the stop used the cancelled context: %v", cancelled)
	}
	want := "Committed " + short7(r.Head()) + " on main — post-commit hook was stopped"
	if res.Outcome != OutcomeDone || b.f.g.footer != want {
		t.Errorf("outcome %v, footer %q, want %q: HEAD was not read", res.Outcome, b.f.g.footer, want)
	}
}

// ── esc before git ──────────────────────────────────────────────────────────────────────────────────────────

// esc while the commit still reads (the identity, the hooks, the operation, the index) says the plain `Cancelled`: nothing
// was started, no hook ran, and a read that failed because it was cut is never `check-failed`. A read that comes back with
// the cancellation itself says the same.
func TestEscDuringTheReadsBeforeGitStartsNothingAndIsNotACheckThatFailed(t *testing.T) {
	linuxOnly(t)
	skipNoSentinel(t)
	cut := errors.New("the read was cut")
	type seam struct {
		name string
		hold func(rd *reader, hold func(ctx context.Context) error)
	}
	seams := []seam{
		{"the identity", func(rd *reader, hold func(context.Context) error) {
			base := rd.commitConfig
			rd.commitConfig = func(ctx context.Context, repo string) (gitread.CommitConfig, error) {
				if err := hold(ctx); err != nil {
					return gitread.CommitConfig{}, err
				}
				return base(ctx, repo)
			}
		}},
		{"the hooks", func(rd *reader, hold func(context.Context) error) {
			base := rd.commitHooks
			rd.commitHooks = func(ctx context.Context, repo string) (gitread.CommitHooks, error) {
				if err := hold(ctx); err != nil {
					return gitread.CommitHooks{}, err
				}
				return base(ctx, repo)
			}
		}},
		{"the unfinished operation", func(rd *reader, hold func(context.Context) error) {
			base := rd.operation
			rd.operation = func(ctx context.Context, repo string) (gitlock.Operation, error) {
				if err := hold(ctx); err != nil {
					return gitlock.OpNone, err
				}
				return base(ctx, repo)
			}
		}},
		{"the index before the hooks", func(rd *reader, hold func(context.Context) error) {
			base := rd.indexDigest
			rd.indexDigest = func(ctx context.Context, repo string) (gitread.IndexDigest, error) {
				if err := hold(ctx); err != nil {
					return gitread.IndexDigest{}, err
				}
				return base(ctx, repo)
			}
		}},
	}
	for _, s := range seams {
		for failure, errOf := range map[string]func(ctx context.Context) error{
			"a read that failed because it was cut": func(context.Context) error { return cut },
			"a read that returns the cancellation":  func(ctx context.Context) error { return ctx.Err() },
		} {
			t.Run(s.name+", "+failure, func(t *testing.T) {
				prog := gitrepo.NewSentinel(t)
				r := stagedOnly(t)
				r.WriteHook("pre-commit", prog.ScriptText())
				spies := countCommits(t)
				headBefore, commits := r.Head(), commitCount(r)
				f := typed(t, r, "msg")
				started := make(chan struct{})
				var once sync.Once
				s.hold(&f.m.reads, func(ctx context.Context) error {
					first := false
					once.Do(func() { first = true; close(started) })
					if !first {
						return nil
					}
					<-ctx.Done()
					return errOf(ctx)
				})
				f.key("enter")
				if !f.started() {
					text, level := f.said()
					t.Fatalf("enter started no write (footer %q at %v)", text, level)
				}
				out := make(chan GitOpResultMsg, 1)
				work := f.run.work
				go func() { res, _ := work().(GitOpResultMsg); out <- res }()
				waitStarted(t, started)
				f.m, _ = press(t, f.m, "esc")
				var res GitOpResultMsg
				select {
				case res = <-out:
				case <-time.After(10 * time.Second):
					t.Fatal("the commit did not end after esc")
				}
				settleSeeing(t, f, res)

				if res.Outcome != OutcomeCancelled || res.Refusal.Code != "" {
					t.Errorf("outcome %v, refusal %+v, want a plain cancellation (not check-failed)", res.Outcome, res.Refusal)
				}
				if f.g.footer != DetailCancelled || f.g.level != components.LevelInfo {
					t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, DetailCancelled)
				}
				if spies.count() != 0 {
					t.Errorf("git was started %d time(s) after esc", spies.count())
				}
				prog.NoSentinel(t)
				if r.Head() != headBefore || commitCount(r) != commits {
					t.Error("a commit appeared")
				}
				if f.m.Running() || f.m.commitDraft != "msg" {
					t.Errorf("running %v, draft %q: the place is freed and the message kept", f.m.Running(), f.m.commitDraft)
				}
				if left := locksUnder(t, r); len(left) != 0 {
					t.Errorf("locks left: %v", left)
				}
			})
		}
	}
}

// ── A lock a stop leaves ────────────────────────────────────────────────────────────────────────────────────

// A hook that leaves a lock of git's behind (the probe before git saw none: the control) and is stopped: the view says it,
// never removes it, and the next commit is refused with the machinery's own sentence before git is asked.
func TestAStoppedCommitSaysTheLockItLeftAndNeverRemovesIt(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, stagedOnly, "pre-commit", blockingHook("touch .git/index.lock"))
	if got := locksUnder(t, r); len(got) != 0 {
		t.Fatalf("a lock is there before the commit: %v, the control is void", got)
	}
	b := commitBlockedIn(t, r, ".git/hook-child.pid")
	if got := locksUnder(t, r); len(got) != 1 || got[0] != "index.lock" {
		t.Fatalf("the hook did not make its lock: %v", got)
	}
	b.pressEsc()
	res, _ := b.end()

	if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped {
		t.Fatalf("outcome %v, footer %q", res.Outcome, b.f.g.footer)
	}
	const sentence = "Lock found: index.lock — writes that need it fail until removed"
	block := footerBlock(b.f.m)
	if !strings.Contains(block, sentence) {
		t.Errorf("the footer does not say the lock:\n%s", block)
	}
	if got := locksUnder(t, r); len(got) != 1 || got[0] != "index.lock" {
		t.Errorf("locks after the stop: %v: DevDesk never removes a lock", got)
	}
	// it has no timer
	b.f.feedAll(components.ClearFooterMsg{ID: b.f.m.footer.ID()})
	if block := footerBlock(b.f.m); !strings.Contains(block, sentence) {
		t.Errorf("the line went with the message:\n%s", block)
	}
	if got, want := len(footerLines(b.f.m)), b.f.m.GetFooterHeight(); got != want {
		t.Errorf("the footer renders %d lines and budgets %d (Rule 124)", got, want)
	}

	// the next commit is refused by the machinery before git is asked
	spies := countCommits(t)
	b.f.key(keymap.New)
	if b.f.m.commitForm == nil {
		text, level := b.f.said()
		t.Fatalf("N did not open the field again (footer %q at %v)", text, level)
	}
	b.f.key("enter")
	again := b.f.result()
	if again.Outcome != OutcomeRefused || again.Refusal.Code != gitgraph.CodeLockHeld || !strings.Contains(b.f.g.footer, "index.lock") {
		t.Errorf("outcome %v, refusal %+v, footer %q, want the lock held", again.Outcome, again.Refusal, b.f.g.footer)
	}
	if spies.count() != 0 {
		t.Errorf("git was started %d time(s) over a lock", spies.count())
	}
}

// The lock the probe finds is said whatever it is, from the probe's own word: here HEAD.lock, found after the stop by a probe that
// saw none before (a long name is cut at its front by the registry's own rule, tested in internal/ui/gitgraph).
func TestTheLockTheProbeFindsAfterTheStopIsTheOneTheLineSays(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, stagedOnly, "pre-commit", blockingHook(""))
	f := typed(t, r, "msg")
	base := f.m.reads.locks
	var calls atomic.Int32
	f.m.reads.locks = func(ctx context.Context, repo string, refs []string) (gitlock.Held, bool, error) {
		if calls.Add(1) == 1 {
			return base(ctx, repo, refs) // the check before the write: nothing is held
		}
		return gitlock.Held{Rel: "HEAD.lock"}, true, nil
	}
	b := pressEnterAndBlock(t, r, f, ".git/hook-child.pid")
	b.pressEsc()
	res, _ := b.end()
	if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped {
		t.Fatalf("outcome %v, footer %q", res.Outcome, b.f.g.footer)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("the locks were probed %d time(s), want twice: before the write and once after the stop", got)
	}
	if block := footerBlock(b.f.m); !strings.Contains(block, "Lock found: HEAD.lock — writes that need it fail until removed") {
		t.Errorf("the footer does not say the lock the probe found:\n%s", block)
	}
}

// A commit that ends by itself is not probed again: the probe after a stop costs a Lstat and only a stop pays for it.
func TestACommitThatEndsByItselfProbesNoLockAfterwards(t *testing.T) {
	linuxOnly(t)
	f := typed(t, withHook(t, stagedOnly, "pre-commit", shHook("exit 0")), "msg")
	base := f.m.reads.locks
	var calls atomic.Int32
	f.m.reads.locks = func(ctx context.Context, repo string, refs []string) (gitlock.Held, bool, error) {
		calls.Add(1)
		return base(ctx, repo, refs)
	}
	f.key("enter")
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("the locks were probed %d time(s), want once (the check before the write)", got)
	}
}

// ── The result of a stopped commit: read and freed; a result of another number is dropped ───────────────────

func TestTheResultOfAStoppedCommitIsReadAndAResultOfAnotherNumberIsDropped(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, stagedOnly, "pre-commit", blockingHook(""))
	b := commitBlockedIn(t, r, ".git/hook-child.pid")
	b.pressEsc()
	var res GitOpResultMsg
	select {
	case res = <-b.out:
	case <-time.After(30 * time.Second):
		t.Fatal("the commit did not end")
	}
	b.done = true

	// a late result of another operation (an older commit of this view, or of a rebuilt one) is not this one's
	for name, strange := range map[string]func(GitOpResultMsg) GitOpResultMsg{
		"another number":     func(m GitOpResultMsg) GitOpResultMsg { m.Gen += 1000; return m },
		"the number before":  func(m GitOpResultMsg) GitOpResultMsg { m.Gen--; return m },
		"no number":          func(m GitOpResultMsg) GitOpResultMsg { m.Gen = 0; return m },
		"another repository": func(m GitOpResultMsg) GitOpResultMsg { m.Repo += "-other"; return m },
	} {
		before := footerNow(b.f.m)
		next, cmd := feed(t, b.f.m, strange(res))
		if cmd != nil || !next.Running() || !next.op.stopping || footerNow(next) != before {
			t.Errorf("%s: the result touched the operation that is stopping: running %v, stopping %v, footer %q (was %q), cmd %v",
				name, next.Running(), next.op.stopping, footerNow(next), before, cmd != nil)
		}
	}
	if b.f.m.commitDraft != "msg" {
		t.Errorf("a dropped result changed the draft: %q", b.f.m.commitDraft)
	}

	// the result of the operation that stops is read, said, and frees the place
	settleSeeing(t, b.f, res)
	if b.f.m.Running() || b.f.g.footer != textCommitStopped {
		t.Errorf("running %v, footer %q after the result of the stopped commit", b.f.m.Running(), b.f.g.footer)
	}
	// and a second delivery of the same result is a result of an operation that has ended: dropped
	before := footerNow(b.f.m)
	next, cmd := feed(t, b.f.m, res)
	if cmd != nil || footerNow(next) != before {
		t.Errorf("the same result was taken twice (footer %q, cmd %v)", footerNow(next), cmd != nil)
	}
}

// The result of a commit that was made earlier is not taken by the commit that runs now, whatever it says.
func TestTheResultOfAnEarlierCommitIsNotTakenByTheNextOne(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, committable, "pre-commit", shHook("exit 0"))
	f, first := committed(t, r, "one")
	if first.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", first.Outcome, first.Refusal)
	}
	literalAdd(t, r, "a.txt")
	r.WriteHook("pre-commit", blockingHook(""))
	// the Changes level lists the new state before N is pressed again
	f.key("ctrl+r")
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the field (footer %q at %v)", text, level)
	}
	f.typ("two")
	b := pressEnterAndBlock(t, r, f, ".git/hook-child.pid")

	before := footerNow(f.m)
	next, cmd := feed(t, f.m, first)
	if cmd != nil || !next.Running() || footerNow(next) != before {
		t.Errorf("the result of the first commit was taken by the second: running %v, footer %q, cmd %v", next.Running(), footerNow(next), cmd != nil)
	}
	b.pressEsc()
	b.end()
}

// ── 60 s is a warning ───────────────────────────────────────────────────────────────────────────────────────

// A hook that runs past the minute is not stopped: the line turns to Warn and the commit is made when the hook ends. The
// clock is the seam's, so no second is waited for; the hook ends when the test says so, not by a signal.
func TestAHookLongerThanTheWarningIsNotStopped(t *testing.T) {
	linuxOnly(t)
	clock := useOpClock(t)
	r := withHook(t, stagedOnly, "pre-commit", shHook(waitForRelease))
	release := func() { _ = os.WriteFile(r.Path(".git", "release"), nil, 0o644) }
	t.Cleanup(release)
	spies := countCommits(t)
	commits := commitCount(r)

	f := typed(t, r, "msg")
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	out := make(chan GitOpResultMsg, 1)
	work := f.run.work
	go func() { res, _ := work().(GitOpResultMsg); out <- res }()
	waitForPid(t, r, ".git/hook.pid")

	clock.advance(30 * time.Second)
	if st := f.m.status(); st.Level != components.LevelInfo || st.Text != "Running commit hooks — 30s · esc stops them" {
		t.Errorf("status %q at %v, want Info before the minute", st.Text, st.Level)
	}
	clock.advance(31 * time.Second)
	st := f.m.status()
	if st.Level != components.LevelWarning || st.Text != "Commit hooks still running — 1m01s · esc stops them" || !st.Activity {
		t.Errorf("status %q at %v (activity %v), want the Warn of the minute", st.Text, st.Level, st.Activity)
	}
	if f.m.op.stopping {
		t.Error("the minute stopped the commit")
	}
	if got := commitCount(r); got != commits {
		t.Error("a commit appeared before the hook ended")
	}

	release()
	var res GitOpResultMsg
	select {
	case res = <-out:
	case <-time.After(30 * time.Second):
		t.Fatal("the hook was released and the commit did not end")
	}
	settleSeeing(t, f, res)
	if res.Outcome != OutcomeDone || !strings.HasPrefix(f.g.footer, "Committed ") || f.g.level != components.LevelInfo {
		t.Errorf("outcome %v, footer %q at %v, want a plain success", res.Outcome, f.g.footer, f.g.level)
	}
	if got := commitCount(r); got != commits+1 {
		t.Errorf("commits %d -> %d", commits, got)
	}
	if specs := spies.all(); len(specs) != 1 || specs[0].Timeout != 0 {
		t.Errorf("the commit started with %+v, want one start with no limit", specs)
	}
}

// ── The view answers while a hook runs ──────────────────────────────────────────────────────────────────────

// Nothing in Update waits for git: the keys a person presses during a long hook are handled at once, the Cmds they return
// end at once, and the line of the footer follows the clock.
func TestTheViewStaysResponsiveWhileAHookRuns(t *testing.T) {
	linuxOnly(t)
	clock := useOpClock(t)
	r := withHook(t, stagedOnly, "pre-commit", shHook(waitForRelease))
	t.Cleanup(func() { _ = os.WriteFile(r.Path(".git", "release"), nil, 0o644) })

	f := typed(t, r, "msg")
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	out := make(chan GitOpResultMsg, 1)
	work := f.run.work
	go func() { res, _ := work().(GitOpResultMsg); out <- res }()
	waitForPid(t, r, ".git/hook.pid")

	level := f.m.Level()
	for _, key := range []string{"tab", "down", "up", "shift+tab"} {
		start := time.Now()
		var cmd tea.Cmd
		f.m, cmd = press(t, f.m, key)
		done := make(chan struct{})
		go func() { leafMsgs(cmd); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("the Cmd of %q waits for the hook", key)
		}
		if spent := time.Since(start); spent > 3*time.Second {
			t.Errorf("%q took %v", key, spent)
		}
		if key == "tab" && f.m.Level() == level {
			t.Error("tab did not change the level while the hook runs")
		}
		if !f.m.Running() {
			t.Fatalf("%q ended the commit", key)
		}
	}
	if help := f.m.GetHelpContent(); help.Title == "" {
		t.Error("the help is empty while a commit runs")
	}
	for _, d := range []time.Duration{0, 4 * time.Second} {
		clock.advance(d)
		if st := f.m.status(); !strings.Contains(st.Text, "esc stops it") && !strings.Contains(st.Text, "esc stops them") {
			t.Errorf("the line says %q while the hook runs", st.Text)
		}
	}
	if !f.m.WantsBlink() {
		t.Error("the router would not repaint the line")
	}
	if err := os.WriteFile(r.Path(".git", "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var res GitOpResultMsg
	select {
	case res = <-out:
	case <-time.After(30 * time.Second):
		t.Fatal("the commit did not end")
	}
	settleSeeing(t, f, res)
	if res.Outcome != OutcomeDone {
		t.Errorf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
}

// ── The panel after a stop ──────────────────────────────────────────────────────────────────────────────────

// A stop does not open the output of the hooks by itself (the user asked for it and is looking at the footer), and V keeps it.
func TestAStopDoesNotOpenTheHookOutputButKeepsItForV(t *testing.T) {
	linuxOnly(t)
	r := withHook(t, stagedOnly, "pre-commit", blockingHook(`echo "lint is running" >&2`))
	b := commitBlockedIn(t, r, ".git/hook-child.pid")
	b.pressEsc()
	res, seen := b.end()
	if res.Outcome != OutcomeCancelled {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if reqs := openRequests(seen); len(reqs) != 0 {
		t.Errorf("the view asked the router to open %d document(s) after a stop", len(reqs))
	}
	if !strings.Contains(res.Output, "lint is running") {
		t.Errorf("the output of the hook is not kept for V: %q", res.Output)
	}
	if !strings.Contains(footerBlock(b.f.m), hookOutputSaying) {
		t.Errorf("the footer does not say which key shows the output:\n%s", footerBlock(b.f.m))
	}
}

// ── The help (Rule 114) ─────────────────────────────────────────────────────────────────────────────────────

// The help no longer says a commit cannot be stopped: it says esc stops the commit and its hooks, that HEAD says whether the
// commit was made, that a hook gets no terminal and no input, and that a minute is a warning and not a stop.
func TestTheHelpSaysEscStopsACommitAndItsHooks(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	var body string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Committing" || s.Title == "Commit hooks" {
			body += s.Body + "\n"
		}
	}
	if body == "" {
		t.Fatal("the help has no section on committing")
	}
	for _, want := range []string{
		"esc stops the commit and its hooks",
		"HEAD says whether the commit was made",
		"no terminal and no input",
		"a minute",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the help (sections Committing and Commit hooks) does not say %q", want)
		}
	}
	for _, gone := range []string{"cannot be stopped once", "can't be interrupted"} {
		if strings.Contains(body, gone) {
			t.Errorf("the help still says %q: a commit can be stopped", gone)
		}
	}
}
