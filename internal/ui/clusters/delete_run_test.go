package clusters

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a (DEVDESK-883), step A3: the chain of a cluster deletion, from the registration the view hands the
// router to the outcome message. It is the chain of a creation (create_run_test.go) on the same lane:
//
//	startDeletion (Update: registers a QUEUED run, starts nothing)
//	  -> jobs.StartMsg{Work, Cancel}               the router admits the run and calls Work
//	  -> waitForLaneToDeleteCmd: operations.Acquire(queue context)
//	  -> ClusterDeleteStartedMsg                   Reporter: running; Continuer: Next runs the deletion
//	  -> runDeletionCmd: defer release(); home; dedicated path; Delete under deleteContext()
//	  -> ClusterDeletedMsg                         Reporter: done, failed or skipped
//
// The lane is released in the goroutine that ran Delete, whatever happens, and never taken when the wait
// ended first. These tests build the value the confirmation will build (confirmedDeletionFor); the gesture
// is 65b. The target of the run is `cluster:<name>` of a KindDelete run: `:ws` also deletes, with absolute
// paths as targets, and the prefix keeps the two apart.

// ── Registering ──────────────────────────────────────────────────────────────

func TestStartDeletionRegistersAQueuedDeleteAndCallsNothing(t *testing.T) {
	useLane(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := newModel(t)

	_, start := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))

	run := start.Run
	if run.Kind != jobs.KindDelete || run.Origin != command.ViewClusters || run.Label != "dev" {
		t.Errorf("run = %s from %s labelled %q, want delete from the clusters view labelled dev", run.Kind, run.Origin, run.Label)
	}
	if len(run.Items) != 1 {
		t.Fatalf("the run holds %d items, want 1", len(run.Items))
	}
	item := run.Items[0]
	if item.Target != "cluster:dev" || item.Display != "cluster 'dev'" || item.State != jobs.ItemQueued {
		t.Errorf("item = %q (%q) %s, want cluster:dev (cluster 'dev') queued: nothing is running until the lane is held", item.Target, item.Display, item.State)
	}
	if start.Cancel == nil {
		t.Error("the registration has no Cancel: a deletion still waiting for the lane could not be cancelled from :jobs")
	}
	if start.Work == nil {
		t.Error("the registration has no Work")
	}
	if start.Invocation != "" {
		t.Errorf("Invocation = %q: no MCP call deletes a cluster", start.Invocation)
	}
	// Rule 110: Update and the Cmd that registers do nothing to the machine.
	if got := fake.DeleteCalls(); got != 0 {
		t.Errorf("Delete was called %d times by startDeletion, want 0: nothing runs in Update", got)
	}
	if !laneIsFree(t) {
		t.Error("the lane is taken by startDeletion: it is taken when the work runs, in a Cmd")
	}
}

// ── Refusing ─────────────────────────────────────────────────────────────────

const (
	beingDeletedWarning = "Cluster 'dev' is already being deleted"
	stillCreatedWarning = "Cluster 'dev' is still being created — wait for the creation to end"
)

// refusedWith runs startDeletion and requires a Warn and no registration.
func refusedWith(t *testing.T, m Model, c confirmedDeletion, want string) Model {
	t.Helper()
	next, cmd := m.startDeletion(c)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("startDeletion returned %T, want clusters.Model", next)
	}
	if start, registered := testutil.MsgOf[jobs.StartMsg](cmd); registered {
		t.Fatalf("a deletion that must be refused registered a run: %+v", start.Run)
	}
	if got := model.footer.Text(); got != want {
		t.Errorf("footer = %q, want exactly %q", got, want)
	}
	if model.footer.Level() != components.LevelWarning {
		t.Errorf("level = %v, want Warn: nothing failed, the action cannot be honored as asked", model.footer.Level())
	}
	return model
}

func TestASecondDeletionOfTheSameNameIsRefusedBeforeTheBroadcast(t *testing.T) {
	useLane(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := newModel(t)
	c := confirmedDeletionFor(t, fake, "dev")

	m, _ = startDeletionOf(t, m, c)
	// No jobs.ChangedMsg came back yet: the decision is made by the Update that started the first.
	refusedWith(t, m, c, beingDeletedWarning)
}

func TestADeletionAlreadyInTheRegistryIsRefusedInAnyContext(t *testing.T) {
	for _, contextName := range []string{ctxName, "other"} {
		t.Run(contextName, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			reg.deletion(contextName, "dev")
			m := feed(t, newModel(t), reg.changed(ctxName))

			refusedWith(t, m, confirmedDeletionFor(t, fakeBackend(), "dev"), beingDeletedWarning)
		})
	}
	t.Run("running", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.startDeleted(reg.deletion("other", "dev"), "dev")
		m := feed(t, newModel(t), reg.changed(ctxName))

		refusedWith(t, m, confirmedDeletionFor(t, fakeBackend(), "dev"), beingDeletedWarning)
	})
}

