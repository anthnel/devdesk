package clusters

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a review, finding 1: the name of a cluster stays locked when the router ABANDONS the work.
//
// A view holds the name it started an operation for (inFlight for a creation, deleting for a deletion) from
// startCreation / startDeletion until the outcome message, the one place that frees it (handleCreated,
// handleDeleted). But a run that is cancelled from `:jobs` AFTER the lane was granted and BEFORE the router
// handled the Started message is abandoned: routeWork finds that Apply does not move the run, calls Abandon(),
// which gives the lane back, and nothing is created or deleted. No ClusterCreatedMsg / ClusterDeletedMsg is
// ever emitted for it, so the name stays held for the life of the view: the next operation on that name is
// refused with `Cluster 'dev' is already being created` (or `deleted`).
//
// What these tests hold, for both chains (the code is the same shape twice):
//
//	(a) a run the registry shows skipped, with no outcome message, frees its name;
//	(b) the registry is not the whole truth until it has admitted the run: a broadcast that does not show the
//	    name yet (nothing, another run, an EARLIER run of the same name that ended) frees nothing, or two
//	    operations on one name could start; and a queued or running run frees nothing either.
//
// The router is played by routedLike: it is the three lines of App.routeWork and App.continueWork that matter
// here (Apply, then Next or Abandon). The real router, end to end, is internal/app/cluster_abandon_test.go.

// operationChain is one of the two chains, seen through what the tests need.
type operationChain struct {
	name  string
	kind  jobs.Kind
	start func(t *testing.T, m Model) (Model, jobs.StartMsg) // the confirmation of an operation on dev
	// startedBy runs the Work of the registration: the lane is granted, the router is next.
	startedBy func(t *testing.T, start jobs.StartMsg) tea.Msg
	// ended is the outcome message of a run that ended normally.
	ended tea.Msg
	// accepted reports whether the model accepts one more operation on dev.
	accepted func(t *testing.T, m Model) bool
}

func operationChains() []operationChain {
	out := []operationChain{
		{
			name: "creation",
			kind: jobs.KindProvision,
			start: func(t *testing.T, m Model) (Model, jobs.StartMsg) {
				return startOf(t, m, confirmedFor(t, fakeBackend(), "dev", profileFor("dev")))
			},
			startedBy: func(t *testing.T, start jobs.StartMsg) tea.Msg { return startedBy(t, start) },
			ended:     ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName},
			accepted: func(t *testing.T, m Model) bool {
				t.Helper()
				_, cmd := m.startCreation(confirmedFor(t, fakeBackend(), "dev", profileFor("dev")))
				_, registered := testutil.MsgOf[jobs.StartMsg](cmd)
				return registered
			},
		},
		{
			name: "deletion",
			kind: jobs.KindDelete,
			start: func(t *testing.T, m Model) (Model, jobs.StartMsg) {
				return startDeletionOf(t, m, confirmedDeletionFor(t, fakeBackend(), "dev"))
			},
			startedBy: func(t *testing.T, start jobs.StartMsg) tea.Msg { return deletionStartedBy(t, start) },
			ended:     ClusterDeletedMsg{Name: dev, Context: ctxName},
			accepted: func(t *testing.T, m Model) bool {
				t.Helper()
				return m.deletionNameIsFree(t)
			},
		},
	}
	// The stop and the start of a cluster (OC-70) hold their names the same way, and are abandoned the same way.
	for _, p := range powerOps {
		out = append(out, operationChain{
			name: p.word,
			kind: p.kind,
			start: func(t *testing.T, m Model) (Model, jobs.StartMsg) {
				return startPowerOf(t, m, confirmedPowerFor(t, stoppable(clusterOf("dev", 1, 1)), "dev", p.op))
			},
			startedBy: func(t *testing.T, start jobs.StartMsg) tea.Msg { return powerStartedBy(t, start) },
			ended:     ClusterPowerDoneMsg{Name: dev, Op: p.op, Context: ctxName},
			accepted: func(t *testing.T, m Model) bool {
				t.Helper()
				return powerAccepted(t, m, confirmedPowerFor(t, stoppable(clusterOf("dev", 1, 1)), "dev", p.op))
			},
		})
	}
	return out
}

