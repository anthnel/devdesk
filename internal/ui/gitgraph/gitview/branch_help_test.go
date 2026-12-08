package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-28, Rule 114: the help of the view says how a branch is made, and the sentence of GG-27 that told the user to
// create a branch "at its hash first" names the key now.

func helpText(c help.Content) string {
	var b strings.Builder
	b.WriteString(c.Description)
	for _, s := range c.Sections {
		b.WriteString("\n" + s.Title + "\n" + s.Body)
	}
	return b.String()
}

func TestTheHelpDescribesTheCreationOfABranch(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	c := m.GetHelpContent()
	var body string
	for _, s := range c.Sections {
		if s.Title == "Creating a branch" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("the help has no section `Creating a branch`")
	}
	for _, want := range []string{"N", "enter", "esc", "←→", "Create and switch", "Graph", "Branches"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	text := helpText(c)
	if strings.Contains(text, "create a branch at its hash first") {
		t.Error("the help still sends the user to create a branch by hand: N does it now")
	}
	if !strings.Contains(c.Description, "N") {
		t.Errorf("the description does not say N creates a branch: %q", c.Description)
	}
}

// The user page quotes what the view says when a branch is created or refused, and names N where it used to say
// there was no key.
func TestTheGitViewPageQuotesTheSentencesOfTheCreationOfABranch(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		"## Creating a branch",
		gitgraph.BranchExists("feat").Text,
		gitgraph.BranchNameConflict("a/b", "a").Text,
		gitgraph.GitRefusesThisName,
		"Branch names cannot start with -",
		"Enter a branch name",
		"Created feat at 1a2b3c4d",
		"Created feat and switched to it",
		" — HEAD is still detached",
		"Created feat — not switched: ",
		"Create feat and switch to it?",
		"Your local changes stay as they are.",
		"Checking the name...",
		gitgraph.KeepThemHint("1a2b3c4d"),
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
	for _, gone := range []string{"no key yet to create a branch", "cancel and create a branch at"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still says %q", gone)
		}
	}
}

// N is lit exactly where the table says it creates a branch.
func TestTheHeaderOfEachLevelSaysWhatNDoes(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	want := map[keymap.GitLevel]string{keymap.GitGraph: "Create branch", keymap.GitBranches: "Create branch"}
	for l, w := range want {
		got := onLevel(t, m, l).actionWords().create
		if got != w {
			t.Errorf("N at %s says %q, want %q", l, got, w)
		}
	}
}
