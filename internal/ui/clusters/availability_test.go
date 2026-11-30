package clusters

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), step 62a.2: `N`, `D` and `Y` are greyed with a reason (Rule 130, criterion 6),
// by ONE computation that the header reads to grey the key and the handler reads to refuse. This is
// also the test OC-61a postponed to this view: `N` read by both (plan 61a, "end-to-end wiring of N").

// ── The shortcut column ──────────────────────────────────────────────────────

func TestTheShortcutsAreTheDocumentedOnes(t *testing.T) {
	type entry struct{ key, description string }
	var got []entry
	for _, s := range newModel(t).GetShortcuts() {
		got = append(got, entry{s.Key, s.Description})
	}
	want := []entry{
		{"N", "Create"}, {"D", "Delete"}, {"Y", "Copy export"},
		// OC-62b: the drill goes after Y, the same list at both levels.
		{"→", "Open nodes"}, {"esc", "Go back"},
		{".", "Sort"}, {"/", "Filter"}, {"ctrl+r", "Refresh"}, {"?", "Help"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("GetShortcuts() = %v, want %v", got, want)
	}
}

// Rule 130: the column is the same in every state, only the greying changes.
func TestTheShortcutKeysDoNotChangeWithTheState(t *testing.T) {
	loading, _ := step(t, newModel(t), answerOf(fakeBackend(), prereqOK())) // a read in flight, nothing listed
	engineDown := func() Model {
		m := loadedWith(t, newModel(t), prereqOK())
		return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(dockerUnreachable())})
	}()
	filtering := feed(t, loaded(t, threeClusters()...), testutil.Key("/"))

	states := map[string]Model{
		"before any answer":       newModel(t),
		"loading":                 loading,
		"blocked, an empty table": loadedWith(t, newModel(t), prereqOn(cluster.PlatformDarwin)),
		"the engine is down":      engineDown,
		"with rows":               loaded(t, threeClusters()...),
		"an empty list":           loadedWith(t, newModel(t), prereqOK()),
		"the filter has the keys": filtering,
	}
	want := testutil.ShortcutKeys(newModel(t).GetShortcuts())
	for name, m := range states {
		if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, want) {
			t.Errorf("%s: keys = %v, want the same %v in every state", name, got, want)
		}
		for _, key := range []string{"N", "D", "Y", "ctrl+r", "/", "?"} {
			if !testutil.HasShortcut(m.GetShortcuts(), key) {
				t.Errorf("%s: %s is not advertised: a key is greyed, never dropped", name, key)
			}
		}
		for _, key := range []string{"ctrl+r", "/", "?"} {
			if !testutil.ShortcutEnabled(m.GetShortcuts(), key) {
				t.Errorf("%s: %s is greyed, it always acts", name, key)
			}
		}
	}
}

// ── `N`: one computation, read by the header and by the handler ──────────────

type createCase struct {
	name  string
	build func(t *testing.T) (Model, *clustertest.Fake)
	want  string
}

func withPrereq(p cluster.Prerequisites) func(t *testing.T) (Model, *clustertest.Fake) {
	return func(t *testing.T) (Model, *clustertest.Fake) {
		fake := fakeBackend()
		m, _ := step(t, newModel(t), answerOf(fake, p))
		if !p.Blocks() {
			m = feed(t, m, ClustersListedMsg{Seq: m.listSeq})
		}
		return m, fake
	}
}

func withEngineDown(unavailable error) func(t *testing.T) (Model, *clustertest.Fake) {
	return func(t *testing.T) (Model, *clustertest.Fake) {
		m, fake := withPrereq(prereqOK())(t)
		m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(unavailable)})
		return m, fake
	}
}