func TestADeletionOfAClusterBeingCreatedIsRefused(t *testing.T) {
	c := func(t *testing.T) confirmedDeletion { return confirmedDeletionFor(t, fakeBackend(), "dev") }

	t.Run("queued", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.provision(ctxName, "dev")
		refusedWith(t, feed(t, newModel(t), reg.changed(ctxName)), c(t), stillCreatedWarning)
	})
	t.Run("running, in another context", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.start(reg.provision("other", "dev"), "dev")
		refusedWith(t, feed(t, newModel(t), reg.changed(ctxName)), c(t), stillCreatedWarning)
	})
	t.Run("started by this view and not broadcast yet", func(t *testing.T) {
		useLane(t)
		m, _ := startOf(t, newModel(t), confirmedFor(t, fakeBackend(), "dev", profileFor("dev")))
		refusedWith(t, m, c(t), stillCreatedWarning)
	})
	t.Run("the creation of another name does not refuse", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.start(reg.provision(ctxName, "prod"), "prod")
		reg.provision(ctxName, "dev-2")
		m := feed(t, newModel(t), reg.changed(ctxName))
		startDeletionOf(t, m, c(t))
	})
	t.Run("a creation that ended does not refuse", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		id := reg.provision(ctxName, "dev")
		reg.start(id, "dev")
		reg.finish(id, "dev", jobs.ItemDone, "")
		startDeletionOf(t, feed(t, newModel(t), reg.changed(ctxName)), c(t))
	})
}

// `:ws` and the file browser delete too: their targets are absolute paths, and only a `cluster:` target
// holds a cluster name.
func TestAForgeDeletionDoesNotHoldAClusterName(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.Start(jobs.NewImmediateRun(jobs.KindDelete, command.ViewWorkspaces, ctxName, "dev", "/home/u/dev"))
	reg.Start(jobs.NewImmediateRun(jobs.KindDelete, command.ViewFiles, ctxName, "dev", "dev"))
	m := feed(t, newModel(t), reg.changed(ctxName))

	if m.beingDeleted("dev") {
		t.Error("beingDeleted(dev) = true for the deletion of a directory named dev")
	}
	startDeletionOf(t, m, confirmedDeletionFor(t, fakeBackend(), "dev"))
}

func TestAFinishedDeletionDoesNotHoldItsName(t *testing.T) {
	reg := newRegistryAt(startAt)
	done := reg.deletion(ctxName, "dev")
	reg.startDeleted(done, "dev")
	reg.finishDeleted(done, "dev", jobs.ItemDone, "")
	failed := reg.deletion(ctxName, "ci")
	reg.finishDeleted(failed, "ci", jobs.ItemFailed, "x")
	live := reg.deletion("other", "queued")
	running := reg.deletion(ctxName, "running")
	reg.startDeleted(running, "running")
	m := feed(t, newModel(t), reg.changed(ctxName))

	for name, want := range map[string]bool{"dev": false, "ci": false, "queued": true, "running": true, "never": false, "": false} {
		if got := m.beingDeleted(name); got != want {
			t.Errorf("beingDeleted(%q) = %v, want %v", name, got, want)
		}
	}
	_ = live
}

func TestStartDeletionRefusesTheZeroNameAndNoBackend(t *testing.T) {
	m := newModel(t)

	refusedWith(t, m, confirmedDeletion{backend: fakeBackend(), name: cluster.Name{}}, "DevDesk cannot delete a cluster with this name")
	refusedWith(t, m, confirmedDeletion{backend: nil, name: existingName(t, "dev")}, reasonDetecting)
}

// ── The lane ─────────────────────────────────────────────────────────────────

func TestTheDeletionWaitsForTheLaneThenStarts(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

	started := deletionStartedBy(t, start)

	tr := started.Transition()
	if tr.Kind != jobs.KindDelete || tr.Target != "cluster:dev" || tr.State != jobs.ItemRunning {
		t.Errorf("Transition = %s %q %s, want delete cluster:dev running", tr.Kind, tr.Target, tr.State)
	}
	if tr.Cancel != nil {
		t.Error("the running transition carries a Cancel: a started deletion cannot be cut (D7: half deleted is worse than deleted)")
	}
	if tr.Discover {
		t.Error("the running transition says Discover: the item was registered with the run")
	}
	if started.Next() == nil {
		t.Error("Next() = nil: the deletion would never go out")
	}
	if !laneIsHeld(t) {
		t.Error("the lane is free between the start message and the deletion: another operation could slip in")
	}
	if fake.DeleteCalls() != 0 {
		t.Error("Delete was called by the wait: it is the next step's")
	}

	deleted := deletedBy(t, started)
	if deleted.Err != nil {
		t.Fatalf("Delete = %v", deleted.Err)
	}
	if !laneIsFree(t) {
		t.Error("the lane is still held after the deletion")
	}
}

// The outcome carries the context the router stamped the run with, so a view of another context shows and
// reads nothing for it.
func TestTheOutcomeCarriesTheContextOfTheRouter(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

	started := receive[ClusterDeleteStartedMsg](t, answerIn(func() any { return testutil.Msg(start.Work("context-a")) }), "the work")
	deleted := deletedBy(t, started)

	if deleted.Context != "context-a" {
		t.Errorf("Context = %q, want the context of the router, context-a", deleted.Context)
	}
	if deleted.Name != existingName(t, "dev") {
		t.Errorf("Name = %q, want dev", deleted.Name)
	}
}

