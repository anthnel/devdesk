package clusters

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), PR 62b, step 6, Rule 114: the help of the view says how to open the nodes of a
// cluster and what their columns mean, and still cites only keys the view acts on (OC-32), at both levels.

func TestTheHelpListsTheKeysThatGoInAndOut(t *testing.T) {
	content := loaded(t, richClusters()...).GetHelpContent()
	bindings := map[string]string{}
	for _, b := range content.KeyBindings {
		bindings[b.Key] = b.Description
	}
	for _, key := range []string{"→", "esc"} {
		if _, ok := bindings[key]; !ok {
			t.Errorf("the help has no binding for %q: %v", key, bindings)
		}
	}
	if d := strings.ToLower(bindings["→"]); !strings.Contains(d, "node") {
		t.Errorf("→ is %q, want it to say it opens the nodes of the selected cluster", bindings["→"])
	}
	if d := strings.ToLower(bindings["esc"]); !strings.Contains(d, "back") && !strings.Contains(d, "list of clusters") {
		t.Errorf("esc is %q, want it to say it goes back to the list of clusters", bindings["esc"])
	}
	// D deletes since OC-65b and Y copies the export since OC-66: neither says it is not available yet.
	if strings.Contains(strings.ToLower(bindings["D"]), "not available yet") {
		t.Errorf("the binding of D is %q: it still says it is not available yet", bindings["D"])
	}
}

func TestTheHelpExplainsTheColumnsOfTheNodes(t *testing.T) {
	var body string
	for _, s := range loaded(t, richClusters()...).GetHelpContent().Sections {
		if strings.Contains(s.Body, "Ports") {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("no section of the help explains the Ports column of the nodes")
	}
	for _, word := range []string{"Role", "State", "Ports", "ID"} {
		if !strings.Contains(body, word) {
			t.Errorf("the section of the nodes does not explain %q:\n%s", word, body)
		}
	}
	lower := strings.ToLower(body)
	for _, role := range []string{"control-plane", "worker", "load-balancer"} {
		if !strings.Contains(lower, role) {
			t.Errorf("the section of the nodes does not name the role %q:\n%s", role, body)
		}
	}
}

func nodesHelpCheck(t *testing.T) testutil.HelpCheck {
	t.Helper()
	state := func(name string, fresh func(t *testing.T) Model) testutil.HelpState {
		return testutil.HelpState{
			Name:      name,
			Scopes:    []string{"Clusters"},
			Fresh:     func(t *testing.T) tea.Model { return fresh(t) },
			Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
			Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
		}
	}
	return testutil.HelpCheck{
		States: append(append(append(deleteConfirmationHelpStates(), copyChoiceHelpState()), windowsChoiceHelpStates()...), []testutil.HelpState{
			state("the nodes, cursor on the second node", func(t *testing.T) Model {
				m, _ := press(t, openedDev(t), "down")
				return m
			}),
			state("the clusters, cursor on a cluster with nodes", func(t *testing.T) Model {
				return selectName(t, loaded(t, richClusters()...), "dev")
			}),
		}...),
		SectionScopes: map[string][]string{
			"Deleting a cluster":           {"Deleting a cluster", "Clusters"},
			"Using a cluster with kubectl": {choiceHelpStateName, "Clusters"},
			"Pasting the line":             {shellChoiceHelpStateName, choiceHelpStateName, "Clusters"},
		},
		Exempt: map[string]string{keymap.CommandMode: "the router opens the command palette from every view"},
	}
}

func TestTheHelpCitesOnlyKeysTheViewActsOnAtTheNodesLevel(t *testing.T) {
	nodesHelpCheck(t).AssertHelpKeysAreBound(t, openedDev(t).GetHelpContent())
	nodesHelpCheck(t).AssertHelpKeysAreBound(t, loaded(t, richClusters()...).GetHelpContent())
}
