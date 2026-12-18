package gitview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-33a review. (1) The fingerprint of the hooks is compared IMMEDIATELY before git, after the reads a commit that named a hook
// makes (the digest of the index, the status, the stamps: several processes), not before them: a hook added or changed while
// those reads ran is not run unannounced. (7) A command of a commit that ended in a way the verdict does not read (the output
// cap, an error of the executor) is still judged by HEAD and its first parent: a commit that was made is said made.

// changedDuring wraps the read of the index so that the first time it is asked, `change` runs: the repository changes in the
// window the reads before git open. It returns a counter of the asks.
func changedDuring(f *flow, change func()) *atomic.Int32 {
	asked := &atomic.Int32{}
	read := f.m.reads.indexDigest
	f.m.reads.indexDigest = func(ctx context.Context, repo string) (gitread.IndexDigest, error) {
		if asked.Add(1) == 1 {
			change()
		}
		return read(ctx, repo)
	}
	return asked
}

func TestAHookChangedWhileTheReadsBeforeGitRunAreNotRun(t *testing.T) {
	skipNoSentinel(t)
	for name, change := range map[string]func(r *gitrepo.Repo, prog *gitrepo.Sentinel){
		"a hook replaced": func(r *gitrepo.Repo, prog *gitrepo.Sentinel) { r.WriteHook("pre-commit", prog.ScriptText()) },
		"a hook added":    func(r *gitrepo.Repo, prog *gitrepo.Sentinel) { r.WriteHook("post-commit", prog.ScriptText()) },
	} {
		t.Run(name, func(t *testing.T) {
			prog := gitrepo.NewSentinel(t)
			r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
			spies := countCommits(t)
			f := typed(t, r, "msg")
			commits := commitCount(r)
			asked := changedDuring(f, func() { change(r, prog) })
			hookRefusedBeforeGit(t, f, r, spies, prog, commits)
			if asked.Load() == 0 {
				t.Fatal("the read before git was never made: the change was never injected")
			}
		})
	}
}

// What the field named still runs when nothing changed during the reads: the second reading of the hooks refuses nothing.
func TestTheHooksAreReadAgainRightBeforeGitAndAnUnchangedOneRuns(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	r.WriteHook("pre-commit", prog.ScriptText())
	f := typed(t, r, "msg")
	var hookReads, digestAt atomic.Int32
	read := f.m.reads.commitHooks
	f.m.reads.commitHooks = func(ctx context.Context, repo string) (gitread.CommitHooks, error) {
		hookReads.Add(1)
		return read(ctx, repo)
	}
	digest := f.m.reads.indexDigest
	f.m.reads.indexDigest = func(ctx context.Context, repo string) (gitread.IndexDigest, error) {
		digestAt.Store(hookReads.Load())
		return digest(ctx, repo)
	}
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	res := f.result()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	prog.SentinelExists(t)
	if digestAt.Load() == 0 {
		t.Fatal("the index was read before the hooks were: the fingerprint check is not in front of it")
	}
	if n := hookReads.Load(); n != 2 {
		t.Errorf("the hooks were read %d time(s) in the Cmd, want 2: once for the refusals and once right before git, after the reads", n)
	}
}

// ── a command that ended in a way the verdict does not read ─────────────────────────────────────────────────

// endedWith runs the real commit, then reports the error given: what the executor says when a command that did its work still
// ended with it (the output cap, a descendant that held the pipes).
func endedWith(t *testing.T, err error) *commitSpies {
	t.Helper()
	spies := &commitSpies{}
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		spies.mu.Lock()
		spies.specs = append(spies.specs, s)
		spies.mu.Unlock()
		res, _ := old(ctx, s)
		return res, err
	}
	t.Cleanup(func() { commitRun = old })
	return spies
}

func TestACommitThatWasMadeIsSaidMadeWhateverErrorTheExecutorEndedWith(t *testing.T) {
	for name, err := range map[string]error{
		"the output cap":     gitexec.ErrOutputTooLarge,
		"an unknown failure": errors.New("gitexec: something else"),
	} {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, "post-commit", shHook("exit 0"))
			endedWith(t, err)
			before := commitCount(r)
			f, res := committed(t, r, "msg")
			if commitCount(r) != before+1 {
				t.Fatal("control: git made no commit")
			}
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v, refusal %+v: the commit exists and HEAD says so", res.Outcome, res.Refusal)
			}
			if !strings.Contains(f.g.footer, "Committed ") {
				t.Errorf("footer %q, want it to say the commit was made", f.g.footer)
			}
		})
	}
}

