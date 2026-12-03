package clusters

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64a1 (DEVDESK-882), step A5 (plan D2 to D6, D10 for the reads; E1 to E10 of the truth table): the
// chain of a creation can be stopped. `K` in `:jobs` cuts the context of the queue; Create derives from
// it, so the tool is killed (G6 in internal/kind); and, in the SAME goroutine and BEFORE the lane is
// given back, ONE compensating Backend.Delete removes what the tool made (guard G12a, compensate.go).
//
// When to compensate (D5): when the backend says the tool had started (cluster.Interrupted(err)), or when
// Create returned nil while the queue was already cancelled. Never for a deadline, a classified failure or
// a bare cancellation: a bare context.Canceled is a call cut BEFORE it began, and deleting then could
// remove a homonym's kubeconfig.
//
// The outcome (D6): ClusterCreatedMsg{Started, Undone, UndoErr}; Err is the interruption (E6: a bare
// context.Canceled); a compensation, successful or not, ends the item skipped/CancelledDetail when it
// removed everything and failed with Detail = cluster.MsgCancelLeftover when it did not.

// ── The cancel travels with the running transition (D2) ──────────────────────

func TestARunningCreationCarriesItsCancel(t *testing.T) {
	for _, how := range []string{"the cancel of the transition", "the cancel of the registration"} {
		t.Run(how, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			spy := newSpy()
			spy.HoldCreate = make(chan struct{})
			live := beginCreation(t, spy, "dev")
			insideCreate(t, spy.Fake)

			tr := live.started.Transition()
			if tr.Cancel == nil {
				t.Fatal("the running transition has no Cancel: `K` could not stop a creation that runs")
			}
			ctx := spy.createContext()
			if ctx == nil || ctx.Err() != nil {
				t.Fatalf("the context of Create = %v before any cancel, want a live one", ctx)
			}
			// The delay of 15 minutes is unchanged: the context derives from the queue and keeps its own bound.
			deadline, ok := ctx.Deadline()
			if left := time.Until(deadline); !ok || left > createTimeout || left < createTimeout-time.Minute {
				t.Errorf("Create has a deadline of %v (set %v), want about %v", left, ok, createTimeout)
			}

			if how == "the cancel of the transition" {
				tr.Cancel()
			} else {
				live.start.Cancel()
			}

			select {
			case <-ctx.Done():
			case <-time.After(liveBound):
				t.Fatal("calling the cancel did not cut the context Create received")
			}
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Errorf("the context of Create ended with %v, want context.Canceled", ctx.Err())
			}
			live.outcome(t)
			if !laneIsFree(t) {
				t.Error("the lane is held after a cancelled creation")
			}
		})
	}
}

// ── E4: the tool was running ─────────────────────────────────────────────────

func TestCancellingARunningCreationKillsItAndDeletesWhatItMade(t *testing.T) {
	useLane(t)
	home := isolateHome(t)
	spy := newSpy()
	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	other := cluster.Cluster{Name: "ci", Ref: mustParse("ci"), Nodes: []cluster.Node{{Name: "ci-control-plane", Running: true}}}
	spy.SetClusters(other)
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)

	live.started.Transition().Cancel()
	created := live.outcome(t)

	if !created.Started || !created.Undone || created.UndoErr != nil {
		t.Errorf("outcome Started=%v Undone=%v UndoErr=%v, want started, undone and no error", created.Started, created.Undone, created.UndoErr)
	}
	if !cluster.Interrupted(created.Err) || !errors.Is(created.Err, context.Canceled) {
		t.Errorf("Err = %v, want the interruption the backend reported (a cancellation)", created.Err)
	}
	if got := spy.DeleteCalls(); got != 1 {
		t.Fatalf("Delete was called %d times, want one compensating delete", got)
	}
	calls := spy.Calls()
	last := calls[len(calls)-1]
	if last.Op != cluster.OpDelete || last.Name != "dev" || last.Kubeconfig != filepath.Join(home, ".kube", "devdesk-dev.yaml") {
		t.Errorf("the compensation is %+v, want a delete of dev with the dedicated kubeconfig of the home", last)
	}
	if tr := created.Transition(); tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail || tr.Target != "cluster:dev" {
		t.Errorf("Transition = %+v, want cluster:dev skipped with the cancelled detail", tr)
	}
	listed, _ := spy.List(context.Background())
	if len(listed) != 1 || listed[0].Name != "ci" {
		t.Errorf("the backend lists %+v, want only the other cluster: the one the creation made is gone and the rest untouched", listed)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after the compensation")
	}
	ctx, endedWith := spy.deleteContext()
	if ctx == nil || endedWith != nil {
		t.Errorf("the compensation ran in %v (ended with %v), want a live context", ctx, endedWith)
	}
}