func TestTheCancelOfTheRegistrationEndsTheWaitForTheLaneOfADeletion(t *testing.T) {
	useLane(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))
	start.Cancel()

	msg := testutil.Msg(start.Work("ctx"))
	deleted, ok := msg.(ClusterDeletedMsg)
	if !ok {
		t.Fatalf("the work answered %T after Cancel, want ClusterDeletedMsg (nothing started)", msg)
	}
	if !errors.Is(deleted.Err, context.Canceled) {
		t.Errorf("Err = %v, want context.Canceled", deleted.Err)
	}
	if deleted.Name != existingName(t, "dev") || deleted.Context != "ctx" {
		t.Errorf("outcome = %q in %q, want dev in ctx", deleted.Name, deleted.Context)
	}
	if fake.DeleteCalls() != 0 {
		t.Error("Delete was called for a deletion that was cancelled before it started")
	}
	if !laneIsFree(t) {
		t.Error("the lane was taken by a deletion that was cancelled")
	}
}

// A deletion that waits for the lane is cancelled from :jobs without anything being started: the lane is
// never handed to it, and it stays where it was.
func TestADeletionCancelledInTheQueueStartsNothing(t *testing.T) {
	useLane(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

	holder, err := operations.Acquire(context.Background()) // another operation holds the lane
	if err != nil {
		t.Fatal(err)
	}
	answer := answerIn(func() any { return testutil.Msg(start.Work("ctx")) })
	if got, quiet := stays(answer); !quiet {
		t.Fatalf("the deletion answered %T while the lane is held", got)
	}
	start.Cancel()

	deleted := receive[ClusterDeletedMsg](t, answer, "the cancelled deletion")
	if !errors.Is(deleted.Err, context.Canceled) {
		t.Errorf("Err = %v, want context.Canceled", deleted.Err)
	}
	tr := deleted.Transition()
	if tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail || tr.Target != "cluster:dev" || tr.Kind != jobs.KindDelete {
		t.Errorf("Transition = %+v, want delete cluster:dev skipped with the cancelled detail", tr)
	}
	if fake.DeleteCalls() != 0 {
		t.Error("Delete was called for a deletion that was cancelled in the queue")
	}
	if !laneIsHeld(t) {
		t.Error("the lane changed hands: the holder lost it, or the cancelled deletion took it")
	}
	holder()
	if !laneIsFree(t) {
		t.Error("the lane was taken by the cancelled deletion once the holder ended")
	}
}

// ── The deletion itself ──────────────────────────────────────────────────────

func TestNextDeletesWithTheDedicatedKubeconfigAndReleasesTheLane(t *testing.T) {
	useLane(t)
	home := isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0), clusterOf("prod", 1, 0))
	_, start := startDeletionOf(t, modelAtHome(t), confirmedDeletionFor(t, fake, "dev"))

	deleted := deletedBy(t, deletionStartedBy(t, start))

	if deleted.Err != nil || deleted.Name != existingName(t, "dev") {
		t.Fatalf("outcome = %+v, want dev with no error", deleted)
	}
	if tr := deleted.Transition(); tr.State != jobs.ItemDone || tr.Target != "cluster:dev" || tr.Kind != jobs.KindDelete || tr.Detail != "" {
		t.Errorf("Transition = %+v, want delete cluster:dev done", tr)
	}
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("the journal holds %d calls, want exactly one: %+v", len(calls), calls)
	}
	want := filepath.Join(home, ".kube", "devdesk-dev.yaml")
	if calls[0].Op != cluster.OpDelete || calls[0].Name != "dev" || calls[0].Kubeconfig != want {
		t.Errorf("call = %+v, want a delete of dev with the dedicated kubeconfig %q", calls[0], want)
	}
	if calls[0].Kubeconfig == filepath.Join(home, ".kube", "config") {
		t.Error("the deletion was given ~/.kube/config")
	}
	if got := fake.DeleteCalls(); got != 1 {
		t.Errorf("Delete was called %d times, want once", got)
	}
	listed, _ := fake.List(context.Background())
	if len(listed) != 1 || listed[0].Name != "prod" {
		t.Errorf("clusters after the deletion = %v, want only prod: one cluster, never all", listed)
	}
	if !laneIsFree(t) {
		t.Error("the lane is not free after a successful deletion")
	}
}

