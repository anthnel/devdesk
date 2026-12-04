package clusters

import (
	"context"
	"errors"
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

// OC-70 (DEVDESK-888): the chain of a cluster stop and of a cluster start, from the registration the view hands
// the router to the outcome message. It is the chain of a deletion (delete_run_test.go) on the same lane:
//
//	startPower (Update: registers a QUEUED run, starts nothing)
//	  -> jobs.StartMsg{Work, Cancel}               the router admits the run and calls Work
//	  -> waitForLaneToPowerCmd: operations.Acquire(queue context)
//	  -> ClusterPowerStartedMsg                    Reporter: running; Continuer: Next runs the call
//	  -> runPowerCmd: defer release(); Stopper.Stop or Start under powerContext(op)
//	  -> ClusterPowerDoneMsg                       Reporter: done, failed or skipped
//
// The lane is released in the goroutine that ran Stop or Start, whatever happens, and never taken when the wait
// ended first. A start keeps the lane while it waits for the API server: that wait is part of the call. Neither
// call is given a path: the dedicated kubeconfig is never in play (it is never opened, read or touched).
// These tests build the value the gesture will build (confirmedPowerFor); the gesture comes with the `K` key.

// ── Registering ──────────────────────────────────────────────────────────────

func TestStartPowerRegistersAQueuedRunAndCallsNothing(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			s := stoppable(clusterOf("dev", 1, 0))

			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))

			run := start.Run
			if run.Kind != p.kind || run.Origin != command.ViewClusters || run.Label != "dev" {
				t.Errorf("run = %s from %s labelled %q, want %s from the clusters view labelled dev", run.Kind, run.Origin, run.Label, p.kind)
			}
			if len(run.Items) != 1 {
				t.Fatalf("the run holds %d items, want 1", len(run.Items))
			}
			item := run.Items[0]
			if item.Target != "cluster:dev" || item.Display != "cluster 'dev'" || item.State != jobs.ItemQueued {
				t.Errorf("item = %q (%q) %s, want cluster:dev (cluster 'dev') queued: nothing is running until the lane is held", item.Target, item.Display, item.State)
			}
			if start.Cancel == nil {
				t.Error("the registration has no Cancel: a power still waiting for the lane could not be cancelled from :jobs")
			}
			if start.Work == nil {
				t.Error("the registration has no Work")
			}
			if start.Invocation != "" {
				t.Errorf("Invocation = %q: no MCP call stops or starts a cluster", start.Invocation)
			}
			// Rule 110: Update and the Cmd that registers do nothing to the machine.
			if got := s.PowerCalls(); len(got) != 0 {
				t.Errorf("the backend saw %v from startPower, want nothing: nothing runs in Update", got)
			}
			if !laneIsFree(t) {
				t.Error("the lane is taken by startPower: it is taken when the work runs, in a Cmd")
			}
		})
	}
}

// ── Refusing ─────────────────────────────────────────────────────────────────

func TestAPowerOnABackendThatDeclaresNoStopIsRefused(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			// A backend that lists, creates and deletes: its capabilities have no OpStop and no OpStart.
			refusedPower(t, newModel(t), confirmedPowerFor(t, fakeBackend(clusterOf("dev", 1, 0)), "dev", p.op), cluster.ReasonStopNotOffered)
		})
	}
	t.Run("stop declared, start not", func(t *testing.T) {
		s := stoppable(clusterOf("dev", 1, 0))
		s.Caps.Operations = []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpStop}
		refusedPower(t, newModel(t), confirmedPowerFor(t, s, "dev", cluster.OpStop), cluster.ReasonStopNotOffered)
	})
}

func TestStartPowerRefusesTheZeroNameNoBackendAndAnotherOperation(t *testing.T) {
	m := newModel(t)
	for _, p := range powerOps {
		refusedPower(t, m, confirmedPower{backend: stoppable(), name: cluster.Name{}, op: p.op}, reasonPowerUnsafeName)
		refusedPower(t, m, confirmedPower{backend: nil, name: existingName(t, "dev"), op: p.op}, reasonDetecting)
	}
	// Only a stop and a start enter this chain: a deletion or a creation is never run through it.
	s := stoppable(clusterOf("dev", 1, 0))
	for _, op := range []cluster.Operation{cluster.OpCreate, cluster.OpDelete, cluster.OpList, cluster.Operation("")} {
		next, cmd := m.startPower(confirmedPower{backend: s, name: existingName(t, "dev"), op: op})
		if _, registered := testutil.MsgOf[jobs.StartMsg](cmd); registered {
			t.Errorf("startPower registered a run for the operation %q", op)
		}
		if model := next.(Model); !model.footer.IsSet() || model.footer.Level() != components.LevelWarning {
			t.Errorf("startPower refused the operation %q in silence: a refusal says why, at Warn", op)
		}
	}
	if got := s.PowerCalls(); len(got) != 0 {
		t.Errorf("the backend saw %v for refused powers", got)
	}
}

