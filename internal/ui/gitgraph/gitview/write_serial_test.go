package gitview

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-11 (DEVDESK-915): the registry is the only lock. A write of the view is a run of kind git-write on
// the path of the repository, and `ws` reads the same registry for its own rows; a second write of the view,
// a sync or a scan on the same repository is refused with the same sentence, another repository is not, and
// the end of the write, however it ended, frees the repository.

// gated is a write whose commands wait for the test: started says they began, release lets them end with
// the answer given.
type gated struct {
	Write
	started chan struct{}
	release chan struct{}
}

func gate(w Write) *gated {
	g := &gated{Write: w, started: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	inner := w.Run
	g.Run = func(ctx context.Context, repo string) (gitexec.Result, error) {
		once.Do(func() { close(g.started) })
		select {
		case <-g.release:
			return inner(ctx, repo)
		case <-ctx.Done():
			return gitexec.Result{}, ctx.Err()
		}
	}
	return g
}

// inBackground runs the write's Cmd the way the runtime does, in a goroutine of its own, and returns
// what it will answer.
func inBackground(f *inflight) <-chan GitOpResultMsg {
	out := make(chan GitOpResultMsg, 1)
	go func() { out <- f.work().(GitOpResultMsg) }()
	return out
}

func wait[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// ── GG-11, criteria 2 and 3: what is refused while the repository is held ───

func TestASecondWriteOfTheViewIsRefusedWhileTheFirstRuns(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	first := gate(branchWrite("one"))
	m, f, _ := g.begin(m, first.Write)
	if f == nil {
		t.Fatalf("the first write did not start: %q", footerNow(m))
	}
	done := inBackground(f)
	<-first.started

	second := count(branchWrite("two"))
	m, f2, _ := g.begin(m, second.Write)
	if f2 != nil {
		t.Fatal("a second write started while the first runs")
	}
	if got := footerNow(m); got != sentenceBusy || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q at %v, want the Warn %q", got, m.footer.Level(), sentenceBusy)
	}
	if second.calls.Load() != 0 || len(g.reg.Snapshot()) != 1 {
		t.Errorf("the refused write left a trace: %d call(s), %d run(s)", second.calls.Load(), len(g.reg.Snapshot()))
	}

	close(first.release)
	res := wait(t, done, "the first write")
	m = g.settle(m, res)
	if res.Outcome != OutcomeDone || !branchExists(r, "one") || branchExists(r, "two") {
		t.Errorf("first = %v, one exists %v, two exists %v", res.Outcome, branchExists(r, "one"), branchExists(r, "two"))
	}
	// and now the place is free
	if _, res := g.run(m, branchWrite("two")); res.Outcome != OutcomeDone {
		t.Errorf("the next write after the first ended: %v %q", res.Outcome, res.Detail)
	}
}

// A run of another view, of any kind, holds the repository: `ws`'s sync, a delete, a scan, and a
// git write another view of the same repository made. The sentence is the one `ws` says.
func TestARunOfAnotherViewHoldsTheRepository(t *testing.T) {
	for _, kind := range []jobs.Kind{jobs.KindSync, jobs.KindScan, jobs.KindDelete, jobs.KindGitWrite} {
		t.Run(string(kind), func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			g := newRig(t)
			m, id := g.holder(m, kind, r.Root)
			w := count(branchWrite("topic"))

			m, f, busy := g.begin(m, w.Write)

			if f != nil || m.Running() {
				t.Fatal("a write started on a repository another run holds")
			}
			if busy != nil {
				t.Error("the view asked the router: its own copy of the registry shows the run that holds the repository, and the refusal is made in Update")
			}
			if got := footerNow(m); got != sentenceBusy || m.footer.Level() != components.LevelWarning {
				t.Errorf("footer = %q at %v, want the Warn %q", got, m.footer.Level(), sentenceBusy)
			}
			if w.calls.Load() != 0 || branchExists(r, "topic") {
				t.Error("the commands of the write ran")
			}
			// and the other run is as it was: the refusal registered nothing and ended nothing
			if got := jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root); len(got) != 1 || got[0].RunID != id {
				t.Errorf("the registry holds %+v, want only the holder", got)
			}
		})
	}
}

// A queued run holds it too: `ws` queues the repositories of a batch.
func TestAQueuedRunHoldsTheRepository(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	g.reg.Start(jobs.NewRun(jobs.KindSync, "ws", testContext, "batch", "/elsewhere/a", r.Root))
	m = g.broadcast(m)
	if _, f, _ := g.begin(m, branchWrite("topic")); f != nil {
		t.Fatal("a write started on a repository a queued sync holds")
	}
}

