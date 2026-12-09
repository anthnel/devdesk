package gitview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-29b (DEVDESK-1006): what Delete does. The write goes through the frozen list in name order, once, with deleteOne and
// the judge of the prune, one `git branch --delete --end-of-options <name>` per branch under a context nothing cancels,
// and says what it did in one bilan (gitgraph.PruneSummary at gitgraph.PruneLevel). The outcome of a lot is always
// OutcomeDone: the run of the registry is done, and the sentence carries what could not be. The classification of what
// each branch came to (the contract of pruneOutcome):
//
//	deleted                                  → PruneDeleted (MovedAfter when git printed another tip than the frozen one; Warn)
//	`branch-not-found`                       → PruneGone
//	`repository-changed` (the tip moved)     → PruneMoved
//	`branch-elsewhere`                       → PruneRefused, PruneElsewhere
//	`branch-not-merged`, `branch-delete-unmerged` → PruneRefused, PruneNotMerged
//	`branch-not-in-upstream`, `branch-unpushed`   → PruneRefused, PruneNotPushed
//	the lock of the branch's own reference (`refs/heads/<name>.lock`, gitlock.InText) → PruneRefused, PruneLocked, and the lot goes on
//	any other lock (packed-refs.lock, HEAD.lock...)  → PruneRefused, PruneLocked for that branch, the lot STOPS and the rest is PruneNotProcessed
//	anything else (check-failed, branch-not-deleted, a signal, a time limit)        → PruneRefused, PruneOther
//
// The journal (never the footer): `INFO [ui/gitgraph] prune: deleted <name> (was <full hash>)` per branch (the name drawable),
// `WARN [ui/gitgraph] prune: <name> not deleted: <git's words, drawable>` per refusal.

// wrapDeleteRun replaces the one start of git of the deletion with a function that may stand in for it: call is the number of
// the start, from 1, and real runs the command as it would have run.
func wrapDeleteRun(t *testing.T, fn func(call int, s gitexec.Spec, real func() (gitexec.Result, error)) (gitexec.Result, error)) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	old := deleteRun
	deleteRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		call := int(n.Add(1))
		return fn(call, s, func() (gitexec.Result, error) { return old(ctx, s) })
	}
	t.Cleanup(func() { deleteRun = old })
	return &n
}

func capturedLog(t *testing.T, s canary.Surface) string {
	t.Helper()
	parts, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// threeAndAGone is the scene of the runs: a1, b1 and c1 are merged and in step with their upstream, g1 lost its upstream.
func threeAndAGone(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := pruneWorld(t)
	for _, n := range []string{"a1", "b1", "c1"} {
		inStep(t, r, n)
	}
	goneUpstream(t, r, "g1")
	return r
}

// confirmed is P pressed and Delete picked: the write is in flight.
func confirmed(t *testing.T, m Model) pruned {
	t.Helper()
	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		text, _ := p.f.said()
		t.Fatalf("no confirmation (footer %q)", text)
	}
	p = p.confirm(t)
	if !p.f.started() {
		text, _ := p.f.said()
		t.Fatalf("Delete started nothing (footer %q)", text)
	}
	return p
}

func requireBranches(t *testing.T, r *gitrepo.Repo, want map[string]bool) {
	t.Helper()
	for name, there := range want {
		if branchExists(r, name) != there {
			t.Errorf("branch %s: there = %v, want %v", name, !there, there)
		}
	}
}