// The path comes from the home directory at the time Delete runs, through the seam, and from the validated
// name: never from what a list reported for the row (ClusterRow.Kubeconfig carries no authority).
func TestTheDeletionPathIsComputedFromTheHomeSeamAndNotFromTheRow(t *testing.T) {
	useLane(t)
	home := t.TempDir()
	calls := useHome(t, home, nil)
	fake := fakeBackend(clusterOf("dev-2", 1, 0))
	poisoned := ClusterRow{Cluster: clusterOf("dev-2", 1, 0), Origin: cluster.OriginDevDesk, Kubeconfig: "/poisoned/devdesk-dev-2.yaml"}
	m := loadedWith(t, newModel(t), prereqOK(), poisoned)
	_, start := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev-2"))

	deleted := deletedBy(t, deletionStartedBy(t, start))

	if deleted.Err != nil {
		t.Fatalf("Delete = %v: the fake refuses a path that is not the dedicated one", deleted.Err)
	}
	if *calls != 1 {
		t.Errorf("the home directory was asked %d times, want once", *calls)
	}
	got := fake.Calls()
	if len(got) != 1 || got[0].Kubeconfig != filepath.Join(home, ".kube", "devdesk-dev-2.yaml") {
		t.Errorf("journal = %+v, want the path computed from the home seam", got)
	}
}

// A step that holds no lane starts nothing, and one that holds the lane but has no backend gives it back.
func TestNextWithoutReleaseOrBackend(t *testing.T) {
	useLane(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))

	if cmd := (ClusterDeleteStartedMsg{deletion: confirmedDeletionFor(t, fake, "dev")}).Next(); cmd != nil {
		t.Error("a message with no lane to give back returned a Cmd: it would delete without the lane")
	}
	if cmd := (ClusterDeleteStartedMsg{}).Next(); cmd != nil {
		t.Error("the zero message returned a Cmd")
	}
	if fake.DeleteCalls() != 0 {
		t.Error("Delete was called by a message with no lane")
	}

	release, err := operations.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	given := 0
	msg := ClusterDeleteStartedMsg{deletion: confirmedDeletion{name: existingName(t, "dev")}, release: func() { given++; release() }}
	if cmd := msg.Next(); cmd != nil {
		t.Error("a message with no backend returned a Cmd")
	}
	if given != 1 {
		t.Errorf("the lane was given back %d times, want once", given)
	}
	if !laneIsFree(t) {
		t.Error("the lane is still held by a message with no backend")
	}
}

func TestAbandonGivesTheLaneBackWithoutDeleting(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))
	started := deletionStartedBy(t, start)
	if !laneIsHeld(t) {
		t.Fatal("setup: the lane is not held by the started deletion")
	}

	started.Abandon()

	if !laneIsFree(t) {
		t.Error("Abandon left the lane held: every later operation would wait for ever")
	}
	if fake.DeleteCalls() != 0 {
		t.Error("Abandon deleted the cluster")
	}
	ClusterDeleteStartedMsg{}.Abandon() // the zero value is safe

	// It gives the lane back once: a second call would hand away a lane that someone else holds by then.
	given := 0
	ClusterDeleteStartedMsg{release: func() { given++ }}.Abandon()
	if given != 1 {
		t.Errorf("Abandon gave the lane back %d times, want once", given)
	}
}

func TestNoHomeDeletesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		home string
		err  error
	}{
		{"the home directory cannot be found", "", errors.New("$HOME is not defined")},
		{"the home directory is relative", "relative/home", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			useHome(t, tc.home, tc.err)
			fake := fakeBackend(clusterOf("dev", 1, 0))
			_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

			deleted := deletedBy(t, deletionStartedBy(t, start))

			var classified *cluster.Error
			if !errors.As(deleted.Err, &classified) || classified.Class != cluster.ClassUnknown || classified.Op != cluster.OpDelete {
				t.Fatalf("Err = %v, want a failure of class unknown on a deletion", deleted.Err)
			}
			if got := cluster.LogText(deleted.Err); !strings.Contains(got, "the home directory cannot be found") {
				t.Errorf("LogText = %q, want the cause named for the log", got)
			}
			if got := cluster.UserMessage(deleted.Err); got != cluster.MsgFailed {
				t.Errorf("UserMessage = %q, want the fixed %q", got, cluster.MsgFailed)
			}
			if tr := deleted.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgFailed {
				t.Errorf("Transition = %+v, want failed with the fixed sentence", tr)
			}
			if fake.DeleteCalls() != 0 {
				t.Error("Delete was called with no home directory to compute the kubeconfig from")
			}
			if !laneIsFree(t) {
				t.Error("the lane is still held")
			}
		})
	}
}

// The lane comes back whatever the outcome (a lane held for ever blocks every later creation and deletion).
func TestTheLaneIsReleasedWhateverTheOutcomeOfADeletion(t *testing.T) {
	unsafe := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, existingName(t, "dev"), "mode 0644", nil)
	for _, tc := range []struct {
		name      string
		setup     func(t *testing.T, fake *clustertest.Fake)
		wantCalls int
		check     func(t *testing.T, d ClusterDeletedMsg)
	}{
		{"the deletion succeeds", func(*testing.T, *clustertest.Fake) {}, 1, func(t *testing.T, d ClusterDeletedMsg) {
			if d.Err != nil {
				t.Errorf("Err = %v", d.Err)
			}
		}},
		{"the tool refuses", func(_ *testing.T, f *clustertest.Fake) { f.DeleteErr = unsafe }, 1, func(t *testing.T, d ClusterDeletedMsg) {
			if !errors.Is(d.Err, cluster.ErrKubeconfigUnsafe) {
				t.Errorf("Err = %v, want the class of the backend", d.Err)
			}
		}},
		{"the deletion context already expired", func(t *testing.T, _ *clustertest.Fake) {
			useDeleteContext(t, func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			})
		}, 1, func(t *testing.T, d ClusterDeletedMsg) {
			if cluster.ClassOf(d.Err) != cluster.ClassTimeout {
				t.Errorf("Err = %v, want a timeout", d.Err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			fake := fakeBackend(clusterOf("dev", 1, 0))
			tc.setup(t, fake)
			_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

			deleted := deletedBy(t, deletionStartedBy(t, start))

			tc.check(t, deleted)
			if got := fake.DeleteCalls(); got != tc.wantCalls {
				t.Errorf("Delete was called %d times, want %d", got, tc.wantCalls)
			}
			if !laneIsFree(t) {
				t.Error("the lane is still held: every later operation would wait for ever")
			}
		})
	}
}