func TestCreateIsGreyedByTheSameComputationInHeaderAndHandler(t *testing.T) {
	notOffered := cluster.ReasonCreateNotOffered
	if notOffered != "Creating a cluster is not available yet" {
		t.Fatalf("ReasonCreateNotOffered = %q: OC-63a replaces it, the view says it until then", notOffered)
	}
	unknownBackend := cluster.ValidateBackend("k3d")
	if unknownBackend == nil {
		t.Fatal("k3d is a known backend: the case below proves nothing")
	}
	// The sentences are read from the engine layer, not copied: the view relays them word for word.
	podmanSentence := podmanUnreachable().(interface{ UserMessage() string }).UserMessage()
	dockerSentence := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()
	if dockerSentence != "Cannot reach the Docker daemon — is it running?" || podmanSentence == "" || podmanSentence == dockerSentence {
		t.Fatalf("the engine sentences are %q and %q", dockerSentence, podmanSentence)
	}

	for _, tc := range []createCase{
		// OC-63a1: until the router has answered the view has no backend and no capabilities, which the
		// creation form (63a2) needs; the reason says so instead of "not available yet" (plan step 14).
		{"not known yet", func(t *testing.T) (Model, *clustertest.Fake) { return newModel(t), fakeBackend() }, reasonDetecting},
		{"macOS", withPrereq(prereqOn(cluster.PlatformDarwin)), "Clusters are supported on Linux and WSL2 for now"},
		{"no tool", withPrereq(prereqWithDetectError(cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil))), cluster.MsgToolNotFound},
		{"an unknown backend", withPrereq(cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, OpenErr: cluster.ValidateBackend("k3d")})), unknownBackend.Error()},
		{"a backend that is not linked", withPrereq(cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, OpenErr: cluster.ErrBackendNotLinked})), cluster.ReasonNotLinked},
		{"the Docker engine is down", withEngineDown(dockerUnreachable()), dockerSentence},
		{"the Podman engine is down", withEngineDown(podmanUnreachable()), podmanSentence},
		{"a tool that did not answer", withPrereq(prereqWithDetectError(cluster.NewError(cluster.ClassUnknown, cluster.OpDetect, cluster.Name{}, "", nil))), notOffered},
		{"a version that was not tested", withPrereq(prereqWithVersion(untestedVersion)), notOffered},
		{"everything is fine", withPrereq(prereqOK()), notOffered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := tc.build(t)

			// The header: greyed, never dropped.
			if !testutil.HasShortcut(m.GetShortcuts(), "N") || !testutil.ShortcutDisabled(m.GetShortcuts(), "N") {
				t.Errorf("N is not advertised and greyed: %v", m.GetShortcuts())
			}
			// The one computation, read twice.
			if got := m.createAvailability(); got.Reason != tc.want {
				t.Errorf("createAvailability().Reason = %q, want %q", got.Reason, tc.want)
			}
			if got := m.availability().Create; got != m.createAvailability() {
				t.Errorf("availability().Create = %+v differs from createAvailability() = %+v: two computations for one question", got, m.createAvailability())
			}

			// The handler: the reason, exactly, at level Warn, and nothing started.
			next, cmd := press(t, m, "N")
			if got := next.footer.Text(); got != tc.want {
				t.Errorf("pressing N says %q, want exactly %q", got, tc.want)
			}
			if next.footer.Level() != components.LevelWarning {
				t.Errorf("the refusal is at level %v, want Warn", next.footer.Level())
			}
			for _, msg := range testutil.Msgs(cmd) {
				if _, ok := msg.(components.ClearFooterMsg); !ok {
					t.Errorf("pressing N produced %T, want only the expiry of the message", msg)
				}
			}
			if calls := fake.Calls(); len(calls) != 0 {
				t.Errorf("pressing N started %v on the backend", calls)
			}
		})
	}
}

// The reason of the engine is the sentence of the view's own EngineDown, word for word, and it goes away
// with the state: a list that succeeds gives N back its older reason (OC-61a criterion 6).
func TestTheEngineReasonLeavesWithTheEngineState(t *testing.T) {
	m, _ := withEngineDown(dockerUnreachable())(t)
	if m.createAvailability().Reason != m.engineDown.Text() || m.engineDown.Text() == "" {
		t.Fatalf("createAvailability() = %q while the engine says %q", m.createAvailability().Reason, m.engineDown.Text())
	}
	m, cmd := press(t, m, "ctrl+r")
	m, _ = run(t, m, cmd)
	m = feed(t, m, answerOf(fakeBackend(), prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq})
	if got := m.createAvailability().Reason; got != cluster.ReasonCreateNotOffered {
		t.Errorf("after a list that succeeds N says %q, want %q", got, cluster.ReasonCreateNotOffered)
	}
}

// A blocking verdict wins over an engine that was down before it: what blocks is said first.
func TestWhatBlocksIsSaidBeforeTheEngine(t *testing.T) {
	m, _ := withEngineDown(dockerUnreachable())(t)
	m = feed(t, m, answerOf(fakeBackend(), prereqOn(cluster.PlatformDarwin)))
	if got := m.createAvailability().Reason; got != cluster.ReasonPlatform {
		t.Errorf("createAvailability() = %q, want %q", got, cluster.ReasonPlatform)
	}
}