// Another repository is not held; the same repository is, whatever the context that started the run
// on it: a repository is one resource of the disk.
func TestAnotherRepositoryIsNotHeldButTheSameOneIsInEveryContext(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, "/somewhere/else")
	if _, res := g.run(m, branchWrite("topic")); res.Outcome != OutcomeDone {
		t.Fatalf("outcome = %v: a run on another repository held this one", res.Outcome)
	}

	other := newRepo(t)
	m = openedWritable(t, other.Root)
	g = newRig(t)
	g.reg.Start(jobs.NewImmediateRun(jobs.KindSync, "ws", "another-context", "x", other.Root))
	m = g.broadcast(m)
	w := count(branchWrite("topic"))
	m, f, busy := g.begin(m, w.Write)
	if f != nil || busy != nil || w.calls.Load() != 0 {
		t.Fatalf("a write started on a repository a run of another context holds (in flight %v, busy %v)", f != nil, busy)
	}
	if got := footerNow(m); got != sentenceBusy {
		t.Errorf("footer = %q", got)
	}
}

// The reads stay possible while the repository is held: the registry gates the writes, not the view.
func TestTheReadsStayPossibleWhileARunHoldsTheRepository(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)

	m, cmd := press(t, m, "ctrl+r")
	if !m.reading() {
		t.Fatal("ctrl+r did not read while `ws` syncs the repository")
	}
	m = drive(t, m, cmd)
	if len(m.graph.Items()) == 0 {
		t.Error("the graph was not read")
	}
	// and the files of a commit (a read, which starts a diff) open
	m, cmd = press(t, m, "enter")
	m = drive(t, m, cmd)
	if m.files == nil {
		t.Error("the files of a commit did not open while a run held the repository")
	}
}

// ── The router is the authority ──────────────────────────────────────────────

// The view asked from a copy of the registry that did not show the other run yet: the router, which
// admits the run, finds it, registers nothing, starts nothing and says so; the view frees its place.
func TestTheRouterRefusesAWriteThatTheViewsCopyDidNotKnowWasHeld(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	g.reg.Start(jobs.NewImmediateRun(jobs.KindSync, "ws", testContext, "x", r.Root)) // not broadcast
	w := count(branchWrite("topic"))

	m, f, busy := g.begin(m, w.Write)

	if f != nil || busy == nil {
		t.Fatalf("the router admitted a write on a held repository (in flight %v, busy %v)", f != nil, busy)
	}
	if _, ok := busy.(WriteBusyMsg); !ok {
		t.Fatalf("the answer is %T, not a WriteBusyMsg", busy)
	}
	if m.Running() {
		t.Error("the place of a write the router refused is still held")
	}
	if got := footerNow(m); got != sentenceBusy || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q at %v", got, m.footer.Level())
	}
	if w.calls.Load() != 0 || len(g.reg.Snapshot()) != 1 {
		t.Errorf("the refused write left a trace: %d call(s), %d run(s)", w.calls.Load(), len(g.reg.Snapshot()))
	}
}

// An answer that is not for the operation that holds the place is dropped, as a result is.
func TestABusyAnswerOfAnotherOperationIsDropped(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	m, gen := began(t, m, keymap.ActStage)
	for name, msg := range map[string]WriteBusyMsg{
		"another number":     {Gen: gen + 1, Repo: m.Repo()},
		"no number":          {Gen: 0, Repo: m.Repo()},
		"another repository": {Gen: gen, Repo: "/elsewhere"},
	} {
		t.Run(name, func(t *testing.T) {
			next, _ := feed(t, m, msg)
			if !next.Running() {
				t.Error("an answer that was not for this operation freed the place")
			}
		})
	}
}

// ── GG-11, criterion 4: every end frees the repository ───────────────────────