// A command that ended in an error and did NOT move HEAD is still a failure, said as before: HEAD decides, in both directions.
func TestACommandThatEndedInAnUnreadErrorAndMadeNoCommitIsAFailure(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
	stubCommit(t, gitexec.Result{}, gitexec.ErrOutputTooLarge)
	f, res := committed(t, r, "msg")
	if res.Outcome == OutcomeDone {
		t.Fatalf("outcome %v: nothing was committed", res.Outcome)
	}
	if strings.HasPrefix(f.g.footer, "Committed ") {
		t.Errorf("footer %q says a commit that does not exist", f.g.footer)
	}
}

// A post-commit that leaves a daemon holding the standard error: git exits 0, Run returns after its wait delay with the commit
// made, and the view says made.
func TestAPostCommitThatLeavesADaemonHoldingStderrDoesNotMakeTheCommitFailed(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the delay of the executor")
	}
	skipNoSentinel(t)
	r := withHook(t, stagedOnly, "post-commit", shHook("sh -c 'sleep 8' 2>&2 &\nexit 0"))
	before := commitCount(r)
	start := time.Now()
	f, res := committed(t, r, "msg")
	if commitCount(r) != before+1 {
		t.Fatal("control: git made no commit")
	}
	if res.Outcome != OutcomeDone || !strings.Contains(f.g.footer, "Committed ") {
		t.Errorf("outcome %v, footer %q, refusal %+v: the commit was made", res.Outcome, f.g.footer, res.Refusal)
	}
	if time.Since(start) > 7*time.Second {
		t.Errorf("the commit waited %v for the daemon", time.Since(start))
	}
}

// ── the trace of the hooks could not be read in full ────────────────────────────────────────────────────────

func TestAnIncompleteTraceOfTheHooksIsSaidInTheFooterOfAMadeCommit(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook("exit 0"))
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := old(ctx, s)
		res.HooksIncomplete = true
		return res, err
	}
	t.Cleanup(func() { commitRun = old })
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if !strings.Contains(f.g.footer, "Hook results may be incomplete") || !strings.Contains(f.g.footer, "Committed ") {
		t.Errorf("footer %q, want the notice in front of the success sentence", f.g.footer)
	}
	if !slices.ContainsFunc(res.Notices, func(r gitgraph.Refusal) bool { return r.Code == gitgraph.CodeCommitHooksIncomplete }) {
		t.Errorf("notices %+v", res.Notices)
	}
}

func TestACommitWithNoHookAnnouncedSaysNothingOfAnIncompleteTrace(t *testing.T) {
	r := stagedOnly(t)
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := old(ctx, s)
		res.HooksIncomplete = true // the executor says so when the file of the trace could not be opened
		return res, err
	}
	t.Cleanup(func() { commitRun = old })
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone || strings.Contains(f.g.footer, "incomplete") {
		t.Errorf("outcome %v, footer %q: there was no hook to be incomplete about", res.Outcome, f.g.footer)
	}
}

// ── what the verdict by HEAD takes and what it leaves to the executor's own sentences ───────────────────────

// failedBeforeGit runs a commit whose command answers (res, err) without running git, and returns the result of the write and
// how many times HEAD was read after the command was asked for.
func failedBeforeGit(t *testing.T, res gitexec.Result, err error) (GitOpResultMsg, int32) {
	t.Helper()
	r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
	f := typed(t, r, "msg")
	var after atomic.Int32
	var armed atomic.Bool
	head := f.m.reads.head
	f.m.reads.head = func(ctx context.Context, repo string) (gitread.HeadInfo, error) {
		if armed.Load() {
			after.Add(1)
		}
		return head(ctx, repo)
	}
	old := commitRun
	commitRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) {
		armed.Store(true)
		return res, err
	}
	t.Cleanup(func() { commitRun = old })
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	got := f.result()
	if !armed.Load() {
		t.Fatal("git was never asked to commit")
	}
	return got, after.Load()
}

