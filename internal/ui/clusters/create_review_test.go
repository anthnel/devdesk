package clusters

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Review of 63a1 (code and security), findings A to E, pinned as tests. What the code must provide:
//
//	A  func (m ClusterCreateStartedMsg) Abandon()      jobs.Abandoner: gives the lane back, never blocks,
//	                                                   starts nothing, is safe on a zero value
//	B  startCreation refuses a name already queued or running, decided in the same Update (no wait for
//	   the registry's ChangedMsg), says so at Warn, and frees the name when ClusterCreatedMsg arrives
//	C  ClusterCreateStartedMsg{}.Next() never panics (zero value, nil release, nil backend)
//	D  ClusterCreatedMsg.Context string: the DevDesk context the creation was started in (the router
//	   hands it to Work); a view of another context shows and reads nothing
//	E  selectAfterList is armed only when the read goes out

// ── A: Abandon ───────────────────────────────────────────────────────────────

func TestAbandoningAStartedCreationGivesTheLaneBackAndCreatesNothing(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()
	_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))
	started := startedBy(t, start)
	if !laneIsHeld(t) {
		t.Fatal("setup: the lane is not held after the start message")
	}

	started.Abandon()

	if !laneIsFree(t) {
		t.Error("the lane is still held after Abandon: a creation cancelled just as it started would block every later one")
	}
	if got := fake.CreateCalls(); got != 0 {
		t.Errorf("Create was called %d times by an abandoned creation, want 0", got)
	}
}

func TestAbandonDoesNotBlockAndIsSafeOnAZeroValue(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ClusterCreateStartedMsg{}.Abandon()
		ClusterCreateStartedMsg{release: func() {}}.Abandon()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Abandon blocked: it runs in Update")
	}
}

// ── B: one creation per name ─────────────────────────────────────────────────

func tryStart(t *testing.T, m Model, c confirmedCreation) (Model, []tea.Msg) {
	t.Helper()
	next, cmd := m.startCreation(c)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("startCreation returned %T, want clusters.Model", next)
	}
	return model, testutil.Msgs(cmd)
}

func startMsgsIn(msgs []tea.Msg) int {
	n := 0
	for _, msg := range msgs {
		if _, ok := msg.(jobs.StartMsg); ok {
			n++
		}
	}
	return n
}

func TestASecondConfirmationOfTheSameNameStartsNothing(t *testing.T) {
	useLane(t)
	fake := fakeBackend()
	m, first := tryStart(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))
	if startMsgsIn(first) != 1 {
		t.Fatalf("setup: the first confirmation registered %d runs, want 1", startMsgsIn(first))
	}

	// Same Update cycle: no ChangedMsg has told the view about the first run yet.
	for attempt := 1; attempt <= 2; attempt++ {
		var msgs []tea.Msg
		m, msgs = tryStart(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))

		if got := startMsgsIn(msgs); got != 0 {
			t.Fatalf("attempt %d: a second creation of dev was registered: one creation per name", attempt)
		}
		text := m.footer.Text()
		if m.footer.Level() != components.LevelWarning || !strings.Contains(text, "'dev'") || !strings.Contains(text, "already being created") {
			t.Errorf("attempt %d: footer = %q at %v, want a fixed Warn that says dev is already being created", attempt, text, m.footer.Level())
		}
		if toolWord.MatchString(text) {
			t.Errorf("the refusal names the tool: %q", text)
		}
	}
	if got := fake.CreateCalls(); got != 0 {
		t.Errorf("Create was called %d times by refused confirmations", got)
	}
}

// Another name is another creation: they go through the lane one after the other.
func TestAnotherNameIsNotRefused(t *testing.T) {
	useLane(t)
	fake := fakeBackend()
	m, _ := tryStart(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))
	_, msgs := tryStart(t, m, confirmedFor(t, fake, "dev-2", profileFor("dev-2")))
	if startMsgsIn(msgs) != 1 {
		t.Error("dev-2 was refused because dev is being created")
	}
}

