package containers

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), criterion 3: `P` leaves the stopped nodes of a local cluster alone and says
// how many it kept. The frozen list is built without them, so the `rm` the engine receives are for
// the other stopped containers and nothing else; the bilan of the removal is OC-27's, unchanged.

const (
	idNodeA = "1111aaaa22223333" // a stopped node of dev
	idNodeB = "2222aaaa22223333" // a dead node of dev
	idNodeC = "3333aaaa22223333" // a running node of dev
)

// pruneNodeRows is the stopped containers of OC-22 (api exited, zombie dead, fresh created), web
// running and cache paused, and the nodes: two stopped (exited, dead) and one running.
func pruneNodeRows() []docker.Container {
	rows := stoppedFixtures()
	for _, n := range []struct{ id, name, state string }{
		{idNodeA, "dev-worker", "exited"},
		{idNodeB, "dev-worker2", "dead"},
		{idNodeC, "dev-control-plane", "running"},
	} {
		c := docker.Container{ID: n.id, Name: n.name, Image: "busybox", State: n.state, NodeLabel: "dev"}
		rows = append(rows, c)
	}
	return rows
}

func TestPruneKeepsTheStoppedNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmOK(idAPI, idZombie, idFresh)...)
		m := preview(t, protModel(t, pruneNodeRows()...))

		text := openProse(t, m)
		for _, name := range []string{"api", "zombie", "fresh"} {
			if !strings.Contains(text, name) {
				t.Errorf("the confirmation does not list %q:\n%s", name, text)
			}
		}
		for _, name := range []string{"dev-worker", "dev-worker2"} {
			if strings.Contains(text, name) {
				t.Errorf("the confirmation lists the node %q:\n%s", name, text)
			}
		}
		if want := "2 cluster nodes kept"; !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}

		m = confirm(t, m)

		wantRemoved(t, fake, idAPI, idZombie, idFresh)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 3 containers")
	})
}

// A node that runs is not a stopped container: it is neither removed nor counted as kept.
func TestPruneDoesNotCountARunningNode(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		rows := append(stoppedFixtures(), docker.Container{ID: idNodeC, Name: "dev-control-plane", Image: "busybox", State: "running", NodeLabel: "dev"})
		m := preview(t, protModel(t, rows...))

		if text := openProse(t, m); strings.Contains(text, "kept") || strings.Contains(text, "dev-control-plane") {
			t.Errorf("the confirmation talks of a running node:\n%s", text)
		}
	})
}

func TestPruneSaysOneClusterNodeKept(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		rows := append(stoppedFixtures(), docker.Container{ID: idNodeA, Name: "dev-worker", Image: "busybox", State: "exited", NodeLabel: "dev"})
		m := preview(t, protModel(t, rows...))

		text := openProse(t, m)
		if !strings.Contains(text, "1 cluster node kept") || strings.Contains(text, "1 cluster nodes") {
			t.Errorf("the confirmation does not say `1 cluster node kept`:\n%s", text)
		}
	})
}

// Nothing else to remove: no confirmation, an Info that says `Nothing to prune` and why.
func TestPruneWithOnlyNodesSaysNothingToPrune(t *testing.T) {
	for want, rows := range map[string][]docker.Container{
		sharedcomponents.NothingToPrune + " — 1 cluster node kept": {
			{ID: idNodeA, Name: "dev-worker", Image: "busybox", State: "exited", NodeLabel: "dev"},
			{ID: idAPI, Name: "web", Image: "busybox", State: "running"},
		},
		sharedcomponents.NothingToPrune + " — 2 cluster nodes kept": {
			{ID: idNodeA, Name: "dev-worker", Image: "busybox", State: "exited", NodeLabel: "dev"},
			{ID: idNodeB, Name: "dev-worker2", Image: "busybox", State: "dead", NodeLabel: "dev"},
		},
	} {
		t.Run(want, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape)
				m := protModel(t, rows...)

				next, cmd := step(t, m, testutil.Key(keymap.Prune))

				footerIsExactly(t, next, sharedcomponents.LevelInfo, want)
				if cmd == nil {
					t.Error("the message has no timer")
				}
				if anyModalOpen(next) || next.pendingAction != "" {
					t.Errorf("P opened a confirmation with nothing to remove; footer = %q", next.footer.Text())
				}
				if calls := destructiveCalls(fake); len(calls) != 0 {
					t.Errorf("the engine was asked to destroy %v", calls)
				}
			})
		})
	}
}

// No node, no suffix: `Nothing to prune` is OC-22's sentence, byte for byte.
func TestNothingToPruneWithNoNodeIsUnchanged(t *testing.T) {
	m := protModel(t, docker.Container{ID: idAPI, Name: "web", Image: "busybox", State: "running"})
	next, _ := step(t, m, testutil.Key(keymap.Prune))
	footerIsExactly(t, next, sharedcomponents.LevelInfo, sharedcomponents.NothingToPrune)
}

// A stopped node whose ID is not one is skipped before it is looked at as a node: it is logged as
// before and is not counted as kept.
func TestAMalformedIDIsStillSkippedBeforeTheNodeCheck(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape, rmOK(idAPI)...)
		bad := docker.Container{ID: "not-an-id", Name: "dev-worker", Image: "busybox", State: "exited", NodeLabel: "dev"}
		api := docker.Container{ID: idAPI, Name: "api", Image: "busybox", State: "exited"}

		m := preview(t, protModel(t, api, bad))
		if text := openProse(t, m); strings.Contains(text, "kept") || strings.Contains(text, "dev-worker") {
			t.Errorf("a node with a malformed ID is counted or listed:\n%s", text)
		}

		only := protModel(t, bad)
		next, _ := step(t, only, testutil.Key(keymap.Prune))
		footerIsExactly(t, next, sharedcomponents.LevelInfo, sharedcomponents.NothingToPrune)
	})
}

// `P` reads the whole list, whatever the state filter hides: a stopped node the default filter
// hides is kept, and counted.
func TestPruneCountsTheNodesTheFilterHides(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		m := feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40})
		m = feed(t, m, ContainersListMsg{Containers: pruneNodeRows(), LabelsRead: true}) // the default filter: running only

		m = preview(t, m)

		if text := openProse(t, m); !strings.Contains(text, "2 cluster nodes kept") {
			t.Errorf("the confirmation does not count the two stopped nodes the filter hides:\n%s", text)
		}
	})
}

// A view with no recognizer prunes what it always did: the label is only text.
func TestPruneWithNoRecognizerRemovesWhatItDid(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmOK(idAPI, idZombie, idFresh, idNodeA, idNodeB)...)
		m := feed(t, New(config.Default()), tea.WindowSizeMsg{Width: 200, Height: 40})
		m = allStates(t, feed(t, m, ContainersListMsg{Containers: pruneNodeRows(), LabelsRead: true}))

		confirm(t, preview(t, m))

		wantRemoved(t, fake, idAPI, idZombie, idFresh, idNodeA, idNodeB)
	})
}

// A stopped container with the name and the image of a node and no label is pruned like any other.
func TestPruneRemovesALookalikeOfANode(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmOK(idNodeA)...)
		look := lookalike("1111aaaa2222", "exited")
		look.ID = idNodeA
		m := preview(t, protModel(t, look))

		if text := openProse(t, m); !strings.Contains(text, "dev-control-plane") || strings.Contains(text, "kept") {
			t.Errorf("the lookalike is not listed, or is counted as a node:\n%s", text)
		}
		confirm(t, m)

		wantRemoved(t, fake, idNodeA)
	})
}
