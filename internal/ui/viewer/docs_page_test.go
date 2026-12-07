package viewer

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The user page of the git view describes the two columns of a diff. What it quotes of the viewer
// must be what the viewer says, and the numbers it gives must be the ones the code uses.

const docsGitPage = "../../../docs-site/docs/reference/git-graph.md"

func TestTheGitViewPageDescribesTheTwoColumnsOfADiff(t *testing.T) {
	b, err := os.ReadFile(docsGitPage)
	if err != nil {
		t.Fatalf("the Git view page of the documentation is unreadable: %v", err)
	}
	page := string(b)
	for _, want := range []string{
		"### Two columns",
		fmt.Sprintf("From **%d columns**", splitAutoWidth),
		fmt.Sprintf("from\n  **%d columns**", splitMinWidth),
		fmt.Sprintf(reasonTooNarrowSplit, splitMinWidth),
		reasonNotADiff,
		"`d` switches between the two layouts",
		"diff_added_changed",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}

func TestTheGitViewPageDescribesTheWholeFileOfADiff(t *testing.T) {
	b, err := os.ReadFile(docsGitPage)
	if err != nil {
		t.Fatalf("the Git view page of the documentation is unreadable: %v", err)
	}
	page := string(b)
	for _, want := range []string{
		"### The whole file",
		"`a` switches a diff between the two",
		reasonNotWholeable,
		reasonWholeReading,
		"`diff · whole file`",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}