// R1: Delete starts one safe delete per branch of the frozen list, in name order, and nothing else of the repository
// moves: every other branch, the remote-tracking branches, the remote, HEAD, the index and the work tree stay.
func TestPruneDeletesTheFrozenListOneSafeDeleteAtATime(t *testing.T) {
	r := mixedScene(t)
	rawGit(t, r, "config", "branch.a1.description", "a description")
	m := openedWritable(t, r.Root)
	reads := countMergedReads(&m)
	branchReads := countMerges(&m)
	deletes, specs := countDeletes(t)
	var lfs atomic.Int32
	m.reads.lfs = func(context.Context, string) (gitread.LFSUse, error) { lfs.Add(1); return gitread.LFSUse{}, nil }
	remote := refsOf(r.Remotes["origin"])
	tracking := rawGit(t, r, "for-each-ref", "refs/remotes/")
	snap := snapshot(t, r)

	p := confirmed(t, m)
	if got := p.f.m.status().Text; got != "Pruning 4 branches..." {
		t.Errorf("while it runs the footer says %q", got)
	}
	if deletes.Load() != 0 {
		t.Error("git was asked to delete before the write ran")
	}
	res := p.finish(t)
	if res.Outcome != OutcomeDone || p.f.g.footer != "Deleted 4 branches" || p.f.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, p.f.g.footer, p.f.g.level, res.LogText())
	}
	if deletes.Load() != 4 {
		t.Fatalf("git was started %d times, want once per branch", deletes.Load())
	}
	for i, name := range []string{"a1", "b1", "c1", "g1"} {
		s := (*specs)[i]
		if s.Repo != r.Root || s.Profile != gitexec.WriteLocal || s.Sub != "branch" || strings.Join(s.Opts, " ") != "--delete" ||
			strings.Join(s.Revs, " ") != name || len(s.Paths) != 0 {
			t.Errorf("start %d was %+v, want `branch --delete %s`", i+1, s, name)
		}
	}
	requireBranches(t, r, map[string]bool{"a1": false, "b1": false, "c1": false, "g1": false,
		"n1": true, "n2": true, "ahead1": true, "wt": true, "my-main": true, "main": true, "caseb": true})
	if cfg := r.Try("config", "--get-regexp", `^branch\.a1\.`).Stdout; cfg != "" {
		t.Errorf("the configuration of a deleted branch stayed: %q", cfg)
	}
	if _, err := os.Stat(filepath.Join(r.GitDir, "logs", "refs", "heads", "a1")); err == nil {
		t.Error("the reflog of a deleted branch stayed")
	}
	if got := refsOf(r.Remotes["origin"]); got != remote {
		t.Error("the remote changed")
	}
	if got := rawGit(t, r, "for-each-ref", "refs/remotes/"); got != tracking {
		t.Error("a remote-tracking branch moved")
	}
	if got := snapshot(t, r); got != snap {
		t.Error("HEAD, the index or the work tree changed")
	}
	// one read of the merged branches, at the press, and one of each branch, right before its own deletion
	if reads.Load() != 1 || branchReads.Load() != 4 {
		t.Errorf("%d reads of the merged branches and %d of a branch, want 1 and 4", reads.Load(), branchReads.Load())
	}
	if lfs.Load() != 0 {
		t.Error("the prune read how the repository uses Git LFS: it converts no file")
	}
	if res.Snapshot.Reread != RereadRefs || p.f.m.kept != "" {
		t.Errorf("reread %v, kept %q: the references are read again and nothing is kept", res.Snapshot.Reread, p.f.m.kept)
	}
	for _, row := range p.f.m.branches.Visible() {
		switch row.Ref.Name {
		case "a1", "b1", "c1", "g1":
			t.Errorf("the table still lists %s", row.Ref.Name)
		}
	}
	if tr := res.Transition(); tr.State != jobs.ItemDone {
		t.Errorf("the run ends %v", tr.State)
	}
	if runs := p.f.g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if strings.Contains(stripANSI(screen(p.f.m)), "creates it back") {
		t.Error("a line that keeps a tip is on screen after a prune")
	}
}

// The list is the one the user was shown: a branch that became prunable after the question is not in it.
func TestThePruneNeverComputesTheListAgain(t *testing.T) {
	r := threeAndAGone(t)
	m := openedWritable(t, r.Root)
	reads := countMergedReads(&m)
	p := pressPrune(t, m)
	inStep(t, r, "late")
	p = p.confirm(t)
	p.finish(t)
	if reads.Load() != 1 {
		t.Errorf("the merged branches were read %d times", reads.Load())
	}
	requireBranches(t, r, map[string]bool{"late": true, "a1": false, "g1": false})
}

