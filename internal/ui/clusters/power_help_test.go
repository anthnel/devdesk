package clusters

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888), Rule 114: the help lists K, says what its choice offers, and names only keys the view
// acts on, in the list and in the choice.

// powerChoiceHelpStateName is the state of the help check in which the choice of K is open.
const powerChoiceHelpStateName = "the choice of K"

// powerChoiceHelpStates is the state the keys of the section "Stopping and starting a cluster" are tried in: the
// choice is open on a cluster that can be stopped, so enter, ← → and esc act (a letter does nothing there).
func powerChoiceHelpStates() []testutil.HelpState {
	return []testutil.HelpState{{
		Name: powerChoiceHelpStateName, Scopes: []string{powerChoiceHelpStateName}, ExplicitOnly: true,
		Fresh: func(t *testing.T) tea.Model {
			m, _ := gestureBase(t, 1, soloRow("dev", true))
			next, _ := press(t, selectName(t, m, "dev"), keymap.Kill)
			return next
		},
		Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	}}
}

func helpSection(t *testing.T, c help.Content, title string) string {
	t.Helper()
	for _, s := range c.Sections {
		if s.Title == title {
			return strings.Join(strings.Fields(s.Body), " ")
		}
	}
	t.Fatalf("the help has no %q section", title)
	return ""
}

func TestTheHelpListsKAndWhatItOffers(t *testing.T) {
	content := loaded(t, threeClusters()...).GetHelpContent()
	var binding string
	for _, b := range content.KeyBindings {
		if b.Key == keymap.Kill {
			binding = b.Description
		}
	}
	if binding == "" {
		t.Fatal("the help has no binding for K")
	}
	for _, want := range []string{btnStop, btnStart, btnDelete, "confirmation"} {
		if !strings.Contains(binding, want) {
			t.Errorf("the binding of K does not mention %q: %q", want, binding)
		}
	}
	if !regexp.MustCompile(`(?i)greyed`).MatchString(binding) {
		t.Errorf("the binding of K does not say when it is greyed: %q", binding)
	}
}

func TestTheStopAndStartSectionSaysWhatIsKeptAndWhatIsNot(t *testing.T) {
	body := helpSection(t, loaded(t, threeClusters()...).GetHelpContent(), "Stopping and starting a cluster")
	for _, want := range []string{
		"K offers Stop cluster on a running cluster and Start cluster on a stopped one, then Delete cluster.",
		"Cancel has the focus when the choice opens, and picking Stop or Start is the confirmation; esc cancels.",
		"Stopping keeps the cluster, its data and its kubeconfig and stops its workloads;",
		"Starting brings its nodes back and waits until the API server answers: the row says starting until then",
		"Only a cluster of one node can be stopped or started for now.",
		"K offers Delete cluster and says why.",
		"A stop or a start waits for any other cluster operation, then cannot be stopped: follow it in :jobs.",
		"DevDesk never opens or changes the kubeconfig.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the section lacks %q:\n%s", want, body)
		}
	}
	// What was not measured is not promised.
	for _, forbidden := range []string{"Start its stopped nodes", "several nodes can be"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("the section says %q, which was never measured", forbidden)
		}
	}
}

func TestTheDeletingSectionSaysThatTheChoiceOfKOpensTheSameConfirmation(t *testing.T) {
	body := helpSection(t, loaded(t, threeClusters()...).GetHelpContent(), "Deleting a cluster")
	if want := "Delete cluster in the choice of K opens this same confirmation."; !strings.Contains(body, want) {
		t.Errorf("the section does not say %q:\n%s", want, body)
	}
}

// The help of the whole view, the new section included, names no tool (guard G10).
func TestTheStopStartHelpNamesNoTool(t *testing.T) {
	for _, text := range helpText(loaded(t, threeClusters()...).GetHelpContent()) {
		if toolWord.MatchString(text) {
			t.Errorf("the help text %q names the cluster tool (guard G10)", text)
		}
	}
}

// The help of the nodes level cites K too, and K is there the same greyed key.
func TestKIsBoundInTheListAndGreyedAtTheNodesLevel(t *testing.T) {
	m := openedDev(t)
	k, ok := shortcutByKey(m, keymap.Kill)
	if !ok || !k.Disabled {
		t.Errorf("K at the nodes level: advertised %v, greyed %v, want advertised and greyed", ok, k.Disabled)
	}
}