// An error the executor raised BEFORE it started git (a refused Spec, a folder that is no longer the top of a repository, a git
// that is too old, unreadable or lacking a form) says nothing of HEAD: the verdict by HEAD is for a command that ran. Those
// keep the sentence the executor's error gets, and HEAD is read no more than for a refused Spec, which the verdict never took.
func TestAnErrorBeforeGitStartedKeepsItsClassifiedSentenceAndReadsNoHeadForIt(t *testing.T) {
	_, baseline := failedBeforeGit(t, gitexec.Result{}, errors.Join(gitexec.ErrInvalidSpec, errors.New("x")))
	for name, tc := range map[string]struct {
		res gitexec.Result
		err error
	}{
		"a refused Spec":         {gitexec.Result{}, errors.Join(gitexec.ErrInvalidSpec, errors.New("x"))},
		"a folder that moved":    {gitexec.Result{Processes: 1}, gitexec.ErrWrongRepository},
		"a git that is too old":  {gitexec.Result{}, gitexec.ErrGitTooOld{}},
		"a git nobody can read":  {gitexec.Result{}, gitexec.ErrGitVersionUnreadable},
		"a form this git lacks":  {gitexec.Result{}, gitexec.ErrUnsupportedByGit{}},
		"a configuration unread": {gitexec.Result{Processes: 1}, errors.New("gitexec: cannot read the configuration of the repository")},
	} {
		t.Run(name, func(t *testing.T) {
			res, after := failedBeforeGit(t, tc.res, tc.err)
			if res.Outcome != OutcomeFailed || res.Refusal.Code != "" {
				t.Errorf("outcome %v, refusal %+v, want a plain failure with the executor's own sentence", res.Outcome, res.Refusal)
			}
			if want := FailureDetail(tc.err); res.Detail != want {
				t.Errorf("detail %q, want %q", res.Detail, want)
			}
			if after != baseline {
				t.Errorf("HEAD was read %d time(s) after the command, %d for a refused Spec: the verdict by HEAD was taken", after, baseline)
			}
		})
	}
}

// A commit made although the executor ended with an error (the output cap, the pipes held by a daemon of a hook): what the hooks
// printed may have been cut, so the notice says the results may be incomplete.
func TestACommitMadeDespiteTheExecutorsErrorSaysTheHookResultsMayBeIncomplete(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook("exit 0"))
	endedWith(t, gitexec.ErrOutputTooLarge)
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if !strings.Contains(f.g.footer, "Hook results may be incomplete") || !strings.Contains(f.g.footer, "Committed ") {
		t.Errorf("footer %q, want the notice and the success sentence", f.g.footer)
	}
}

func TestACommitMadeWhileADaemonHeldTheOutputSaysTheHookResultsMayBeIncomplete(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the delay of the executor")
	}
	skipNoSentinel(t)
	r := withHook(t, stagedOnly, "post-commit", shHook("sh -c 'sleep 8' 2>&2 &\nexit 0"))
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone || !strings.Contains(f.g.footer, "Hook results may be incomplete") {
		t.Errorf("outcome %v, footer %q, want the notice: the output was read until the delay ended", res.Outcome, f.g.footer)
	}
}

// The journal says that the command ended with an error after the commit was made, by the class of the error and nothing a
// hook printed.
func TestTheJournalSaysTheClassOfTheErrorOfACommitThatWasMadeAndNothingAHookPrinted(t *testing.T) {
	const canary = "CANARY-OF-A-HOOK-7f3a"
	r := withHook(t, stagedOnly, "post-commit", shHook("echo "+canary+" >&2\nexit 0"))
	endedWith(t, gitexec.ErrOutputTooLarge)
	logged := captureLog(t)
	_, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	text := logged()
	if !strings.Contains(text, "commit was made") || !strings.Contains(text, FailureDetail(gitexec.ErrOutputTooLarge)) {
		t.Errorf("the journal says %q, want the class of the error and that the commit was made", text)
	}
	if strings.Contains(text, canary) {
		t.Errorf("the journal holds what a hook printed: %q", text)
	}
}
