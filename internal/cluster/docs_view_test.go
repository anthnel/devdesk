package cluster_test

import (
	"regexp"
	"strings"
	"testing"
)

// OC-62 (DEVDESK-878), step 62a.5: the Clusters view exists, so the user page stops promising it and
// says how to open it and what its columns mean; the architecture notes hold the section the next
// stories extend.

const docsArchitecture = "../../docs/architecture/clusters.md"

func TestTheClustersPageNoLongerPromisesTheView(t *testing.T) {
	page := readFile(t, docsPage)

	if strings.Contains(page, "arrives in a later release") {
		t.Error("the page still says the Clusters view arrives in a later release: it is here")
	}
	if !regexp.MustCompile(`(?m)^##+ The Clusters view\s*$`).MatchString(page) {
		t.Error("the page has no section \"The Clusters view\"")
	}
}

func TestTheClustersPageSaysHowToOpenTheViewAndWhatItShows(t *testing.T) {
	page := readFile(t, docsPage)

	for _, want := range []string{
		"`:clusters`", "`:k8s`", // the two ways to open it
		"Name", "Origin", "Nodes", "State", // the columns
		"`ctrl+r`",          // the refresh
		"`N`", "`D`", "`Y`", // the keys that come with their stories
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not mention %s", want)
		}
	}
	// Origin is a display, never a proof: anyone can create a file of that name (V5).
	if !regexp.MustCompile(`(?i)not a proof|no proof|does not prove|never a proof`).MatchString(page) {
		t.Error("the page does not say that Origin is no proof of who created a cluster")
	}
	// The command that does not exist.
	if strings.Contains(page, "`:kind`") && !strings.Contains(strings.ToLower(page), "unknown") {
		t.Error("the page names :kind without saying it is not a command")
	}
}

func TestTheArchitectureNotesHaveTheViewSection(t *testing.T) {
	notes := readFile(t, docsArchitecture)

	if !regexp.MustCompile(`(?m)^##+ The Clusters view`).MatchString(notes) {
		t.Error("docs/architecture/clusters.md has no section \"The Clusters view\"")
	}
	for _, want := range []string{"ReadOrigin", "ListCalls", "internal/ui/clusters"} {
		if !strings.Contains(notes, want) {
			t.Errorf("docs/architecture/clusters.md does not mention %s", want)
		}
	}
}