// ── The lane is given back after the compensation, never before (plan 8.d of the lot) ───────

func TestTheCompensationRunsBeforeTheLaneIsReleased(t *testing.T) {
	useLane(t)
	isolateHome(t)
	spy := newSpy()
	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	spy.HoldDelete = make(chan struct{})
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)

	// A second creation waits for the lane behind the first.
	_, startB := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev-2", profileFor("dev-2")))
	answerB := make(chan any, 1)
	go func() { answerB <- testutil.Msg(startB.Work("ctx")) }()

	live.started.Transition().Cancel()
	if got := insideDelete(t, spy.Fake); got != mustParse("dev") {
		t.Fatalf("the compensation deletes %q, want dev", got)
	}
	select {
	case got := <-answerB:
		t.Fatalf("the second operation got the lane (%T) while the compensation of the first is still running", got)
	case <-time.After(150 * time.Millisecond):
	}
	if !laneIsHeld(t) {
		t.Error("the lane is free while the compensation runs: another operation could slip in between the cut and the delete")
	}

	spy.HoldDelete <- struct{}{}
	created := live.outcome(t)
	if !created.Undone || created.UndoErr != nil {
		t.Fatalf("outcome = %+v, want a compensation that removed everything", created)
	}
	select {
	case got := <-answerB:
		started, ok := got.(ClusterCreateStartedMsg)
		if !ok {
			t.Fatalf("the second creation answered %T, want ClusterCreateStartedMsg", got)
		}
		if spy.DeleteCalls() != 1 {
			t.Errorf("Delete was called %d times by the time the lane changed hands, want 1 (and finished)", spy.DeleteCalls())
		}
		started.Abandon()
	case <-time.After(liveBound):
		t.Fatal("the lane was never given back after the compensation")
	}
}

// ── E1, E3: nothing was made, nothing is deleted ─────────────────────────────

