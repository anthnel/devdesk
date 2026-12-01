package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65b (DEVDESK-883), step B2: `D` and Rule 130. One computation, deleteAvailability, read by the header
// (GetShortcuts), by the key and, on the frozen target, by the confirmation (deleteAvailabilityFor). The
// plan is .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md, section 5 (the order of the reasons) and B2.
//
// What the production code must provide for this file to compile (availability.go):
//
//	const reasonBeingCreated = "This cluster is still being created — wait for the creation to end"
//	const reasonBeingDeleted = "This cluster is already being deleted"
//	func (m Model) deleteAvailability() shortcut.Availability
//	func (m Model) deleteAvailabilityFor(ref cluster.Name) shortcut.Availability
//	Model fields: deleteModal *components.TypedConfirmModal, deleteTarget *deleteTarget
//
// and `D` opens the confirmation (delete.go) when it is available, says its reason at Warn when it is not.

// deleteBase is a model answered with a backend of the tested version and handed rows: dev (DevDesk, 3 nodes,
// running), ci (other, stopped), part (DevDesk, partial), unk (origin unknown), st (DevDesk, stopped).
func deleteBase(t *testing.T, rows ...ClusterRow) (Model, *clustertest.Fake) {
	t.Helper()
	fake := fakeBackend()
	m, _ := step(t, newModel(t), answerOf(fake, prereqOK()))
	if m.listSeq == 0 {
		t.Fatal("the answer started no read")
	}
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
	return m, fake
}

func deleteRows() []ClusterRow {
	return []ClusterRow{
		rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("ci", 0, 2), cluster.OriginOther),
		rowOf(clusterOf("part", 1, 2), cluster.OriginDevDesk),
		rowOf(clusterOf("unk", 1, 0), cluster.OriginUnknown),
		rowOf(clusterOf("st", 0, 3), cluster.OriginDevDesk),
	}
}

// onDev is a model on the row dev, with the registry broadcast of reg (nil: none).
func onDev(t *testing.T, reg *registryAt) (Model, *clustertest.Fake) {
	t.Helper()
	m, fake := deleteBase(t, deleteRows()...)
	m = selectName(t, m, "dev")
	if reg != nil {
		m = feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName))
	}
	return m, fake
}

type deleteCase struct {
	name   string
	build  func(t *testing.T) (Model, *clustertest.Fake)
	reason string // "" when `D` is available
}

