package gitview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The confirmation of a tracking fits 80 columns whatever the names are: the title holds the remote branch alone (at most
// 64 cells: the name cut at 40 and the fixed words), the local name is in the wrapped message, and no line of the modal is
// wider than the terminal.
func TestTheConfirmationOfATrackFitsEightyColumnsWithTwoNamesOfSixtyCells(t *testing.T) {
	long := strings.Repeat("a", 60)
	track := gitgraph.Track{Remote: "origin", Local: long, Upstream: "refs/remotes/origin/" + long, Merge: "refs/heads/" + long, Tip: strings.Repeat("1", 40)}
	target := trackTarget(track, Basis{})
	target.carried, target.total = []string{"scratch.txt"}, 1
	modal := newSwitchModal(target).View()

	lines := modalLines(modal)
	if len(lines) == 0 {
		t.Fatal("the modal is empty")
	}
	if w := ansi.StringWidth(lines[0]); w > 74 {
		t.Errorf("the title is %d cells wide, want at most 74: %q", w, lines[0])
	}
	if w := ansi.StringWidth(lines[0]); w > 64 {
		t.Errorf("the title is %d cells wide, want at most 64: %q", w, lines[0])
	}
	for _, l := range strings.Split(modal, "\n") {
		if w := ansi.StringWidth(l); w > 80 {
			t.Errorf("a line of the modal is %d cells wide: %q", w, ansi.Strip(l))
		}
	}
	text := modalText(modal)
	if !strings.Contains(text, "Track origin/") || !strings.Contains(text, "and switch to it?") {
		t.Errorf("the title does not say the tracking: %q", lines[0])
	}
	if strings.Contains(lines[0], " as ") {
		t.Errorf("the local name is in the title: %q", lines[0])
	}
	if !strings.Contains(text, "local branch "+strings.Repeat("a", 20)) {
		t.Errorf("the message does not name the local branch:\n%s", text)
	}
}