// The name is free again once the creation ended: success, failure, or a cancellation in the queue.
func TestTheNameIsFreeAgainAfterTheEnd(t *testing.T) {
	dev := mustParse("dev")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"success", nil},
		{"failure", cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil)},
		{"cancelled in the queue", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			fake := fakeBackend()
			m, _ := tryStart(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))
			if _, msgs := tryStart(t, m, confirmedFor(t, fake, "dev", profileFor("dev"))); startMsgsIn(msgs) != 0 {
				t.Fatal("setup: the name was not held while the creation ran")
			}

			m, _ = step(t, m, ClusterCreatedMsg{Name: dev, Err: tc.err})
			m, msgs := tryStart(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))

			if startMsgsIn(msgs) != 1 {
				t.Errorf("after a creation that ended by %s, dev is still refused (footer %q)", tc.name, m.footer.Text())
			}
		})
	}
}

// What the registry says counts too, whatever the context: a creation started in another context and
// still going holds its name (the cluster lives on the engine), and a finished one does not.
func TestTheRegistryHoldsANameForEveryContext(t *testing.T) {
	useLane(t)
	fake := fakeBackend()
	reg := newRegistryAt(startAt)
	reg.provision("other", "dev")
	m := feed(t, newModel(t), reg.changed(ctxName))

	m, msgs := tryStart(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))
	if startMsgsIn(msgs) != 0 || !strings.Contains(m.footer.Text(), "already being created") {
		t.Errorf("a creation of dev queued in another context did not hold the name (footer %q)", m.footer.Text())
	}

	reg2 := newRegistryAt(startAt)
	id := reg2.provision(ctxName, "ci")
	reg2.start(id, "ci")
	reg2.finish(id, "ci", jobs.ItemDone, "")
	m = feed(t, newModel(t), reg2.changed(ctxName))
	if _, msgs := tryStart(t, m, confirmedFor(t, fake, "ci", profileFor("ci"))); startMsgsIn(msgs) != 1 {
		t.Error("a finished creation still holds its name")
	}
}

// ── C: a zero start message never panics ─────────────────────────────────────

func TestAZeroStartedMessageDoesNothingAndDoesNotPanic(t *testing.T) {
	var zero ClusterCreateStartedMsg
	if cmd := zero.Next(); cmd != nil {
		t.Errorf("Next() of a zero message = a command, want nil: %v", testutil.Msgs(cmd))
	}
	if tr := zero.Transition(); tr.Target != "" {
		t.Errorf("Transition().Target = %q on a zero message, want none (it matches no run)", tr.Target)
	}
}

func TestANilReleaseOrANilBackendNeverReachesCreate(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()

	// No release function: nothing to give back, and nothing is created.
	noRelease := ClusterCreateStartedMsg{creation: confirmedFor(t, fake, "dev", profileFor("dev"))}
	if cmd := noRelease.Next(); cmd != nil {
		t.Errorf("Next() with a nil release returned a command: %v", testutil.Msgs(cmd))
	}
	if fake.CreateCalls() != 0 {
		t.Error("Create was called with a nil release")
	}

	// No backend: the lane the message carries is still given back, exactly once.
	released := 0
	noBackend := ClusterCreateStartedMsg{
		creation: confirmedCreation{name: mustParse("dev"), profile: profileFor("dev")},
		release:  func() { released++ },
	}
	if cmd := noBackend.Next(); cmd != nil {
		testutil.Msgs(cmd)
	}
	if released != 1 {
		t.Errorf("the release of a message with no backend ran %d times, want once: the lane would stay taken", released)
	}
}

// ── D: a creation belongs to the context it was started in ───────────────────

func TestTheOutcomeCarriesTheContextTheCreationWasStartedIn(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()
	_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))

	started := testutil.Msg(start.Work("work-context"))
	created, ok := testutil.Msg(started.(ClusterCreateStartedMsg).Next()).(ClusterCreatedMsg)
	if !ok {
		t.Fatalf("the creation answered no ClusterCreatedMsg")
	}
	if created.Context != "work-context" {
		t.Errorf("Context = %q, want the context the router handed to Work: a switch while it ran changes the view's context, not the creation's", created.Context)
	}

	// A creation cancelled in the queue says its context too.
	_, start = startOf(t, newModel(t), confirmedFor(t, fake, "dev-2", profileFor("dev-2")))
	start.Cancel()
	cancelled, ok := testutil.Msg(start.Work("work-context")).(ClusterCreatedMsg)
	if !ok || cancelled.Context != "work-context" {
		t.Errorf("a cancelled creation answered %+v, want it to carry its context", cancelled)
	}
}

