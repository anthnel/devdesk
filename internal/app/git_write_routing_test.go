package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-11 (DEVDESK-915) at the router: a write of the git view is a run of the jobs registry, admitted
// against the registry itself, ended by its result whether or not the view is still there, and refused
// to MCP's cancel. The test-only action creates a branch with one WriteLocal command; no key starts it (F has its own test, git_fetch_test.go).

func branchWrite(name string, run func(ctx context.Context, repo string) (gitexec.Result, error)) gitview.Write {
	w := gitview.Write{
		Op: keymap.ActCreateBranch, Refs: []string{"refs/heads/" + name},
		Touched: gitview.RereadRefs, Done: "Created the branch",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			// the one shape of a creation the executor accepts (GG-28): the full hash HEAD is at, --no-track
			head, err := gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}})
			if err != nil {
				return head, err
			}
			return gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--no-track"},
				Revs: []string{name, strings.TrimSpace(head.Stdout)}})
		},
	}
	if run != nil {
		w.Run = run
	}
	return w
}

// writeBench is a router with the git view open on a real repository.
type writeBench struct {
	a *App
	r *gitrepo.Repo
}

func newWriteBench(t *testing.T) *writeBench {
	t.Helper()
	skip.OnWindows(t, "writes of the git view are greyed outside Linux and WSL2 (D211), and the tests run the real git")
	t.Cleanup(gitview.SwapPlatformForTest())
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	testutil.FastTimers(t, &animationBlinkInterval)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	r := gitrepo.New(t)
	a := router(t, &bareView{})
	a.currentContext = "default"
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	return &writeBench{a: a, r: r}
}

func (b *writeBench) view(t *testing.T) gitview.Model {
	t.Helper()
	v, ok := b.a.views[command.ViewGit].(gitview.Model)
	if !ok {
		t.Fatalf("the router holds %T as the git view", b.a.views[command.ViewGit])
	}
	return v
}

// start asks for a write through the view and returns what the key handler of a story would return.
func (b *writeBench) start(t *testing.T, w gitview.Write) tea.Cmd {
	t.Helper()
	next, cmd := gitview.StartWriteForTest(b.view(t), w)
	b.a.setView(command.ViewGit, next)
	return cmd
}

func (b *writeBench) writes() []jobs.Run {
	var out []jobs.Run
	for _, run := range b.a.jobs.Snapshot() {
		if run.Kind == jobs.KindGitWrite {
			out = append(out, run)
		}
	}
	return out
}

func (b *writeBench) held() []jobs.Active {
	return jobs.ActiveOn(b.a.jobs.Snapshot(), b.a.currentContext, b.r.Root)
}

func branchExists(r *gitrepo.Repo, name string) bool {
	return r.Try("rev-parse", "--verify", "--quiet", "refs/heads/"+name).Err == nil
}

// A write is registered when the router admits it, holds the repository while it runs, and is
// settled by its result, which the view takes second.
func TestAGitWriteIsARunOfTheRegistryFromStartToResult(t *testing.T) {
	b := newWriteBench(t)

	// the start message is admitted by the router; the Cmd it hands out has not run
	var work tea.Cmd
	for _, msg := range testutil.Msgs(b.start(t, branchWrite("topic", nil))) {
		start, ok := msg.(jobs.StartMsg)
		if !ok {
			continue
		}
		if start.Busy == nil {
			t.Error("the run is not exclusive: nothing stops a second one from being admitted")
		}
		_, cmd := b.a.Update(msg)
		work = cmd
	}
	runs := b.writes()
	if len(runs) != 1 || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning || runs[0].Context != "default" {
		t.Fatalf("runs = %+v", runs)
	}
	if len(b.held()) != 1 {
		t.Fatal("the registry does not hold the repository while the write runs")
	}
	if !b.view(t).Running() {
		t.Error("the view does not run the operation")
	}

	pump(t, b.a, work)

	if !branchExists(b.r, "topic") {
		t.Error("the write was not made")
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
}

// The registry is read when the router admits the run: the view's copy did not show the run `ws`
// started a moment ago, and the router, which holds the registry, refuses. Nothing is registered or
// started and the view says why.
func TestTheRouterRefusesAWriteOnARepositoryTheViewDidNotKnowWasHeld(t *testing.T) {
	b := newWriteBench(t)
	// a sync of `ws`, in the registry and not yet broadcast: the view's copy is older
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, "default", "x", b.r.Root))
	var ran bool
	w := branchWrite("topic", func(context.Context, string) (gitexec.Result, error) { ran = true; return gitexec.Result{}, nil })

	// the registry holds a running run, so the animation chain never settles: step by hand
	var busy []gitview.WriteBusyMsg
	for _, msg := range testutil.Msgs(b.start(t, w)) {
		start, ok := msg.(jobs.StartMsg)
		if !ok {
			continue
		}
		_, cmd := b.a.Update(start)
		for _, answer := range testutil.Msgs(cmd) {
			if refused, ok := answer.(gitview.WriteBusyMsg); ok {
				busy = append(busy, refused)
				b.a.Update(refused)
			}
		}
	}
	if len(busy) != 1 {
		t.Fatalf("the router answered %d refusal(s), want one", len(busy))
	}
	if ran || branchExists(b.r, "topic") {
		t.Fatal("a write started on a repository `ws` is syncing")
	}
	if len(b.writes()) != 0 {
		t.Errorf("the refused write was registered: %+v", b.writes())
	}
	if b.view(t).Running() {
		t.Error("the view still holds the place of a write the router refused")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
}

