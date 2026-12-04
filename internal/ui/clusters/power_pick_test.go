package clusters

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888), what picking a button of the choice does. `Stop cluster` and `Start cluster` ARE the
// confirmation (reversible, Cancel was the default): one queued run on the cluster the choice froze when it
// opened, after the availability was read again and the cluster was found again, unchanged, in the last list.
// `Delete cluster` never deletes: it opens the confirmation that asks for the name again.

const wantChoiceChangedDev = "Cluster 'dev' changed — " + wantChoiceChanged

// devAndProd is dev and prod, one node each, running.
func devAndProd() []ClusterRow { return []ClusterRow{soloRow("dev", true), soloRow("prod", true)} }

// ── Stop and start ───────────────────────────────────────────────────────────

func TestPickingStopClusterRegistersOneQueuedStopOfThatCluster(t *testing.T) {
	m, fake := gestureBase(t, 1, devAndProd()...)
	m = kOpens(t, m, "dev")

	m, seen := pick(t, m, btnStop)

	start, ok := registrationIn(seen)
	if !ok {
		t.Fatalf("picking %q registered no run (footer %q)", btnStop, m.footer.Text())
	}
	if start.Run.Kind != jobs.KindStop || start.Run.Label != "dev" || len(start.Run.Items) != 1 || start.Run.Items[0].Target != "cluster:dev" {
		t.Errorf("the run is %s %q on %+v, want a stop of cluster:dev", start.Run.Kind, start.Run.Label, start.Run.Items)
	}
	registrations := 0
	for _, msg := range seen {
		if _, is := msg.(jobs.StartMsg); is {
			registrations++
		}
	}
	if registrations != 1 {
		t.Errorf("%d registrations, want exactly one", registrations)
	}
	if powerChoiceOpen(m, "dev") || m.deleteModal != nil {
		t.Error("a modal is still open after the pick: the pick is the confirmation, nothing asks again")
	}
	// Update does no I/O: nothing reached the backend before the router ran the registration.
	nothingRan(t, fake, "the pick, before the lane")
	if m.poweringOp("dev") != cluster.OpStop {
		t.Error("the view does not hold the name while the stop is queued")
	}
}

func TestPickingStartClusterRegistersOneQueuedStartOfThatCluster(t *testing.T) {
	m, fake := gestureBase(t, 1, soloRow("dev", false), soloRow("prod", true))
	m = kOpens(t, m, "dev")

	_, seen := pick(t, m, btnStart)

	start, ok := registrationIn(seen)
	if !ok || start.Run.Kind != jobs.KindStart || start.Run.Items[0].Target != "cluster:dev" {
		t.Fatalf("picking %q registered %+v (ok %v), want a start of cluster:dev", btnStart, start.Run, ok)
	}
	nothingRan(t, fake, "the pick, before the lane")
}

// The cluster is the one the choice froze: a cursor that moved and a list that arrived while it was open change
// nothing of what is stopped.
func TestTheClusterOfAPickIsTheOneTheChoiceFroze(t *testing.T) {
	m, fake := gestureBase(t, 1, devAndProd()...)
	m = kOpens(t, m, "dev")
	m.table.Update(testutil.Key("down")) // the modal holds the keyboard: the table is moved directly
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: devAndProd()})
	if row, ok := m.table.Selected(); !ok || row.Cluster.Name != "prod" {
		t.Fatal("setup: the cursor is not on prod")
	}
	if !powerChoiceOpen(m, "dev") {
		t.Fatal("a list that arrived closed the choice: it is frozen")
	}

	m, seen := pick(t, m, btnStop)
	start, ok := registrationIn(seen)
	if !ok || start.Run.Items[0].Target != "cluster:dev" || start.Run.Label != "dev" {
		t.Fatalf("the run is %+v (ok %v), want the stop of dev: the target was frozen when the choice opened", start.Run, ok)
	}
	done := runOf(t, start)
	if done.Err != nil || done.Name.String() != "dev" || done.Op != cluster.OpStop {
		t.Fatalf("the stop ended as %+v", done)
	}
	if got, want := fake.PowerCalls(), []clustertest.PowerCall{{Op: cluster.OpStop, Name: "dev"}}; !slices.Equal(got, want) {
		t.Errorf("the backend saw %v, want %v: one cluster, the frozen one", got, want)
	}
}

