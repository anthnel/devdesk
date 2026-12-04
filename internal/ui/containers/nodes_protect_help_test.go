package containers

import (
	"regexp"
	"strings"
	"testing"
)

// OC-86 (DEVDESK-973), Rule 114: the help of Containers says what is protected, where the
// recognition comes from, what is refused and where a cluster is deleted. It cites only keys the view
// acts on (help_keys_test.go reads the whole help, this section included) and names no cluster tool.

func nodesHelpSection(t *testing.T) string {
	t.Helper()
	for _, s := range loadedModel(t).GetHelpContent().Sections {
		if s.Title == "Cluster nodes" {
			return s.Body
		}
	}
	t.Fatal("the help has no section titled `Cluster nodes`")
	return ""
}

func TestTheHelpSaysNodesAreProtected(t *testing.T) {
	body := strings.ToLower(nodesHelpSection(t))
	for _, want := range []string{
		"label",     // where the recognition comes from
		"delete",    // what is refused
		":clusters", // where a cluster is deleted
		"prune",     // P keeps the stopped nodes
		"selection", // a selection is deleted without them
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the `Cluster nodes` section does not say %q:\n%s", want, body)
		}
	}
}

// The words of the section are the view's own: the cluster tool is never named (guard G10 reads the
// literals; this reads what the help renders).
func TestTheNodesHelpNamesNoClusterTool(t *testing.T) {
	word := regexp.MustCompile(`(?i)\bkind\b`)
	help := loadedModel(t).GetHelpContent()
	if word.MatchString(nodesHelpSection(t)) {
		t.Error("the `Cluster nodes` section names the cluster tool")
	}
	for _, kb := range help.KeyBindings {
		if word.MatchString(kb.Description) {
			t.Errorf("the help of %q names the cluster tool: %s", kb.Key, kb.Description)
		}
	}
}

// The keys whose behavior changed say it: K names the cluster in its confirmations, D refuses a
// node, P keeps the stopped ones.
func TestTheKeysThatChangedSayNodes(t *testing.T) {
	for _, key := range []string{"K", "D", "P"} {
		found := false
		for _, kb := range loadedModel(t).GetHelpContent().KeyBindings {
			if kb.Key == key {
				found = true
				if !strings.Contains(strings.ToLower(kb.Description), "node") {
					t.Errorf("the help of %s does not mention cluster nodes:\n%s", key, kb.Description)
				}
			}
		}
		if !found {
			t.Errorf("the help has no entry for %s", key)
		}
	}
}
