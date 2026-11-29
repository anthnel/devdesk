package containers

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-54 (DEVDESK-869), Rules 114 and 130: the help says `D` can delete a whole project, that the
// running containers are stopped first, and that the volumes are not deleted; the header keeps the
// same keys with or without a project, and `D` is lit on a project container.

// dHelp is the entry of D in the help bindings.
func dHelp(t *testing.T) string {
	t.Helper()
	for _, kb := range loadedModel(t).GetHelpContent().KeyBindings {
		if kb.Key == keymap.Delete {
			return kb.Description
		}
	}
	t.Fatal("the help has no entry for D")
	return ""
}

// The entry of D names the project scope (`This container` or all of them), what happens to a
// running one, and that volumes are not deleted, as one sentence that names volumes and the
// negation; it keeps what OC-25 already said (`Stop and delete`, never forced).
func TestTheHelpOfDDescribesTheProjectDelete(t *testing.T) {
	d := dHelp(t)
	l := strings.ToLower(d)
	for _, word := range []string{"project", "all", "this container", "stop", "never forced", "stop and delete"} {
		if !strings.Contains(l, word) {
			t.Errorf("the help for D does not mention %q:\n%s", word, d)
		}
	}
	if !sentenceHolding(strings.Join(strings.Fields(d), " "), "volumes", "not") {
		t.Errorf("no sentence of the help for D says the volumes are not deleted:\n%s", d)
	}
}

// The section about actions on several containers (it already describes K on a project) says D
// does the same for a deletion, and says the volumes stay; the entry stays in the one section, not a
// second one.
func TestTheSeveralContainersSectionDescribesTheProjectDelete(t *testing.T) {
	body := containersSection(t, "Actions on several containers")
	flat := strings.Join(strings.Fields(body), " ")
	if !sentenceHolding(flat, "'d'", "project") && !sentenceHolding(flat, "delete", "project") {
		t.Errorf("the section does not say that D deletes a whole project:\n%s", body)
	}
	if !sentenceHolding(flat, "volumes", "not") {
		t.Errorf("the section does not say the volumes are not deleted:\n%s", body)
	}
}

// D is advertised and enabled on a container of a project exactly as on any other, and greyed with
// no row (Rule 130): the scope is asked by the modal, not by a second key, and the set of keys does
// not depend on the project.
func TestDIsEnabledOnAProjectContainerAndTheKeysDoNotDependOnTheProject(t *testing.T) {
	installDelete(t, runEngine(t, engine.Docker))
	if !testutil.ShortcutEnabled(selectNamed(t, delModel(t), "api").GetShortcuts(), keymap.Delete) {
		t.Error("D is greyed on a running container of a project")
	}
	if !testutil.ShortcutDisabled(newTestModel(t).GetShortcuts(), keymap.Delete) {
		t.Error("D is lit on an empty table")
	}
	reference := testutil.ShortcutKeys(newTestModel(t).GetShortcuts())
	for _, name := range []string{"api", "solo", "omega"} {
		got := testutil.ShortcutKeys(selectNamed(t, delModel(t), name).GetShortcuts())
		if strings.Join(got, ",") != strings.Join(reference, ",") {
			t.Errorf("the keys on %q are %q, on an empty table %q", name, got, reference)
		}
	}
}

// An operation in progress is not a cause of greying (Rule 130): while a lot runs D stays lit (the
// press says why it cannot start, see TestDWhileALotRunsSaysSoAndOpensNothing).
func TestDStaysLitWhileALotRuns(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape, deleteExchanges(delMembers()...)...)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)
		m = o.pickLabel(t, m, projectDeleteLabel)
		if m.batch == nil {
			t.Fatal("setup: no lot runs")
		}

		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) {
			t.Error("D is greyed while a lot runs")
		}
	})
}