func TestACancelBeforeTheToolStartedDeletesNothing(t *testing.T) {
	t.Run("E1: still waiting for the lane", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		spy := newSpy()
		_, start := startOf(t, newModel(t), confirmedFor(t, spy, "dev", profileFor("dev")))
		start.Cancel()

		created, ok := testutil.Msg(start.Work("ctx")).(ClusterCreatedMsg)
		if !ok {
			t.Fatal("the cancelled wait did not answer an outcome")
		}

		if created.Started || created.Undone || created.UndoErr != nil {
			t.Errorf("outcome Started=%v Undone=%v UndoErr=%v, want a creation that never started and compensated nothing", created.Started, created.Undone, created.UndoErr)
		}
		if !errors.Is(created.Err, context.Canceled) {
			t.Errorf("Err = %v, want context.Canceled", created.Err)
		}
		if spy.CreateCalls() != 0 || spy.DeleteCalls() != 0 {
			t.Errorf("Create %d times and Delete %d times, want neither", spy.CreateCalls(), spy.DeleteCalls())
		}
	})

	t.Run("E3: the backend says the call was cut before it began", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		spy := newSpy() // no InterruptLeaves: the cancel while it waits is the bare cancellation
		spy.HoldCreate = make(chan struct{})
		live := beginCreation(t, spy, "dev")
		insideCreate(t, spy.Fake)

		live.started.Transition().Cancel()
		created := live.outcome(t)

		if !created.Started {
			t.Error("Started is false: the item was running, Create had been called")
		}
		if created.Undone || created.UndoErr != nil {
			t.Errorf("Undone=%v UndoErr=%v, want no compensation: nothing was said to have been made (a delete could remove a homonym's kubeconfig)", created.Undone, created.UndoErr)
		}
		if !errors.Is(created.Err, context.Canceled) || cluster.Interrupted(created.Err) {
			t.Errorf("Err = %v, want the bare cancellation", created.Err)
		}
		if spy.DeleteCalls() != 0 {
			t.Errorf("Delete was called %d times, want 0", spy.DeleteCalls())
		}
		if tr := created.Transition(); tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail {
			t.Errorf("Transition = %+v, want skipped with the cancelled detail", tr)
		}
		if !laneIsFree(t) {
			t.Error("the lane is held")
		}
	})

	t.Run("the cancel arrives between the lane and Create", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		spy := newSpy()
		spy.InterruptLeaves = true
		_, start := startOf(t, newModel(t), confirmedFor(t, spy, "dev", profileFor("dev")))
		started := startedBy(t, start)
		start.Cancel() // the user pressed K right after the lane was granted

		created := createdBy(t, started)

		if created.Undone || spy.DeleteCalls() != 0 {
			t.Errorf("a creation cut before the tool started was compensated (Undone=%v, Delete calls=%d)", created.Undone, spy.DeleteCalls())
		}
		if !errors.Is(created.Err, context.Canceled) {
			t.Errorf("Err = %v, want a cancellation", created.Err)
		}
		if !laneIsFree(t) {
			t.Error("the lane is held")
		}
	})
}

// ── E6, E7: Create answered nil ──────────────────────────────────────────────

// E6: Create returned nil but the queue was cancelled meanwhile: the cluster is complete and the user
// asked to stop, so it is compensated, and the cancellation is the answer.
func TestACreationThatSucceededAfterTheCancelIsCompensated(t *testing.T) {
	useLane(t)
	isolateHome(t)
	spy := newSpy()
	_, start := startOf(t, newModel(t), confirmedFor(t, spy, "dev", profileFor("dev")))
	spy.afterCreate = start.Cancel // the cancel lands just as the tool returns
	started := startedBy(t, start)

	created := createdBy(t, started)

	if !created.Started || !created.Undone || created.UndoErr != nil {
		t.Errorf("outcome Started=%v Undone=%v UndoErr=%v, want started, undone, no error", created.Started, created.Undone, created.UndoErr)
	}
	if !errors.Is(created.Err, context.Canceled) {
		t.Errorf("Err = %v, want context.Canceled: «ready» is never said for a creation the user stopped", created.Err)
	}
	if spy.DeleteCalls() != 1 {
		t.Errorf("Delete was called %d times, want 1", spy.DeleteCalls())
	}
	if listed, _ := spy.List(context.Background()); len(listed) != 0 {
		t.Errorf("the backend still lists %+v after the compensation", listed)
	}
	if tr := created.Transition(); tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail {
		t.Errorf("Transition = %+v, want skipped with the cancelled detail", tr)
	}
}

// A creation that ended before the cancel is kept: the cancel of a finished run changes nothing.
func TestACreationThatFinishedBeforeTheCancelIsKept(t *testing.T) {
	useLane(t)
	isolateHome(t)
	spy := newSpy()
	_, start := startOf(t, newModel(t), confirmedFor(t, spy, "dev", profileFor("dev")))

	created := createdBy(t, startedBy(t, start))
	start.Cancel() // too late: the outcome is already built

	if created.Err != nil || !created.Started || created.Undone || created.UndoErr != nil {
		t.Errorf("outcome = %+v, want a successful creation, started, never compensated", created)
	}
	if spy.DeleteCalls() != 0 {
		t.Errorf("Delete was called %d times for a creation that finished first", spy.DeleteCalls())
	}
	if listed, _ := spy.List(context.Background()); len(listed) != 1 {
		t.Errorf("the backend lists %+v, want the cluster that was made", listed)
	}
	if tr := created.Transition(); tr.State != jobs.ItemDone {
		t.Errorf("Transition = %+v, want done", tr)
	}
}