func gitFooter(v gitview.Model) string { return ansi.Strip(v.RenderFooter(160)) }

// A write whose view was dropped (a context switch, the view left, a saved configuration) is
// cancelled with the view, and its result, which no view takes, still settles the run: the repository
// is free, and a new view can write.
func TestAWriteWhoseViewWasDroppedStillEndsItsRunAtTheRouter(t *testing.T) {
	b := newWriteBench(t)
	started := make(chan struct{})
	var once sync.Once
	w := branchWrite("topic", func(ctx context.Context, repo string) (gitexec.Result, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return gitexec.Result{}, ctx.Err()
	})
	var work tea.Cmd
	for _, msg := range testutil.Msgs(b.start(t, w)) {
		if start, ok := msg.(jobs.StartMsg); ok {
			_, work = b.a.Update(start)
		}
	}
	answer := make(chan tea.Msg, 1)
	go func() {
		for _, msg := range testutil.Msgs(work) {
			if _, ok := msg.(gitview.GitOpResultMsg); ok {
				answer <- msg
			}
		}
	}()
	<-started
	if len(b.held()) != 1 {
		t.Fatal("the write does not hold the repository")
	}

	b.a.dropGitView()
	if run := b.writes()[0]; !run.Cancelled() || run.Finished() {
		t.Errorf("dropping the view left the run cancelled=%v finished=%v: `:jobs` and MCP must read it stopping", run.Cancelled(), run.Finished())
	}
	var result tea.Msg
	select {
	case result = <-answer:
	case <-time.After(30 * time.Second):
		t.Fatal("the write was not ended with its view")
	}
	if len(b.held()) != 1 {
		t.Fatal("the repository was freed before the result came")
	}
	if _, cmd := b.a.Update(result); cmd == nil {
		// the registry changed: its broadcast is the Cmd
		t.Log("no broadcast")
	}
	if len(b.held()) != 0 {
		t.Errorf("the result of a write whose view is gone did not free the repository: %+v", b.held())
	}
	runs := b.writes()
	if len(runs) != 1 || !runs[0].Finished() || runs[0].State() != jobs.RunCancelled {
		t.Errorf("runs = %+v, want one cancelled run, not a done one", runs)
	}
	if _, held := b.a.views[command.ViewGit]; held {
		t.Error("the result brought the dropped view back")
	}
}

// A write that cannot be stopped (a switch once git started) is not marked as asked to stop when its view is
// dropped: the run keeps reading running, and its real result settles it as done.
func TestDroppingTheViewDoesNotMarkAnUninterruptibleWrite(t *testing.T) {
	b := newWriteBench(t)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w := branchWrite("topic", func(ctx context.Context, repo string) (gitexec.Result, error) {
		once.Do(func() { close(started) })
		<-release
		return gitexec.Result{}, nil
	})
	w.Uninterruptible = true
	var work tea.Cmd
	for _, msg := range testutil.Msgs(b.start(t, w)) {
		if start, ok := msg.(jobs.StartMsg); ok {
			_, work = b.a.Update(start)
		}
	}
	answer := make(chan tea.Msg, 1)
	go func() {
		for _, msg := range testutil.Msgs(work) {
			if _, ok := msg.(gitview.GitOpResultMsg); ok {
				answer <- msg
			}
		}
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the write never started")
	}
	b.a.dropGitView()
	if run := b.writes()[0]; run.Cancelled() || run.Finished() {
		t.Errorf("the run of a write that cannot be stopped was marked: cancelled=%v finished=%v", run.Cancelled(), run.Finished())
	}
	close(release)
	var result tea.Msg
	select {
	case result = <-answer:
	case <-time.After(30 * time.Second):
		t.Fatal("the write did not end")
	}
	b.a.Update(result)
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 {
		t.Error("the repository is still held")
	}
}