// deletePanicker is a backend whose Delete panics.
type deletePanicker struct{ *clustertest.Fake }

func (deletePanicker) Delete(context.Context, cluster.Name, string) error {
	panic("boom\x1b[31mred\x07")
}

// A panic in Delete does not keep the lane, and ends the item with a failure instead of leaving it running:
// the stack goes to the log, redacted and with no raw control character of the panic value.
func TestAPanicOfTheBackendEndsTheDeletion(t *testing.T) {
	useLane(t)
	isolateHome(t)
	logged := capturedLog(t)
	b := deletePanicker{fakeBackend(clusterOf("dev", 1, 0))}
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, b, "dev"))
	started := deletionStartedBy(t, start)

	deleted := deletedBy(t, started)

	var classified *cluster.Error
	if !errors.As(deleted.Err, &classified) || classified.Class != cluster.ClassUnknown || classified.Op != cluster.OpDelete {
		t.Fatalf("Err = %v, want a failure of class unknown on a deletion", deleted.Err)
	}
	if deleted.Name != existingName(t, "dev") || deleted.Context != ctxName {
		t.Errorf("outcome = %q in %q, want dev in %s: the item must be settled", deleted.Name, deleted.Context, ctxName)
	}
	if got := cluster.LogText(deleted.Err); !strings.Contains(got, "the deletion stopped unexpectedly") {
		t.Errorf("LogText = %q, want the cause named for the log", got)
	}
	if got := cluster.UserMessage(deleted.Err); got != cluster.MsgFailed {
		t.Errorf("UserMessage = %q, want the fixed %q", got, cluster.MsgFailed)
	}
	if !laneIsFree(t) {
		t.Error("a panic in Delete left the lane held")
	}
	log := logged.String()
	if !strings.Contains(log, "ERROR [ui/clusters] delete dev: panic: ") || !strings.Contains(log, "boom") {
		t.Errorf("log = %q, want the panic named with its operation and cluster", log)
	}
	if !strings.Contains(log, "goroutine") {
		t.Errorf("log = %q, want the stack", log)
	}
	if strings.ContainsAny(log, "\x1b\x07") {
		t.Errorf("a control character of the panic value reached the log: %q", log)
	}
}

// ── Not cut once started (D7, criterion 5) ───────────────────────────────────

// The deletion runs in a context of its own: cancelling the queue's (what `:jobs` does to a run) after the
// deletion started cuts nothing. Half deleted is worse than deleted.
func TestCancellingAStartedDeletionCutsNothing(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	fake.HoldDelete = make(chan struct{})
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))
	started := deletionStartedBy(t, start)
	done := answerIn(func() any { return testutil.Msg(started.Next()) })
	select {
	case <-fake.DeleteStarted():
	case <-time.After(chainBound):
		t.Fatal("the deletion never reached Delete")
	}

	start.Cancel() // the context of the queue ends while Delete runs
	if got, quiet := stays(done); !quiet {
		t.Fatalf("the deletion ended (%+v) when the context of the queue was cancelled", got)
	}
	fake.HoldDelete <- struct{}{}

	deleted := receive[ClusterDeletedMsg](t, done, "the deletion")
	if deleted.Err != nil {
		t.Errorf("Err = %v, want the deletion to complete: a started deletion is not cut", deleted.Err)
	}
	if listed, _ := fake.List(context.Background()); len(listed) != 0 {
		t.Errorf("clusters after the deletion = %v, want none", listed)
	}
}

func TestADeletionPastItsDeadlineFails(t *testing.T) {
	t.Run("an expired context", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		useDeleteContext(t, func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		})
		fake := fakeBackend(clusterOf("dev", 1, 0))
		_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

		deleted := deletedBy(t, deletionStartedBy(t, start))

		tr := deleted.Transition()
		if tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgDeleteTimeout {
			t.Errorf("Transition = %s %q, want failed with %q", tr.State, tr.Detail, cluster.MsgDeleteTimeout)
		}
		if got := fake.Calls(); len(got) != 0 {
			t.Errorf("journal = %+v: a call whose context had ended is not recorded", got)
		}
	})
	t.Run("a deadline that passes while it runs", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		useDeleteContext(t, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 30*time.Millisecond)
		})
		fake := fakeBackend(clusterOf("dev", 1, 0))
		fake.HoldDelete = make(chan struct{})
		_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

		deleted := deletedBy(t, deletionStartedBy(t, start))

		tr := deleted.Transition()
		if tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgDeleteTimeout {
			t.Errorf("Transition = %s %q, want failed with %q", tr.State, tr.Detail, cluster.MsgDeleteTimeout)
		}
		if listed, _ := fake.List(context.Background()); len(listed) != 1 {
			t.Errorf("clusters after a timed out deletion = %v, want the cluster kept: it is half deleted, not gone", listed)
		}
		if !laneIsFree(t) {
			t.Error("the lane is still held after the deadline")
		}
	})
}