// ── E10: a slow cluster is not a broken one ──────────────────────────────────

func TestADeadlineIsNotCompensated(t *testing.T) {
	useLane(t)
	isolateHome(t)
	useCreateContext(t, func(parent context.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(parent, 50*time.Millisecond)
	})
	spy := newSpy()
	spy.InterruptLeaves = true // even a backend that would report an interruption: a deadline is no cancel
	spy.HoldCreate = make(chan struct{})
	_, start := startOf(t, newModel(t), confirmedFor(t, spy, "dev", profileFor("dev")))

	created := createdBy(t, startedBy(t, start))

	if cluster.ClassOf(created.Err) != cluster.ClassTimeout || !errors.Is(created.Err, context.DeadlineExceeded) {
		t.Errorf("Err = %v, want a timeout", created.Err)
	}
	if !created.Started || created.Undone || created.UndoErr != nil || spy.DeleteCalls() != 0 {
		t.Errorf("outcome Started=%v Undone=%v UndoErr=%v Delete calls=%d, want started and never compensated", created.Started, created.Undone, created.UndoErr, spy.DeleteCalls())
	}
	if tr := created.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgTimeout {
		t.Errorf("Transition = %+v, want failed with the sentence of the timeout", tr)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held")
	}
}

// ── A compensation that fails ────────────────────────────────────────────────

func TestAFailedCompensationEndsTheItemFailedWithTheLeftoverDetail(t *testing.T) {
	useLane(t)
	isolateHome(t)
	spy := newSpy()
	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	spy.DeleteErr = cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustParse("dev"), "marker-xyz: the tool was slow", nil)
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)

	live.started.Transition().Cancel()
	created := live.outcome(t)

	if !created.Started || !created.Undone || created.UndoErr == nil {
		t.Fatalf("outcome Started=%v Undone=%v UndoErr=%v, want a compensation that ran and failed", created.Started, created.Undone, created.UndoErr)
	}
	if cluster.ClassOf(created.UndoErr) != cluster.ClassTimeout {
		t.Errorf("UndoErr = %v, want the error of the delete, as the backend gave it", created.UndoErr)
	}
	if !cluster.Interrupted(created.Err) {
		t.Errorf("Err = %v, want the interruption still: the creation was cancelled, the compensation is a second fact", created.Err)
	}
	tr := created.Transition()
	if tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgCancelLeftover || tr.Target != "cluster:dev" {
		t.Errorf("Transition = %s %q on %q, want failed with %q: the sentence that says what is left and where to finish it", tr.State, tr.Detail, tr.Target, cluster.MsgCancelLeftover)
	}
	if strings.Contains(tr.Detail, "marker-xyz") {
		t.Error("the detail carries the text of the tool")
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after a failed compensation")
	}
	if listed, _ := spy.List(context.Background()); len(listed) != 1 {
		t.Errorf("the backend lists %+v, want the partial cluster the failed delete left", listed)
	}
}

// The journal says what happened, and only in DevDesk's words and the redacted cause (S9): no path, no
// word of the tool outside LogText.
func TestTheCompensationIsLogged(t *testing.T) {
	t.Run("failure", func(t *testing.T) {
		useLane(t)
		home := isolateHome(t)
		buf := capturedLog(t)
		spy := newSpy()
		spy.InterruptLeaves = true
		spy.HoldCreate = make(chan struct{})
		spy.DeleteErr = cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustParse("dev"), "the tool was slow", nil)
		live := beginCreation(t, spy, "dev")
		insideCreate(t, spy.Fake)
		live.started.Transition().Cancel()
		created := live.outcome(t)

		deliver(t, modelAtHome(t), "ctx", created)

		want := "ERROR [ui/clusters] cancel dev: compensation: " + cluster.LogText(spy.DeleteErr)
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, buf.String())
		}
		if strings.Contains(buf.String(), home) {
			t.Errorf("the log holds the home directory:\n%s", buf.String())
		}
	})

	t.Run("success", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		buf := capturedLog(t)
		spy := newSpy()
		spy.InterruptLeaves = true
		spy.HoldCreate = make(chan struct{})
		live := beginCreation(t, spy, "dev")
		insideCreate(t, spy.Fake)
		live.started.Transition().Cancel()
		created := live.outcome(t)

		deliver(t, modelAtHome(t), "ctx", created)

		if want := "INFO [ui/clusters] cancel dev: compensated"; !strings.Contains(buf.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, buf.String())
		}
	})
}