// What holds a name refuses a stop and a start of it: a creation (queued, running, or asked to stop), a
// deletion, a stop and a start, here or in the registry, in any context (the cluster lives on the engine).
// Another cluster's operation does not, nor does one that ended.
func TestAPowerIsRefusedOnANameBeingCreatedCancelledDeletedOrPowered(t *testing.T) {
	type setup func(reg *registryAt)
	create := func(running bool) setup {
		return func(reg *registryAt) {
			id := reg.provision("other", "dev")
			if running {
				reg.start(id, "dev")
			}
		}
	}
	for _, tc := range []struct {
		name  string
		setup setup
		want  string
	}{
		{"its creation is queued", create(false), reasonBeingCreated},
		{"its creation is running", create(true), reasonBeingCreated},
		{"its creation was asked to stop", func(reg *registryAt) {
			id := reg.provision(ctxName, "dev")
			reg.start(id, "dev")
			reg.Cancel(id)
		}, reasonBeingCancelled},
		{"its deletion is queued", func(reg *registryAt) { reg.deletion("other", "dev") }, reasonBeingDeleted},
		{"its deletion is running", func(reg *registryAt) { reg.startDeleted(reg.deletion(ctxName, "dev"), "dev") }, reasonBeingDeleted},
		{"its stop is queued", func(reg *registryAt) { reg.power("other", jobs.KindStop, "dev") }, reasonBeingStopped},
		{"its stop is running", func(reg *registryAt) { reg.startPowered(reg.power(ctxName, jobs.KindStop, "dev"), "dev") }, reasonBeingStopped},
		{"its start is queued", func(reg *registryAt) { reg.power("other", jobs.KindStart, "dev") }, reasonBeingStarted},
		{"its start is running", func(reg *registryAt) { reg.startPowered(reg.power(ctxName, jobs.KindStart, "dev"), "dev") }, reasonBeingStarted},
	} {
		for _, p := range powerOps {
			t.Run(tc.name+", then a "+p.word, func(t *testing.T) {
				reg := newRegistryAt(startAt)
				tc.setup(reg)
				m := feed(t, newModel(t), reg.changed(ctxName))

				refusedPower(t, m, confirmedPowerFor(t, stoppable(clusterOf("dev", 1, 0)), "dev", p.op), tc.want)
			})
		}
	}

	t.Run("what the registry does not hold yet: the view's own", func(t *testing.T) {
		useLane(t)
		fake := fakeBackend(clusterOf("dev", 1, 0))
		s := stoppable(clusterOf("dev", 1, 0))

		m, _ := startOf(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))
		refusedPower(t, m, confirmedPowerFor(t, s, "dev", cluster.OpStop), reasonBeingCreated)

		m, _ = startDeletionOf(t, newModel(t), confirmedDeletionFor(t, fake, "dev"))
		refusedPower(t, m, confirmedPowerFor(t, s, "dev", cluster.OpStart), reasonBeingDeleted)
	})
	t.Run("another cluster's operation, or one that ended, does not refuse", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.startPowered(reg.power(ctxName, jobs.KindStop, "prod"), "prod")
		reg.start(reg.provision(ctxName, "ci"), "ci")
		done := reg.power(ctxName, jobs.KindStart, "dev")
		reg.startPowered(done, "dev")
		reg.finishPowered(done, "dev", jobs.ItemDone, "")
		failed := reg.power(ctxName, jobs.KindStop, "dev")
		reg.finishPowered(failed, "dev", jobs.ItemFailed, "x")
		m := feed(t, newModel(t), reg.changed(ctxName))

		for _, p := range powerOps {
			if !powerAccepted(t, m, confirmedPowerFor(t, stoppable(clusterOf("dev", 1, 0)), "dev", p.op)) {
				t.Errorf("a %s of dev was refused while only other clusters' operations run and its own ended", p.word)
			}
		}
	})
}

// The decision is made in the Update that starts the first: a second confirmation that comes before the
// registry's broadcast is refused too, with the sentence of the operation that holds the name.
func TestASecondPowerOfTheSameNameIsRefusedBeforeTheBroadcast(t *testing.T) {
	for _, first := range powerOps {
		for _, second := range powerOps {
			t.Run(first.word+" then "+second.word, func(t *testing.T) {
				useLane(t)
				s := stoppable(clusterOf("dev", 1, 0))
				m, _ := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", first.op))

				want := reasonBeingStopped
				if first.op == cluster.OpStart {
					want = reasonBeingStarted
				}
				refusedPower(t, m, confirmedPowerFor(t, s, "dev", second.op), want)
			})
		}
	}
}

// ── The lane ─────────────────────────────────────────────────────────────────

func TestThePowerWaitsForTheLaneThenCalls(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			s := stoppable(clusterOf("dev", 1, 0))
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))

			started := powerStartedBy(t, start)

			tr := started.Transition()
			if tr.Kind != p.kind || tr.Target != "cluster:dev" || tr.State != jobs.ItemRunning {
				t.Errorf("Transition = %s %q %s, want %s cluster:dev running", tr.Kind, tr.Target, tr.State, p.kind)
			}
			if tr.Cancel != nil {
				t.Error("the running transition carries a Cancel: a started stop or start cannot be cut (D7)")
			}
			if tr.Discover {
				t.Error("the running transition says Discover: the item was registered with the run")
			}
			if started.Next() == nil {
				t.Error("Next() = nil: the call would never go out")
			}
			if !laneIsHeld(t) {
				t.Error("the lane is free between the start message and the call: another operation could slip in")
			}
			if got := s.PowerCalls(); len(got) != 0 {
				t.Errorf("the backend saw %v from the wait: the call is the next step's", got)
			}

			done := poweredBy(t, started)
			if done.Err != nil {
				t.Fatalf("%s = %v", p.word, done.Err)
			}
			if done.Name != existingName(t, "dev") || done.Op != p.op || done.Context != ctxName {
				t.Errorf("outcome = %q %s in %q, want dev %s in %s", done.Name, done.Op, done.Context, p.op, ctxName)
			}
			if tr := done.Transition(); tr.State != jobs.ItemDone || tr.Target != "cluster:dev" || tr.Kind != p.kind || tr.Detail != "" {
				t.Errorf("Transition = %+v, want %s cluster:dev done", tr, p.kind)
			}
			if got, want := s.PowerCalls(), []clustertest.PowerCall{{Op: p.op, Name: "dev"}}; !reflect.DeepEqual(got, want) {
				t.Errorf("the backend saw %v, want exactly %v", got, want)
			}
			if !laneIsFree(t) {
				t.Error("the lane is still held after the call")
			}
		})
	}
}