func deleteCases() []deleteCase {
	engineSentence := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()
	return []deleteCase{
		// ── what greys it, in the order of section 5 ──
		{"inside a cluster", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			return opened(t, m, "dev"), fake
		}, reasonGoBack},
		{"no row", func(t *testing.T) (Model, *clustertest.Fake) { return deleteBase(t) }, reasonNoCluster},
		{"a name that does not pass the rule", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := deleteBase(t, rowOf(clusterOf("Bad Name", 1, 0), cluster.OriginOther))
			return m, fake
		}, reasonUnsafeName},
		{"the prerequisites block", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			p := prereqOn(cluster.PlatformDarwin)
			m.prereq = &p
			return m, fake
		}, cluster.ReasonPlatform},
		{"the engine cannot be asked", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m, fake
		}, engineSentence},
		{"the backend declares no deletion", func(t *testing.T) (Model, *clustertest.Fake) {
			caps := testCaps()
			caps.Operations = []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate}
			p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: caps, Detected: true,
				Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
			fake := fakeBackend()
			m, _ := step(t, newModel(t), answerOf(fake, p))
			m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: deleteRows()})
			return selectName(t, m, "dev"), fake
		}, cluster.ReasonDeleteNotOffered},
		{"the router has not answered with a backend", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			m.backend = nil
			return m, fake
		}, reasonDetecting},
		{"the router has not answered at all", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			m.prereq = nil
			return m, fake
		}, reasonDetecting},
		{"its creation is running", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			id := reg.provision(ctxName, "dev")
			reg.start(id, "dev")
			return onDev(t, reg)
		}, reasonBeingCreated},
		{"its creation is queued", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			reg.provision(ctxName, "dev")
			return onDev(t, reg)
		}, reasonBeingCreated},
		{"its creation runs in another context: the cluster lives on the engine", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			id := reg.provision("elsewhere", "dev")
			reg.start(id, "dev")
			m, fake := onDev(t, nil)
			return feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName)), fake
		}, reasonBeingCreated},
		{"this view just started its creation", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			m, _ = startOf(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))
			return m, fake
		}, reasonBeingCreated},
		{"its deletion is queued", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			reg.deletion(ctxName, "dev")
			return onDev(t, reg)
		}, reasonBeingDeleted},
		{"its deletion is running in another context", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			id := reg.deletion("elsewhere", "dev")
			reg.startDeleted(id, "dev")
			m, fake := onDev(t, nil)
			return feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName)), fake
		}, reasonBeingDeleted},
		{"this view just started its deletion", func(t *testing.T) (Model, *clustertest.Fake) {
			useLane(t)
			m, fake := onDev(t, nil)
			m, _ = startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))
			return m, fake
		}, reasonBeingDeleted},

		// ── what does NOT grey it ──
		{"a cluster of DevDesk", func(t *testing.T) (Model, *clustertest.Fake) { return onDev(t, nil) }, ""},
		{"a cluster that is not DevDesk's (criterion 6)", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := deleteBase(t, deleteRows()...)
			return selectName(t, m, "ci"), fake
		}, ""},
		{"an origin that could not be read: not knowing is not a no", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := deleteBase(t, deleteRows()...)
			return selectName(t, m, "unk"), fake
		}, ""},
		{"a stopped cluster", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := deleteBase(t, deleteRows()...)
			return selectName(t, m, "st"), fake
		}, ""},
		{"a partial cluster is offered like a complete one (criterion 9)", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := deleteBase(t, deleteRows()...)
			return selectName(t, m, "part"), fake
		}, ""},
		{"another cluster is being created", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			id := reg.provision(ctxName, "prod")
			reg.start(id, "prod")
			return onDev(t, reg)
		}, ""},
		{"another cluster is queued for deletion: the lane makes it wait", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			reg.deletion(ctxName, "prod")
			return onDev(t, reg)
		}, ""},
		{"a deletion of the file browser holds no cluster name", func(t *testing.T) (Model, *clustertest.Fake) {
			reg := newRegistryAt(startAt)
			reg.Start(jobs.NewRun(jobs.KindDelete, command.ViewClusters, ctxName, "dev", "/home/u/dev"))
			return onDev(t, reg)
		}, ""},
		{"a read of the list is in flight", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			if cmd := m.startList(); cmd == nil || !m.listing {
				t.Fatal("setup: no read started")
			}
			return m, fake
		}, ""},
		{"a failure nobody read yet", func(t *testing.T) (Model, *clustertest.Fake) {
			m, fake := onDev(t, nil)
			failure := jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(7, "prod", ctxName)}}
			return feed(t, m, failure), fake
		}, ""},
	}
}

func TestDeleteAvailability(t *testing.T) {
	for _, tc := range deleteCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := tc.build(t)
			got := m.deleteAvailability()
			if got.Reason != tc.reason {
				t.Errorf("deleteAvailability() = %q, want %q", got.Reason, tc.reason)
			}
			if got.Enabled() != (tc.reason == "") {
				t.Errorf("Enabled() = %v for the reason %q", got.Enabled(), got.Reason)
			}
			if a := m.availability().Delete; a != got {
				t.Errorf("availability().Delete = %+v, deleteAvailability() = %+v: two computations of one question (Rule 130)", a, got)
			}
		})
	}
}

// The header and the key read the same computation: a greyed `D` says its reason at Warn and starts
// nothing; an available one opens the confirmation and says nothing.
func TestTheHeaderAndTheKeyOfDAgree(t *testing.T) {
	for _, tc := range deleteCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := tc.build(t)
			if got := testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete); got != (tc.reason != "") {
				t.Errorf("the header greys D: %v, want %v", got, tc.reason != "")
			}
			before := fake.ListCalls()
			next, cmd := press(t, m, keymap.Delete)
			msgs := quickMsgs(cmd)
			if tc.reason != "" {
				if next.footer.Text() != tc.reason || next.footer.Level() != components.LevelWarning {
					t.Errorf("D says %q at level %v, want %q at Warn", next.footer.Text(), next.footer.Level(), tc.reason)
				}
				if next.deleteModal != nil || next.deleteTarget != nil {
					t.Error("a greyed D opened the confirmation")
				}
			} else {
				if next.deleteModal == nil || next.deleteTarget == nil {
					t.Fatalf("an available D opened no confirmation (footer %q)", next.footer.Text())
				}
				if next.footer.IsSet() {
					t.Errorf("opening the confirmation said %q: it is silent, the modal speaks", next.footer.Text())
				}
			}
			for _, msg := range msgs {
				switch msg.(type) {
				case components.ClearFooterMsg:
				default:
					if _, ok := msg.(interface{ Transition() jobs.Transition }); ok {
						t.Errorf("D produced %T: pressing it only opens a question", msg)
					}
				}
			}
			if calls := fake.Calls(); len(calls) != 0 || fake.DeleteCalls() != 0 {
				t.Errorf("D reached the backend: %v (%d delete calls)", calls, fake.DeleteCalls())
			}
			if fake.ListCalls() != before {
				t.Error("D read the list")
			}
		})
	}
}

