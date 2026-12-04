package clusters

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), step 62a.2, criterion 6 and Rule 114: the help lists N, D and Y, says what `:k8s`
// is, and names only keys the view acts on (OC-32).

func screenOf(m Model) string { return m.Render() + "\n" + m.RenderFooter(160) }

func clustersHelpCheck(t *testing.T) testutil.HelpCheck {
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
		States: append(append(append(append(deleteConfirmationHelpStates(), copyChoiceHelpState()), windowsChoiceHelpStates()...), powerChoiceHelpStates()...), []testutil.HelpState{
			// The cursor is on the second row: up and down both move it.
			state("the clusters, cursor on the second row", func(t *testing.T) Model {
				m, _ := press(t, loaded(t, threeClusters()...), "down")
				return m
			}),
			state("an empty list", func(t *testing.T) Model { return loadedWith(t, newModel(t), prereqOK()) }),
			// OC-65b: the confirmation of a deletion holds the keyboard too (deleteConfirmationHelpStates).
			// OC-63a2: the creation form holds the keyboard (a letter and ? are text there, the help is opened
			// from the list), so only the keys its section names are tried in it.
			{
				Name: "the creation form", Scopes: []string{"New cluster"}, Typing: true, ExplicitOnly: true,
				Fresh: func(t *testing.T) tea.Model {
					m, _ := ready(t, config.Default())
					m, _ = formOpened(t, m)
					return m
				},
				Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
			},
		}...),
		SectionScopes: map[string][]string{
			"Creating a cluster": {"New cluster", "Clusters"},
			"Deleting a cluster": {"Deleting a cluster", "Clusters"},
			// OC-67: the choice of Y holds the keyboard, so the keys its section names are tried in it.
			"Using a cluster with kubectl": {choiceHelpStateName, "Clusters"},
			// OC-87e: the choice of a shell and the choice of a line for a Windows shell hold the keyboard too.
			"Pasting the line": {shellChoiceHelpStateName, choiceHelpStateName, "Clusters"},
			// OC-70: the choice of K holds the keyboard too; K itself is tried in the list.
			"Stopping and starting a cluster": {powerChoiceHelpStateName, "Clusters"},
		},
		Exempt: map[string]string{keymap.CommandMode: "the router opens the command palette from every view"},
	}
}

// choiceHelpStateName is the state of the help check in which the choice of Y is open.
const choiceHelpStateName = "the choice of Y"

// copyChoiceHelpState is the state the keys of the section "Using a cluster with kubectl" are tried in: the
// choice between the two lines is open, so enter, ← → and esc act (a letter does nothing there).
func copyChoiceHelpState() testutil.HelpState {
	return testutil.HelpState{
		Name: choiceHelpStateName, Scopes: []string{choiceHelpStateName}, ExplicitOnly: true,
		Fresh: func(t *testing.T) tea.Model {
			m, _ := listedWithKubeconfigs(t, "dev")
			next, _ := press(t, m, "Y")
			return next
		},
		Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	}
}

// shellChoiceHelpStateName is the state of the help check in which the choice of a shell is open.
const shellChoiceHelpStateName = "the choice of a shell"

// windowsChoiceHelpStates are the states the keys of the section "Pasting the line" are tried in (OC-87e): the
// choice of a shell, which a parent that is no shell opens, and the usual choice for PowerShell. enter, esc and
// the arrows act in both; a letter does nothing.
func windowsChoiceHelpStates() []testutil.HelpState {
	state := func(name string, scopes []string, parent shellKind, keys ...string) testutil.HelpState {
		return testutil.HelpState{
			Name: name, Scopes: scopes, ExplicitOnly: true,
			Fresh: func(t *testing.T) tea.Model {
				useWindows(t, parent)
				m, _ := listedWithKubeconfigs(t, "dev")
				for _, key := range keys {
					m, _ = press(t, m, key)
				}
				return m
			},
			Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
			Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
		}
	}
	return []testutil.HelpState{
		state(shellChoiceHelpStateName, []string{shellChoiceHelpStateName}, shellUnknown, "Y"),
		state("the choice of Y, for PowerShell", []string{choiceHelpStateName}, shellPowerShell, "Y"),
	}
}