// The outcome carries the context the router stamped the run with, so a view of another context shows and
// reads nothing for it.
func TestThePowerOutcomeCarriesTheContextOfTheRouter(t *testing.T) {
	useLane(t)
	s := stoppable(clusterOf("dev", 1, 0))
	_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", cluster.OpStop))

	started := receive[ClusterPowerStartedMsg](t, answerIn(func() any { return testutil.Msg(start.Work("context-a")) }), "the work")
	done := poweredBy(t, started)

	if done.Context != "context-a" {
		t.Errorf("Context = %q, want the context of the router, context-a", done.Context)
	}
}

// Neither call knows a path: the home directory is not asked, so no kubeconfig, dedicated or not, can be
// opened by this chain (criterion 2: the file is never touched).
func TestAPowerNeverAsksForTheHomeDirectory(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			calls := useHome(t, "", errors.New("$HOME is not defined"))
			s := stoppable(clusterOf("dev", 1, 0))
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))

			done := poweredBy(t, powerStartedBy(t, start))

			if done.Err != nil {
				t.Fatalf("%s = %v: it needs no home directory", p.word, done.Err)
			}
			if *calls != 0 {
				t.Errorf("the home directory was asked %d times, want never: nothing here reads a path", *calls)
			}
		})
	}
}

func TestTheCancelOfTheRegistrationEndsTheWaitForTheLaneOfAPower(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			s := stoppable(clusterOf("dev", 1, 0))
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))
			start.Cancel()

			msg := testutil.Msg(start.Work("ctx"))
			done, ok := msg.(ClusterPowerDoneMsg)
			if !ok {
				t.Fatalf("the work answered %T after Cancel, want ClusterPowerDoneMsg (nothing started)", msg)
			}
			if !errors.Is(done.Err, context.Canceled) {
				t.Errorf("Err = %v, want context.Canceled", done.Err)
			}
			if done.Name != existingName(t, "dev") || done.Op != p.op || done.Context != "ctx" {
				t.Errorf("outcome = %q %s in %q, want dev %s in ctx", done.Name, done.Op, done.Context, p.op)
			}
			if got := s.PowerCalls(); len(got) != 0 {
				t.Errorf("the backend saw %v for a power that was cancelled before it started", got)
			}
			if !laneIsFree(t) {
				t.Error("the lane was taken by a power that was cancelled")
			}
		})
	}
}

// A power that waits for the lane is cancelled from :jobs without anything being started: the lane is never
// handed to it, it is skipped with the cancelled detail, and no compensation exists for it.
func TestAPowerCancelledInTheQueueStartsNothing(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			s := stoppable(clusterOf("dev", 1, 0))
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))

			holder, err := operations.Acquire(context.Background()) // another operation holds the lane
			if err != nil {
				t.Fatal(err)
			}
			answer := answerIn(func() any { return testutil.Msg(start.Work("ctx")) })
			if got, quiet := stays(answer); !quiet {
				t.Fatalf("the power answered %T while the lane is held", got)
			}
			start.Cancel()

			done := receive[ClusterPowerDoneMsg](t, answer, "the cancelled power")
			if !errors.Is(done.Err, context.Canceled) {
				t.Errorf("Err = %v, want context.Canceled", done.Err)
			}
			tr := done.Transition()
			if tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail || tr.Target != "cluster:dev" || tr.Kind != p.kind {
				t.Errorf("Transition = %+v, want %s cluster:dev skipped with the cancelled detail", tr, p.kind)
			}
			if got := s.PowerCalls(); len(got) != 0 {
				t.Errorf("the backend saw %v for a power cancelled in the queue", got)
			}
			if !laneIsHeld(t) {
				t.Error("the lane changed hands: the holder lost it, or the cancelled power took it")
			}
			holder()
			if !laneIsFree(t) {
				t.Error("the lane was taken by the cancelled power once the holder ended")
			}
		})
	}
}