// ── `D` and `Y`: a row first, then their story ───────────────────────────────

func TestDeleteAndCopyNeedARow(t *testing.T) {
	for _, tc := range []struct {
		key        string
		withARow   string
		withoutRow string
	}{
		{"D", "Deleting a cluster is not available yet", "No cluster selected"},
		{"Y", "Copying the KUBECONFIG export is not available yet", "No cluster selected"},
	} {
		t.Run(tc.key+" without a row", func(t *testing.T) {
			m := loadedWith(t, newModel(t), prereqOK()) // an empty table
			checkRefusal(t, m, tc.key, tc.withoutRow)
		})
		t.Run(tc.key+" on a row", func(t *testing.T) {
			m := loaded(t, rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk))
			checkRefusal(t, m, tc.key, tc.withARow)
		})
	}
}

// checkRefusal asserts the key is greyed in the header and refused with exactly reason, and that the
// refusal is the one availability() computes.
func checkRefusal(t *testing.T, m Model, key, reason string) {
	t.Helper()
	if !testutil.ShortcutDisabled(m.GetShortcuts(), key) {
		t.Errorf("%s is not greyed", key)
	}
	a := m.availability()
	got := map[string]shortcut.Availability{"D": a.Delete, "Y": a.Copy}[key]
	if got.Reason != reason {
		t.Errorf("availability for %s = %q, want %q", key, got.Reason, reason)
	}
	next, cmd := press(t, m, key)
	if next.footer.Text() != reason || next.footer.Level() != components.LevelWarning {
		t.Errorf("pressing %s says %q at level %v, want %q at Warn", key, next.footer.Text(), next.footer.Level(), reason)
	}
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(components.ClearFooterMsg); !ok {
			t.Errorf("pressing %s produced %T, want only the expiry of the message", key, msg)
		}
	}
	if len(next.table.Items()) != len(m.table.Items()) {
		t.Errorf("pressing %s changed the rows", key)
	}
}

// Criterion 8: with no row, the keys of a row are greyed "No cluster selected" in every state of an empty
// table, whatever the reason the table is empty.
func TestKeysOfARowAreGreyedOnEveryEmptyTable(t *testing.T) {
	empty := map[string]Model{
		"before any answer": newModel(t),
		"blocked":           loadedWith(t, newModel(t), prereqOn(cluster.PlatformDarwin)),
		"an empty list":     loadedWith(t, newModel(t), prereqOK()),
		"the engine is down": func() Model {
			m, _ := withEngineDown(dockerUnreachable())(t)
			return m
		}(),
	}
	for name, m := range empty {
		for _, key := range []string{"D", "Y"} {
			next, _ := press(t, m, key)
			if got := next.footer.Text(); got != "No cluster selected" {
				t.Errorf("%s: %s says %q, want %q", name, key, got, "No cluster selected")
			}
		}
	}
}

// A refusal, whatever the key, runs nothing: no read, no request to the router.
func TestARefusedKeyStartsNothing(t *testing.T) {
	fake := fakeBackend(clusterOf("dev", 3, 0))
	m := listedBy(t, newModel(t), fake, prereqOK())
	before := fake.ListCalls()

	for _, key := range []string{"N", "D", "Y"} {
		_, cmd := press(t, m, key)
		for _, msg := range testutil.Msgs(cmd) {
			switch msg.(type) {
			case ClustersListedMsg, shared.ClusterPrerequisitesRequestMsg:
				t.Errorf("%s produced %T", key, msg)
			}
		}
	}
	if got := fake.ListCalls(); got != before {
		t.Errorf("the refusals read the list %d more times", got-before)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("the refusals called the backend: %v", calls)
	}
}

// ── The refusal outlives nothing: it is a footer message with its timer ─────

func TestARefusalExpires(t *testing.T) {
	m := loaded(t, threeClusters()...)
	next, _ := press(t, m, "D")
	if !next.footer.IsSet() {
		t.Fatal("no message after the refusal")
	}
	next = clearMessage(t, next)
	if next.footer.IsSet() {
		t.Errorf("the refusal %q is still there after its timer", next.footer.Text())
	}
}