func TestEveryEndOfAWriteFreesTheRepository(t *testing.T) {
	cases := map[string]func(t *testing.T, r *gitrepo.Repo) (Write, func()){
		"done": func(t *testing.T, r *gitrepo.Repo) (Write, func()) { return branchWrite("topic"), func() {} },
		"git failed": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			w := branchWrite("main") // exists already
			return w, func() {}
		},
		"refused: the repository changed": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			return branchWrite("topic"), func() { r.WriteFile("new.txt", "x\n") }
		},
		"refused: a lock": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			return branchWrite("topic"), func() { lockAt(t, r, "HEAD.lock") }
		},
		"refused: a check that failed": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			return branchWrite("topic"), func() {}
		},
		"a command that panics": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			w := branchWrite("topic")
			w.Run = func(context.Context, string) (gitexec.Result, error) { panic("the story's command") }
			return w, func() {}
		},
		"a command that is cancelled": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			w := branchWrite("topic")
			w.Run = func(context.Context, string) (gitexec.Result, error) { return gitexec.Result{}, context.Canceled }
			return w, func() {}
		},
		"a command that times out": func(t *testing.T, r *gitrepo.Repo) (Write, func()) {
			w := branchWrite("topic")
			w.Run = func(context.Context, string) (gitexec.Result, error) { return gitexec.Result{}, gitexec.ErrTimeout }
			return w, func() {}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			g := newRig(t)
			if name == "refused: a check that failed" {
				m.reads.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
					return gitread.Status{}, errors.New("boom")
				}
			}
			w, change := build(t, r)
			change()
			m, f, _ := g.begin(m, w)
			if f == nil {
				t.Fatalf("the write did not start: %q", footerNow(m))
			}
			m, res := f.finish(m)

			if m.Running() {
				t.Errorf("a write that ended (%v) still holds the place of the view", res.Outcome)
			}
			if got := jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root); len(got) != 0 {
				t.Errorf("a write that ended (%v) still holds the repository: %+v", res.Outcome, got)
			}
			runs := g.reg.Snapshot()
			if len(runs) != 1 || !runs[0].Finished() {
				t.Errorf("the run is not settled: %+v", runs)
			}
			// the next write is not held by what happened to this one
			m.reads = linux(m).reads
			m, next := g.run(m, branchWrite("after"))
			if next.Outcome != OutcomeDone && next.Outcome != OutcomeRefused {
				t.Errorf("the write after it: %v %q", next.Outcome, next.Detail)
			}
			if footerNow(m) == sentenceBusy {
				t.Error("the next write was refused as held")
			}
		})
	}
}

// What the registry says of each outcome: done, skipped for a refusal and a cancellation, failed with a
// fixed sentence.
func TestTheResultTellsTheRegistryHowTheWriteEnded(t *testing.T) {
	repo := "/home/dev/app"
	refused := OpRefused(1, repo, keymap.ActStage, gitgraph.ReasonRepositoryChanged)
	for name, tc := range map[string]struct {
		msg    GitOpResultMsg
		state  jobs.ItemState
		detail string
	}{
		"done":      {OpDone(1, repo, keymap.ActStage, "Staged", "", Snapshot{}), jobs.ItemDone, ""},
		"refused":   {refused, jobs.ItemSkipped, gitgraph.ReasonRepositoryChanged.Text},
		"cancelled": {ResultOf(1, repo, keymap.ActStage, gitexec.Result{}, context.Canceled, "x", 0), jobs.ItemSkipped, jobs.CancelledDetail},
		"failed": {ResultOf(1, repo, keymap.ActStage, gitexec.Result{}, &gitexec.ExitError{Sub: "add", Code: 128, Detail: "fatal: secret"},
			"x", 0), jobs.ItemFailed, detailGitFailed},
		"failed on a lock": {GitOpResultMsg{Gen: 1, Repo: repo, Op: keymap.ActStage, Outcome: OutcomeFailed,
			Refusal: gitgraph.LockHeld("index.lock"), Detail: gitgraph.LockHeld("index.lock").Text}, jobs.ItemFailed,
			"Another git process is running in this repository (index.lock)"},
	} {
		t.Run(name, func(t *testing.T) {
			var _ jobs.Reporter = tc.msg
			got := tc.msg.Transition()
			if got.Kind != jobs.KindGitWrite || got.Target != repo || got.State != tc.state || got.Detail != tc.detail {
				t.Errorf("Transition = %+v, want %s %q on %s", got, tc.state, tc.detail, repo)
			}
		})
	}
	// a refusal that is not the registry's is not carried to it
	forged := GitOpResultMsg{Repo: repo, Outcome: OutcomeRefused, Refusal: gitgraph.Refusal{Code: "x", Text: "run rm -rf"}}
	if got := forged.Transition().Detail; got != "Not done" {
		t.Errorf("a forged refusal reached the registry as %q", got)
	}
}