// admitted is what the router does with a registration: the registry takes the run in this context. The
// view hears about it by the broadcast that follows (reg.changed).
func admitted(reg *registryAt, start jobs.StartMsg) jobs.JobID {
	run := start.Run
	run.Context = ctxName
	return reg.Start(run)
}

// routedLike is what App.routeWork and App.continueWork do with a message that reports on a run and carries
// a next step: the transition is applied, and the next step goes on only when the registry moved the run;
// otherwise the message is abandoned (it gives back the lane it holds). It reports whether the run moved.
func routedLike(reg *registryAt, msg tea.Msg) (moved bool) {
	moved = true
	if reporter, ok := msg.(jobs.Reporter); ok {
		moved = reg.Apply(reporter.Transition())
	}
	if _, ok := msg.(jobs.Continuer); !ok || moved {
		return moved
	}
	if abandoner, ok := msg.(jobs.Abandoner); ok {
		abandoner.Abandon()
	}
	return moved
}

// earlierRun admits a run of kind on dev and takes it to the given end, as an earlier operation of the same
// name that ended: the registry keeps it, so a later broadcast still shows a terminal item for the target.
func earlierRun(reg *registryAt, kind jobs.Kind, end jobs.ItemState) {
	run := jobs.NewRun(kind, command.ViewClusters, ctxName, "dev", dev.JobTarget()).WithDisplay(dev.JobTarget(), dev.JobDisplay())
	id := reg.Start(run)
	if end == jobs.ItemSkipped {
		reg.Cancel(id)
		return
	}
	reg.Advance(id, dev.JobTarget(), jobs.ItemRunning, "")
	detail := ""
	if end == jobs.ItemFailed {
		detail = "failed earlier"
	}
	reg.Advance(id, dev.JobTarget(), end, detail)
}

// ── (a) The abandoned run frees its name ─────────────────────────────────────

func TestAnAbandonedRunFreesItsName(t *testing.T) {
	for _, c := range operationChains() {
		t.Run(c.name, func(t *testing.T) {
			useLane(t)
			m := settled(t, fakeBackend())
			m, start := c.start(t, m)
			reg := newRegistryAt(startAt)
			id := admitted(reg, start)
			m = feed(t, m, reg.changed(ctxName))
			if c.accepted(t, m) {
				t.Fatal("setup: the name is free while its run is queued")
			}

			// The lane is granted: the Started message is on its way to the router.
			started := c.startedBy(t, start)
			if !laneIsHeld(t) {
				t.Fatal("setup: the lane is not held once the work answered")
			}

			// `K` on `:jobs`: the queued item is skipped and the view hears it, before the router has the message.
			if !reg.Cancel(id) {
				t.Fatal("setup: the registry refused to cancel the queued run")
			}
			m = feed(t, m, reg.changed(ctxName))

			// The router gets the message late: the run no longer moves, the lane goes back, nothing starts.
			if routedLike(reg, started) {
				t.Fatal("setup: the registry moved a cancelled run to running")
			}
			if !laneIsFree(t) {
				t.Error("the lane is still held after the router abandoned the work")
			}

			if !c.accepted(t, m) {
				t.Errorf("a %s that the registry shows skipped, with no outcome message, still holds its name: "+
					"a new one on the same name is refused until the view is rebuilt", c.name)
			}
		})
	}
}