// A step that holds no lane starts nothing, and one that holds the lane but has no backend gives it back and
// settles its run as failed.
func TestNextOfAPowerWithoutReleaseOrBackend(t *testing.T) {
	useLane(t)
	s := stoppable(clusterOf("dev", 1, 0))

	if cmd := (ClusterPowerStartedMsg{power: confirmedPowerFor(t, s, "dev", cluster.OpStop)}).Next(); cmd != nil {
		t.Error("a message with no lane to give back returned a Cmd: it would call without the lane")
	}
	if cmd := (ClusterPowerStartedMsg{}).Next(); cmd != nil {
		t.Error("the zero message returned a Cmd")
	}
	if got := s.PowerCalls(); len(got) != 0 {
		t.Errorf("the backend saw %v from a message with no lane", got)
	}

	release, err := operations.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	given := 0
	msg := ClusterPowerStartedMsg{power: confirmedPower{name: existingName(t, "dev"), op: cluster.OpStop}, release: func() { given++; release() }}
	cmd := msg.Next()
	if given != 1 {
		t.Errorf("the lane was given back %d times, want once", given)
	}
	if !laneIsFree(t) {
		t.Error("the lane is still held by a message with no backend")
	}
	// The run was admitted as running: it must settle, or it stays running for good.
	if cmd == nil {
		t.Fatal("a message with no backend returned no Cmd: its run would stay running for good")
	}
	done, ok := cmd().(ClusterPowerDoneMsg)
	if !ok {
		t.Fatalf("the Cmd answered %T, want a ClusterPowerDoneMsg", cmd())
	}
	if done.Err == nil || cluster.ClassOf(done.Err) != cluster.ClassUnknown {
		t.Errorf("the outcome error is %v (class %v), want a failure of class unknown", done.Err, cluster.ClassOf(done.Err))
	}
	if done.Name != msg.power.name || done.Op != cluster.OpStop {
		t.Errorf("the outcome names %v %v, want dev %v", done.Name, done.Op, cluster.OpStop)
	}
	if tr := done.Transition(); tr.State != jobs.ItemFailed || tr.Detail == "" {
		t.Errorf("the transition is %+v, want a failed item with a sentence", tr)
	}
}

func TestAbandonGivesTheLaneBackWithoutCallingTheBackend(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			s := stoppable(clusterOf("dev", 1, 0))
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))
			started := powerStartedBy(t, start)
			if !laneIsHeld(t) {
				t.Fatal("setup: the lane is not held by the started power")
			}

			started.Abandon()

			if !laneIsFree(t) {
				t.Error("Abandon left the lane held: every later operation would wait for ever")
			}
			if got := s.PowerCalls(); len(got) != 0 {
				t.Errorf("Abandon called the backend: %v", got)
			}
			ClusterPowerStartedMsg{}.Abandon() // the zero value is safe

			// It gives the lane back once: a second call would hand away a lane that someone else holds by then.
			given := 0
			ClusterPowerStartedMsg{release: func() { given++ }}.Abandon()
			if given != 1 {
				t.Errorf("Abandon gave the lane back %d times, want once", given)
			}
		})
	}
}

// The cluster lane serializes creations, deletions, stops and starts together, in arrival order: a start loads
// the machine as much as the end of a creation.
func TestStopsStartsAndCreationsShareOneLaneInArrivalOrder(t *testing.T) {
	t.Run("a power waits for a creation", func(t *testing.T) {
		for _, p := range powerOps {
			t.Run(p.word, func(t *testing.T) {
				useLane(t)
				isolateHome(t)
				s := stoppable(clusterOf("prod", 1, 0))
				s.HoldCreate = make(chan struct{})
				m := newModel(t)

				_, startC := startOf(t, m, confirmedFor(t, s, "dev", profileFor("dev")))
				startedC := startedBy(t, startC)
				doneC := answerIn(func() any { return testutil.Msg(startedC.Next()) })
				select {
				case <-s.CreateStarted():
				case <-time.After(chainBound):
					t.Fatal("the creation never reached Create")
				}

				_, startP := startPowerOf(t, m, confirmedPowerFor(t, s, "prod", p.op))
				startedP := answerIn(func() any { return testutil.Msg(startP.Work(ctxName)) })
				if got, quiet := stays(startedP); !quiet {
					t.Fatalf("the %s went out (%T) while the creation holds the lane", p.word, got)
				}
				if got := s.PowerCalls(); len(got) != 0 {
					t.Fatalf("the backend saw %v while the creation holds the lane", got)
				}

				s.HoldCreate <- struct{}{}
				if created := receive[ClusterCreatedMsg](t, doneC, "the creation"); created.Err != nil {
					t.Fatalf("Create = %v", created.Err)
				}
				started := receive[ClusterPowerStartedMsg](t, startedP, "the power after the creation")
				if got := s.PowerCalls(); len(got) != 0 {
					t.Errorf("the backend saw %v before the power ran its step, want nothing", got)
				}
				if done := poweredBy(t, started); done.Err != nil {
					t.Fatalf("%s = %v", p.word, done.Err)
				}
				if got, want := opsOf(s.Fake), []string{"create dev"}; !reflect.DeepEqual(got, want) {
					t.Errorf("creations and deletions = %v, want %v", got, want)
				}
				if got, want := s.PowerCalls(), []clustertest.PowerCall{{Op: p.op, Name: "prod"}}; !reflect.DeepEqual(got, want) {
					t.Errorf("power calls = %v, want %v", got, want)
				}
			})
		}
	})

	t.Run("a creation and a deletion wait for a stop", func(t *testing.T) {
		useLane(t)
		isolateHome(t)
		s := stoppable(clusterOf("prod", 1, 0), clusterOf("ci", 1, 0))
		s.HoldStop = make(chan struct{})
		m := newModel(t)

		_, startP := startPowerOf(t, m, confirmedPowerFor(t, s, "prod", cluster.OpStop))
		startedP := powerStartedBy(t, startP)
		doneP := answerIn(func() any { return testutil.Msg(startedP.Next()) })
		waitForPowerCalls(t, s, 1)

		_, startC := startOf(t, m, confirmedFor(t, s, "dev", profileFor("dev")))
		startedC := answerIn(func() any { return testutil.Msg(startC.Work("ctx")) })
		if got, quiet := stays(startedC); !quiet { // the creation is in the queue before the deletion asks
			t.Fatalf("the creation went out (%T) while the stop holds the lane", got)
		}
		_, startD := startDeletionOf(t, m, confirmedDeletionFor(t, s, "ci"))
		startedD := answerIn(func() any { return testutil.Msg(startD.Work("ctx")) })
		if got, quiet := stays(startedD); !quiet {
			t.Fatalf("the deletion went out (%T) while the stop holds the lane", got)
		}

		s.HoldStop <- struct{}{}
		if done := receive[ClusterPowerDoneMsg](t, doneP, "the stop"); done.Err != nil {
			t.Fatalf("Stop = %v", done.Err)
		}
		// First come, first served: the creation asked first, the deletion goes on after it.
		created := receive[ClusterCreateStartedMsg](t, startedC, "the creation after the stop")
		if got, quiet := stays(startedD); !quiet {
			t.Fatalf("the deletion went out (%T) beside the creation", got)
		}
		created.Abandon()
		receive[ClusterDeleteStartedMsg](t, startedD, "the deletion after the creation")
	})

	t.Run("a start waits for a stop and keeps the arrival order", func(t *testing.T) {
		useLane(t)
		s := stoppable(clusterOf("prod", 1, 0), clusterOf("dev", 0, 1))
		s.HoldStop = make(chan struct{})
		m := newModel(t)

		_, startStop := startPowerOf(t, m, confirmedPowerFor(t, s, "prod", cluster.OpStop))
		startedStop := powerStartedBy(t, startStop)
		doneStop := answerIn(func() any { return testutil.Msg(startedStop.Next()) })
		waitForPowerCalls(t, s, 1)

		_, startStart := startPowerOf(t, m, confirmedPowerFor(t, s, "dev", cluster.OpStart))
		startedStart := answerIn(func() any { return testutil.Msg(startStart.Work(ctxName)) })
		if got, quiet := stays(startedStart); !quiet {
			t.Fatalf("the start went out (%T) while the stop holds the lane", got)
		}

		s.HoldStop <- struct{}{}
		receive[ClusterPowerDoneMsg](t, doneStop, "the stop")
		if done := poweredBy(t, receive[ClusterPowerStartedMsg](t, startedStart, "the start after the stop")); done.Err != nil {
			t.Fatalf("Start = %v", done.Err)
		}
		want := []clustertest.PowerCall{{Op: cluster.OpStop, Name: "prod"}, {Op: cluster.OpStart, Name: "dev"}}
		if got := s.PowerCalls(); !reflect.DeepEqual(got, want) {
			t.Errorf("power calls = %v, want %v, in arrival order", got, want)
		}
	})
}

