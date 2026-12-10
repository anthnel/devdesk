package gitview

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-30 (Rule 114): the help of the Branches level says what enter does on a remote branch, what refuses it and what a
// failure leaves, cites only keys the view acts on, and the header while the question is open names the keys that answer
// it.
func TestTheHeaderAndTheHelpOfATrack(t *testing.T) {
	r, _ := trackWorld(t)
	r.WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	m = onBranches(t, m, "origin/feature-x")

	s := pressTrackOn(t, m, "origin/feature-x")
	if s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	if keys := testutil.ShortcutKeys(s.m.GetShortcuts()); !slices.Equal(keys, []string{"←→", "enter", "esc"}) {
		t.Errorf("the header while the question is open: %v", keys)
	}

	c := m.GetHelpContent()
	var text strings.Builder
	text.WriteString(c.Description)
	for _, sec := range c.Sections {
		text.WriteString(" " + sec.Title + " " + sec.Body)
	}
	for _, want := range []string{
		"Tracking a remote branch", "never guessed", "origin/HEAD", "already exists", "refspec",
		"Created <branch> tracking", "its upstream is not", noteUninterruptible,
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("the help does not say %q", want)
		}
	}
	gitgraphtest.AssertHelp(t, keymap.GitBranches, c, helpCheck(m))
}

// Rule 114: the description at the top of the help is the one place that says what the view changes, so it names every
// action the view acts on: the tracking of a remote branch (GG-30) and the prune of the merged branches (P) are in the
// opening sentence that lists them, not only in a section below it.
func TestTheDescriptionOfTheHelpNamesTheTrackingAndThePrune(t *testing.T) {
	r, _ := trackWorld(t)
	m := onBranches(t, openedWritable(t, r.Root), "origin/feature-x")
	c := m.GetHelpContent()
	opening, _, _ := strings.Cut(c.Description, ": ")
	for _, want := range []string{"tracking of a remote branch", "D", "P"} {
		if !strings.Contains(opening, want) {
			t.Errorf("the sentence that lists what the view changes lacks %q: %q", want, opening)
		}
	}
	if !strings.Contains(c.Description, "P on the Branches level") {
		t.Errorf("the description does not say what P does: %q", c.Description)
	}
	gitgraphtest.AssertHelp(t, keymap.GitBranches, c, helpCheck(m))
}