// E9: a second cancel while the compensation runs cuts nothing: its context is its own.
func TestTheCompensationIsNotCutByASecondCancel(t *testing.T) {
	useLane(t)
	isolateHome(t)
	spy := newSpy()
	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	spy.HoldDelete = make(chan struct{})
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)

	live.started.Transition().Cancel()
	insideDelete(t, spy.Fake)
	live.started.Transition().Cancel() // the user presses K again
	live.start.Cancel()
	spy.HoldDelete <- struct{}{}
	created := live.outcome(t)

	if !created.Undone || created.UndoErr != nil {
		t.Errorf("outcome Undone=%v UndoErr=%v, want a compensation that went to the end", created.Undone, created.UndoErr)
	}
	ctx, endedWith := spy.deleteContext()
	if endedWith != nil {
		t.Errorf("the context of the compensation ended with %v: a cancel of the queue cut it", endedWith)
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > deleteTimeout {
		t.Errorf("the compensation has deadline %v (set %v), want one bounded by deleteTimeout", time.Until(deadline), ok)
	}
}

func TestAPanicOfTheCompensationReleasesTheLane(t *testing.T) {
	useLane(t)
	isolateHome(t)
	spy := newSpy()
	spy.InterruptLeaves = true
	spy.deletePanics = true
	spy.HoldCreate = make(chan struct{})
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)

	live.started.Transition().Cancel()
	created := live.outcome(t)

	if !created.Undone || created.UndoErr == nil {
		t.Errorf("outcome Undone=%v UndoErr=%v, want a compensation that failed", created.Undone, created.UndoErr)
	}
	if got := cluster.UserMessage(created.UndoErr); got != cluster.MsgFailed || strings.Contains(cluster.UserMessage(created.UndoErr), "boom") {
		t.Errorf("UserMessage of the panic = %q, want the fixed sentence", got)
	}
	if tr := created.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgCancelLeftover {
		t.Errorf("Transition = %+v, want failed with the leftover detail", tr)
	}
	if !laneIsFree(t) {
		t.Error("a panic of the compensation left the lane held")
	}
}

// The path of the compensation is the one runCreationCmd computed, from the same home, asked once.
func TestTheCompensationUsesTheDedicatedPathOfTheHome(t *testing.T) {
	useLane(t)
	home := isolateHome(t)
	calls := useHome(t, home, nil)
	spy := newSpy()
	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)

	live.started.Transition().Cancel()
	live.outcome(t)

	var got []string
	for _, c := range spy.Calls() {
		got = append(got, string(c.Op)+" "+c.Kubeconfig)
	}
	want := []string{
		string(cluster.OpCreate) + " " + filepath.Join(home, ".kube", "devdesk-dev.yaml"),
		string(cluster.OpDelete) + " " + filepath.Join(home, ".kube", "devdesk-dev.yaml"),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls = %q, want %q", got, want)
	}
	if *calls != 1 {
		t.Errorf("the home directory was asked %d times, want once for the whole chain", *calls)
	}
}

// ── What the outcome says ────────────────────────────────────────────────────