// ── esc: Cancelling..., and the registry reads stopping then cancelled ──────

func TestEscStopsTheWriteAndTheRegistryReadsStoppingThenCancelled(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	w := gate(branchWrite("topic"))
	m, f, _ := g.begin(m, w.Write)
	done := inBackground(f)
	<-w.started

	m, cmd := press(t, m, "esc")
	if got := footerNow(m); got != noteCancelling {
		t.Fatalf("footer = %q", got)
	}
	var marks []jobs.CancelTargetMsg
	for _, msg := range testutil.Msgs(cmd) {
		if c, ok := msg.(jobs.CancelTargetMsg); ok {
			marks = append(marks, c)
		}
	}
	if len(marks) != 1 || marks[0].Kind != jobs.KindGitWrite || marks[0].Target != r.Root {
		t.Fatalf("esc asked the registry %+v, want one mark on the git write of the repository", marks)
	}
	// asking again says the same and marks nothing more
	if _, again := press(t, m, "esc"); len(onlyOf[jobs.CancelTargetMsg](testutil.Msgs(again))) != 0 {
		t.Error("a second esc marked the run again")
	}

	// the router's half: the run reads stopping, and the key of :jobs stays greyed
	id, ok := g.reg.FindItem(jobs.KindGitWrite, r.Root)
	if !ok || !g.reg.Cancel(id) {
		t.Fatal("the registry did not take the mark")
	}
	m = g.broadcast(m)
	run := g.reg.Snapshot()[0]
	if !run.Cancelled() || run.Finished() || run.Stoppable() {
		t.Errorf("run cancelled %v finished %v stoppable %v: it must read stopping", run.Cancelled(), run.Finished(), run.Stoppable())
	}
	if _, f2, _ := g.begin(m, branchWrite("two")); f2 != nil {
		t.Error("a second write started while the first was stopping")
	}

	res := wait(t, done, "the stopped write")
	m = g.settle(m, res)
	if res.Outcome != OutcomeCancelled {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	if end := g.reg.Snapshot()[0]; end.State() != jobs.RunCancelled || !end.Finished() {
		t.Errorf("the run is %q after the result", end.State())
	}
	if m.Running() || len(jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root)) != 0 {
		t.Error("a cancelled write still holds the place or the repository")
	}
	if branchExists(r, "topic") {
		t.Error("the stopped write was made")
	}
}

