package containers

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), criterion 4, for a marked selection: the nodes are taken out of a deletion
// at the moment the selection is frozen, the confirmation counts them as `skipped (cluster node)`
// (the reason that comes before `busy`), and a selection made only of nodes greys `D`. `K` still
// acts on nodes, and its confirmation says how many of the containers are nodes and of which
// clusters. There is no check at launch: a label does not change after the container was created.

// A deletion of a selection that holds nodes: the confirmation lists only the others and counts
// the nodes, the engine receives `stop`/`rm` for the others by full ID and nothing for a node.
func TestASelectionDeleteSkipsTheNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := protRows()
		others := protNamed("alpha", "golf")
		fake := installScopeWith(t, shape, psFull(rows...), selDeleteExchanges(others...)...)
		o := &scopeOutcome{}
		m := marked(t, protModel(t, rows...), "alpha", "bravo", "charlie", "golf")

		m = o.pressDelete(t, m)
		if !anyModalOpen(m) {
			t.Fatalf("D opened no confirmation; footer = %q (%v)", m.footer.Text(), m.footer.Level())
		}
		text := openModalText(t, m)
		wantModalNames(t, text, []string{"alpha", "golf"}, []string{"bravo", "charlie"})
		if want := skippedLine(2, "cluster node"); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
		if !strings.Contains(text, nContainers(2)) {
			t.Errorf("the confirmation does not count the %s it deletes:\n%s", nContainers(2), text)
		}

		m = o.affirm(t, m)
		o.finish(t, m)

		wantJournal(t, fake, selDeleteJournal(others...)...)
		if len(o.requests) != 1 || o.requests[0].Verb != docker.BatchDelete || !slices.Equal(o.requests[0].Targets, targetsOf(others)) {
			t.Errorf("requests = %+v, want ONE delete batch on %+v", o.requests, targetsOf(others))
		}
	})
}

// A node is counted before `busy`: the reasons read `cluster node, busy`, in that order, and a busy
// node is counted once, as a node.
func TestSkippedReasonsListClusterNodeBeforeBusy(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "alpha", "bravo", "echo", "golf")
		m.containerTable.MarkBusy("a7a7a7a7a7a7", "Stopping golf") // golf is busy, bravo is a node

		m = o.pressDelete(t, m)

		text := openModalText(t, m)
		if want := skippedLine(2, "cluster node, busy"); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
		wantModalNames(t, text, []string{"alpha", "echo"}, []string{"bravo", "golf"})
	})
}

func TestABusyNodeIsCountedAsANodeOnly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "alpha", "bravo")
		m.containerTable.MarkBusy("b2b2b2b2b2b2", "Stopping bravo")

		m = o.pressDelete(t, m)

		text := openModalText(t, m)
		if want := skippedLine(1, "cluster node"); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
		if strings.Contains(text, "busy") {
			t.Errorf("a busy node is counted twice (as a node and as busy):\n%s", text)
		}
	})
}

// A selection of nodes only: D is greyed with the reason, the header says so, pressing it opens
// nothing and runs nothing. The marks decide, not the row under the cursor.
func TestASelectionOfNodesOnlyGreysDelete(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "bravo", "charlie", "delta")
		m = selectNamed(t, m, "alpha") // the cursor is on a container that is not a node

		if got := m.deletion().Reason; got != wantNodesOnlyReason {
			t.Errorf("deletion().Reason = %q, want %q", got, wantNodesOnlyReason)
		}
		if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
			t.Error("D is not greyed on a selection of nodes")
		}

		got := press(t, m, keymap.Delete)

		footerIsExactly(t, got.model, sharedcomponents.LevelWarning, wantNodesOnlyReason)
		if !got.hasTimer || got.acted || anyModalOpen(got.model) {
			t.Errorf("D on a selection of nodes: timer %v, acted %v, modal %v", got.hasTimer, got.acted, anyModalOpen(got.model))
		}
		wantNothingRan(t, fake, o, got.model)
		wantSelection(t, got.model, "bravo", "charlie", "delta")
	})
}

// One container that is not a node is enough to keep D lit, and the marks beat the row under the
// cursor even when that row is a node.
func TestASelectionWithOneOtherContainerKeepsDeleteLit(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "alpha", "bravo")
		m = selectNamed(t, m, "bravo") // the cursor is on a node

		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) {
			t.Fatalf("D is greyed on a selection with one container that is not a node (reason %q)", m.deletion().Reason)
		}
		m = o.pressDelete(t, m)
		text := openModalText(t, m)
		wantModalNames(t, text, []string{"alpha"}, []string{"bravo"})
		if want := skippedLine(1, "cluster node"); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
	})
}

// K stays available on nodes (every action of their state): a selection of nodes only is offered the
// verbs, the confirmation names the cluster and the engine receives the verb for each node.
func TestKOnASelectionOfNodesOnlyStillWorks(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := protNamed("bravo", "india")
		fake := installScopeWith(t, shape, psFull(protRows()...), verbsOnFull("stop", nodes...)...)
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "bravo", "india")
		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
			t.Fatalf("K is greyed on a selection of nodes (reason %q)", m.lifecycle().Reason)
		}

		o.runSelection(t, m, "Stop")

		wantJournal(t, fake, journalOnFull("stop", nodes...)...)
	})
}