// The default context is bounded by deleteTimeout and owes nothing to the queue's: Background with a
// deadline, so cancelling a run cannot end it.
func TestTheDeleteContextIsBoundedAndIndependent(t *testing.T) {
	if deleteTimeout != 2*time.Minute {
		t.Errorf("deleteTimeout = %v, want 2m (hypothesis: six times the worst measured delete, to recalibrate with OC-68)", deleteTimeout)
	}
	ctx, cancel := deleteContext()
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("the deletion context has no deadline: a hung tool would hold the lane for ever")
	}
	if left := time.Until(deadline); left > deleteTimeout || left < deleteTimeout-10*time.Second {
		t.Errorf("the deletion context ends in %v, want about %v", left, deleteTimeout)
	}
	if ctx.Err() != nil {
		t.Errorf("the deletion context is born ended: %v", ctx.Err())
	}
}

// ── One lane for both operations ─────────────────────────────────────────────

func opsOf(fake *clustertest.Fake) []string {
	var out []string
	for _, call := range fake.Calls() {
		out = append(out, string(call.Op)+" "+call.Name)
	}
	return out
}

// The cluster lane serializes creations and deletions together, in arrival order: a measured deletion
// during a creation can make it fail (OC-58 section 6).
func TestCreationsAndDeletionsShareOneLaneInArrivalOrder(t *testing.T) {
	t.Run("a deletion waits for a creation", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		fake := fakeBackend(clusterOf("prod", 1, 0))
		fake.HoldCreate = make(chan struct{})
		m := newModel(t)

		_, startC := startOf(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))
		startedC := startedBy(t, startC)
		doneC := answerIn(func() any { return testutil.Msg(startedC.Next()) })
		select {
		case <-fake.CreateStarted():
		case <-time.After(chainBound):
			t.Fatal("the creation never reached Create")
		}

		_, startD := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "prod"))
		startedD := answerIn(func() any { return testutil.Msg(startD.Work("ctx")) })
		if got, quiet := stays(startedD); !quiet {
			t.Fatalf("the deletion went out (%T) while the creation holds the lane", got)
		}
		if fake.DeleteCalls() != 0 {
			t.Fatal("Delete was called while the creation holds the lane")
		}

		fake.HoldCreate <- struct{}{}
		if created := receive[ClusterCreatedMsg](t, doneC, "the creation"); created.Err != nil {
			t.Fatalf("Create = %v", created.Err)
		}
		started := receive[ClusterDeleteStartedMsg](t, startedD, "the deletion after the creation")
		if got := fake.DeleteCalls(); got != 0 {
			t.Errorf("Delete was called %d times before the deletion ran its step, want 0", got)
		}
		if deleted := deletedBy(t, started); deleted.Err != nil {
			t.Fatalf("Delete = %v", deleted.Err)
		}
		if got, want := opsOf(fake), []string{"create dev", "delete prod"}; !reflect.DeepEqual(got, want) {
			t.Errorf("operations in order = %v, want %v", got, want)
		}
	})

	t.Run("a creation waits for a deletion", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		fake := fakeBackend(clusterOf("prod", 1, 0))
		fake.HoldDelete = make(chan struct{})
		m := newModel(t)

		_, startD := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "prod"))
		startedD := deletionStartedBy(t, startD)
		doneD := answerIn(func() any { return testutil.Msg(startedD.Next()) })
		select {
		case <-fake.DeleteStarted():
		case <-time.After(chainBound):
			t.Fatal("the deletion never reached Delete")
		}

		_, startC := startOf(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))
		startedC := answerIn(func() any { return testutil.Msg(startC.Work("ctx")) })
		if got, quiet := stays(startedC); !quiet {
			t.Fatalf("the creation went out (%T) while the deletion holds the lane", got)
		}
		if fake.CreateCalls() != 0 {
			t.Fatal("Create was called while the deletion holds the lane")
		}

		fake.HoldDelete <- struct{}{}
		if deleted := receive[ClusterDeletedMsg](t, doneD, "the deletion"); deleted.Err != nil {
			t.Fatalf("Delete = %v", deleted.Err)
		}
		started := receive[ClusterCreateStartedMsg](t, startedC, "the creation after the deletion")
		fake.HoldCreate = nil
		if created := createdBy(t, started); created.Err != nil {
			t.Fatalf("Create = %v", created.Err)
		}
		if got, want := opsOf(fake), []string{"delete prod", "create dev"}; !reflect.DeepEqual(got, want) {
			t.Errorf("operations in order = %v, want %v", got, want)
		}
	})

	t.Run("two deletions go one after the other", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		fake := fakeBackend(clusterOf("dev", 1, 0), clusterOf("prod", 1, 0))
		fake.HoldDelete = make(chan struct{})
		m := newModel(t)

		_, startA := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))
		doneA := answerIn(func() any { return testutil.Msg(deletionStartedBy(t, startA).Next()) })
		select {
		case <-fake.DeleteStarted():
		case <-time.After(chainBound):
			t.Fatal("the first deletion never reached Delete")
		}
		_, startB := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "prod"))
		startedB := answerIn(func() any { return testutil.Msg(startB.Work("ctx")) })
		if got, quiet := stays(startedB); !quiet {
			t.Fatalf("the second deletion went out (%T) while the first holds the lane", got)
		}
		fake.HoldDelete <- struct{}{}
		receive[ClusterDeletedMsg](t, doneA, "the first deletion")
		started := receive[ClusterDeleteStartedMsg](t, startedB, "the second deletion")
		fake.HoldDelete = nil
		deletedBy(t, started)
		if got, want := opsOf(fake), []string{"delete dev", "delete prod"}; !reflect.DeepEqual(got, want) {
			t.Errorf("operations in order = %v, want %v", got, want)
		}
	})
}