// Every pick is judged on the cluster as it is NOW: a cluster that is no longer the one the choice described is
// not stopped under it.
func TestAPickOnAClusterThatChangedIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []ClusterRow // the list that arrives while the choice of dev (one node, running) is open
	}{
		{"its row is gone", []ClusterRow{soloRow("prod", true)}},
		{"the list is empty", nil},
		{"it has more nodes", append([]ClusterRow{rowOf(clusterOf("dev", 2, 0), cluster.OriginDevDesk)}, soloRow("prod", true))},
		{"it was stopped meanwhile", append([]ClusterRow{soloRow("dev", false)}, soloRow("prod", true))},
	} {
		for _, button := range []string{btnStop, btnDelete} {
			t.Run(tc.name+" / "+button, func(t *testing.T) {
				m, fake := gestureBase(t, 1, devAndProd()...)
				m = kOpens(t, m, "dev")
				m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: tc.rows})
				if !powerChoiceOpen(m, "dev") {
					t.Fatal("setup: the list closed the choice: it is frozen, the refusal comes with the pick")
				}

				m, seen := pick(t, m, button)

				if _, ok := registrationIn(seen); ok {
					t.Error("a run was registered for a cluster that changed")
				}
				if m.deleteModal != nil {
					t.Error("the confirmation of a deletion opened on a cluster that changed")
				}
				if powerChoiceOpen(m, "dev") {
					t.Error("the choice is still open")
				}
				if got := m.footer.Text(); got != wantChoiceChangedDev || m.footer.Level() != components.LevelWarning {
					t.Errorf("the footer says %q at %v, want %q at Warn", got, m.footer.Level(), wantChoiceChangedDev)
				}
				nothingRan(t, fake, "a cluster that changed")
			})
		}
	}
}

// What stands in the way now is said, and nothing starts (the availability is read again on the frozen cluster).
func TestAPickReadsTheAvailabilityAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		button string
		change func(t *testing.T, m Model) Model
		want   string
	}{
		{"a creation of the same name started meanwhile", btnStop, func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			reg.start(reg.provision(ctxName, "dev"), "dev")
			return feed(t, m, reg.changed(ctxName))
		}, reasonBeingCreated},
		{"its deletion was queued by another view", btnStop, func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			reg.deletion("elsewhere", "dev")
			return feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName))
		}, reasonBeingDeleted},
		{"its start began in another view", btnStop, func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			reg.startPowered(reg.power("elsewhere", jobs.KindStart, "dev"), "dev")
			return feed(t, m, reg.changed(ctxName))
		}, reasonBeingStarted},
		{"the prerequisites block now", btnStop, func(t *testing.T, m Model) Model {
			return feed(t, m, answerOf(fakeBackend(), prereqOn(cluster.PlatformDarwin)))
		}, cluster.ReasonPlatform},
		{"the backend is gone", btnStop, func(t *testing.T, m Model) Model {
			m.backend = nil
			return m
		}, reasonDetecting},
		{"a deletion of the same name was queued meanwhile", btnDelete, func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			reg.deletion("elsewhere", "dev")
			return feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName))
		}, reasonBeingDeleted},
		{"its stop was started by another view", btnDelete, func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			reg.startPowered(reg.power("elsewhere", jobs.KindStop, "dev"), "dev")
			return feed(t, m, reg.changed(ctxName))
		}, reasonBeingStopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := gestureBase(t, 1, devAndProd()...)
			m = kOpens(t, m, "dev")
			m = tc.change(t, m)
			if !powerChoiceOpen(m, "dev") {
				t.Fatal("setup: the choice closed by itself: the target is frozen, the refusal comes with the pick")
			}

			m, seen := pick(t, m, tc.button)

			if _, ok := registrationIn(seen); ok {
				t.Error("a run was registered")
			}
			if m.deleteModal != nil || powerChoiceOpen(m, "dev") {
				t.Error("a modal is still open")
			}
			if got := m.footer.Text(); got != tc.want || m.footer.Level() != components.LevelWarning {
				t.Errorf("the footer says %q at %v, want %q at Warn", got, m.footer.Level(), tc.want)
			}
			nothingRan(t, fake, "a refused pick")
		})
	}
}

