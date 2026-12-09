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
		"Created <branch> tracking", "without its upstream", noteUninterruptible,
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("the help does not say %q", want)
		}
	}
	gitgraphtest.AssertHelp(t, keymap.GitBranches, c, helpCheck(m))
}
