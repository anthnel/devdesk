package jobs

import (
	"testing"

	"github.com/anthnel/devdesk/internal/command"
)

// OC-65a (DEVDESK-883), step A4: a cluster deletion is a KindDelete run on the target `cluster:<name>`
// (decision 1 of the lot), and the registry's rule for a delete that worked applies as it is: the failures
// of every kind on that target, in that context, are forgotten, so the failed creation of a cluster that
// was then deleted does not mark a row that no longer exists. The rule matches a target that is not an
// absolute path exactly: `cluster:dev-2` is another cluster.
//
// Nothing to add to the registry: this characterizes what the machinery of OC-65a relies on.

func clusterRun(kind Kind, contextName, name string) Run {
	target := "cluster:" + name
	return NewRun(kind, command.ViewClusters, contextName, name, target).WithDisplay(target, "cluster '"+name+"'")
}

func TestASuccessfulClusterDeletionForgetsItsCreationFailure(t *testing.T) {
	r := New()
	failProvision := func(contextName, name string) {
		id := r.Start(clusterRun(KindProvision, contextName, name))
		r.Advance(id, "cluster:"+name, ItemRunning, "")
		r.Advance(id, "cluster:"+name, ItemFailed, "The cluster operation failed — check logs")
	}
	failProvision("ctx", "dev")
	failProvision("ctx", "dev-2")
	failProvision("other", "dev")
	for _, k := range []FailureKey{keyOf(KindProvision, "cluster:dev", "ctx"), keyOf(KindProvision, "cluster:dev-2", "ctx"), keyOf(KindProvision, "cluster:dev", "other")} {
		if !has(r, k) {
			t.Fatalf("setup: the failure %+v is not remembered", k)
		}
	}

	id := r.Start(clusterRun(KindDelete, "ctx", "dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")
	if !has(r, keyOf(KindProvision, "cluster:dev", "ctx")) {
		t.Error("a deletion that is still running forgot the failure of the creation")
	}
	r.Advance(id, "cluster:dev", ItemDone, "")

	if has(r, keyOf(KindProvision, "cluster:dev", "ctx")) {
		t.Error("the failure of the creation of dev is still remembered after dev was deleted")
	}
	if !has(r, keyOf(KindProvision, "cluster:dev-2", "ctx")) {
		t.Error("the deletion of dev forgot the failure of dev-2: a target that is not a path matches exactly")
	}
	if !has(r, keyOf(KindProvision, "cluster:dev", "other")) {
		t.Error("the deletion forgot a failure of another context")
	}
}

func TestAFailedClusterDeletionIsRememberedAndForgetsNothing(t *testing.T) {
	r := New()
	prov := r.Start(clusterRun(KindProvision, "ctx", "dev"))
	r.Advance(prov, "cluster:dev", ItemRunning, "")
	r.Advance(prov, "cluster:dev", ItemFailed, "creation failed")

	id := r.Start(clusterRun(KindDelete, "ctx", "dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")
	r.Advance(id, "cluster:dev", ItemFailed, "The cluster was not fully deleted in time — some of its nodes may remain")

	if !has(r, keyOf(KindProvision, "cluster:dev", "ctx")) {
		t.Error("a failed deletion forgot the failure of the creation")
	}
	var found *Failure
	for _, f := range r.Failures() {
		if f.FailureKey == keyOf(KindDelete, "cluster:dev", "ctx") {
			found = &f
		}
	}
	if found == nil || found.Display != "cluster 'dev'" || found.Detail != "The cluster was not fully deleted in time — some of its nodes may remain" {
		t.Errorf("the failure of the deletion = %+v, want it remembered with its display and its sentence", found)
	}

	// A new deletion that works settles both.
	again := r.Start(clusterRun(KindDelete, "ctx", "dev"))
	r.Advance(again, "cluster:dev", ItemRunning, "")
	r.Advance(again, "cluster:dev", ItemDone, "")
	if len(r.Failures()) != 0 {
		t.Errorf("failures after a deletion that worked = %+v, want none for dev", r.Failures())
	}
}

// A cluster deletion cannot be cut once it has started, and the Verb that `:jobs` and the footers read says
// what it does (Rule 129).
func TestAClusterDeletionIsNotCancellableAndSaysDeleting(t *testing.T) {
	if KindDelete.Cancellable() {
		t.Error("a deletion is cancellable: half deleted is worse than deleted (D7)")
	}
	if got := KindDelete.Verb(); got != "Deleting" {
		t.Errorf("Verb() = %q, want Deleting", got)
	}
}

// A stop or a start that worked says the cluster is in the state that was asked for: the failure of the
// opposite operation on the same cluster is no longer news (OC-70). Only the other kind, only the exact target,
// only the context of the run; a failed one forgets nothing.
func TestASuccessfulStopOrStartForgetsTheFailureOfTheOtherOne(t *testing.T) {
	for _, tc := range []struct{ done, forgotten Kind }{{KindStart, KindStop}, {KindStop, KindStart}} {
		t.Run(string(tc.done), func(t *testing.T) {
			r := New()
			settle := func(kind Kind, contextName, name string, state ItemState) {
				id := r.Start(clusterRun(kind, contextName, name))
				r.Advance(id, "cluster:"+name, ItemRunning, "")
				r.Advance(id, "cluster:"+name, state, "The cluster operation failed — check logs")
			}
			settle(tc.forgotten, "ctx", "dev", ItemFailed)
			settle(tc.forgotten, "ctx", "dev-2", ItemFailed)
			settle(tc.forgotten, "other", "dev", ItemFailed)
			settle(tc.done, "ctx", "dev", ItemFailed)

			settle(tc.done, "ctx", "dev", ItemSkipped)
			if !has(r, keyOf(tc.forgotten, "cluster:dev", "ctx")) {
				t.Error("a skipped run forgot the failure of the other operation")
			}

			// A running item that is not settled forgets nothing either.
			id := r.Start(clusterRun(tc.done, "ctx", "dev"))
			r.Advance(id, "cluster:dev", ItemRunning, "")
			if !has(r, keyOf(tc.forgotten, "cluster:dev", "ctx")) {
				t.Error("a run that is still running forgot the failure of the other operation")
			}
			r.Advance(id, "cluster:dev", ItemDone, "")

			if has(r, keyOf(tc.forgotten, "cluster:dev", "ctx")) {
				t.Errorf("the failure of the %s of dev is still remembered after a %s worked", tc.forgotten, tc.done)
			}
			if !has(r, keyOf(tc.forgotten, "cluster:dev-2", "ctx")) {
				t.Error("the success forgot the failure of another cluster: the target matches exactly")
			}
			if !has(r, keyOf(tc.forgotten, "cluster:dev", "other")) {
				t.Error("the success forgot a failure of another context")
			}
			if has(r, keyOf(tc.done, "cluster:dev", "ctx")) {
				t.Error("the failure of the same kind was not cleared by its own success")
			}
		})
	}
}

func TestASuccessfulStopOrStartLeavesTheFailuresOfOtherKindsAlone(t *testing.T) {
	r := New()
	id := r.Start(clusterRun(KindProvision, "ctx", "dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")
	r.Advance(id, "cluster:dev", ItemFailed, "The cluster operation failed — check logs")

	id = r.Start(clusterRun(KindStart, "ctx", "dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")
	r.Advance(id, "cluster:dev", ItemDone, "")

	if !has(r, keyOf(KindProvision, "cluster:dev", "ctx")) {
		t.Error("a start that worked forgot the failure of the creation, which says the cluster was never made")
	}
}
