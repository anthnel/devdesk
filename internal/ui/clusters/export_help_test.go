package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-66 (DEVDESK-884), Rule 114: the help says what Y does now, and what it never does. The keys the help
// names are held by help_keys_test.go (AssertHelpKeysAreBound), which is why Y is cited only if it acts.

func TestTheHelpSaysWhatYCopiesAndThatItIsNeverTheContent(t *testing.T) {
	for name, m := range map[string]Model{
		"the clusters": loaded(t, threeClusters()...),
		"the nodes":    openedDev(t),
	} {
		t.Run(name, func(t *testing.T) {
			content := m.GetHelpContent()
			var binding string
			for _, b := range content.KeyBindings {
				if b.Key == "Y" {
					binding = b.Description
				}
			}
			if binding == "" {
				t.Fatal("the help has no binding for Y")
			}
			lower := strings.ToLower(binding)
			if strings.Contains(lower, "not available yet") {
				t.Errorf("the binding of Y still says it is not available yet: %q", binding)
			}
			for _, want := range []string{"KUBECONFIG", "content"} {
				if !strings.Contains(binding, want) {
					t.Errorf("the binding of Y does not mention %q (what it copies, and that the content is not): %q", want, binding)
				}
			}
			// Y opens a choice and copies a line: the binding says both lines, and that nothing is written.
			for _, want := range []string{"choice", "add", "alone", "paste", "no file", "never its content"} {
				if !strings.Contains(lower, want) {
					t.Errorf("the binding of Y does not say %q (Y opens a choice between two lines, nothing is written): %q", want, binding)
				}
			}
			if strings.Contains(binding, "export KUBECONFIG='<path>'") {
				t.Errorf("the binding of Y still describes the single line it copied before the choice: %q", binding)
			}
			if toolWord.MatchString(binding) {
				t.Errorf("the binding of Y names the cluster tool (guard G10): %q", binding)
			}
			// The description must not promise the opposite of the binding.
			for _, sentence := range strings.Split(content.Description, ". ") {
				if strings.Contains(sentence, "KUBECONFIG") && strings.Contains(strings.ToLower(sentence), "not available yet") {
					t.Errorf("the description still says copying is not available yet: %q", sentence)
				}
			}
			if !strings.Contains(strings.ToLower(content.Description), "deleting") {
				t.Errorf("the description lost the sentence about deleting: %q", content.Description)
			}
		})
	}
}

// OC-67, Rule 114: a section explains using a cluster with kubectl, and what it says is true: the order of the
// list, which context stays current, a name that is already there, and a shell that is not POSIX. It names the
// keys of the choice, and the help check tries them in the state where the choice is open.
func TestTheHelpHasASectionOnUsingAClusterWithKubectl(t *testing.T) {
	const title = "Using a cluster with kubectl"
	body := sectionBody(t, title)
	for _, want := range []string{"current-context", "fish", "KUBECONFIG", "kubectl"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section %q does not mention %q:\n%s", title, want, body)
		}
	}
	lower := strings.ToLower(body)
	for _, want := range []string{"enter", "esc"} {
		if !strings.Contains(lower, want) {
			t.Errorf("the section %q does not say %q:\n%s", title, want, body)
		}
	}
	if toolWord.MatchString(body) {
		t.Errorf("the section names the cluster tool (guard G10):\n%s", body)
	}
}

// The keys the choice answers are the keys its header lists, and the help check tries them where it is open.
func TestTheKeysOfTheChoiceAreBoundInItsHelpState(t *testing.T) {
	check := clustersHelpCheck(t)
	var state *testutil.HelpState
	for i := range check.States {
		if check.States[i].Name == choiceHelpStateName {
			state = &check.States[i]
		}
	}
	if state == nil {
		t.Fatalf("the help check has no state %q", choiceHelpStateName)
	}
	if m := state.Fresh(t).(Model); !choiceIsOpen(m) {
		t.Fatal("the state of the help check does not open the choice")
	}
	for _, key := range []string{"enter", "left", "right", "esc"} {
		if !check.Acts(t, *state, key) {
			t.Errorf("%q does nothing in the open choice", key)
		}
	}
}