// The name freed by an abandoned run is free for good: the next run on it holds it again like any other, and
// the skipped item the registry keeps does not free that one.
func TestTheNextRunOfAFreedNameHoldsItAgain(t *testing.T) {
	for _, c := range operationChains() {
		t.Run(c.name, func(t *testing.T) {
			useLane(t)
			m := settled(t, fakeBackend())
			m, start := c.start(t, m)
			reg := newRegistryAt(startAt)
			id := admitted(reg, start)
			m = feed(t, m, reg.changed(ctxName))
			started := c.startedBy(t, start)
			reg.Cancel(id)
			m = feed(t, m, reg.changed(ctxName))
			routedLike(reg, started)
			if !c.accepted(t, m) {
				t.Fatal("setup: the abandoned run still holds its name (TestAnAbandonedRunFreesItsName)")
			}

			// The second attempt: held from the confirmation, whatever the registry still keeps of the first.
			m, second := c.start(t, m)
			if c.accepted(t, m) {
				t.Fatal("setup: a name whose second run was just confirmed is free")
			}
			m = feed(t, m, reg.changed(ctxName)) // the skipped item of the first run is all it shows
			if c.accepted(t, m) {
				t.Error("the skipped item of the abandoned run freed the name of the second run before the registry admitted it")
			}
			admitted(reg, second)
			m = feed(t, m, reg.changed(ctxName))
			if c.accepted(t, m) {
				t.Error("the name is free while its second run is queued")
			}
		})
	}
}

// ── (b) The name is held until the run has ended ─────────────────────────────

// The race: the confirmation holds the name in the Update that decides, and the registry hears of the run
// one message later (jobs.StartMsg, then the broadcast). A broadcast that comes in between does not show the
// name, and must not be taken for "the run ended", or two operations on one name could start.
func TestTheNameIsHeldUntilTheRegistryHasAdmittedTheRun(t *testing.T) {
	for _, c := range operationChains() {
		for _, end := range []jobs.ItemState{jobs.ItemDone, jobs.ItemFailed, jobs.ItemSkipped} {
			t.Run(c.name+" after an earlier run "+string(end), func(t *testing.T) {
				useLane(t)
				reg := newRegistryAt(startAt)
				earlierRun(reg, c.kind, end)
				m := feed(t, settled(t, fakeBackend()), reg.changed(ctxName))
				if !c.accepted(t, m) {
					t.Fatal("setup: an earlier run that ended holds the name")
				}

				m, start := c.start(t, m)
				for name, msg := range map[string]jobs.ChangedMsg{
					"the registry as it was (the earlier run alone)": reg.changed(ctxName),
					"an empty registry":     {Context: ctxName},
					"another cluster's run": otherClusterRun(t, c.kind),
				} {
					m = feed(t, m, msg)
					if c.accepted(t, m) {
						t.Errorf("the name was freed by a broadcast that cannot show the run yet (%s): "+
							"a second %s of dev could start beside the first", name, c.name)
					}
				}

				id := admitted(reg, start)
				m = feed(t, m, reg.changed(ctxName))
				if c.accepted(t, m) {
					t.Error("the name is free while its run is queued")
				}
				reg.Advance(id, dev.JobTarget(), jobs.ItemRunning, "")
				m = feed(t, m, reg.changed(ctxName))
				if c.accepted(t, m) {
					t.Error("the name is free while its run is running")
				}

				// The run ends normally: the outcome message frees the name, as before.
				reg.Advance(id, dev.JobTarget(), jobs.ItemDone, "")
				m = feed(t, m, reg.changed(ctxName), c.ended)
				if !c.accepted(t, m) {
					t.Error("the name is still held after the outcome of its run")
				}
			})
		}
	}
}

// addOtherClusterRun puts a running run on another cluster into the registry.
func addOtherClusterRun(reg *registryAt, kind jobs.Kind) {
	other := mustExisting("ci")
	run := jobs.NewRun(kind, command.ViewClusters, ctxName, "ci", other.JobTarget()).WithDisplay(other.JobTarget(), other.JobDisplay())
	reg.Advance(reg.Start(run), other.JobTarget(), jobs.ItemRunning, "")
}

// otherClusterRun is a broadcast whose registry holds only a running run on another cluster, as the one a
// view gets between its confirmation and the admission of its own run.
func otherClusterRun(t *testing.T, kind jobs.Kind) jobs.ChangedMsg {
	t.Helper()
	reg := newRegistryAt(startAt)
	addOtherClusterRun(reg, kind)
	return reg.changed(ctxName)
}