// A branch another work tree has been given, one that was deleted, one that moved: each is told apart, none stops the lot, and
// what is said is a count and a reason, never a name.
func TestWhatChangedAfterTheQuestionIsSaidPerBranchAndTheLotGoesOn(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, r *gitrepo.Repo)
		want   string
		level  components.Level
		gone   bool // the branch b1 is gone afterwards
	}{
		"the tip moved": {func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-ref", "refs/heads/b1", rawGit(t, r, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "moved"))
		}, "Deleted 3 of 4 branches — 1 skipped (tip moved)", components.LevelWarning, false},
		"another work tree took it": {func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "worktree", "add", "-q", filepath.Join(t.TempDir(), "elsewhere"), "b1")
		}, "Deleted 3 of 4 branches — 1 could not be deleted (checked out elsewhere)", components.LevelWarning, false},
		"it was deleted": {func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "branch", "-D", "b1") },
			"Deleted 3 of 4 branches — 1 already gone", components.LevelInfo, true},
		"it lost its upstream configuration": {func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "config", "--unset", "branch.b1.remote")
			rawGit(t, r, "config", "--unset", "branch.b1.merge")
		}, "Deleted 3 of 4 branches — 1 could not be deleted (not pushed)", components.LevelWarning, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := threeAndAGone(t)
			m := openedWritable(t, r.Root)
			p := pressPrune(t, m)
			if p.f.m.pruneConfirm == nil {
				t.Fatal("no confirmation")
			}
			tc.change(t, r)
			p = p.confirm(t)
			res := p.f.result()
			if res.Outcome != OutcomeDone && res.Outcome != OutcomeRefused {
				t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
			}
			if p.f.g.footer != tc.want || p.f.g.level != tc.level {
				t.Errorf("footer %q at %v, want %q at %v", p.f.g.footer, p.f.g.level, tc.want, tc.level)
			}
			requireBranches(t, r, map[string]bool{"a1": false, "c1": false, "g1": false, "b1": !tc.gone})
		})
	}
}

// Case C of the measure, for a lot: git refuses a branch the view judged merged (a picture that was out of date) and the
// lot goes on with the others. The reason is the registry's (not merged), git's words go to the log, and a text nobody
// measured is `see logs` at Error.
func TestGitRefusingOneBranchDoesNotStopThePrune(t *testing.T) {
	exit := &gitexec.ExitError{Sub: "branch", Code: 1}
	for name, tc := range map[string]struct {
		res   gitexec.Result
		want  string
		level components.Level
	}{
		"not fully merged": {gitexec.Result{Stderr: "error: the branch 'b1' is not fully merged\nhint: If you are sure you want to delete it, run 'git branch -D b1'\n"},
			"Deleted 3 of 4 branches — 1 could not be deleted (not merged)", components.LevelWarning},
		"a text nobody measured": {gitexec.Result{Stderr: "fatal: something new\nsecret-token=hunter2\n"},
			"Deleted 3 of 4 branches — 1 could not be deleted (see logs)", components.LevelError},
	} {
		t.Run(name, func(t *testing.T) {
			r := threeAndAGone(t)
			m := openedWritable(t, r.Root)
			logs := canary.CaptureLog(t, "log")
			calls := wrapDeleteRun(t, func(_ int, s gitexec.Spec, real func() (gitexec.Result, error)) (gitexec.Result, error) {
				if s.Revs[0] == "b1" {
					return tc.res, exit
				}
				return real()
			})
			p := confirmed(t, m)
			res := p.finish(t)
			if res.Outcome != OutcomeDone || p.f.g.footer != tc.want || p.f.g.level != tc.level {
				t.Errorf("outcome %v, footer %q at %v, want %q at %v", res.Outcome, p.f.g.footer, p.f.g.level, tc.want, tc.level)
			}
			if calls.Load() != 4 {
				t.Errorf("git was started %d times: a refusal stopped the lot", calls.Load())
			}
			requireBranches(t, r, map[string]bool{"a1": false, "b1": true, "c1": false, "g1": false})
			if strings.Contains(p.f.g.footer, "hunter2") || strings.Contains(stripANSI(screen(p.f.m)), "hunter2") {
				t.Error("git's own words reached the screen")
			}
			if log := capturedLog(t, logs); !strings.Contains(log, "WARN [ui/gitgraph] prune: b1 not deleted:") {
				t.Errorf("the journal does not say b1 was not deleted:\n%s", log)
			}
		})
	}
}

