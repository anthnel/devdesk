package clusters

import (
	"strings"
	"testing"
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
			// The description must not promise the opposite of the binding.
			for _, sentence := range strings.Split(content.Description, ". ") {
				if strings.Contains(sentence, "KUBECONFIG") && strings.Contains(strings.ToLower(sentence), "not available yet") {
					t.Errorf("the description still says copying is not available yet: %q", sentence)
				}
			}
			if !strings.Contains(strings.ToLower(content.Description), "deleting") {
				t.Errorf("the description lost the sentence about deleting, which is still not available: %q", content.Description)
			}
		})
	}
}
