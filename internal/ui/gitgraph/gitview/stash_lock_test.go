package gitview

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-35 (DEVDESK-924), criterion 4, a lock the push meets: the index lock appears between the check of the write and the push
// (a git process of another terminal or of an editor). The machinery would word it as a lock and say nothing about the tree,
// but the push may have made its entry and cleaned the tree before the error, so the write reads the work tree and the stack
// again on this path too. The sentence is the registry's: `stash-failed-unchanged` when both are as they were (the cause, the
// lock, goes to the log), `stash-failed-changed` otherwise, and never "unchanged" when the state could not be read.

// lockedPush is what a `stash push` that met the lock of the index leaves.
func lockedPush(r *gitrepo.Repo) (gitexec.Result, error) {
	detail := "fatal: Unable to create '" + r.Root + "/.git/index.lock': File exists."
	return gitexec.Result{ExitCode: 128, Stderr: detail}, &gitexec.ExitError{Sub: "stash push", Code: 128, Detail: detail}
}

// (a) the lock is met before the push changed anything: the footer says the files are unchanged, at Error, nothing is recorded.
func TestAStashPushThatMeetsALockBeforeChangingAnythingSaysTheFilesAreUnchanged(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash push" {
			return lockedPush(r)
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (refusal %+v), footer %q: the push met a lock", res.Outcome, res.Refusal, f.g.footer)
	}
	if res.Refusal.Code != gitgraph.CodeStashFailedUnchanged {
		t.Errorf("refusal %q, want %q: nothing changed", res.Refusal.Code, gitgraph.CodeStashFailedUnchanged)
	}
	if text := strings.ToLower(f.g.footer); !strings.Contains(text, "unchanged") || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want the sentence that says the files are unchanged, at Error", f.g.footer, f.g.level)
	}
	if !exists(r, "u.txt") || len(stackOf(r)) != 0 {
		t.Error("the untracked file is gone or an entry was made")
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v: nothing was stashed", got)
	}
}

// (b) the lock is met after git made its entry and cleaned the tree: the footer never says unchanged, the entry holds the
// untracked file, nothing is recorded.
func TestAStashPushThatMeetsALockAfterGitStashedDoesNotSayTheFilesAreUnchanged(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := run(ctx, s)
		if s.Sub == "stash push" && err == nil {
			return lockedPush(r)
		}
		return res, err
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (refusal %+v), footer %q", res.Outcome, res.Refusal, f.g.footer)
	}
	if res.Refusal.Code != gitgraph.CodeStashFailedChanged {
		t.Errorf("refusal %q, want %q: the tree is not as it was", res.Refusal.Code, gitgraph.CodeStashFailedChanged)
	}
	if text := strings.ToLower(f.g.footer); strings.Contains(text, "unchanged") || !strings.Contains(text, "stash") || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want an Error that sends the user to the files and the stash list, never saying unchanged", f.g.footer, f.g.level)
	}
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" || exists(r, "u.txt") {
		t.Errorf("the entry holds %v and the file is in the tree %v: nothing may be lost", got, exists(r, "u.txt"))
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v: the failure left nothing proven", got)
	}
}

// (c) the lock is met and the work tree cannot be read again: the state is not known, so the footer never says unchanged.
func TestAStashPushThatMeetsALockWhoseStateCannotBeReadAgainDoesNotSayTheFilesAreUnchanged(t *testing.T) {
	r := stashable(t)
	var pushed, failedOnce atomic.Bool
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash push" {
			pushed.Store(true)
			return lockedPush(r)
		}
		return run(ctx, s)
	})
	f := onStash(t, r)
	base := f.m.reads.status
	f.m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		if pushed.Load() && failedOnce.CompareAndSwap(false, true) {
			return gitread.Status{}, context.DeadlineExceeded
		}
		return base(ctx, repo, req)
	}
	f.stash()
	if !f.started() {
		text, level := f.said()
		t.Fatalf("the stash started no write (footer %q at %v)", text, level)
	}
	res := f.result()
	if !failedOnce.Load() {
		t.Fatal("the work tree was not read again after the lock: the state is unknown and the footer cannot say unchanged")
	}
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (refusal %+v), footer %q", res.Outcome, res.Refusal, f.g.footer)
	}
	if res.Refusal.Code != gitgraph.CodeStashFailedChanged {
		t.Errorf("refusal %q, want %q: the state is not known", res.Refusal.Code, gitgraph.CodeStashFailedChanged)
	}
	if text := strings.ToLower(f.g.footer); strings.Contains(text, "unchanged") || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want an Error that never says unchanged", f.g.footer, f.g.level)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v", got)
	}
}