// ── What the outcome says to the registry ────────────────────────────────────

// The sentence of a failed item is the fixed sentence of the class: the cause of the tool is for the log.
func TestTheFailedTransitionCarriesTheSentenceNeverTheCause(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	fake.DeleteErr = cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, existingName(t, "dev"), "SECRET-CAUSE", nil)
	_, start := startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))

	deleted := deletedBy(t, deletionStartedBy(t, start))

	tr := deleted.Transition()
	if tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgFailed {
		t.Errorf("Transition = %s %q, want failed with %q", tr.State, tr.Detail, cluster.MsgFailed)
	}
	if strings.Contains(tr.Detail, "SECRET-CAUSE") || strings.Contains(fmt.Sprintf("%+v", tr), "SECRET-CAUSE") {
		t.Errorf("the cause of the tool reached the transition: %+v", tr)
	}
}

func TestTheOutcomeOfADeletionIsAReporter(t *testing.T) {
	dev := existingName(t, "dev")
	for _, tc := range []struct {
		name       string
		err        error
		wantState  jobs.ItemState
		wantDetail string
	}{
		{"success", nil, jobs.ItemDone, ""},
		{"cancelled", context.Canceled, jobs.ItemSkipped, jobs.CancelledDetail},
		{"cancelled and wrapped", fmt.Errorf("waiting: %w", context.Canceled), jobs.ItemSkipped, jobs.CancelledDetail},
		{"kubeconfig unsafe", cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "", nil), jobs.ItemFailed, cluster.KubeconfigUnsafeMessage(dev)},
		{"timeout of a deletion", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil), jobs.ItemFailed, cluster.MsgDeleteTimeout},
		{"engine not supported", cluster.NewError(cluster.ClassEngineNotSupported, cluster.OpDelete, dev, "", nil), jobs.ItemFailed, cluster.MsgEngineNotSupported},
		{"tool not found", cluster.NewError(cluster.ClassToolNotFound, cluster.OpDelete, dev, "", nil), jobs.ItemFailed, cluster.MsgToolNotFound},
		{"a bare deadline", context.DeadlineExceeded, jobs.ItemFailed, cluster.MsgTimeout},
		{"an error of no class never leaks its text", errors.New("marker-xyz at /home/me/.kube"), jobs.ItemFailed, cluster.MsgFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := ClusterDeletedMsg{Name: dev, Err: tc.err}.Transition()
			if tr.Kind != jobs.KindDelete || tr.Target != "cluster:dev" {
				t.Errorf("Transition addresses %s %q, want delete cluster:dev", tr.Kind, tr.Target)
			}
			if tr.State != tc.wantState || tr.Detail != tc.wantDetail {
				t.Errorf("Transition = %s %q, want %s %q", tr.State, tr.Detail, tc.wantState, tc.wantDetail)
			}
			if tr.Cancel != nil || tr.Discover {
				t.Errorf("Transition = %+v: an outcome carries neither a Cancel nor a Discover", tr)
			}
		})
	}
}

// Both messages the router routes are Reporters; only the first is a Continuer and an Abandoner.
func TestTheDeletionMessagesImplementTheRouterInterfaces(t *testing.T) {
	var _ jobs.Reporter = ClusterDeleteStartedMsg{}
	var _ jobs.Continuer = ClusterDeleteStartedMsg{}
	var _ jobs.Abandoner = ClusterDeleteStartedMsg{}
	var _ jobs.Reporter = ClusterDeletedMsg{}
	var msg any = ClusterDeletedMsg{}
	if _, ok := msg.(jobs.Continuer); ok {
		t.Error("ClusterDeletedMsg is a Continuer: nothing follows an outcome")
	}
	if _, ok := msg.(jobs.Abandoner); ok {
		t.Error("ClusterDeletedMsg is an Abandoner: it holds no lane")
	}
}

