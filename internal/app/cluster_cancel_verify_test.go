package app

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
)

// OC-64b (DEVDESK-882), the router's half: the compensation of a cancelled creation is verified
// under the lane, through the real chain (the form of :clusters, the cluster lane, the fake backend and `K`
// of :jobs). The late node of the measurement (docs/measurements/2026-12-03-cluster-cancel.md) is the fake's
// ReappearAfterDelete: the first delete is followed by a node that appears after it. The settle is neutralised
// by TestMain (clusters.SwapSettleWaitForTest), so nothing waits.

func TestANodeThatAppearsAfterTheCompensationIsDeletedAgainThroughTheRouter(t *testing.T) {
	b := newCancelBench(t)
	b.fake.ReappearAfterDelete = 1
	run := runningCreation(t, b)
	b.p.command("jobs")

	b.p.key("K")
	b.p.settle()

	if got := b.fake.DeleteCalls(); got != 2 {
		t.Fatalf("Delete was called %d times, want 2: the late node is deleted by the second attempt", got)
	}
	var journal []string
	for _, c := range b.fake.Calls() {
		journal = append(journal, string(c.Op)+" "+c.Name)
	}
	if got := strings.Join(journal, ", "); got != "create dev-2, delete dev-2, delete dev-2" {
		t.Errorf("the backend saw %q, want the creation, then two deletes of the same cluster", got)
	}
	after := provisionRun(t, b)
	if after.ID != run.ID || after.State() != jobs.RunCancelled || !after.Finished() || after.Leftover() {
		t.Errorf("run %d reads %q (finished %v, leftover %v), want a cancelled run, settled and clean", after.ID, after.State(), after.Finished(), after.Leftover())
	}
	if listed, _ := b.fake.List(t.Context()); len(listed) != 2 {
		t.Errorf("the backend lists %d clusters, want the two it had before: the late node is gone", len(listed))
	}
}

func TestACompensationThatCannotRemoveTheLateNodeReadsCancelledPartialThroughTheRouter(t *testing.T) {
	b := newCancelBench(t)
	b.fake.ReappearAfterDelete = 9
	runningCreation(t, b)
	b.p.command("jobs")

	b.p.key("K")
	b.p.settle()

	if got := b.fake.DeleteCalls(); got != 2 {
		t.Errorf("Delete was called %d times, want 2 and no more", got)
	}
	run := provisionRun(t, b)
	if run.State() != jobs.RunCancelled || !run.Leftover() {
		t.Fatalf("the run reads %q (leftover %v), want cancelled with a leftover", run.State(), run.Leftover())
	}
	var found bool
	for _, f := range b.a.jobs.Failures() {
		if f.Kind == jobs.KindProvision && f.Target == "cluster:dev-2" {
			found = true
			if f.Detail != cluster.MsgCancelLeftover {
				t.Errorf("the failure says %q, want %q", f.Detail, cluster.MsgCancelLeftover)
			}
		}
	}
	if !found {
		t.Errorf("no failure of cluster:dev-2 in the memory: %+v", b.a.jobs.Failures())
	}
	if frame := clustersFrame(b.a); !strings.Contains(frame, "cancelled, partial") {
		t.Errorf(":jobs does not say cancelled, partial:\n%s", frame)
	}
	// The lane came back: the verification does not keep it.
	b.p.command("clusters")
	b.p.key("N")
	b.create()
	if got := b.fake.CreateCalls(); got != 2 {
		t.Errorf("Create was called %d times, want 2: the lane was kept by a verification that gave up", got)
	}
}