// A lock on the reference of one branch is that branch's: it is refused as locked and the lot goes on.
func TestALockOnOneBranchRefusesThatBranchAndTheLotContinues(t *testing.T) {
	r := threeAndAGone(t)
	m := openedWritable(t, r.Root)
	calls := wrapDeleteRun(t, func(call int, s gitexec.Spec, real func() (gitexec.Result, error)) (gitexec.Result, error) {
		if s.Revs[0] == "b1" {
			lockAt(t, r, "refs/heads/b1.lock") // another process takes it right before git
		}
		return real()
	})
	p := confirmed(t, m)
	res := p.finish(t)
	if res.Outcome != OutcomeDone || p.f.g.footer != "Deleted 3 of 4 branches — 1 could not be deleted (locked)" || p.f.g.level != components.LevelWarning {
		t.Errorf("outcome %v, footer %q at %v", res.Outcome, p.f.g.footer, p.f.g.level)
	}
	if calls.Load() != 4 {
		t.Errorf("git was started %d times, want 4: the lock of one branch stops no other", calls.Load())
	}
	requireBranches(t, r, map[string]bool{"a1": false, "b1": true, "c1": false, "g1": false})
}

// A lock that is the repository's (packed-refs, which every deletion takes, measured in docs/measurements/2026-12-09-branch-prune.md)
// stops the lot: what was done stays done, the branch that met it is locked, the rest is not processed, and the sentence
// is an Error since a part of what was asked was never tried.
func TestARepositoryLockStopsTheLotAndTheRestIsNotProcessed(t *testing.T) {
	r := threeAndAGone(t)
	rawGit(t, r, "config", "core.packedRefsTimeout", "0") // git would wait a second for the lock: the repository's own setting
	m := openedWritable(t, r.Root)
	calls := wrapDeleteRun(t, func(call int, s gitexec.Spec, real func() (gitexec.Result, error)) (gitexec.Result, error) {
		if s.Revs[0] == "b1" {
			lockAt(t, r, "packed-refs.lock")
		}
		return real()
	})
	p := confirmed(t, m)
	res := p.finish(t)
	want := "Deleted 1 of 4 branches — 1 could not be deleted (locked), 2 not processed"
	if res.Outcome != OutcomeDone || p.f.g.footer != want || p.f.g.level != components.LevelError {
		t.Errorf("outcome %v, footer %q at %v, want %q at Error", res.Outcome, p.f.g.footer, p.f.g.level, want)
	}
	if calls.Load() != 2 {
		t.Errorf("git was started %d times, want 2: nothing is started after a lock of the repository", calls.Load())
	}
	requireBranches(t, r, map[string]bool{"a1": false, "b1": true, "c1": true, "g1": true})
}