// ── Rule 110 ─────────────────────────────────────────────────────────────────

func TestNoMessageOfADeletionDoesIOInUpdate(t *testing.T) {
	useLane(t)
	home := useHome(t, t.TempDir(), nil)
	reads := 0
	previous := readOrigin
	readOrigin = func(h string, ref cluster.Name) (cluster.Origin, string) { reads++; return previous(h, ref) }
	t.Cleanup(func() { readOrigin = previous })

	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := loadedOn(t, fake)
	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "dev"), "dev")
	listed := fake.ListCalls()

	m, _ = step(t, m, reg.changed(ctxName))
	m, _ = startDeletionOf(t, m, confirmedDeletionFor(t, fake, "prod"))
	_, _ = step(t, m, ClusterDeletedMsg{Name: existingName(t, "dev"), Context: ctxName})
	_, _ = step(t, m, ClusterDeletedMsg{Name: existingName(t, "dev"), Context: ctxName, Err: context.DeadlineExceeded})

	if got := fake.DeleteCalls(); got != 0 {
		t.Errorf("Delete was called %d times from Update", got)
	}
	if got := fake.ListCalls() - listed; got != 0 {
		t.Errorf("the list was read %d times from Update", got)
	}
	if *home != 0 || reads != 0 {
		t.Errorf("Update asked for the home directory %d times and looked at %d origins, want none", *home, reads)
	}
	if !laneIsFree(t) {
		t.Error("Update took the lane")
	}
}

// ── The two Cmds, called directly ────────────────────────────────────────────

// The lane is read when the Cmd is built, in Update, not when it runs: a Cmd that reads the package variable
// later could wait for another lane than the one the registration was made for (a test that swaps it, or a
// future rebuild of the process-wide lane).
func TestTheLaneIsReadBeforeTheWaitCmdRuns(t *testing.T) {
	useLane(t)
	first := operations
	cmd := waitForLaneToDeleteCmd(context.Background(), ctxName, confirmedDeletionFor(t, fakeBackend(), "dev"))
	if cmd == nil {
		t.Fatal("waitForLaneToDeleteCmd returned no Cmd")
	}
	operations = cluster.NewLane() // another lane replaces it before the Cmd runs

	started, ok := testutil.Msg(cmd).(ClusterDeleteStartedMsg)
	if !ok {
		t.Fatal("the Cmd did not answer with ClusterDeleteStartedMsg")
	}
	defer started.Abandon()
	if release, err := first.Acquire(withShortDeadline(t)); err == nil {
		release()
		t.Error("the Cmd waited for another lane than the one it was built for")
	}
}

// A wait whose context ended before the Cmd ran answers with the cancellation and takes nothing.
func TestTheWaitCmdAnswersAnEndedContextWithTheCancellation(t *testing.T) {
	useLane(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	msg := testutil.Msg(waitForLaneToDeleteCmd(ctx, "context-b", confirmedDeletionFor(t, fakeBackend(), "dev")))

	deleted, ok := msg.(ClusterDeletedMsg)
	if !ok || !errors.Is(deleted.Err, context.Canceled) || deleted.Context != "context-b" || deleted.Name != existingName(t, "dev") {
		t.Fatalf("the Cmd answered %+v, want the cancellation of dev in context-b", msg)
	}
	if !laneIsFree(t) {
		t.Error("the lane was taken by a wait that had ended")
	}
}

// runDeletionCmd gives the lane back once, in every outcome, and stamps the outcome with the context it was
// given; the started message passes the context the router stamped the run with.
func TestRunDeletionCmdReleasesOnceAndStampsTheContext(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*clustertest.Fake)
	}{
		{"success", func(*clustertest.Fake) {}},
		{"failure", func(f *clustertest.Fake) {
			f.DeleteErr = cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, existingName(t, "dev"), "x", nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			fake := fakeBackend(clusterOf("dev", 1, 0))
			tc.setup(fake)
			released := 0

			msg := testutil.Msg(runDeletionCmd(confirmedDeletionFor(t, fake, "dev"), "context-c", func() { released++ }))

			deleted, ok := msg.(ClusterDeletedMsg)
			if !ok || deleted.Context != "context-c" {
				t.Fatalf("the Cmd answered %+v, want an outcome in context-c", msg)
			}
			if released != 1 {
				t.Errorf("the lane was given back %d times, want exactly once", released)
			}
		})
	}

	t.Run("the started message hands over its context and its lane", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		fake := fakeBackend(clusterOf("dev", 1, 0))
		release, err := operations.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		started := ClusterDeleteStartedMsg{deletion: confirmedDeletionFor(t, fake, "dev"), context: "context-d", release: release}

		deleted := deletedBy(t, started)

		if deleted.Context != "context-d" {
			t.Errorf("Context = %q, want context-d: the one the router stamped the run with", deleted.Context)
		}
		if !laneIsFree(t) {
			t.Error("the lane the message held was not given back")
		}
	})
}
