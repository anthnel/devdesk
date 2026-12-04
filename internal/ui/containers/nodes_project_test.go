package containers

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// OC-86 (DEVDESK-973), criterion 4, for a Compose project that holds nodes (an image can carry any
// label): `D` on a container of the project that is not a node deletes the project WITHOUT its nodes
// and counts them as `skipped (cluster node)`; `K` on the project still acts on every member, and its
// confirmation says how many of them are nodes. The scope modal itself is unchanged.

// nodeShop is the project `shop`: api and web run, cache is stopped, db is a node of `dev`.
func nodeShop() []docker.Container {
	return []docker.Container{
		protCtr("f1f1f1f1f1f1", "api", "running", scopeProject, ""),
		protCtr("f2f2f2f2f2f2", "cache", "exited", scopeProject, ""),
		protCtr("f3f3f3f3f3f3", "db", "running", scopeProject, "dev"),
		protCtr("f4f4f4f4f4f4", "web", "created", scopeProject, ""),
	}
}

func TestAProjectDeleteSkipsItsNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := nodeShop()
		others := slices.DeleteFunc(slices.Clone(members), func(c docker.Container) bool { return c.Name == "db" })
		fake := installScopeWith(t, shape, psFull(members...), deleteExchanges(others...)...)
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, members...), "api")

		m = o.pressDeleteKey(t, m)
		if m.choiceModal == nil || !slices.Contains(m.choiceModal.Choices(), allLabel(4, scopeProject)) {
			t.Fatalf("the scope modal does not offer %q; modal = %v", allLabel(4, scopeProject), modalOffers(m))
		}
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		text := modalText(t, m)
		wantModalNames(t, text, []string{"api", "cache", "web"}, []string{"db"})
		if want := skippedLine(1, "cluster node"); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}

		m = o.pickLabel(t, m, projectDeleteLabel)
		o.finish(t, m)

		wantJournal(t, fake, deleteJournal(others...)...)
		if len(o.requests) != 1 || o.requests[0].Verb != docker.BatchDelete || !slices.Equal(o.requests[0].Targets, targetsOf(others)) {
			t.Errorf("requests = %+v, want ONE delete batch on %+v", o.requests, targetsOf(others))
		}
	})
}

// The nodes of a project are never reached by `This container` either: the row the user picks is not
// a node (D is greyed on a node), so that path is the OC-25 modal of that row, as it was.
func TestAProjectDeleteOfThisContainerIsUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(nodeShop()...))
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, nodeShop()...), "cache")

		m = o.pressDeleteKey(t, m)
		m = o.pickLabel(t, m, thisContainer)

		if m.confirmModal == nil {
			t.Fatalf("This container opened no confirmation; footer = %q", m.footer.Text())
		}
		if text := openProse(t, m); strings.Contains(text, "skipped") || strings.Contains(text, "node") {
			t.Errorf("the confirmation of one container talks about nodes:\n%s", text)
		}
	})
}

// A deletion of a project that the frozen members make all nodes is refused with the sentence of the
// selection and nothing is read or run. It cannot happen through the keys (the row D was pressed on
// is a member and is not a node), so the test freezes other members into the open scope: a defence
// in depth for the one place the lot is built.
func TestAProjectOfNodesOnlyIsRefused(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := nodeShop()
		fake := installScopeWith(t, shape, psFull(members...))
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, members...), "api")
		m = o.pressDeleteKey(t, m)
		if m.projectScope == nil {
			t.Fatalf("D opened no scope; footer = %q", m.footer.Text())
		}
		var onlyNodes []docker.Container
		for _, c := range members {
			c.NodeLabel = "dev"
			onlyNodes = append(onlyNodes, c)
		}
		m.projectScope.members = onlyNodes

		m = o.pickLabel(t, m, allLabel(4, scopeProject))

		footerIsExactly(t, m, sharedcomponents.LevelWarning, wantNodesOnlyReason)
		wantNothingRan(t, fake, o, m)
		if anyModalOpen(m) {
			t.Errorf("a confirmation opened for nodes only:\n%s", openModalText(t, m))
		}
	})
}

// K on a project: the verbs, the full IDs and the lot are as before, nodes included; the confirmation
// says how many are nodes.
func TestStopOnAProjectWithNodesNamesTheCluster(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := nodeShop()
		fake := installScopeWith(t, shape, psFull(members...), verbsOnFull("stop", members...)...)
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, members...), "api")

		m = o.pressScopeKey(t, m)
		m = o.pickLabel(t, m, allLabel(4, scopeProject))

		if got, want := modalOffers(m), []string{"Stop", "Restart", "Start"}; !slices.Equal(got, want) {
			t.Errorf("the verbs = %q, want them unchanged: %q", got, want)
		}
		if want := "1 of them is a node of cluster 'dev'."; !strings.Contains(modalProse(t, m), want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, modalText(t, m))
		}
		m = o.pickLabel(t, m, "Stop")
		o.finish(t, m)

		wantJournal(t, fake, journalOnFull("stop", members...)...)
	})
}

// A project with no node says nothing of nodes, on K and on D.
func TestAProjectWithNoNodeSaysNothingOfNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(shopMembers()...))
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, shopMembers()...), "api")

		k := o.pressScopeKey(t, m)
		k = o.pickLabel(t, k, allLabel(4, scopeProject))
		d := o.pressDeleteKey(t, m)
		d = o.pickLabel(t, d, allLabel(4, scopeProject))

		for name, got := range map[string]Model{"K": k, "D": d} {
			if text := modalProse(t, got); strings.Contains(text, "node") {
				t.Errorf("%s: a confirmation with no node mentions nodes:\n%s", name, text)
			}
		}
	})
}

// D on a node row greys before any scope, and K on the same row still offers its scope.
func TestKOnANodeOfAProjectStillOffersItsScope(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(nodeShop()...))
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, nodeShop()...), "db")

		if !keyIsLit(m, keymap.Kill) {
			t.Fatalf("K is greyed on a node of a project (reason %q)", m.lifecycle().Reason)
		}
		m = o.pressScopeKey(t, m)
		if m.choiceModal == nil || !slices.Contains(m.choiceModal.Choices(), allLabel(4, scopeProject)) {
			t.Errorf("K on a node of a project offers %v, want its scope", modalOffers(m))
		}
	})
}

func keyIsLit(m Model, key string) bool {
	for _, s := range m.GetShortcuts() {
		if s.Key == key {
			return !s.Disabled
		}
	}
	return false
}

// A member with the name and the image of a node and no label is deleted with its project.
func TestAProjectDeleteDoesNotSkipALookalike(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		look := lookalike("f3f3f3f3f3f3", "running")
		look.Project = scopeProject
		members := nodeShop()
		members[2] = look // replaces the node `db`
		fake := installScopeWith(t, shape, psFull(members...), deleteExchanges(members...)...)
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, members...), "api")

		m = o.pressDeleteKey(t, m)
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		if text := modalText(t, m); strings.Contains(text, "skipped") {
			t.Errorf("a member that is not a node is skipped:\n%s", text)
		}
		m = o.pickLabel(t, m, projectDeleteLabel)
		o.finish(t, m)

		wantJournal(t, fake, deleteJournal(members...)...)
	})
}