// ── The call itself ──────────────────────────────────────────────────────────

// The lane comes back whatever the outcome (a lane held for ever blocks every later operation).
func TestTheLaneIsReleasedWhateverTheOutcomeOfAPower(t *testing.T) {
	name := existingName(t, "dev")
	for _, p := range powerOps {
		for _, tc := range []struct {
			name  string
			setup func(t *testing.T, s *clustertest.Stopping)
			check func(t *testing.T, d ClusterPowerDoneMsg)
		}{
			{"it succeeds", func(*testing.T, *clustertest.Stopping) {}, func(t *testing.T, d ClusterPowerDoneMsg) {
				if d.Err != nil {
					t.Errorf("Err = %v", d.Err)
				}
			}},
			{"the backend refuses", func(_ *testing.T, s *clustertest.Stopping) {
				err := cluster.NewError(cluster.ClassUnknown, p.op, name, "a node is paused", nil)
				s.StopErr, s.StartErr = err, err
			}, func(t *testing.T, d ClusterPowerDoneMsg) {
				if got := cluster.UserMessage(d.Err); got != cluster.MsgFailed {
					t.Errorf("UserMessage = %q, want the fixed %q", got, cluster.MsgFailed)
				}
			}},
			{"the context already expired", func(t *testing.T, _ *clustertest.Stopping) {
				usePowerContext(t, func(cluster.Operation) (context.Context, context.CancelFunc) {
					return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				})
			}, func(t *testing.T, d ClusterPowerDoneMsg) {
				if cluster.ClassOf(d.Err) != cluster.ClassTimeout {
					t.Errorf("Err = %v, want a timeout", d.Err)
				}
			}},
		} {
			t.Run(p.word+": "+tc.name, func(t *testing.T) {
				useLane(t)
				s := stoppable(clusterOf("dev", 1, 0))
				tc.setup(t, s)
				_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))

				done := poweredBy(t, powerStartedBy(t, start))

				tc.check(t, done)
				if !laneIsFree(t) {
					t.Error("the lane is still held: every later operation would wait for ever")
				}
			})
		}
	}
}

