package gitview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/wslenv"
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

// The refusal of a platform that has no writes is the registry's own value, code and level included, not a text rebuilt
// from the greyed reason of the header; and a short name with several readings, all of them taken, names the same reading
// every time: the shortest remote, which is the longest local name (`origin/a/b` is `a/b` of `origin`).
func TestTheRefusalsOfTheKeyAreTheRegistrysOwnAndNameOneReadingDeterministically(t *testing.T) {
	r, _ := trackWorld(t)
	tip := publishBranch(t, r, "origin", "a/b", "ab.txt")
	rawGit(t, r, "branch", "a/b", tip)
	rawGit(t, r, "branch", "b", tip)
	m := openedWritable(t, r.Root)
	m = onBranches(t, m, "origin/a/b")
	row, _ := m.branches.Selected()
	for i := 0; i < 3; i++ {
		if got, refused := m.trackRefusal(row.Ref); !refused || got != gitgraph.LocalBranchExists("a/b") {
			t.Fatalf("trackRefusal = %+v, %v, want the registry's %+v", got, refused, gitgraph.LocalBranchExists("a/b"))
		}
	}
	m.facts.GOOS, m.facts.WSL = "windows", wslenv.KindNone
	if got, refused := m.trackRefusal(row.Ref); !refused || got != gitgraph.ReasonWritesNeedLinux {
		t.Errorf("trackRefusal = %+v, %v, want the registry's %+v", got, refused, gitgraph.ReasonWritesNeedLinux)
	}
}