// esc asks the registry to mark the run, and `:jobs` and MCP cannot stop a write that started.
func TestMCPCannotStopAGitWriteThatHasStarted(t *testing.T) {
	a := router(t, &bareView{})
	id := a.jobs.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "default", "app", "/home/dev/app"))

	reply := make(chan error, 1)
	a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

	err := <-reply
	want := "job " + itoa(int(id)) + " is a git write that has started: it cannot be stopped from here — stop it with esc in the git view in DevDesk"
	if err == nil || err.Error() != want {
		t.Fatalf("the answer is %v, want the error %q", err, want)
	}
	if run := a.jobs.Snapshot()[0]; run.Cancelled() || run.Items[0].State != jobs.ItemRunning {
		t.Errorf("a refused cancel changed the registry: cancelled=%v item=%q", run.Cancelled(), run.Items[0].State)
	}
}

func TestTheMarkOfEscMakesTheRunReadStopping(t *testing.T) {
	a := router(t, &bareView{})
	a.jobs.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "default", "app", "/home/dev/app"))

	_, cmd := a.Update(jobs.CancelTargetMsg{Kind: jobs.KindGitWrite, Target: "/home/dev/app"})
	_ = cmd
	run := a.jobs.Snapshot()[0]
	if !run.Cancelled() || run.Finished() || run.Stoppable() {
		t.Errorf("cancelled %v finished %v stoppable %v: the run must read stopping", run.Cancelled(), run.Finished(), run.Stoppable())
	}
	// a mark on a run that is not there, or has settled, is nothing
	if _, c := a.Update(jobs.CancelTargetMsg{Kind: jobs.KindGitWrite, Target: "/elsewhere"}); c != nil {
		t.Error("a mark on no run broadcast a change")
	}
}

// The end of a write is the end of its run: it is applied to the registry whichever view is on
// screen, the way the end of a cluster operation is.
func TestTheResultOfAGitWriteReachesTheRegistryWhateverViewIsOnScreen(t *testing.T) {
	a := router(t, &bareView{})
	repo := "/home/dev/app"
	a.jobs.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "default", "app", repo))
	if a.currentView == command.ViewGit {
		t.Fatal("setup: the git view is on screen")
	}

	a.Update(gitview.OpDone(7, repo, keymap.ActCreateBranch, "Created the branch", "", gitview.Snapshot{}))

	if run := a.jobs.Snapshot()[0]; !run.Finished() || run.State() != jobs.RunDone {
		t.Errorf("the run is %q after its result", run.State())
	}
}

// ── The reverse: a run is refused on a repository a git write holds ─────────

const heldReason = "An operation is already running on this repository"

// A sync, a scan or any other run asked for on a repository an exclusive run holds is refused by the
// router that admits runs: nothing is registered, none of its work starts, and a key press hears it in
// the footer. The registry is read against every context.
func TestARunIsRefusedOnARepositoryAGitWriteHolds(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(repo string) jobs.Run
	}{
		{"a sync", func(repo string) jobs.Run { return jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "", "x", repo) }},
		{"a scan of several", func(repo string) jobs.Run {
			return jobs.NewRun(jobs.KindScan, command.ViewSecurity, "", "x", "/elsewhere/a", repo)
		}},
		{"a delete", func(repo string) jobs.Run {
			return jobs.NewImmediateRun(jobs.KindDelete, command.ViewWorkspaces, "", "x", repo)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fastTimers(t)
			a := router(t, &bareView{})
			repo := "/home/dev/app"
			// stamped with a context that is not the current one: the repository is one resource
			a.jobs.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "another-context", "app", repo))
			ran := false
			cut := false
			start := jobs.StartMsg{Run: tc.run(repo), Cancel: func() { cut = true },
				Work: func(string) tea.Cmd { ran = true; return nil }}

			_, cmd := a.Update(start)

			if ran {
				t.Error("the work of a refused run started")
			}
			if !cut {
				t.Error("the function that stops the pipeline of a refused run was not called")
			}
			if runs := a.jobs.Snapshot(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite {
				t.Errorf("a refused run was registered: %+v", runs)
			}
			posted := false
			for _, msg := range answeredMsgs(t, cmd) {
				if p, ok := msg.(components.PostFooterMsg); ok && p.Level == components.LevelWarning && p.Text == heldReason {
					posted = true
				}
			}
			if !posted {
				t.Errorf("the refusal was not said in the footer at Warn: %v", answeredMsgs(t, cmd))
			}
		})
	}
}