// ── K on a lot: the confirmation says how many are nodes, and of which clusters ──

func TestStopOnASelectionWithNodesNamesTheCluster(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := protRows()
		marks := protNamed("alpha", "bravo", "india", "golf")
		fake := installScopeWith(t, shape, psFull(rows...), verbsOnFull("stop", marks...)...)
		o := &scopeOutcome{}
		m := marked(t, protModel(t, rows...), "alpha", "bravo", "india", "golf")

		m = o.walkToConfirmation(t, m, "Stop")
		if want := "2 of them are nodes of cluster 'dev'."; !strings.Contains(openProse(t, m), want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, openModalText(t, m))
		}
		m = o.affirm(t, m)
		o.finish(t, m)

		// A node is not taken out of a K: the verb runs on each container of the lot.
		wantJournal(t, fake, journalOnFull("stop", marks...)...)
	})
}

func TestStopOnASelectionWithOneNodeSaysIsNotAre(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "alpha", "bravo")

		m = o.walkToConfirmation(t, m, "Stop")

		if want := "1 of them is a node of cluster 'dev'."; !strings.Contains(openProse(t, m), want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, openModalText(t, m))
		}
	})
}

func TestStopOnASelectionNamesEveryCluster(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "alpha", "bravo", "juliet")

		m = o.walkToConfirmation(t, m, "Stop")

		if want := "2 of them are nodes of clusters 'dev', 'test'."; !strings.Contains(openProse(t, m), want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, openModalText(t, m))
		}
	})
}

// Many clusters: three names, then how many more.
func TestStopOnASelectionCutsTheListOfClusters(t *testing.T) {
	clusters := []string{"east", "west", "north", "south", "central"}
	names := []string{"kilo", "lima", "mike", "nova", "oscar"}
	var rows []docker.Container
	for i, c := range clusters {
		short := string(rune('a'+i)) + string(rune('1'+i))
		short = strings.Repeat(short, 6)
		rows = append(rows, protCtr(short, names[i], "running", "", c))
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(rows...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t, rows...), names...)

		m = o.walkToConfirmation(t, m, "Stop")

		text := openProse(t, m)
		for _, c := range clusters[:3] {
			if !strings.Contains(text, "'"+c+"'") {
				t.Errorf("the confirmation does not name the cluster %q:\n%s", c, text)
			}
		}
		for _, c := range clusters[3:] {
			if strings.Contains(text, "'"+c+"'") {
				t.Errorf("the confirmation names the cluster %q, beyond the three it shows:\n%s", c, text)
			}
		}
		if !strings.Contains(text, "and 2 more") {
			t.Errorf("the confirmation does not say `and 2 more` clusters:\n%s", text)
		}
	})
}

// A selection with no node says nothing about nodes.
func TestStopOnASelectionWithNoNodeSaysNothingOfNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t), "alpha", "golf")

		m = o.walkToConfirmation(t, m, "Stop")

		if text := openProse(t, m); strings.Contains(text, "node") {
			t.Errorf("a confirmation with no node mentions nodes:\n%s", text)
		}
	})
}

// The names of the clusters are engine text: drawn printable, and the modal stays within 80 columns.
func TestTheClusterNamesOfALotAreDrawnPrintable(t *testing.T) {
	hostile := []docker.Container{
		protCtr("a1a1a1a1a1a1", "alpha", "running", "", ""),
		protCtr("b2b2b2b2b2b2", "bravo", "running", "", "ev\x1b[31mil\u202eprod\n"),
		protCtr("c3c3c3c3c3c3", "charlie", "running", "", strings.Repeat("y", 300)),
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(hostile...))
		o := &scopeOutcome{}
		m := marked(t, protModel(t, hostile...), "alpha", "bravo", "charlie")

		m = o.walkToConfirmation(t, m, "Stop")

		text := openModalText(t, m)
		if !strings.Contains(prose(text), "of them are nodes of clusters") {
			t.Fatalf("setup: the confirmation does not name the clusters:\n%s", text)
		}
		wantClean(t, "the confirmation", strings.ReplaceAll(text, "\n", " "))
		screenWidthOK(t, "confirmation", text)
	})
}

// A container with the name and the image of a node and no label is deleted with the rest: the
// protection reads the label and nothing else.
func TestALookalikeIsDeletedWithASelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake1 := lookalike("a1a1a1a1a1a1", "exited")
		rows := []docker.Container{fake1, protCtr("b2b2b2b2b2b2", "zulu", "exited", "", "dev")}
		fake := installScopeWith(t, shape, psFull(rows...), selDeleteExchanges(fake1)...)
		o := &scopeOutcome{}
		m := marked(t, protModel(t, rows...), "dev-control-plane", "zulu")

		m = o.pressDelete(t, m)
		wantModalNames(t, openModalText(t, m), []string{"dev-control-plane"}, []string{"zulu"})
		m = o.affirm(t, m)
		o.finish(t, m)

		wantJournal(t, fake, selDeleteJournal(fake1)...)
	})
}