// deleteConfirmationHelpStates are the two states of the confirmation of a deletion the help check tries the
// keys of the section "Deleting a cluster" in (OC-65b). In the field a letter is text, and ↓ goes to the action
// once the name matches; on the action the arrows move between the buttons.
func deleteConfirmationHelpStates() []testutil.HelpState {
	state := func(name string, fresh func(t *testing.T) Model) testutil.HelpState {
		return testutil.HelpState{
			Name: name, Scopes: []string{"Deleting a cluster"}, Typing: true, ExplicitOnly: true,
			Fresh:     func(t *testing.T) tea.Model { return fresh(t) },
			Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
			Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
		}
	}
	return []testutil.HelpState{
		state("the confirmation of a deletion, in the field", func(t *testing.T) Model {
			m, _ := deleteBase(t, deleteRows()...)
			return typeText(t, openDelete(t, m, "dev"), "dev")
		}),
		state("the confirmation of a deletion, on the action", func(t *testing.T) Model {
			m, _ := deleteBase(t, deleteRows()...)
			m, _ = answering(t, typeText(t, openDelete(t, m, "dev"), "dev"), "enter")
			return m
		}),
	}
}

func TestClustersHelpCitesOnlyKeysTheViewActsOn(t *testing.T) {
	m := loaded(t, threeClusters()...)
	clustersHelpCheck(t).AssertHelpKeysAreBound(t, m.GetHelpContent())
}

func TestHelpSaysK8sIsAnAliasOfThisView(t *testing.T) {
	desc := loaded(t).GetHelpContent().Description
	lower := strings.ToLower(desc)
	if !strings.Contains(desc, ":k8s") {
		t.Errorf("the description does not name :k8s: %q", desc)
	}
	if !strings.Contains(lower, "alias") {
		t.Errorf("the description does not say :k8s is an alias of this view: %q", desc)
	}
	if !strings.Contains(lower, "not") || !strings.Contains(lower, "manifest") {
		t.Errorf("the description does not say it is not an analysis of Kubernetes manifests (that is :sec): %q", desc)
	}
	if !strings.Contains(desc, ":sec") {
		t.Errorf("the description does not send manifest analysis to :sec: %q", desc)
	}
}

func TestTheHelpListsTheKeys(t *testing.T) {
	content := loaded(t, threeClusters()...).GetHelpContent()
	if content.Title != "Clusters" {
		t.Errorf("Title = %q, want Clusters", content.Title)
	}
	bindings := map[string]string{}
	for _, b := range content.KeyBindings {
		bindings[b.Key] = b.Description
	}
	for _, key := range []string{"N", "D", "Y", ".", "/", "ctrl+r", "?", "ctrl+p"} {
		if _, ok := bindings[key]; !ok {
			t.Errorf("the help has no binding for %q: %v", key, bindings)
		}
	}
	// OC-63a2: N creates, so its binding says what it opens (the form, in create_form_help_test.go).
	// OC-66: Y acts, so its binding no longer says it is not available yet (export_test.go holds what it says).
	// OC-65b: D acts too (delete_help_test.go holds what its binding says).
	if strings.Contains(strings.ToLower(bindings["D"]), "not available yet") {
		t.Errorf("the binding of D is %q: it still says it is not available yet", bindings["D"])
	}
	if d := strings.ToLower(bindings["ctrl+r"]); !strings.Contains(d, "detect") || !strings.Contains(d, "list") {
		t.Errorf("ctrl+r is %q, want it to say it detects the cluster tool again and reads the list", bindings["ctrl+r"])
	}
}

func sectionBody(t *testing.T, title string) string {
	t.Helper()
	for _, s := range loaded(t, threeClusters()...).GetHelpContent().Sections {
		if s.Title == title {
			return s.Body
		}
	}
	t.Fatalf("the help has no %q section", title)
	return ""
}

