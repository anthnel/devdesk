package gitview

import (
	"context"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// GG-35 (DEVDESK-924), criterion 4, the failures: whatever goes wrong, no untracked file is deleted without an entry that
// holds it, the view reads the repository again, and the footer says what is true. The failures are made through the seam of
// the three starts (stashRun) or through the machine (a lock, a memory that cannot be written); the contract is in
// stash_helpers_test.go.

// failedPush is what a `stash push` that git ended with an error leaves.
func failedPush() (gitexec.Result, error) {
	return gitexec.Result{ExitCode: 1, Stderr: "error: could not write the stash"}, &gitexec.ExitError{Sub: "stash push", Code: 1, Detail: "error: could not write the stash"}
}

// (a) the push fails before it touched anything: the footer says the tree is unchanged and no file is lost.
func TestAStashPushThatFailsBeforeTouchingTheTreeSaysTheFilesAreUnchanged(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash push" {
			return failedPush()
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (refusal %+v), footer %q: the push failed", res.Outcome, res.Refusal, f.g.footer)
	}
	if text := strings.ToLower(f.g.footer); !strings.Contains(text, "unchanged") || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want the registry's sentence that says the files are unchanged, at Error", f.g.footer, f.g.level)
	}
	if !exists(r, "u.txt") || fileContent(t, r, "u.txt") != "untracked\n" {
		t.Error("the untracked file is gone or changed: it was deleted without an entry that holds it")
	}
	if got := stackOf(r); len(got) != 0 {
		t.Errorf("the stack holds %v", got)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v: nothing was stashed", got)
	}
	// the view read the repository again and still lists the three files
	if rows := changeFiles(f.m); len(rows) != 3 {
		t.Errorf("the Changes level lists %d files after the failure, want the 3 still there", len(rows))
	}
}

// (a, real) a lock of the index held by someone else: git cannot start, whatever refuses it, no file is lost and nothing is
// recorded.
func TestAStashWhileTheIndexIsLockedLosesNoFileAndRecordsNothing(t *testing.T) {
	r := stashable(t)
	f := onStash(t, r)
	r.WriteFile(".git/index.lock", "")
	f.stash()
	if !f.started() {
		// the check before the write found the lock: the registry says so and nothing ran
		text, _ := f.said()
		if !strings.Contains(strings.ToLower(text), "lock") {
			t.Errorf("the stash was refused with %q, want the sentence of a lock", text)
		}
	} else if res := f.result(); res.Outcome == OutcomeDone {
		t.Fatalf("the stash is done with the index locked (footer %q)", f.g.footer)
	}
	if !exists(r, "u.txt") {
		t.Error("the untracked file is gone: it was deleted without an entry that holds it")
	}
	if got := stackOf(r); len(got) != 0 {
		t.Errorf("the stack holds %v", got)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v", got)
	}
}

// (a, killed) the push made its entry and then the command ended with an error: the tree is NOT as it was and the footer
// must not say it is. The entry is not recorded (the push cannot be proven the view's), and it holds the untracked file.
func TestAStashPushThatFailsAfterGitStashedDoesNotSayTheFilesAreUnchangedAndRecordsNothing(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := run(ctx, s)
		if s.Sub == "stash push" && err == nil {
			return gitexec.Result{ExitCode: -1}, &gitexec.ExitError{Sub: "stash push", Code: -1, Signal: "killed"}
		}
		return res, err
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	text := strings.ToLower(f.g.footer)
	if strings.Contains(text, "unchanged") || !strings.Contains(text, "stash") || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want an Error that sends the user to the files and the stash list, never saying unchanged", f.g.footer, f.g.level)
	}
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" {
		t.Errorf("the entry holds %v: the untracked file left the tree and must be in an entry", got)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v: the failure left nothing proven", got)
	}
	if rows := changeFiles(f.m); len(rows) != 0 {
		t.Errorf("the Changes level lists %d files: the view was not read again after the failure", len(rows))
	}
	if rows := f.m.stashes.Items(); len(rows) != 1 {
		t.Errorf("the Stash level lists %d entries, want the one git made", len(rows))
	}
}

// (b) the push succeeds and the memory cannot be written: the entry is foreign to the view, it holds the untracked file, and
// the footer says so at Warn.
func TestAStashWhoseMemoryCannotBeWrittenIsDoneAndSaidNotRecorded(t *testing.T) {
	r := stashable(t)
	f := onStash(t, r)
	unblock := blockMemory(t)
	f.stash()
	if !f.started() {
		text, level := f.said()
		t.Fatalf("no write started (footer %q at %v)", text, level)
	}
	res := f.result()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (footer %q): git made the entry", res.Outcome, f.g.footer)
	}
	if f.g.footer != notRecordedSentence || f.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", f.g.footer, f.g.level, notRecordedSentence)
	}
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" || exists(r, "u.txt") {
		t.Errorf("the entry holds %v and the file is in the tree %v: nothing may be lost", got, exists(r, "u.txt"))
	}
	if rows := f.m.stashes.Items(); len(rows) != 1 {
		t.Errorf("the Stash level lists %d entries, want the one git made", len(rows))
	}
	unblock()
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v", got)
	}
}

// (c) the push succeeds and the read after it fails: the same sentence, nothing recorded, nothing lost.
func TestAStashWhoseReadAfterThePushFailsIsDoneAndSaidNotRecorded(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "reflog" {
			return gitexec.Result{ExitCode: 128, Stderr: "fatal: bad"}, &gitexec.ExitError{Sub: "reflog", Code: 128, Detail: "fatal: bad"}
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	expectNotRecorded(t, f, res, r)
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" || exists(r, "u.txt") {
		t.Errorf("the entry holds %v and the file is in the tree %v: nothing may be lost", got, exists(r, "u.txt"))
	}
}

// What the reflog says is read as data: a line that is not a SHA and a subject is no entry to record.
func TestAStashWhoseReflogAnswersWithGarbageRecordsNothing(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "reflog" {
			return gitexec.Result{Stdout: "not-a-sha On main: whatever\n"}, nil
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	expectNotRecorded(t, f, res, r)
}

// The head of the stack is read before the push so that the entry can be told from another afterwards: a read that fails for
// any reason but "there is no stack" ends the write before git changes anything.
func TestAStashWhoseHeadOfTheStackCannotBeReadPushesNothing(t *testing.T) {
	r := stashable(t)
	spies := stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "rev-parse" {
			return gitexec.Result{ExitCode: 128, Stderr: "fatal: bad"}, &gitexec.ExitError{Sub: "rev-parse", Code: 128, Detail: "fatal: bad"}
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v, footer %q: the head of the stack could not be read", res.Outcome, f.g.footer)
	}
	if text := strings.ToLower(f.g.footer); !strings.Contains(text, "unchanged") || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want the sentence that says the files are unchanged, at Error", f.g.footer, f.g.level)
	}
	for _, s := range spies.all() {
		if s.Sub == "stash push" {
			t.Error("git was asked to push the stash though the head of the stack was not known")
		}
	}
	if !exists(r, "u.txt") || len(stackOf(r)) != 0 || len(ownedOf(t, r)) != 0 {
		t.Error("something changed: the file is gone, an entry was made or one was recorded")
	}
}