func onlyOf[T tea.Msg](msgs []tea.Msg) []T {
	var out []T
	for _, m := range msgs {
		if v, ok := m.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

// A view dropped while its write runs: the router calls Cancel on it, and the result, which the
// registry takes first and the dropped view never sees, still frees the repository.
func TestAWriteWhoseViewWasDroppedStillFreesTheRepository(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	w := gate(branchWrite("topic"))
	m, f, _ := g.begin(m, w.Write)
	done := inBackground(f)
	<-w.started

	m.Cancel() // dropGitView
	res := wait(t, done, "the write of the dropped view")
	if res.Outcome != OutcomeCancelled {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	// the registry only: the view is gone
	if got := jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root); len(got) != 1 {
		t.Fatalf("the registry freed the repository before the result: %+v", got)
	}
	g.reg.Apply(res.Transition())
	if got := jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root); len(got) != 0 {
		t.Errorf("the result did not free the repository: %+v", got)
	}
	// a view built again on the repository can write
	fresh := openedWritable(t, r.Root)
	fresh = g.broadcast(fresh)
	if _, res := g.run(fresh, branchWrite("again")); res.Outcome != OutcomeDone {
		t.Errorf("the write of the new view: %v", res.Outcome)
	}
}

// ── GG-10, criterion 4: a refresh takes no lock and waits for none ──────────

func TestARefreshReadsWhileEveryLockIsHeld(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("scratch.txt", "x\n")
	locks := []string{lockAt(t, r, "index.lock"), lockAt(t, r, "HEAD.lock"), lockAt(t, r, "refs/heads/x.lock"),
		lockAt(t, r, "packed-refs.lock"), lockAt(t, r, "shallow.lock"), lockAt(t, r, "config.lock")}
	finished := make(chan *Model, 1)
	go func() {
		// the opening, a ctrl+r, and the return of the terminal's focus: every refresh of the view
		m := opened(t, r.Root)
		m = pressed(t, m, "ctrl+r")
		m, cmd := feed(t, m, shared.TerminalFocusMsg{Focused: true, Resume: true})
		got := drive(t, m, cmd)
		finished <- &got
	}()
	var m Model
	select {
	case p := <-finished:
		m = *p
	case <-time.After(60 * time.Second):
		t.Fatal("a refresh waited for a lock")
	}
	if len(m.graph.Items()) == 0 || len(m.changes.Items()) == 0 || len(m.branches.Items()) == 0 {
		t.Errorf("the tables were not filled: %d commits, %d changes, %d refs", len(m.graph.Items()), len(m.changes.Items()), len(m.branches.Items()))
	}
	for i := range m.levelFail {
		if m.levelFail[i] != nil {
			t.Errorf("level %d failed: %+v", i, m.levelFail[i])
		}
	}
	if m.repoFail != nil || m.Stale() {
		t.Errorf("the repository failed (%v) or is stale (%v)", m.repoFail, m.Stale())
	}
	for _, p := range locks {
		if !fileExists(p) {
			t.Errorf("a refresh removed %s", p)
		}
	}
}

// ── GG-10, criterion 4: an unreadable status shows the last known state ─────

func TestAnUnreadableStatusKeepsTheLastKnownStateAndSaysSo(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("scratch.txt", "x\n")
	m := opened(t, r.Root)
	m.level = keymap.GitChanges
	rows := len(m.changes.Items())
	if rows == 0 || m.Stale() {
		t.Fatalf("setup: %d change(s), stale %v", rows, m.Stale())
	}

	good := m.reads.status
	m.reads.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
		return gitread.Status{}, errors.New("boom")
	}
	m = pressed(t, m, "ctrl+r")

	if got := len(m.changes.Items()); got != rows {
		t.Errorf("the table holds %d row(s) after a status that could not be read, want the last known %d", got, rows)
	}
	if !m.Stale() {
		t.Error("the level is not marked stale")
	}
	st := m.status()
	if st.Level != components.LevelError || !strings.HasPrefix(st.Text, noteStale) {
		t.Errorf("status = %+v, want the Error that begins %q", st, noteStale)
	}
	if !containsAll(footerText(m), "last known state", "Cannot read this repository") {
		t.Errorf("footer = %q", footerText(m))
	}

	// what is read again is not stale any more
	m.reads.status = good
	m = pressed(t, m, "ctrl+r")
	if m.Stale() || len(m.changes.Items()) != rows {
		t.Errorf("after a good read: stale %v, %d row(s)", m.Stale(), len(m.changes.Items()))
	}
}

// A level that never had rows is not stale: it says why it could not be read, and shows nothing as if
// it were a state.
func TestALevelThatNeverHadRowsIsNotStale(t *testing.T) {
	r := newRepo(t)
	isolate(t)
	m := sized(New(r.Root))
	m.reads.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
		return gitread.Status{}, errors.New("boom")
	}
	m = drive(t, m, m.Init())
	m.level = keymap.GitChanges
	if m.Stale() || len(m.changes.Items()) != 0 {
		t.Errorf("stale %v with %d row(s)", m.Stale(), len(m.changes.Items()))
	}
	if st := m.status(); st.Level != components.LevelError || !containsAll(st.Text, "Cannot read this repository") || containsAll(st.Text, noteStale) {
		t.Errorf("status = %+v", st)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

// A filter that hides every row does not make a level empty: stale is about the rows that were loaded
// (what the view holds), not the ones the filter lets through.
func TestAFilterThatHidesEveryRowDoesNotHideThatTheLevelIsStale(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("scratch.txt", "x\n")
	m := opened(t, r.Root)
	m.level = keymap.GitChanges
	rows := len(m.changes.Items())
	if rows == 0 {
		t.Fatal("setup: no change")
	}
	m, _ = press(t, m, "/")
	for _, msg := range testutil.Type("zzzzzzzz") {
		m, _ = feed(t, m, msg)
	}
	m, _ = press(t, m, "enter")
	if len(m.changes.Visible()) != 0 {
		t.Fatalf("the filter kept %d rows", len(m.changes.Visible()))
	}

	m.reads.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
		return gitread.Status{}, errors.New("boom")
	}
	m = pressed(t, m, "ctrl+r")

	if len(m.changes.Items()) != rows || !m.Stale() {
		t.Errorf("%d row(s) held, stale %v: the filter hid the last known state", len(m.changes.Items()), m.Stale())
	}
	if st := m.status(); !strings.HasPrefix(st.Text, noteStale) {
		t.Errorf("status = %q", st.Text)
	}
}