// The order of section 5: the first reason that holds is the one said.
func TestTheOrderOfTheReasons(t *testing.T) {
	darwin := prereqOn(cluster.PlatformDarwin)
	engine := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()
	creating := func() *registryAt {
		reg := newRegistryAt(startAt)
		id := reg.provision(ctxName, "dev")
		reg.start(id, "dev")
		return reg
	}
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) Model
		want  string
	}{
		{"inside a cluster beats an engine that is down", func(t *testing.T) Model {
			m, _ := onDev(t, nil)
			m = opened(t, m, "dev")
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m
		}, reasonGoBack},
		{"a name that does not pass the rule beats an engine that is down", func(t *testing.T) Model {
			m, _ := deleteBase(t, rowOf(clusterOf("Bad Name", 1, 0), cluster.OriginOther))
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m
		}, reasonUnsafeName},
		{"what blocks beats the engine", func(t *testing.T) Model {
			m, _ := onDev(t, nil)
			m.prereq = &darwin
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m
		}, cluster.ReasonPlatform},
		{"what blocks beats a creation of the same name", func(t *testing.T) Model {
			m, _ := onDev(t, creating())
			m.prereq = &darwin
			return m
		}, cluster.ReasonPlatform},
		{"the engine beats a creation of the same name", func(t *testing.T) Model {
			m, _ := onDev(t, creating())
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m
		}, engine},
		{"a creation of the same name beats its deletion", func(t *testing.T) Model {
			reg := creating()
			reg.deletion(ctxName, "dev")
			m, _ := onDev(t, reg)
			return m
		}, reasonBeingCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.build(t).deleteAvailability().Reason; got != tc.want {
				t.Errorf("deleteAvailability() = %q, want %q", got, tc.want)
			}
		})
	}
}

// The confirmation reads the availability again on the frozen target, not on the row under the cursor.
func TestTheAvailabilityOfAFrozenTargetDoesNotFollowTheCursor(t *testing.T) {
	reg := newRegistryAt(startAt)
	id := reg.provision(ctxName, "dev")
	reg.start(id, "dev")
	m, _ := onDev(t, reg)
	m = selectName(t, m, "ci") // the cursor is on a cluster that is fine

	if got := m.deleteAvailabilityFor(mustExisting("dev")).Reason; got != reasonBeingCreated {
		t.Errorf("deleteAvailabilityFor(dev) = %q, want %q: the creation of dev is the target's, not the cursor's", got, reasonBeingCreated)
	}
	if got := m.deleteAvailabilityFor(mustExisting("ci")); !got.Enabled() {
		t.Errorf("deleteAvailabilityFor(ci) = %q, want it available", got.Reason)
	}
	if got := m.deleteAvailabilityFor(cluster.Name{}).Reason; got != reasonUnsafeName {
		t.Errorf("deleteAvailabilityFor(zero) = %q, want %q", got, reasonUnsafeName)
	}
	p := prereqOn(cluster.PlatformDarwin)
	m.prereq = &p
	if got := m.deleteAvailabilityFor(mustExisting("ci")).Reason; got != cluster.ReasonPlatform {
		t.Errorf("deleteAvailabilityFor(ci) = %q after the prerequisites blocked, want %q", got, cluster.ReasonPlatform)
	}
	m.prereq = nil
	if got := m.deleteAvailabilityFor(mustExisting("ci")).Reason; got != reasonDetecting {
		t.Errorf("deleteAvailabilityFor(ci) = %q with no answer of the router, want %q", got, reasonDetecting)
	}
}