// An MCP call that would start the run is answered with the refusal, and starts nothing.
func TestAnMCPRunIsRefusedOnARepositoryAGitWriteHolds(t *testing.T) {
	fastTimers(t)
	a := router(t, &bareView{})
	repo := "/home/dev/app"
	a.jobs.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "default", "app", repo))
	reply := make(chan mcpStartReply, 1)
	a.pendingInvocations = map[invocationID]chan mcpStartReply{"7": reply}
	ran := false

	a.Update(jobs.StartMsg{Run: jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "", "x", repo), Invocation: "7",
		Work: func(string) tea.Cmd { ran = true; return nil }})

	got := <-reply
	if got.err == nil || got.err.Error() != heldReason || got.id != 0 {
		t.Errorf("the call was answered %+v, want the refusal %q", got, heldReason)
	}
	if ran || len(a.jobs.Snapshot()) != 1 {
		t.Error("a refused call started work or registered a run")
	}
}

// Once the write has ended the repository is free again, and a run on another repository was never held.
func TestARunIsAdmittedOnceTheGitWriteEndedOrOnAnotherRepository(t *testing.T) {
	fastTimers(t)
	a := router(t, &bareView{})
	a.jobs.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "default", "app", "/home/dev/app"))
	ran := 0
	work := func(string) tea.Cmd { ran++; return nil }

	a.Update(jobs.StartMsg{Run: jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "", "x", "/home/dev/other"), Work: work})
	a.jobs.Apply(jobs.Transition{Kind: jobs.KindGitWrite, Target: "/home/dev/app", State: jobs.ItemDone})
	a.Update(jobs.StartMsg{Run: jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "", "x", "/home/dev/app"), Work: work})

	if ran != 2 {
		t.Errorf("%d of the 2 admissible runs started", ran)
	}
}

// Two writes: the router refuses the second whichever context stamped the first (the view's own check
// reads the same registry).
func TestAGitWriteIsRefusedOnARepositoryAnotherContextHolds(t *testing.T) {
	fastTimers(t)
	a := router(t, &bareView{})
	repo := "/home/dev/app"
	a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, "another-context", "x", repo))
	ran, busy := false, false
	_, cmd := a.Update(jobs.StartMsg{Run: jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "", "app", repo),
		Work: func(string) tea.Cmd { ran = true; return nil },
		Busy: func() tea.Msg { busy = true; return nil }})
	answeredMsgs(t, cmd)
	if ran || !busy {
		t.Errorf("work started %v, busy answered %v: the write must be refused with the answer of the view", ran, busy)
	}
	if len(a.jobs.Snapshot()) != 1 {
		t.Error("a refused write was registered")
	}
}

// fastTimers shortens the animation and the footer timers a router test would otherwise wait for.
func fastTimers(t *testing.T) {
	t.Helper()
	testutil.FastTimers(t, &animationBlinkInterval)
	testutil.FastTimers(t, &components.FooterMsgDuration)
}

// answeredMsgs is testutil.Msgs that fails the test instead of waiting for a Cmd that never answers: a run
// that is admitted when it must not be starts the animation chain, which does not end.
func answeredMsgs(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	out := make(chan []tea.Msg, 1)
	go func() { out <- testutil.Msgs(cmd) }()
	select {
	case msgs := <-out:
		return msgs
	case <-time.After(10 * time.Second):
		t.Fatal("a Cmd did not answer: the run was admitted and its animation chain started, so it was not refused")
		return nil
	}
}