// What the fixed sentence of a failure is, by the class the backend gave: a stop that ran out of time says to
// stop again, a start whose wait for the API server expired says so, and the cause stays in the journal.
func TestTheFailedTransitionOfAPowerCarriesTheFixedSentence(t *testing.T) {
	dev := existingName(t, "dev")
	startedWaiting := cluster.NewError(cluster.ClassTimeout, cluster.OpStart, dev, "", context.DeadlineExceeded)
	startedWaiting.WaitingForAPI = true

	for _, tc := range []struct {
		op   cluster.Operation
		kind jobs.Kind
		err  error
		want string
	}{
		{cluster.OpStop, jobs.KindStop, cluster.NewError(cluster.ClassTimeout, cluster.OpStop, dev, "", context.DeadlineExceeded), cluster.MsgStopTimeout},
		{cluster.OpStart, jobs.KindStart, startedWaiting, cluster.MsgStartTimeout},
		{cluster.OpStart, jobs.KindStart, cluster.NewError(cluster.ClassUnsupportedCluster, cluster.OpStart, dev, "", nil), cluster.MsgPowerSeveralNodes},
		{cluster.OpStop, jobs.KindStop, cluster.NewError(cluster.ClassUnknown, cluster.OpStop, dev, "secret cause", nil), cluster.MsgFailed},
	} {
		t.Run(string(tc.kind)+" "+tc.want, func(t *testing.T) {
			tr := ClusterPowerDoneMsg{Name: dev, Op: tc.op, Context: ctxName, Err: tc.err}.Transition()
			if tr.Kind != tc.kind || tr.Target != "cluster:dev" || tr.State != jobs.ItemFailed || tr.Detail != tc.want {
				t.Errorf("Transition = %+v, want failed %s of cluster:dev with %q", tr, tc.kind, tc.want)
			}
			if strings.Contains(tr.Detail, "secret") {
				t.Errorf("the transition carries the cause: %q", tr.Detail)
			}
		})
	}
}

// powerPanicker is a backend whose Stop and Start panic.
type powerPanicker struct{ *clustertest.Stopping }

func (powerPanicker) Stop(context.Context, cluster.Name) error  { panic("boom\x1b[31mred\x07") }
func (powerPanicker) Start(context.Context, cluster.Name) error { panic("boom\x1b[31mred\x07") }

// A panic of the backend does not keep the lane, and ends the item with a failure instead of leaving it
// running: the stack goes to the log, redacted, with no raw control character of the panic value.
func TestAPanicOfTheBackendEndsThePower(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			logged := capturedLog(t)
			b := powerPanicker{stoppable(clusterOf("dev", 1, 0))}
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, b, "dev", p.op))

			done := poweredBy(t, powerStartedBy(t, start))

			var classified *cluster.Error
			if !errors.As(done.Err, &classified) || classified.Class != cluster.ClassUnknown || classified.Op != p.op {
				t.Fatalf("Err = %v, want a failure of class unknown on a %s", done.Err, p.word)
			}
			if done.Name != existingName(t, "dev") || done.Op != p.op || done.Context != ctxName {
				t.Errorf("outcome = %q %s in %q: the item must be settled", done.Name, done.Op, done.Context)
			}
			if got := cluster.LogText(done.Err); got == cluster.UserMessage(done.Err) || strings.Contains(got, "boom") {
				t.Errorf("LogText = %q, want a cause named for the log that is not the panic value", got)
			}
			if got := cluster.UserMessage(done.Err); got != cluster.MsgFailed {
				t.Errorf("UserMessage = %q, want the fixed %q", got, cluster.MsgFailed)
			}
			if tr := done.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgFailed {
				t.Errorf("Transition = %+v, want failed with the fixed sentence", tr)
			}
			if !laneIsFree(t) {
				t.Error("a panic in the backend left the lane held")
			}
			log := logged.String()
			if !strings.Contains(log, "ERROR [ui/clusters] "+p.word+" dev: panic: ") || !strings.Contains(log, "boom") || !strings.Contains(log, "goroutine") {
				t.Errorf("log = %q, want the panic named with its operation and cluster, and the stack", log)
			}
			if strings.ContainsAny(log, "\x1b\x07") {
				t.Errorf("a control character of the panic value reached the log: %q", log)
			}
		})
	}
}

// A backend whose capabilities say it stops but that is no cluster.Stopper (a bug of the backend, or a fake
// of another package) does not crash the chain or keep the lane: the item fails with the fixed sentence.
func TestABackendThatDeclaresStopButIsNoStopperFailsTheItem(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			b := fakeBackend(clusterOf("dev", 1, 0))
			b.Caps.Operations = append(b.Caps.Operations, cluster.OpStop, cluster.OpStart)
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, b, "dev", p.op))

			done := poweredBy(t, powerStartedBy(t, start))

			if cluster.ClassOf(done.Err) != cluster.ClassUnknown || cluster.UserMessage(done.Err) != cluster.MsgFailed {
				t.Errorf("Err = %v, want a failure of class unknown with the fixed sentence", done.Err)
			}
			if !laneIsFree(t) {
				t.Error("the lane is still held")
			}
		})
	}
}

// ── Not cut once started (D7) ────────────────────────────────────────────────

// The call runs in a context of its own: cancelling the queue's (what `:jobs` does to a run) after the call
// started cuts nothing. The engine call that went out is finished by the daemon, and the wait for the API
// server only reads.
func TestCancellingAStartedPowerCutsNothing(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			s := stoppable(clusterOf("dev", 1, 0))
			s.HoldStop, s.HoldStart = make(chan struct{}), make(chan struct{})
			_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", p.op))
			started := powerStartedBy(t, start)
			done := answerIn(func() any { return testutil.Msg(started.Next()) })
			waitForPowerCalls(t, s, 1)

			start.Cancel() // the context of the queue ends while the call runs
			if got, quiet := stays(done); !quiet {
				t.Fatalf("the %s ended (%+v) when the context of the queue was cancelled", p.word, got)
			}
			if !laneIsHeld(t) {
				t.Error("the lane was given back while the call still runs")
			}
			if p.op == cluster.OpStart {
				s.HoldStart <- struct{}{}
			} else {
				s.HoldStop <- struct{}{}
			}

			got := receive[ClusterPowerDoneMsg](t, done, "the call")
			if got.Err != nil {
				t.Errorf("Err = %v, want the call to complete: a started stop or start is not cut", got.Err)
			}
		})
	}
}