func TestTheOutcomeSaysWhetherTheCreationHadStarted(t *testing.T) {
	portTaken := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustParse("dev"), "port is already allocated", nil)
	bad := profileFor("dev")
	bad.Nodes = []cluster.NodeSpec{{Role: cluster.RoleWorker}}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *spyBackend)
		prof  func() cluster.Profile
		want  bool
	}{
		{"it succeeds", func(*testing.T, *spyBackend) {}, nil, true},
		{"the tool refuses", func(_ *testing.T, f *spyBackend) { f.CreateErr = portTaken }, nil, true},
		{"the backend refuses the request", func(*testing.T, *spyBackend) {}, func() cluster.Profile { return bad }, true},
		{"the home directory cannot be found", func(t *testing.T, _ *spyBackend) { useHome(t, "", errors.New("$HOME is not defined")) }, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			spy := newSpy()
			tc.setup(t, spy)
			profile := profileFor("dev")
			if tc.prof != nil {
				profile = tc.prof()
			}
			_, start := startOf(t, newModel(t), confirmedFor(t, spy, "dev", profile))

			created := createdBy(t, startedBy(t, start))

			if created.Started != tc.want {
				t.Errorf("Started = %v, want %v", created.Started, tc.want)
			}
			if created.Undone || created.UndoErr != nil || spy.DeleteCalls() != 0 {
				t.Errorf("a failure that is not a cancellation was compensated: Undone=%v UndoErr=%v Delete calls=%d", created.Undone, created.UndoErr, spy.DeleteCalls())
			}
			if created.Err != nil {
				if tr := created.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.UserMessage(created.Err) {
					t.Errorf("Transition = %+v, want failed with the fixed sentence of the class (unchanged)", tr)
				}
			}
		})
	}
}

// ── The view reads the list after a compensation (D10), and says nothing new (64a2) ──────────

func TestACompensationReadsTheListNowAndLater(t *testing.T) {
	dev := mustParse("dev")
	interrupted := cluster.NewInterrupted(cluster.OpCreate, dev)
	for _, tc := range []struct {
		name      string
		msg       ClusterCreatedMsg
		wantReads bool
		// wantFooter is the bilan 64a2 says ("" = nothing timed): a stop that left nothing says one Info.
		wantFooter string
	}{
		{"undone, nothing left", ClusterCreatedMsg{Name: dev, Context: "ctx", Err: interrupted, Started: true, Undone: true}, true, wantCancelledBilan},
		{"undone, the delete failed", ClusterCreatedMsg{Name: dev, Context: "ctx", Err: interrupted, Started: true, Undone: true, UndoErr: cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil)}, true, ""},
		{"E6, a bare cancellation after a complete creation", ClusterCreatedMsg{Name: dev, Context: "ctx", Err: context.Canceled, Started: true, Undone: true}, true, wantCancelledBilan},
		{"another context", ClusterCreatedMsg{Name: dev, Context: "another", Err: interrupted, Started: true, Undone: true}, false, ""},
		{"E3, cut before the tool: nothing to read", ClusterCreatedMsg{Name: dev, Context: "ctx", Err: context.Canceled, Started: true}, false, wantCancelledBilan},
		{"E1, never started", ClusterCreatedMsg{Name: dev, Context: "ctx", Err: context.Canceled}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useRelistAfter(t, time.Millisecond)
			fake := fakeBackend()
			m := loadedOn(t, fake)
			before := fake.ListCalls()

			m, msgs := deliver(t, m, "ctx", tc.msg)

			var read, relist bool
			for _, got := range msgs {
				switch got.(type) {
				case ClustersListedMsg:
					read = true
				case clustersRelistMsg:
					relist = true
				}
			}
			if tc.wantReads {
				if !read || fake.ListCalls() != before+1 {
					t.Errorf("the list was read %d times (message seen: %v), want one read at once", fake.ListCalls()-before, read)
				}
				if !relist {
					t.Error("no delayed read is armed: nodes may still appear after the tool was killed (30 s, NodesMayAppearWithin)")
				}
			} else if read || relist || fake.ListCalls() != before {
				t.Errorf("the view read the list (read %v, relist %v, %d calls) for an outcome that left nothing to look for", read, relist, fake.ListCalls()-before)
			}
			// 64a2: a stop that left nothing says one Info bilan; the sentences of what is left are derived,
			// never timed (cancel_bilan_test.go, cancel_leftover_test.go).
			if got := m.footer.Text(); got != tc.wantFooter {
				t.Errorf("the footer says %q (level %v), want %q", got, m.footer.Level(), tc.wantFooter)
			}
		})
	}
}