// A lock that is there before the lot starts (the check of the write meets it) refuses the whole lot: nothing is
// deleted, and the lock is said as the machinery says it.
func TestALockHeldBeforeThePruneRefusesItWhole(t *testing.T) {
	for name, lock := range map[string]string{
		"the reference of one branch": "refs/heads/c1.lock",
		"packed-refs":                 "packed-refs.lock",
		"HEAD":                        "HEAD.lock",
		"the index":                   "index.lock",
	} {
		t.Run(name, func(t *testing.T) {
			r := threeAndAGone(t)
			m := openedWritable(t, r.Root)
			deletes, _ := countDeletes(t)
			p := pressPrune(t, m)
			if p.f.m.pruneConfirm == nil {
				t.Fatal("no confirmation")
			}
			lockAt(t, r, lock)
			refs := refsOf(r)
			p = p.confirm(t)
			var text string
			var level components.Level
			if p.f.started() {
				if res := p.finish(t); res.Outcome != OutcomeRefused && res.Outcome != OutcomeFailed {
					t.Errorf("outcome %v", res.Outcome)
				}
				text, level = p.f.g.footer, p.f.g.level
			} else {
				text, level = p.f.said()
			}
			if want := gitgraph.LockHeld(lock).Text; text != want || level != components.LevelError {
				t.Errorf("footer %q at %v, want %q at Error", text, level, want)
			}
			if deletes.Load() != 0 || refsOf(r) != refs {
				t.Errorf("%d starts of git, or the references changed", deletes.Load())
			}
		})
	}
}

// What changed in HEAD or in the work tree between the question and the answer is a refusal of the whole lot, from the
// check every write makes, and nothing is deleted.
func TestWhatChangedInTheRepositoryBetweenTheQuestionAndTheAnswerRefusesTheLot(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"HEAD moved":        func(t *testing.T, r *gitrepo.Repo) { r.CommitFile("later.txt", "l\n", "later") },
		"a file appeared":   func(t *testing.T, r *gitrepo.Repo) { r.WriteFile("new.txt", "n\n") },
		"HEAD was detached": func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "switch", "-q", "--detach") },
	} {
		t.Run(name, func(t *testing.T) {
			r := threeAndAGone(t)
			m := openedWritable(t, r.Root)
			deletes, _ := countDeletes(t)
			p := pressPrune(t, m)
			change(t, r)
			refs := refsOf(r)
			p = p.confirm(t)
			text, level := p.f.said()
			if p.f.started() {
				res := p.finish(t)
				if res.Outcome != OutcomeRefused {
					t.Errorf("outcome %v", res.Outcome)
				}
				text, level = p.f.g.footer, p.f.g.level
			}
			if text != gitgraph.ReasonRepositoryChanged.Text && !strings.HasPrefix(text, gitgraph.ReasonHeadDetached.Text) || level != components.LevelWarning {
				t.Errorf("footer %q at %v", text, level)
			}
			if deletes.Load() != 0 || refsOf(r) != refs {
				t.Error("a branch was deleted")
			}
		})
	}
}

// A name that starts with a dash or is the name of a file of the work tree is deleted by its own name.
func TestAPruneOfABranchNamedLikeAnOptionOrAFileDeletesItByItsOwnName(t *testing.T) {
	r := pruneWorld(t)
	for _, name := range []string{"-x", "README"} {
		rawGit(t, r, "update-ref", "refs/remotes/origin/"+name, r.Head())
		rawGit(t, r, "update-ref", "refs/heads/"+name, r.Head())
		rawGit(t, r, "config", "branch."+name+".remote", "origin")
		rawGit(t, r, "config", "branch."+name+".merge", "refs/heads/"+name)
	}
	r.WriteFile("-x", "a file called like an option\n")
	m := openedWritable(t, r.Root)
	_, specs := countDeletes(t)
	p := confirmed(t, m)
	res := p.finish(t)
	if res.Outcome != OutcomeDone || p.f.g.footer != "Deleted 2 branches" {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.f.g.footer, res.LogText())
	}
	requireBranches(t, r, map[string]bool{"-x": false, "README": false})
	for _, s := range *specs {
		if len(s.Revs) != 1 || len(s.Opts) != 1 || s.Opts[0] != "--delete" {
			t.Errorf("a start was %+v", s)
		}
	}
	if got := read(t, r, "-x"); got != "a file called like an option\n" {
		t.Errorf("the file changed: %q", got)
	}
	if got := read(t, r, "README.md"); got == "" {
		t.Error("README.md is gone")
	}
}