// Each call has a deadline of its own: two minutes for a stop (11 s per node measured), three for a start
// (0.6 s per node, then the wait for the API server): hypotheses at least ten times the measure.
func TestThePowerContextIsBoundedAndIndependent(t *testing.T) {
	for _, tc := range []struct {
		op   cluster.Operation
		want time.Duration
	}{
		{cluster.OpStop, stopTimeout}, {cluster.OpStart, startTimeout},
	} {
		ctx, cancel := powerContext(tc.op)
		deadline, ok := ctx.Deadline()
		if !ok {
			cancel()
			t.Fatalf("the %s context has no deadline: a hung engine would hold the lane for ever", tc.op)
		}
		if left := time.Until(deadline); left > tc.want || left < tc.want-10*time.Second {
			t.Errorf("the %s context ends in %v, want about %v", tc.op, left, tc.want)
		}
		if ctx.Err() != nil {
			t.Errorf("the %s context is born ended: %v", tc.op, ctx.Err())
		}
		cancel()
	}
	if stopTimeout != 2*time.Minute || startTimeout != 3*time.Minute {
		t.Errorf("stopTimeout = %v, startTimeout = %v, want 2m and 3m", stopTimeout, startTimeout)
	}
}

// A deadline that passes while the call runs is the fixed sentence of the operation, and the nodes are left as
// they are (the list read afterwards says what is true).
func TestAPowerPastItsDeadlineFails(t *testing.T) {
	t.Run("a stop", func(t *testing.T) {
		useLane(t)
		usePowerContext(t, func(cluster.Operation) (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 30*time.Millisecond)
		})
		s := stoppable(clusterOf("dev", 1, 0))
		s.HoldStop = make(chan struct{})
		_, start := startPowerOf(t, newModel(t), confirmedPowerFor(t, s, "dev", cluster.OpStop))

		done := poweredBy(t, powerStartedBy(t, start))

		if tr := done.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgStopTimeout {
			t.Errorf("Transition = %+v, want failed with %q", tr, cluster.MsgStopTimeout)
		}
		if listed, _ := s.List(context.Background()); len(listed) != 1 || listed[0].State() != cluster.StateRunning {
			t.Errorf("clusters after a timed out stop = %v, want the nodes as they were", listed)
		}
		if !laneIsFree(t) {
			t.Error("the lane is still held after the deadline")
		}
	})
}

// ── The bilan ────────────────────────────────────────────────────────────────

func powerFailure(op cluster.Operation, name cluster.Name, err error) ClusterPowerDoneMsg {
	return ClusterPowerDoneMsg{Name: name, Op: op, Context: ctxName, Err: err}
}

func TestAPowerThatWorkedSaysSoAndReadsTheList(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			calls := useHome(t, t.TempDir(), nil)
			s := stoppable(clusterOf("dev", 1, 0))
			m := settled(t, s, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
			m, _ = startPowerOf(t, m, confirmedPowerFor(t, s, "dev", p.op))
			before := s.ListCalls()

			m, cmd := step(t, m, ClusterPowerDoneMsg{Name: dev, Op: p.op, Context: ctxName})

			if got, want := m.footer.Text(), p.past+" cluster 'dev'"; got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelInfo {
				t.Errorf("level = %v, want Info: it worked, a neutral fact", m.footer.Level())
			}
			if got := s.ListCalls(); got != before {
				t.Fatalf("the list was read %d times in Update, want 0: the read is a Cmd (Rule 110)", got-before)
			}
			if m.selectAfterList != "" {
				t.Errorf("selectAfterList = %q: a stop or a start moves no cursor", m.selectAfterList)
			}
			if !powerAccepted(t, m, confirmedPowerFor(t, s, "dev", p.op)) {
				t.Error("the name is still held after the outcome")
			}
			listed, ok := firstOf[ClustersListedMsg](testutil.Msgs(cmd))
			if !ok || listed.Seq != m.listSeq {
				t.Fatalf("the outcome read nothing, or a read the model does not expect: %+v (listSeq %d)", listed, m.listSeq)
			}
			if got := s.ListCalls(); got != before+1 {
				t.Errorf("the list was read %d times by the Cmd, want once", got-before)
			}
			// Criterion 2: the kubeconfig is never in play.
			if *calls != 0 {
				t.Errorf("the home directory was asked %d times, want never", *calls)
			}
		})
	}
}