// ── An answer that is not the open choice's ──────────────────────────────────

// A pick in flight from a choice that was closed must not reach the one opened afterwards on the same cluster:
// each opening has its own number, and the answer repeats it.
func TestAPickFromAnOlderOpeningDoesNothing(t *testing.T) {
	m, fake := gestureBase(t, 1, devAndProd()...)
	m = kOpens(t, m, "dev")
	m, stale := pickWithoutDelivering(t, m, btnStop)
	if len(stale) == 0 {
		t.Fatal("setup: the key produced no answer")
	}
	m, _ = answerChoice(t, m, "esc") // the user cancels; the pick was already on its way
	m = kOpens(t, m, "dev")

	next, after := deliverMsgs(t, m, stale)

	if _, ok := registrationIn(after); ok {
		t.Error("an answer of a closed choice registered a run through the one opened after it")
	}
	if !powerChoiceOpen(next, "dev") {
		t.Error("a stale answer closed the choice that is open")
	}
	if next.footer.IsSet() {
		t.Errorf("a stale answer said %q", next.footer.Text())
	}
	nothingRan(t, fake, "a stale pick")

	// The open choice is still answerable, by its own answer.
	_, seen := pick(t, next, btnStop)
	if _, ok := registrationIn(seen); !ok {
		t.Error("the open choice could not be answered")
	}
}

// An answer that arrives with no choice open does nothing: not a run, not a confirmation, not a footer line.
func TestAnAnswerWithNoChoiceOpenDoesNothing(t *testing.T) {
	m, fake := gestureBase(t, 1, devAndProd()...)
	opened := kOpens(t, m, "dev")
	_, inFlight := pickWithoutDelivering(t, opened, btnStop)
	if len(inFlight) == 0 {
		t.Fatal("setup: the key produced no answer")
	}

	next, after := deliverMsgs(t, m, inFlight) // m: the choice was never opened
	if _, ok := registrationIn(after); ok || next.deleteModal != nil || next.footer.IsSet() {
		t.Errorf("an answer with no choice open did something (footer %q, registered %v)", next.footer.Text(), ok)
	}
	nothingRan(t, fake, "an answer with no choice")
}

// ── Delete cluster ───────────────────────────────────────────────────────────