// esc while the lot runs says it cannot be interrupted and cancels nothing: the lot completes, the run is not marked.
func TestEscWhileThePruneRunsSaysItCannotBeInterruptedAndCancelsNothing(t *testing.T) {
	r := threeAndAGone(t)
	m := openedWritable(t, r.Root)
	p := confirmed(t, m)
	m, _ = press(t, p.f.m, "esc")
	if got := footerNow(m); got != notePruneUninterruptible {
		t.Errorf("esc says %q", got)
	}
	if m.op.stopping {
		t.Error("esc asked the prune to stop")
	}
	if runs := p.f.g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunRunning {
		t.Errorf("the run was marked: %+v", runs)
	}
	m, res := p.f.run.finish(m)
	if res.Outcome != OutcomeDone || branchExists(r, "a1") || branchExists(r, "g1") {
		t.Errorf("outcome %v: the lot did not complete", res.Outcome)
	}
	_ = m
}

// While the lot runs another P, and a D, are refused with the registry's sentence and start nothing.
func TestAnotherPOrDWhileThePruneRunsIsRefused(t *testing.T) {
	r := threeAndAGone(t)
	m := openedWritable(t, r.Root)
	p := confirmed(t, m)
	second := newFlow(t, p.f.m)
	second.g = p.f.g
	second.key("P")
	if text, _ := second.said(); text != gitgraph.ReasonOperationRunning.Text || second.m.pruneConfirm != nil || second.m.prunePre != nil {
		t.Errorf("a second P: footer %q", text)
	}
	d := pressDeleteOn(t, onBranches(t, p.f.m, "a1"), "a1")
	if d.m.deleteConfirm != nil || d.f != nil {
		t.Error("a D opened over the running prune")
	}
	p.finish(t)
	if branchExists(r, "a1") {
		t.Error("the lot did not complete")
	}
}

// The journal says each tip that went, in full, and the footer, the kept line and the screen never do: a user who wants a
// branch back reads the log, and a hash is nothing to put in a sentence.
func TestEachDeletedBranchKeepsItsTipInTheLogAndNeverInTheFooter(t *testing.T) {
	r := threeAndAGone(t)
	tips := map[string]string{}
	for _, n := range []string{"a1", "b1", "c1", "g1"} {
		tips[n] = branchOf(r, n)
	}
	m := openedWritable(t, r.Root)
	logs := canary.CaptureLog(t, "log")
	p := confirmed(t, m)
	p.finish(t)
	log := capturedLog(t, logs)
	for name, tip := range tips {
		if want := "INFO [ui/gitgraph] prune: deleted " + name + " (was " + tip + ")"; !strings.Contains(log, want) {
			t.Errorf("the journal does not hold %q:\n%s", want, log)
		}
	}
	// the footer, the line it keeps and the sentence of the result: the table has a column of commits of its own
	surface := footerText(p.f.m) + "\n" + p.f.g.footer + "\n" + p.f.m.kept
	for name, tip := range tips {
		if strings.Contains(surface, tip[:7]) || strings.Contains(surface, name+" (was") {
			t.Errorf("the tip of %s is in what the footer says", name)
		}
	}
}

// A line that a D kept is replaced by a lot that ran (a lot keeps nothing), and stays when the lot did not run.
func TestAPruneKeepsNothingAndClearsWhatAPreviousDKept(t *testing.T) {
	r := threeAndAGone(t)
	inStep(t, r, "x1")
	m := openedWritable(t, r.Root)
	d := pressDeleteOn(t, m, "x1").confirm(t)
	m, _ = d.finish(t)
	if m.kept == "" {
		t.Fatal("the deletion kept no line: the test proves nothing")
	}
	kept := m.kept

	// a lot the check refuses (a lock) did not run: what D kept is still true and stays
	lock := lockAt(t, r, "refs/heads/a1.lock")
	refused := pressPrune(t, m)
	if refused.f.m.pruneConfirm == nil {
		t.Fatal("no confirmation")
	}
	refused = refused.confirm(t)
	if refused.f.started() {
		refused.finish(t)
	}
	if refused.f.m.kept != kept {
		t.Errorf("a lot that did not run replaced the kept line: %q", refused.f.m.kept)
	}
	removeFile(t, lock)

	// a lot that ran replaces it with nothing
	p := confirmed(t, refused.f.m)
	m = func() Model { p.finish(t); return p.f.m }()
	if m.kept != "" {
		t.Errorf("the kept line is %q after a prune that ran", m.kept)
	}
	if strings.Contains(stripANSI(screen(m)), "creates it back") {
		t.Error("the line a D kept is still on screen")
	}
}