func TestAPowerThatFailedSaysTheFixedSentenceLogsTheCauseAndReadsTheList(t *testing.T) {
	startWaiting := cluster.NewError(cluster.ClassTimeout, cluster.OpStart, dev, "the probe saw 3 failures", context.DeadlineExceeded)
	startWaiting.WaitingForAPI = true
	for _, tc := range []struct {
		name string
		op   cluster.Operation
		err  error
		want string // after "Failed to <word> cluster 'dev' — "
	}{
		{"a start that timed out waiting for the API", cluster.OpStart, startWaiting, "The API server did not answer in time"},
		{"a stop that timed out", cluster.OpStop, cluster.NewError(cluster.ClassTimeout, cluster.OpStop, dev, "", context.DeadlineExceeded), "Not fully stopped in time; stop it again"},
		{"a refusal of the engine", cluster.OpStop, cluster.NewError(cluster.ClassUnknown, cluster.OpStop, dev, "stop of dev-control-plane refused", nil), cluster.MsgFailed},
		{"a start of a cluster with several nodes", cluster.OpStart, cluster.NewError(cluster.ClassUnsupportedCluster, cluster.OpStart, dev, "", nil), cluster.MsgPowerSeveralNodes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			useRelistAfter(t, time.Millisecond) // a timeout arms a delayed read, which testutil.Msgs would wait for
			logged := capturedLog(t)
			s := stoppable(clusterOf("dev", 1, 0))
			m := settled(t, s, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
			m, _ = startPowerOf(t, m, confirmedPowerFor(t, s, "dev", tc.op))
			before := s.ListCalls()

			m, cmd := step(t, m, powerFailure(tc.op, dev, tc.err))

			word := "stop"
			if tc.op == cluster.OpStart {
				word = "start"
			}
			if got, want := m.footer.Text(), "Failed to "+word+" cluster 'dev' — "+tc.want; got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelError {
				t.Errorf("level = %v, want Error", m.footer.Level())
			}
			if strings.Contains(m.footer.Text(), "refused") || strings.Contains(m.footer.Text(), "probe") {
				t.Errorf("the footer carries the cause: %q", m.footer.Text())
			}
			if got, want := logged.String(), "ERROR [ui/clusters] "+word+" dev: "+cluster.LogText(tc.err); !strings.Contains(got, want) {
				t.Errorf("log = %q, want %q: the cause is in the journal only", got, want)
			}
			if _, ok := firstOf[ClustersListedMsg](testutil.Msgs(cmd)); !ok {
				t.Error("a failed power read nothing: it may have left the nodes half stopped, and the list shows them as they are")
			}
			if got := s.ListCalls(); got != before+1 {
				t.Errorf("the list was read %d times, want once", got-before)
			}
			if !powerAccepted(t, m, confirmedPowerFor(t, s, "dev", tc.op)) {
				t.Error("the name is still held after a failure")
			}
		})
	}
}

// A call that ran out of time may have left nodes still moving (the engine finishes what it was asked), so the
// list is read again later; any other failure reads once, at once, and arms nothing.
func TestAPowerThatTimedOutReadsTheListAgainLater(t *testing.T) {
	timedOut := func(op cluster.Operation) error {
		return cluster.NewError(cluster.ClassTimeout, op, dev, "", context.DeadlineExceeded)
	}
	for _, p := range powerOps {
		for _, tc := range []struct {
			name  string
			err   error
			later bool
		}{
			{"a timeout", timedOut(p.op), true},
			{"a refusal of the engine", cluster.NewError(cluster.ClassUnknown, p.op, dev, "refused", nil), false},
			{"a success", nil, false},
		} {
			t.Run(p.word+" "+tc.name, func(t *testing.T) {
				useLane(t)
				s := stoppable(clusterOf("dev", 1, 0))
				m := settled(t, s, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
				m, _ = startPowerOf(t, m, confirmedPowerFor(t, s, "dev", p.op))

				m, got := received(t, m, powerFailure(p.op, dev, tc.err))

				if !hasMsg[ClustersListedMsg](got) {
					t.Error("the list was not read at once")
				}
				if has := hasMsg[clustersRelistMsg](got); has != tc.later {
					t.Errorf("a delayed read armed = %v, want %v", has, tc.later)
				}
				if tc.later {
					before := s.ListCalls()
					_, cmd := step(t, m, delayedRead(t, got))
					testutil.Msgs(cmd)
					if s.ListCalls() != before+1 {
						t.Errorf("the delayed read made %d reads, want one", s.ListCalls()-before)
					}
				}
			})
		}
	}
}

// A cancellation never started anything: nothing is said and nothing is read. Another context's outcome is
// that context's business, but its name is freed.
func TestACancelledOrForeignPowerSaysNothingAndReadsNothing(t *testing.T) {
	for _, p := range powerOps {
		for _, tc := range []struct {
			name string
			msg  ClusterPowerDoneMsg
		}{
			{"cancelled", ClusterPowerDoneMsg{Name: dev, Op: p.op, Context: ctxName, Err: context.Canceled}},
			{"another context", ClusterPowerDoneMsg{Name: dev, Op: p.op, Context: "other"}},
			{"another context, failed", ClusterPowerDoneMsg{Name: dev, Op: p.op, Context: "other", Err: cluster.NewError(cluster.ClassUnknown, p.op, dev, "", nil)}},
		} {
			t.Run(p.word+" "+tc.name, func(t *testing.T) {
				useLane(t)
				s := stoppable(clusterOf("dev", 1, 0))
				m := settled(t, s, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
				m, _ = startPowerOf(t, m, confirmedPowerFor(t, s, "dev", p.op))
				before := s.ListCalls()

				m, cmd := step(t, m, tc.msg)

				if m.footer.IsSet() {
					t.Errorf("the footer says %q: nothing of this context's was done", m.footer.Text())
				}
				testutil.Msgs(cmd)
				if got := s.ListCalls(); got != before {
					t.Errorf("the list was read %d times, want 0", got-before)
				}
				if !powerAccepted(t, m, confirmedPowerFor(t, s, "dev", p.op)) {
					t.Error("the name is still held after the outcome")
				}
			})
		}
	}
}
