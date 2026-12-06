package jobs

import (
	"testing"

	"github.com/anthnel/devdesk/internal/command"
)

// GG-11 (DEVDESK-915): a write of the git view is a run of its own kind, on the path of the
// repository. The value is read by the MCP server and `:jobs`, so it is part of the contract.

const repoPath = "/home/dev/work/app"

func gitWriteRun() Run {
	return NewImmediateRun(KindGitWrite, command.ViewGit, "ctx", "app", repoPath)
}

func TestTheGitWriteKindIsDeclaredLikeEveryOther(t *testing.T) {
	if string(KindGitWrite) != "git-write" {
		t.Errorf("KindGitWrite = %q: the value is read by the MCP field kind and cannot change", KindGitWrite)
	}
	kinds := Kinds()
	if kinds[len(kinds)-1] != KindGitWrite {
		t.Errorf("Kinds() ends with %q: kinds are appended, never inserted (the order is read by the footer)", kinds[len(kinds)-1])
	}
	if got := KindGitWrite.Verb(); got != "Writing" {
		t.Errorf("Verb() = %q, want Writing", got)
	}
	if KindGitWrite.Cancellable() || KindGitWrite.Compensates() || !KindGitWrite.RefusesCancelOnceStarted() {
		t.Error("a git write is not cancellable, compensates nothing and refuses a cancellation once started (D7, D221)")
	}
	// the Type column of `:jobs` is nine cells wide
	if n := len(string(KindGitWrite)); n > 9 {
		t.Errorf("%q is %d cells: the Type column of :jobs is 9", KindGitWrite, n)
	}
}

// What `K` of `:jobs` finds: a git write has no queue (it starts when it is admitted), so it is
// never stoppable from there; the view that runs it stops it with esc.
func TestAGitWriteIsNotStoppableFromTheRegistry(t *testing.T) {
	run := gitWriteRun()
	if run.Stoppable() || run.ItemStoppable(run.Items[0]) {
		t.Error("a running git write is stoppable from `:jobs`")
	}
}

// esc in the git view marks the run as asked to stop without ending anything: the state reads
// stopping, then cancelled when the result settles it, and the key of `:jobs` stays greyed.
func TestCancellingTheTargetMarksTheRunAndTheResultSettlesIt(t *testing.T) {
	r := at(noon)
	id := r.Start(gitWriteRun())
	found, ok := r.FindItem(KindGitWrite, repoPath)
	if !ok || found != id {
		t.Fatalf("FindItem = %v, %v", found, ok)
	}
	if !r.Cancel(id) {
		t.Fatal("Cancel refused a running git write")
	}
	stopping := r.Snapshot()[0]
	if !stopping.Cancelled() || stopping.Finished() || stopping.Stoppable() {
		t.Errorf("the run is cancelled %v, finished %v, stoppable %v: it must read stopping and stay unfinished", stopping.Cancelled(), stopping.Finished(), stopping.Stoppable())
	}
	if !r.Apply(Transition{Kind: KindGitWrite, Target: repoPath, State: ItemSkipped, Detail: "Cancelled"}) {
		t.Fatal("the result did not find its run")
	}
	end := r.Snapshot()[0]
	if end.State() != RunCancelled || !end.Finished() {
		t.Errorf("State = %q, finished %v after the result", end.State(), end.Finished())
	}
}

// A run that ended frees its target: the registry holds nothing for it, whatever the outcome.
func TestEveryOutcomeOfAGitWriteFreesItsTarget(t *testing.T) {
	for _, state := range []ItemState{ItemDone, ItemSkipped, ItemFailed} {
		t.Run(string(state), func(t *testing.T) {
			r := at(noon)
			r.Start(gitWriteRun())
			if len(ActiveOn(r.Snapshot(), "ctx", repoPath)) != 1 {
				t.Fatal("a running git write does not hold its repository")
			}
			r.Apply(Transition{Kind: KindGitWrite, Target: repoPath, State: state, Detail: "x"})
			if got := ActiveOn(r.Snapshot(), "ctx", repoPath); len(got) != 0 {
				t.Errorf("a git write that ended %s still holds the repository: %+v", state, got)
			}
		})
	}
}

// The target is the one a row of `ws` is found by: the same key, so ActiveOn on the path with any
// kind (what ws asks) sees the write, and another repository is free.
func TestAGitWriteHoldsItsRepositoryAndOnlyIt(t *testing.T) {
	r := at(noon)
	r.Start(gitWriteRun())
	snap := r.Snapshot()
	if got := ActiveOn(snap, "ctx", repoPath+"/"); len(got) != 1 || got[0].Kind != KindGitWrite {
		t.Errorf("the path with a trailing separator is another target: %+v", got)
	}
	if got := ActiveOn(snap, "ctx", "/home/dev/work/other"); len(got) != 0 {
		t.Errorf("another repository is held: %+v", got)
	}
	if got := ActiveOn(snap, "other-context", repoPath); len(got) != 0 {
		t.Errorf("another context is held: %+v", got)
	}
}