// The cost of a lot, from what the seams report: per branch one read of the branch (two commands, four processes) and
// one deletion (three processes), once; nothing for the list again.
func TestWhatAPruneCostsInProcesses(t *testing.T) {
	r := pruneWorld(t)
	for _, n := range []string{"a1", "b1", "c1"} {
		inStep(t, r, n)
	}
	m := openedWritable(t, r.Root)
	var readProcesses, deleteProcesses []int
	base := m.reads.branchMerge
	m.reads.branchMerge = func(ctx context.Context, repo string, req gitread.BranchMergeRequest) (gitread.BranchMerge, error) {
		var events []gitread.Event
		stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
		got, err := base(ctx, repo, req)
		stop()
		readProcesses = append(readProcesses, gitread.ProcessCount(events))
		return got, err
	}
	wrapDeleteRun(t, func(_ int, s gitexec.Spec, real func() (gitexec.Result, error)) (gitexec.Result, error) {
		res, err := real()
		deleteProcesses = append(deleteProcesses, res.Processes)
		return res, err
	})
	p := confirmed(t, m)
	p.finish(t)
	if len(readProcesses) != 3 || len(deleteProcesses) != 3 {
		t.Fatalf("%d reads and %d deletions for three branches", len(readProcesses), len(deleteProcesses))
	}
	for i := range 3 {
		if readProcesses[i] != 4 || deleteProcesses[i] != 3 {
			t.Errorf("branch %d: %d processes to read it and %d to delete it, want 4 and 3", i+1, readProcesses[i], deleteProcesses[i])
		}
	}
}

// A hook of the repository never runs for a lot: the reference-transaction hook is the one a reference update meets, and the
// profile turns it off. The raw command is the control.
func TestPruneRunsNoHookOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	r := threeAndAGone(t)
	mergedBranch(t, r, "control")
	tr := r.Arm(gitrepo.HookReferenceTransaction)
	m := openedWritable(t, r.Root)
	rawGit(t, r, "branch", "-d", "control")
	tr.SentinelExists(t)
	tr.Reset()

	p := confirmed(t, m)
	if res := p.finish(t); res.Outcome != OutcomeDone || branchExists(r, "a1") {
		t.Fatalf("outcome %v: the lot did not happen, so a silent sentinel proves nothing", res.Outcome)
	}
	tr.NoSentinel(t)
}

// No vector of the harness runs during a lot: the sentinel traps, armed one after the other, stay silent, with the raw
// command of the vector as the control.
func TestNoVectorRunsDuringAPrune(t *testing.T) {
	skipNoSentinel(t)
	fired := 0
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			r := pruneWorld(t)
			inStep(t, r, "feat")
			tr := r.Arm(v)
			tr.Fire() // the control: the raw command of the vector starts its sentinel
			tr.SentinelExists(t)
			tr.Reset()
			m := openedWritable(t, r.Root)
			p := pressPrune(t, m)
			if p.f.m.pruneConfirm == nil {
				// a vector the view refuses on (the audit refuses a repository whose configuration names a program) is a
				// refusal before git: silent too
				tr.NoSentinel(t)
				return
			}
			p = p.confirm(t)
			if p.f.started() {
				// only a lot that really ran counts: it was done and a branch went, so a silent sentinel proves something
				if res := p.finish(t); res.Outcome == OutcomeDone && !branchExists(r, "feat") {
					fired++
				}
			}
			tr.NoSentinel(t)
		})
	}
	if fired == 0 {
		t.Error("no vector reached the prune: the test proves nothing")
	}
}