// A run queued or running holds its name through any number of broadcasts, whoever's they are.
func TestAQueuedOrRunningRunKeepsItsNameThroughEveryBroadcast(t *testing.T) {
	for _, c := range operationChains() {
		for _, running := range []bool{false, true} {
			state := "queued"
			if running {
				state = "running"
			}
			t.Run(c.name+" "+state, func(t *testing.T) {
				useLane(t)
				m, start := c.start(t, settled(t, fakeBackend()))
				reg := newRegistryAt(startAt)
				id := admitted(reg, start)
				if running {
					reg.Advance(id, dev.JobTarget(), jobs.ItemRunning, "")
				}
				for range 3 {
					m = feed(t, m, reg.changed(ctxName), jobs.FrameMsg{Blink: true})
					if c.accepted(t, m) {
						t.Fatalf("a %s %s freed its name", state, c.name)
					}
				}
				// Another cluster's run joins the registry the broadcast carries: dev is still there, still held.
				addOtherClusterRun(reg, c.kind)
				m = feed(t, m, reg.changed(ctxName))
				if c.accepted(t, m) {
					t.Errorf("a broadcast that also carries another run freed the name of a %s %s", state, c.name)
				}
			})
		}
	}
}

// ── Finding 2: the bilan reads the list with the model it returns ────────────

// handleDeleted ended with `return m, tea.Batch(notice, m.startList())`: startList has a pointer receiver
// and moves listSeq and listing while the same return statement reads m. The order of those two reads is not
// the language's to promise, so a returned model could carry the sequence number of the read BEFORE the one
// its Cmd runs, and the answer of that read would be dropped as stale (handleListed: msg.Seq != m.listSeq).
// handleCreated isolates the call (read := m.startList()). The model returned and the read must agree.
func TestTheModelOfABilanCarriesTheSequenceOfItsRead(t *testing.T) {
	failure := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, mustParse("dev"), "cause", nil)
	deleteFailure := cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, "cause", nil)
	for _, tc := range []struct {
		name string
		msg  tea.Msg
		// before are the rows the view holds, after the names the engine answers once the bilan reads again.
		before []string
		after  []string
	}{
		{"a deletion that worked", ClusterDeletedMsg{Name: dev, Context: ctxName}, []string{"dev", "prod"}, []string{"prod"}},
		{"a deletion that failed", ClusterDeletedMsg{Name: dev, Context: ctxName, Err: deleteFailure}, []string{"dev", "prod"}, []string{"prod"}},
		{"a creation that worked", ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName}, []string{"prod"}, []string{"dev", "prod"}},
		{"a creation that failed", ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Err: failure}, []string{"prod"}, []string{"dev", "prod"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useRelistAfter(t, 1) // a failed creation schedules a later read: one nanosecond, not 30 s
			var rows []ClusterRow
			for _, name := range tc.before {
				rows = append(rows, rowOf(clusterOf(name, 1, 0), cluster.OriginDevDesk))
			}
			var engine []cluster.Cluster
			for _, name := range tc.after {
				engine = append(engine, clusterOf(name, 1, 0))
			}
			m := settled(t, fakeBackend(engine...), rows...)
			seqBefore := m.listSeq

			m, cmd := step(t, m, tc.msg)

			if m.listSeq != seqBefore+1 || !m.listing {
				t.Fatalf("the model the bilan returned has listSeq %d (listing %v), want %d and true: its read is number %d",
					m.listSeq, m.listing, seqBefore+1, seqBefore+1)
			}
			listed, ok := firstOf[ClustersListedMsg](testutil.Msgs(cmd))
			if !ok {
				t.Fatal("the bilan read nothing")
			}
			if listed.Seq != m.listSeq {
				t.Fatalf("the read is number %d and the model it came from says %d: the answer would be dropped as stale", listed.Seq, m.listSeq)
			}

			m, _ = step(t, m, listed)
			if m.listing {
				t.Error("the answer of the read was dropped: the view is still reading")
			}
			if got := namesOf(m); !slices.Equal(got, tc.after) {
				t.Errorf("rows after the read = %v, want %v", got, tc.after)
			}
		})
	}
}
