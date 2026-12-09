package gitview

import (
	"context"
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-29b (DEVDESK-1006), step 6: the deletion of ONE branch is a function the prune calls once per branch, with its own
// judge. The contract (gitview/delete_branch.go):
//
//	func deleteOne(ctx context.Context, repo string, reads reader, t deleteTarget, out *deleteOutcome,
//		judge func(gitgraph.DeleteFacts) gitgraph.DeleteVerdict) (gitexec.Result, error)
//	func runDelete(ctx, repo, reads, t, out) = deleteOne(ctx, repo, reads, t, out, gitgraph.JudgeDelete)   // GG-29 unchanged
//
// deleteOne is what runDelete was: the context is checked, the branch is read again (a missing read is a failed check, a
// failed read is the check's own refusal), a branch that is gone is `branch-not-found` and one that moved is
// `repository-changed` (the judge is asked of neither), then the judge decides from the facts of that read, and only then
// is git started, once, under a context that cannot be cancelled. A refusal of the judge is a *refusalError that reads
// the references again and starts nothing. It reports what git said in out.

func targetOf(t *testing.T, m Model, name, tip string) deleteTarget {
	t.Helper()
	basis, ok := m.basis()
	if !ok {
		t.Fatal("the view has no picture of the repository")
	}
	return deleteTarget{branch: name, tip: tip, head: basis}
}

func TestDeleteOneTakesItsJudge(t *testing.T) {
	r := deleteWorld(t)
	lone := mergedBranch(t, r, "lone") // never pushed: JudgeDelete goes on with a notice, JudgePrune refuses
	m := openedWritable(t, r.Root)
	deletes, _ := countDeletes(t)

	var asked []gitgraph.DeleteFacts
	record := func(judge func(gitgraph.DeleteFacts) gitgraph.DeleteVerdict) func(gitgraph.DeleteFacts) gitgraph.DeleteVerdict {
		return func(f gitgraph.DeleteFacts) gitgraph.DeleteVerdict {
			asked = append(asked, f)
			return judge(f)
		}
	}
	target := targetOf(t, m, "lone", lone)

	// the judge of the prune refuses a branch that was never pushed: git is not asked, the references are read again
	var out deleteOutcome
	_, err := deleteOne(t.Context(), r.Root, m.reads, target, &out, record(gitgraph.JudgePrune))
	var refusal *refusalError
	if !errors.As(err, &refusal) || refusal.refusal != gitgraph.BranchUnpushed("lone") || refusal.reread != RereadRefs || refusal.failed {
		t.Fatalf("err = %v, want the refusal of a branch never pushed, reading the references again", err)
	}
	if deletes.Load() != 0 || !branchExists(r, "lone") {
		t.Errorf("git was started %d times for a branch the judge refused", deletes.Load())
	}
	if len(asked) != 1 {
		t.Fatalf("the judge was asked %d times", len(asked))
	}
	want := gitgraph.DeleteFacts{Branch: "lone", Into: "main"}
	if got := asked[0]; got != want {
		t.Errorf("the judge was given %+v, want %+v (the facts of the read of the branch)", got, want)
	}

	// the judge of D lets the same branch go: deleteOne does what the judge says and nothing else
	out = deleteOutcome{}
	if _, err := deleteOne(t.Context(), r.Root, m.reads, target, &out, record(gitgraph.JudgeDelete)); err != nil {
		t.Fatalf("JudgeDelete: %v", err)
	}
	if deletes.Load() != 1 || branchExists(r, "lone") {
		t.Errorf("%d starts of git, branch still there %v", deletes.Load(), branchExists(r, "lone"))
	}
	if out.warned || out.moved {
		t.Errorf("out = %+v for a plain deletion", out)
	}
}

// A judge of its own is the whole decision: one that refuses what no rule of the view would, refuses.
func TestDeleteOneRefusesWithTheSentenceOfAJudgeThatRefuses(t *testing.T) {
	r := deleteWorld(t)
	tip := mergedBranch(t, r, "feat")
	m := openedWritable(t, r.Root)
	deletes, _ := countDeletes(t)
	nope := func(gitgraph.DeleteFacts) gitgraph.DeleteVerdict {
		r := gitgraph.ReasonBranchDeleteNameUnsafe
		return gitgraph.DeleteVerdict{Refusal: &r}
	}
	var out deleteOutcome
	_, err := deleteOne(t.Context(), r.Root, m.reads, targetOf(t, m, "feat", tip), &out, nope)
	var refusal *refusalError
	if !errors.As(err, &refusal) || refusal.refusal != gitgraph.ReasonBranchDeleteNameUnsafe {
		t.Fatalf("err = %v", err)
	}
	if deletes.Load() != 0 || !branchExists(r, "feat") {
		t.Error("git was started, or the branch is gone")
	}
}

// The judge decides from a read that has been compared with what was frozen: a branch that is gone or that moved never
// reaches it, and neither does a read that failed or a view with no read.
func TestDeleteOneDoesNotAskTheJudgeOfWhatItAlreadyRefused(t *testing.T) {
	asked := 0
	judge := func(f gitgraph.DeleteFacts) gitgraph.DeleteVerdict { asked++; return gitgraph.JudgeDelete(f) }
	run := func(t *testing.T, r interface{ Head() string }, m Model, target deleteTarget) error {
		t.Helper()
		var out deleteOutcome
		_, err := deleteOne(t.Context(), m.repo, m.reads, target, &out, judge)
		return err
	}
	t.Run("gone", func(t *testing.T) {
		r := deleteWorld(t)
		tip := mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		target := targetOf(t, m, "feat", tip)
		rawGit(t, r, "branch", "-D", "feat")
		var refusal *refusalError
		if err := run(t, r, m, target); !errors.As(err, &refusal) || refusal.refusal != gitgraph.ReasonBranchNotFound || refusal.reread != RereadRefs {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("moved", func(t *testing.T) {
		r := deleteWorld(t)
		tip := mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		target := targetOf(t, m, "feat", tip)
		r.CommitFile("x.txt", "x\n", "x")
		rawGit(t, r, "update-ref", "refs/heads/feat", r.Head())
		var refusal *refusalError
		if err := run(t, r, m, target); !errors.As(err, &refusal) || refusal.refusal != gitgraph.ReasonRepositoryChanged || refusal.reread != RereadEverything {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("no read", func(t *testing.T) {
		r := deleteWorld(t)
		tip := mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		m.reads.branchMerge = nil
		var refusal *refusalError
		if err := run(t, r, m, targetOf(t, m, "feat", tip)); !errors.As(err, &refusal) || refusal.refusal != gitgraph.ReasonCheckFailed {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a context that is over", func(t *testing.T) {
		r := deleteWorld(t)
		tip := mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var out deleteOutcome
		_, err := deleteOne(ctx, r.Root, m.reads, targetOf(t, m, "feat", tip), &out, judge)
		if !errors.Is(err, context.Canceled) || !branchExists(r, "feat") {
			t.Errorf("err = %v", err)
		}
	})
	if asked != 0 {
		t.Errorf("the judge was asked %d times of a branch that never reached it", asked)
	}
}

// runDelete is deleteOne with the judge of D: what GG-29 did, branch for branch (its tests are the proof; this is the
// equality of the two on one case each way).
func TestRunDeleteIsDeleteOneWithTheJudgeOfD(t *testing.T) {
	r := deleteWorld(t)
	tip := mergedBranch(t, r, "feat")
	un := unmergedBranch(t, r, "un")
	m := openedWritable(t, r.Root)
	deletes, _ := countDeletes(t)
	var out deleteOutcome
	if _, err := runDelete(t.Context(), r.Root, m.reads, targetOf(t, m, "feat", tip), &out); err != nil || branchExists(r, "feat") {
		t.Fatalf("err = %v, branch still there %v", err, branchExists(r, "feat"))
	}
	var refusal *refusalError
	_, err := runDelete(t.Context(), r.Root, m.reads, targetOf(t, m, "un", un), &out)
	if !errors.As(err, &refusal) || refusal.refusal.Code != gitgraph.CodeBranchNotMerged || refusal.refusal.Level != components.LevelWarning {
		t.Errorf("err = %v, want the refusal of a branch with commits HEAD does not hold", err)
	}
	if deletes.Load() != 1 || !branchExists(r, "un") {
		t.Errorf("%d starts of git, un still there %v", deletes.Load(), branchExists(r, "un"))
	}
	var _ gitexec.Result
}