func TestAViewOfAnotherContextShowsAndReadsNothing(t *testing.T) {
	dev := mustParse("dev")
	failure := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil)
	for _, tc := range []struct {
		name string
		err  error
	}{{"a success", nil}, {"a failure", failure}, {"a failure with nodes that may remain", func() error {
		e := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "", nil)
		e.NodesMayRemain = true
		return e
	}()}} {
		t.Run(tc.name, func(t *testing.T) {
			useRelistAfter(t, time.Millisecond)
			fake := fakeBackend()
			m := feed(t, loadedOn(t, fake), jobs.ChangedMsg{Context: "context-b"})
			before := fake.ListCalls()

			m, cmd := step(t, m, ClusterCreatedMsg{Name: dev, Err: tc.err, Context: "context-a"})
			msgs := testutil.Msgs(cmd)

			if m.footer.IsSet() {
				t.Errorf("the view of context-b says %q about a creation of context-a", m.footer.Text())
			}
			if m.selectAfterList != "" {
				t.Errorf("selectAfterList = %q: the cursor would jump on a cluster of another context", m.selectAfterList)
			}
			for _, msg := range msgs {
				if _, ok := msg.(ClustersListedMsg); ok {
					t.Error("a list was read for a creation of another context")
				}
				if _, ok := msg.(clustersRelistMsg); ok {
					t.Error("a delayed read was scheduled for a creation of another context")
				}
			}
			if got := fake.ListCalls() - before; got != 0 {
				t.Errorf("the list was read %d times", got)
			}
		})
	}
}

func TestTheViewOfTheSameContextSaysItAsBefore(t *testing.T) {
	fake := fakeBackend()
	m := feed(t, loadedOn(t, fake), jobs.ChangedMsg{Context: "context-a"})
	m, cmd := step(t, m, ClusterCreatedMsg{Name: mustParse("dev"), Context: "context-a"})
	if got := m.footer.Text(); got != "Cluster 'dev' is ready — Y copies the KUBECONFIG export" {
		t.Errorf("footer = %q, want the bilan in the context that started the creation", got)
	}
	before := fake.ListCalls()
	run(t, m, cmd)
	if fake.ListCalls() != before+1 {
		t.Error("the list was not read again in the context that started the creation")
	}
}

// ── E: the cursor only moves for a read that goes out ────────────────────────

func TestNothingIsArmedWhenNoReadGoesOut(t *testing.T) {
	dev := mustParse("dev")
	for name, build := range map[string]func(t *testing.T) Model{
		"no answer from the router yet": func(t *testing.T) Model { return newModel(t) },
		"a verdict that blocks": func(t *testing.T) Model {
			return loadedWith(t, newModel(t), prereqOn(cluster.PlatformDarwin))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := build(t)

			m, cmd := step(t, m, ClusterCreatedMsg{Name: dev})
			testutil.Msgs(cmd)

			if m.selectAfterList != "" {
				t.Errorf("selectAfterList = %q with no read in flight: it would fire on an unrelated list later", m.selectAfterList)
			}
		})
	}
}

// The unrelated list that arrives later does not move the cursor onto a cluster that happens to be called dev.
func TestALaterUnrelatedListLeavesTheCursorAlone(t *testing.T) {
	fake := fakeBackend(clusterOf("aa", 1, 0), clusterOf("dev", 1, 0))
	m, _ := step(t, newModel(t), ClusterCreatedMsg{Name: mustParse("dev")}) // no backend: nothing to read with
	m = listedBy(t, m, fake, prereqOK())
	if row, ok := m.table.Selected(); !ok || row.Cluster.Name != "aa" {
		t.Errorf("the cursor is on %q, want it left on the first row (aa)", row.Cluster.Name)
	}
}

// The one that does go out still selects (the path of TestASuccessSaysTheClusterIsReadyAndReadsTheList).
func TestAReadThatGoesOutArmsTheCursor(t *testing.T) {
	fake := fakeBackend(clusterOf("aa", 1, 0), clusterOf("dev", 1, 0))
	m := loadedOn(t, fake, rowOf(clusterOf("aa", 1, 0), cluster.OriginDevDesk))
	m, _ = step(t, m, ClusterCreatedMsg{Name: mustParse("dev")})
	if m.selectAfterList != "dev" {
		t.Errorf("selectAfterList = %q, want dev: the read goes out", m.selectAfterList)
	}
}