// What is left after a failed compensation is said by the failure memory, which already existed: the
// sentence of the detail, behind the usual opening.
func TestAFailedCompensationIsSaidByTheFailureMemory(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	reg := newRegistryAt(at)
	id := reg.provision("ctx", "dev")
	reg.start(id, "dev")
	reg.Cancel(id)
	m := loadedOn(t, fakeBackend())
	m = feed(t, m, reg.changed("ctx")) // the view has seen the run: a failure that comes next is news

	created := ClusterCreatedMsg{
		Name: mustParse("dev"), Context: "ctx", Err: cluster.NewInterrupted(cluster.OpCreate, mustParse("dev")),
		Started: true, Undone: true, UndoErr: cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustParse("dev"), "", nil),
	}
	if !reg.Apply(created.Transition()) {
		t.Fatal("the registry did not take the outcome")
	}
	run := reg.Snapshot()[0]
	if run.State() != jobs.RunCancelled || !run.Leftover() {
		t.Fatalf("the run reads %q (leftover %v), want a cancelled run with a leftover", run.State(), run.Leftover())
	}
	m = feed(t, m, reg.changed("ctx"))
	m, _ = deliver(t, m, "ctx", created)
	m = feed(t, m, reg.changed("ctx"))

	// 64a2: the derived sentence replaces the generic one. There is no row of dev in this list, so it says to
	// read again (the variants are cancel_leftover_test.go's).
	st := m.status()
	if st.Text != wantLeftoverV3 || st.Level != components.LevelError {
		t.Errorf("status = %q (level %v), want %q at Error", st.Text, st.Level, wantLeftoverV3)
	}
}

// Security review of OC-64a1: a creation the backend REFUSED (a name taken by a cluster someone else made,
// maybe a second instance of DevDesk) is classified as such even when the user's `K` lands just after: the
// queue is cancelled, the error is the tool's own. Compensating then would delete THEIR cluster and THEIR
// dedicated kubeconfig, so nothing is deleted and the outcome keeps its class (the kind side of the rule is
// create_exit_test.go in internal/kind).
func TestAClassifiedFailureIsNeverCompensatedWhateverTheQueueSays(t *testing.T) {
	dev := mustParse("dev")
	for name, refusal := range map[string]error{
		"name taken":            cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "node(s) already exist", nil),
		"name taken, wrapped":   fmt.Errorf("creating: %w", cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "node(s) already exist", nil)),
		"port taken":            cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "port is already allocated", nil),
		"unknown class":         cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "boom", nil),
		"kubeconfig left":       cluster.NewError(cluster.ClassKubeconfigLeft, cluster.OpCreate, dev, "", nil),
		"a timeout of the tool": cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil),
	} {
		t.Run(name, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			spy := newSpy()
			spy.InterruptLeaves = true
			spy.CreateErr = refusal
			_, start := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev", profileFor("dev")))
			spy.afterCreate = start.Cancel // the cancel lands as the backend answers its refusal

			created := createdBy(t, startedBy(t, start))

			if spy.DeleteCalls() != 0 || created.Undone || created.UndoErr != nil {
				t.Errorf("Delete calls=%d Undone=%v UndoErr=%v, want nothing compensated: the failure was the tool's own", spy.DeleteCalls(), created.Undone, created.UndoErr)
			}
			if !errors.Is(created.Err, refusal) || cluster.Interrupted(created.Err) {
				t.Errorf("Err = %v, want the refusal as the backend gave it", created.Err)
			}
			if tr := created.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.UserMessage(refusal) {
				t.Errorf("Transition = %+v, want failed with the fixed sentence of the class", tr)
			}
			if !laneIsFree(t) {
				t.Error("the lane is held")
			}
		})
	}
}
