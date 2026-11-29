package containers

import (
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-53 (DEVDESK-868), criterion 5 and Rules 114 and 130: the help says the order in which a
// project's containers start is not guaranteed (without a Compose file nothing says how they
// depend on each other), says that `K` can act on a whole project, and that `esc` stops a lot; the
// header announces `esc` while a lot runs.

// helpText is everything the help says: description, bindings, sections.
func helpText(m Model) string {
	c := m.GetHelpContent()
	var b strings.Builder
	b.WriteString(c.Description + "\n")
	for _, kb := range c.KeyBindings {
		b.WriteString(kb.Key + ": " + kb.Description + "\n")
	}
	for _, s := range c.Sections {
		b.WriteString(s.Title + "\n" + s.Body + "\n")
	}
	return b.String()
}

// sentences cuts the help into sentences, lines included.
func sentences(text string) []string {
	return regexp.MustCompile(`[.\n]`).Split(text, -1)
}

// Criterion 5: the help says the start order is not guaranteed, in one sentence that names the
// order and the missing guarantee (a Compose file is the only place a dependency order lives, and
// DevDesk reads none).
func TestTheHelpSaysTheStartOrderOfAProjectIsNotGuaranteed(t *testing.T) {
	text := helpText(loadedModel(t))
	found := false
	for _, s := range sentences(text) {
		l := strings.ToLower(s)
		if strings.Contains(l, "order") && strings.Contains(l, "not guaranteed") {
			found = true
		}
	}
	if !found {
		t.Errorf("no sentence of the help says an order is `not guaranteed`:\n%s", text)
	}
}

// The help describes what K does on a project: the scope, the three verbs, the members the count
// covers (every state), and that Pause, Kill and Delete are not offered for a whole project.
func TestTheHelpDescribesTheProjectScopeOfK(t *testing.T) {
	var k string
	for _, kb := range loadedModel(t).GetHelpContent().KeyBindings {
		if kb.Key == keymap.Kill {
			k = kb.Description
		}
	}
	if k == "" {
		t.Fatal("the help has no entry for K")
	}
	l := strings.ToLower(k)
	for _, word := range []string{"project", "this container", "all", "stop", "restart", "start"} {
		if !strings.Contains(l, word) {
			t.Errorf("the help for K does not mention %q:\n%s", word, k)
		}
	}
	for _, kept := range []string{"Pause", "Resume", "Kill (SIGKILL)"} {
		if !strings.Contains(k, kept) {
			t.Errorf("the help for K lost the OC-29 actions: it no longer mentions %q", kept)
		}
	}
}

// The help says esc stops a lot (OC-52 left the announcement to this story): one sentence that
// names esc and cancelling.
func TestTheHelpSaysEscCancelsALot(t *testing.T) {
	text := helpText(loadedModel(t))
	for _, s := range sentences(text) {
		l := strings.ToLower(s)
		if strings.Contains(l, "esc") && strings.Contains(l, "cancel") && (strings.Contains(l, "several") || strings.Contains(l, "project") || strings.Contains(l, "batch") || strings.Contains(l, "lot")) {
			return
		}
	}
	t.Errorf("no sentence of the help says that esc cancels an action on several containers:\n%s", text)
}

// While a lot runs the header advertises `esc` (enabled, "Cancel ..."), so the user can find the
// way out of an action that can take minutes; once it ends the key is greyed or gone. PROPOSED:
// Rule 130 asks for a stable key set, so greying is the better form of "gone", both pass here.
func TestEscIsAnnouncedWhileALotRuns(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape, verbsOnFull("stop", shopMembers()...)...)
		o := &scopeOutcome{}
		m := selectNamed(t, scopeModel(t), "api")
		if testutil.ShortcutEnabled(m.GetShortcuts(), "esc") {
			t.Fatal("setup: esc is enabled with no lot")
		}

		m = o.pressScopeKey(t, m)
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		m = o.pickLabel(t, m, "Stop")
		if m.batch == nil {
			t.Fatal("setup: no lot runs")
		}

		shortcuts := m.GetShortcuts()
		if !testutil.ShortcutEnabled(shortcuts, "esc") {
			t.Fatalf("esc is not advertised while a lot runs: %q", testutil.ShortcutKeys(shortcuts))
		}
		if d := shortcutDescription(shortcuts, "esc"); !strings.HasPrefix(d, "Cancel") {
			t.Errorf("esc is described as %q, want a description that starts with `Cancel` (Rule 137)", d)
		}
		if !testutil.ShortcutEnabled(shortcuts, keymap.Kill) {
			t.Error("K is greyed while a lot runs: an operation in progress is not a cause of greying (Rule 130)")
		}

		m = o.finish(t, m)
		if testutil.ShortcutEnabled(m.GetShortcuts(), "esc") {
			t.Error("esc is still advertised as enabled after the lot ended")
		}
	})
}

// Nothing else of the header changed with the project scope: the key set outside a lot is the one
// of OC-29 for a project container, a row without a project and an empty table (Rule 130).
func TestTheShortcutKeysDoNotDependOnTheProject(t *testing.T) {
	installScope(t, runEngine(t, engine.Docker))
	reference := testutil.ShortcutKeys(newTestModel(t).GetShortcuts())
	for _, name := range []string{"api", "solo", "omega"} {
		got := testutil.ShortcutKeys(selectNamed(t, scopeModel(t), name).GetShortcuts())
		if strings.Join(got, ",") != strings.Join(reference, ",") {
			t.Errorf("the keys on %q are %q, on an empty table %q", name, got, reference)
		}
	}
}

// K is advertised and enabled on a container of a project exactly as on any other: the scope is
// asked by the modal, not by a second key.
func TestKIsEnabledOnAProjectContainer(t *testing.T) {
	installScope(t, runEngine(t, engine.Docker))
	shortcuts := selectNamed(t, scopeModel(t), "api").GetShortcuts()
	if !testutil.ShortcutEnabled(shortcuts, keymap.Kill) {
		t.Error("K is greyed on a running container of a project")
	}
}