func TestTheHelpExplainsEachColumnAndOriginIsNoProof(t *testing.T) {
	body := sectionBody(t, "Columns")
	for _, column := range []string{"Name", "Origin", "Nodes", "State"} {
		if !strings.Contains(body, column) {
			t.Errorf("the Columns section does not explain %q:\n%s", column, body)
		}
	}
	if !regexp.MustCompile(`(?i)proof|prove|guarantee`).MatchString(body) {
		t.Errorf("the Columns section does not say Origin is not a proof of who created a cluster:\n%s", body)
	}
}

func TestTheHelpSaysWhereTheListComesFrom(t *testing.T) {
	body := sectionBody(t, "Where the list comes from")
	for _, want := range []string{"app.container_engine", "ctrl+r"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if !strings.Contains(strings.ToLower(body), "periodic") && !strings.Contains(strings.ToLower(body), "automatic") {
		t.Errorf("the section does not say the list is not read on a timer:\n%s", body)
	}
}

func TestTheHelpSaysWhatTheClusterToolEntryIs(t *testing.T) {
	body := sectionBody(t, "Cluster tool")
	if !strings.Contains(strings.ToLower(body), "tested") {
		t.Errorf("the Cluster tool section does not explain the version that was not tested:\n%s", body)
	}
}

func TestTheHelpHasTheActivityLegend(t *testing.T) {
	title := indicator.Legend().Title
	body := ""
	for _, s := range loaded(t).GetHelpContent().Sections {
		if s.Title == title {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatalf("the help has no %q section (indicator.Legend)", title)
	}
	for _, state := range []indicator.State{indicator.Skipped, indicator.Failed, indicator.Unknown} {
		if !strings.Contains(body, indicator.Glyph(state, true)) {
			t.Errorf("the legend does not show the glyph %q of %v", indicator.Glyph(state, true), state)
		}
	}
	for _, label := range []string{"stopped (no node running)", "partial (some nodes are not running)", "no node found"} {
		if !strings.Contains(body, label) {
			t.Errorf("the legend does not say %q:\n%s", label, body)
		}
	}
}

// ── What names the tool ──────────────────────────────────────────────────────

// toolWord is guard G10's word, insensitive to case and whole: the English "kind" is a hit too.
var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

// helpText is every text of a help.Content.
func helpText(c help.Content) []string {
	out := []string{c.Title, c.Description}
	for _, b := range c.KeyBindings {
		out = append(out, b.Key, b.Description)
	}
	for _, s := range c.Sections {
		out = append(out, s.Title, s.Body)
	}
	return out
}

// TestNoUserTextOfTheViewNamesTheTool is the run-time double of guard G10 for the texts that are built
// (the guard reads literals): the title, the header, the shortcuts, the help, the refusals and the
// footer in every state.
func TestNoUserTextOfTheViewNamesTheTool(t *testing.T) {
	states := map[string]Model{
		"before any answer": newModel(t),
		"with rows":         loaded(t, threeClusters()...),
		"blocked":           loadedWith(t, newModel(t), prereqOn("darwin")),
		"untested":          clearMessage(t, loadedWith(t, newModel(t), prereqWithVersion(untestedVersion), threeClusters()...)),
	}
	for name, m := range states {
		var texts []string
		texts = append(texts, m.GetTitle(), footerLine(m), m.rowLine(), m.createAvailability().Reason)
		for _, info := range m.GetHeaderInfo("work") {
			texts = append(texts, info.Key, info.Value)
		}
		for _, s := range m.GetShortcuts() {
			texts = append(texts, s.Key, s.Description)
		}
		texts = append(texts, helpText(m.GetHelpContent())...)
		for _, key := range []string{"N", "D", "Y"} {
			next, _ := press(t, m, key)
			texts = append(texts, next.footer.Text())
		}
		for _, text := range texts {
			if toolWord.MatchString(text) {
				t.Errorf("%s: the text %q names the cluster tool: say \"cluster tool\", never its name (guard G10)", name, text)
			}
		}
	}
}