// Criterion 1: `Delete cluster` goes through the confirmation of D, which asks for the name again. Picking it
// deletes nothing and registers nothing.
func TestDeleteClusterOpensTheNamedConfirmationAndNeverDeletes(t *testing.T) {
	for _, row := range []ClusterRow{soloRow("dev", true), soloRow("dev", false), rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), pausedRow("dev", 0, 0)} {
		m, fake := gestureBase(t, 1, row, soloRow("prod", true))
		m = kOpens(t, m, "dev")

		m, seen := pick(t, m, btnDelete)

		if _, ok := registrationIn(seen); ok {
			t.Error("picking Delete cluster registered a run: only the confirmation that asks for the name may")
		}
		if powerChoiceOpen(m, "dev") {
			t.Error("the choice is still open")
		}
		if m.deleteModal == nil || m.deleteTarget == nil {
			t.Fatalf("picking Delete cluster opened no confirmation (footer %q)", m.footer.Text())
		}
		if got := joined(m.Render()); !containsAll(got, "Delete cluster 'dev'?", "Cluster name") {
			t.Errorf("the confirmation is not the one of D:\n%s", stripped(m.Render()))
		}
		if m.deleteTarget.ref.String() != "dev" {
			t.Errorf("the confirmation froze %q, want dev", m.deleteTarget.ref)
		}
		nothingRan(t, fake, "picking Delete cluster")
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

// The name has to be typed again, and only then, with the same two enters as D, is a deletion registered: the
// path from K is the path of D, not a shorter one.
func TestDeleteClusterFromKNeedsTheNameTypedAgain(t *testing.T) {
	// openedFromK is a confirmation reached through K on dev, the cursor having left dev meanwhile. Each call
	// builds its own: the modal is shared by the copies of a model.
	openedFromK := func(t *testing.T) (Model, *clustertest.Stopping) {
		m, fake := gestureBase(t, 1, devAndProd()...)
		m = kOpens(t, m, "dev")
		m.table.Update(testutil.Key("down"))
		m, _ = pick(t, m, btnDelete)
		if m.deleteTarget == nil || m.deleteTarget.ref.String() != "dev" {
			t.Fatal("the confirmation did not freeze dev")
		}
		return m, fake
	}

	// A wrong name and the name of the row under the cursor start nothing.
	for _, wrong := range []string{"prod", "dev "} {
		m, _ := openedFromK(t)
		m = typeText(t, m, wrong)
		_, after := answering(t, m, "enter", "enter")
		if _, ok := firstOf[jobs.StartMsg](after); ok {
			t.Errorf("typing %q registered a deletion", wrong)
		}
	}

	m, fake := openedFromK(t)
	_, start := confirmDeletion(t, m, "dev")
	if start.Run.Kind != jobs.KindDelete || start.Run.Items[0].Target != "cluster:dev" {
		t.Errorf("the run is %s on %v, want a deletion of cluster:dev", start.Run.Kind, start.Run.Items)
	}
	nothingRan(t, fake, "the registration, before the lane")
}

// esc in the confirmation that came from K cancels it, as for D: nothing is deleted, no choice comes back.
func TestEscInTheConfirmationOfKDeletesNothing(t *testing.T) {
	m, fake := gestureBase(t, 1, devAndProd()...)
	m = kOpens(t, m, "dev")
	m, _ = pick(t, m, btnDelete)
	m, after := answering(t, m, "esc")
	if m.deleteModal != nil || powerChoiceOpen(m, "dev") || m.InEditMode() {
		t.Error("a modal is still open after esc")
	}
	if _, ok := firstOf[jobs.StartMsg](after); ok {
		t.Error("esc registered a run")
	}
	nothingRan(t, fake, "esc")
}

// ── The whole path: the key, the pick, the lane, the backend, the bilan ──────

func TestAStopFromTheKeyToTheBilan(t *testing.T) {
	for _, tc := range []struct {
		row    ClusterRow
		button string
		op     cluster.Operation
		want   string
	}{
		{soloRow("dev", true), btnStop, cluster.OpStop, "Stopped cluster 'dev'"},
		{soloRow("dev", false), btnStart, cluster.OpStart, "Started cluster 'dev'"},
	} {
		t.Run(tc.button, func(t *testing.T) {
			useHome(t, t.TempDir(), nil)
			m, fake := gestureBase(t, 1, tc.row, soloRow("prod", true))
			m = kOpens(t, m, "dev")
			m, seen := pick(t, m, tc.button)
			start, ok := registrationIn(seen)
			if !ok {
				t.Fatal("no registration")
			}
			listsBefore := fake.ListCalls()

			done := runOf(t, start)
			if done.Err != nil {
				t.Fatalf("the call ended with %v", done.Err)
			}
			if got, want := fake.PowerCalls(), []clustertest.PowerCall{{Op: tc.op, Name: "dev"}}; !slices.Equal(got, want) {
				t.Errorf("the backend saw %v, want exactly %v", got, want)
			}
			if fake.DeleteCalls() != 0 {
				t.Error("a stop or a start deleted something")
			}

			next, cmd := step(t, m, done)
			if got := next.footer.Text(); got != tc.want || next.footer.Level() != components.LevelInfo {
				t.Errorf("the bilan is %q at %v, want %q at Info", got, next.footer.Level(), tc.want)
			}
			if got := fake.ListCalls(); got != listsBefore {
				t.Fatalf("the list was read %d times in Update, want 0: the read is a Cmd (Rule 110)", got-listsBefore)
			}
			if cmd == nil {
				t.Error("the outcome asked for no read of the list")
			}
			// The list read again is the one that says what the containers say now.
			_, msgs := run(t, next, cmd)
			if _, ok := firstOf[ClustersListedMsg](msgs); !ok {
				t.Errorf("the Cmd of the outcome did not read the list: %v", msgs)
			}
			if fake.ListCalls() <= listsBefore {
				t.Error("the list was not read again after the outcome")
			}
		})
	}
}
