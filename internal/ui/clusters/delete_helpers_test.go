package clusters

import (
	"context"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a (DEVDESK-883), the machinery of a cluster deletion: what the view must provide for the tests of
// this PR to compile. The plan is .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md, 6.3 and 7 (A3, A4).
// There is no gesture yet (65b): `D` stays greyed, and a deletion is started by a test that builds the value
// the confirmation will build, here in a _test.go file. That is the one place, besides
// (Model).handleDeleteConfirmed of 65b, where a confirmedDeletion literal may be written (guard G12b, 65b).
//
//	package clusters (internal/ui/clusters)
//	  type confirmedDeletion struct { backend cluster.Backend; name cluster.Name }
//	  var deleteContext func() (context.Context, context.CancelFunc)   // 2 min (deleteTimeout), a seam
//	  const deleteTimeout = 2 * time.Minute
//	  func (m Model) startDeletion(c confirmedDeletion) (tea.Model, tea.Cmd)
//	  func waitForLaneToDeleteCmd(ctx context.Context, contextName string, c confirmedDeletion) tea.Cmd
//	  func runDeletionCmd(c confirmedDeletion, contextName string, release func()) tea.Cmd
//	  type ClusterDeleteStartedMsg struct{ deletion confirmedDeletion; context string; release func() }
//	    (Transition(), Next(), Abandon(): jobs.Reporter, jobs.Continuer, jobs.Abandoner)
//	  type ClusterDeletedMsg struct{ Name cluster.Name; Context string; Err error }  (Transition(): jobs.Reporter)
//	  func acquireLane(ctx context.Context, lane *cluster.Lane) (release func(), err error)
//	  func recoverOperation(op cluster.Operation, name cluster.Name, msg *tea.Msg, failed func(error) tea.Msg)
//	  Model: field deleting map[string]bool; methods beingDeleted(name string) bool,
//	         operationLine() (components.Status, bool) (the renamed creationLine), handleDeleted
//	  components.ItemCluster ("cluster" / "clusters")

// useDeleteContext replaces the context Delete runs in (production: 2 minutes).
func useDeleteContext(t *testing.T, f func() (context.Context, context.CancelFunc)) {
	t.Helper()
	previous := deleteContext
	deleteContext = f
	t.Cleanup(func() { deleteContext = previous })
}

// existingName parses the name of a cluster that already exists (the rule of the names the tool reports).
func existingName(t testing.TB, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseName(s)
	if err != nil {
		t.Fatalf("ParseName(%q): %v", s, err)
	}
	return n
}

// mustExisting parses the name of an existing cluster that a test wrote itself.
func mustExisting(name string) cluster.Name {
	n, err := cluster.ParseName(name)
	if err != nil {
		panic(err)
	}
	return n
}

// confirmedDeletionFor builds what the confirmation of a deletion freezes, in a _test.go file.
func confirmedDeletionFor(t testing.TB, b cluster.Backend, name string) confirmedDeletion {
	t.Helper()
	return confirmedDeletion{backend: b, name: existingName(t, name)}
}

// startDeletionOf runs startDeletion and returns the registration the router would receive.
func startDeletionOf(t *testing.T, m Model, c confirmedDeletion) (Model, jobs.StartMsg) {
	t.Helper()
	next, cmd := m.startDeletion(c)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("startDeletion returned %T, want clusters.Model", next)
	}
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("startDeletion asked the router for no run (no jobs.StartMsg); footer %q", model.footer.Text())
	}
	return model, start
}

// deletionStartedBy runs the Work of a registration: it waits for the lane, then says the deletion started.
func deletionStartedBy(t *testing.T, start jobs.StartMsg) ClusterDeleteStartedMsg {
	t.Helper()
	if start.Work == nil {
		t.Fatal("the registration has no Work")
	}
	msg := testutil.Msg(start.Work(ctxName))
	started, ok := msg.(ClusterDeleteStartedMsg)
	if !ok {
		t.Fatalf("the work answered %T, want ClusterDeleteStartedMsg", msg)
	}
	return started
}

// deletedBy runs the next step of a started deletion and returns its outcome.
func deletedBy(t *testing.T, started ClusterDeleteStartedMsg) ClusterDeletedMsg {
	t.Helper()
	cmd := started.Next()
	if cmd == nil {
		t.Fatal("Next() = nil: the deletion would never go out")
	}
	msg := testutil.Msg(cmd)
	deleted, ok := msg.(ClusterDeletedMsg)
	if !ok {
		t.Fatalf("the deletion answered %T, want ClusterDeletedMsg", msg)
	}
	return deleted
}

// deletion admits a deletion of name in a context, queued, as the router would after startDeletion.
func (r *registryAt) deletion(contextName, name string) jobs.JobID {
	n := mustExisting(name)
	run := jobs.NewRun(jobs.KindDelete, command.ViewClusters, contextName, name, n.JobTarget()).
		WithDisplay(n.JobTarget(), n.JobDisplay())
	return r.Start(run)
}

// startDeleted moves the deletion to running at the registry's clock.
func (r *registryAt) startDeleted(id jobs.JobID, name string) {
	r.Advance(id, mustExisting(name).JobTarget(), jobs.ItemRunning, "")
}

// finishDeleted settles the deletion.
func (r *registryAt) finishDeleted(id jobs.JobID, name string, state jobs.ItemState, detail string) {
	r.Advance(id, mustExisting(name).JobTarget(), state, detail)
}

// ── Bounded waits on a goroutine ─────────────────────────────────────────────

const chainBound = 2 * time.Second

// answerIn runs f in a goroutine and returns the channel that receives its result.
func answerIn(f func() any) <-chan any {
	ch := make(chan any, 1)
	go func() { ch <- f() }()
	return ch
}

// receive waits, bounded, for a message of type T.
func receive[T any](t *testing.T, ch <-chan any, what string) T {
	t.Helper()
	select {
	case got := <-ch:
		typed, ok := got.(T)
		if !ok {
			var zero T
			t.Fatalf("%s answered %T, want %T", what, got, zero)
		}
		return typed
	case <-time.After(chainBound):
		t.Fatalf("%s never answered", what)
	}
	var zero T
	return zero
}

// stays reports whether nothing arrives on ch for a short while.
func stays(ch <-chan any) (any, bool) {
	select {
	case got := <-ch:
		return got, false
	case <-time.After(100 * time.Millisecond):
		return nil, true
	}
}
