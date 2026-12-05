package workspaces

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// countReads wraps the repository read with a counter for the test.
func countReads(t *testing.T) *int {
	t.Helper()
	n := 0
	real := readRepoStatus
	readRepoStatus = func(path string) (git.RepoStatus, error) {
		n++
		return real(path)
	}
	t.Cleanup(func() { readRepoStatus = real })
	return &n
}

// threeRepos is a workspaces root of real repositories, r1 to r3, each a
// clone of the harness's base repository (which sits in the root too).
func threeRepos(t *testing.T) string {
	t.Helper()
	base := gitrepo.New(t)
	for _, name := range []string{"r1", "r2", "r3"} {
		base.Clone(name)
	}
	return filepath.Dir(base.Root)
}

// loads delivers the listing a Cmd reads, as the runtime would. It fails when
// the Cmd reads nothing, which is what a navigation that should load does.
func loads(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for _, msg := range testutil.Msgs(cmd) {
		if e, ok := msg.(EntriesLoadedMsg); ok {
			return feed(t, m, e)
		}
	}
	t.Fatal("the gesture read no listing")
	return m
}

// readsNothing fails when cmd would read a listing.
func readsNothing(t *testing.T, cmd tea.Cmd, gesture string) {
	t.Helper()
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(EntriesLoadedMsg); ok {
			t.Fatalf("%s read the listing again", gesture)
		}
	}
}

// openedAt builds the view over root and lets it read its first listing.
func openedAt(t *testing.T, root string) Model {
	t.Helper()
	cfg := testConfig()
	cfg.App.WorkspacesDir = root
	m := feed(t, New(cfg, nil, testContext), tea.WindowSizeMsg{Width: 160, Height: 30})
	return loads(t, m, m.loadEntries())
}

// selectPath puts the cursor on path, which must be listed.
func selectPath(t *testing.T, m Model, path string) Model {
	t.Helper()
	idx, ok := m.indexOfPath(path)
	if !ok {
		t.Fatalf("%s is not listed", path)
	}
	m.table.SetCursor(idx)
	return m
}

func selectedPath(m Model) string {
	e, _ := m.selectedEntry()
	return e.Path
}

// The defect: going into a repository and back up read every repository of the
// parent again (16 git processes each), while the table still showed the rows
// of the directory just left. Back up now shows the kept rows in the same
// Update, reads nothing, and the cursor is on the folder the user came from.
func TestGoingBackUpShowsTheParentAtOnceAndReadsNoRepository(t *testing.T) {
	reads := countReads(t)
	root := threeRepos(t)
	m := openedAt(t, root)
	if *reads != 4 {
		t.Fatalf("opening read %d repositories, want the 4 of the root", *reads)
	}
	r2 := filepath.Join(root, "r2")
	m = selectPath(t, m, r2)

	m, cmd := step(t, m, testutil.Key("right"))
	m = loads(t, m, cmd)
	before := *reads

	m, cmd = step(t, m, testutil.Key("left"))
	if m.currentPath != "" || m.listingPath != "" {
		t.Fatalf("back up left the view at %q with the rows of %q", m.currentPath, m.listingPath)
	}
	if _, ok := m.indexOfPath(filepath.Join(root, "r1")); !ok {
		t.Fatal("the rows of the root are not on screen right after the key")
	}
	if got := selectedPath(m); got != r2 {
		t.Errorf("cursor on %q after back up, want the folder the user came from %q", got, r2)
	}
	readsNothing(t, cmd, "back up")
	if *reads != before {
		t.Errorf("back up read %d repositories, want 0", *reads-before)
	}
}

// Going into a directory already seen reads nothing either.
func TestGoingBackIntoADirectoryAlreadySeenReadsNothing(t *testing.T) {
	root := threeRepos(t)
	m := selectPath(t, openedAt(t, root), filepath.Join(root, "r2"))
	m, cmd := step(t, m, testutil.Key("right"))
	m = loads(t, m, cmd)
	m, _ = step(t, m, testutil.Key("left"))

	m, cmd = step(t, m, testutil.Key("right"))
	readsNothing(t, cmd, "going into r2 a second time")
	if want := filepath.Join(root, "r2"); m.listingPath != want {
		t.Errorf("rows of %q on screen, want those of %q", m.listingPath, want)
	}
}

// ctrl+r forgets every kept directory, not only the one on screen.
func TestRefreshForgetsEveryKeptDirectory(t *testing.T) {
	root := threeRepos(t)
	m := selectPath(t, openedAt(t, root), filepath.Join(root, "r2"))
	m, cmd := step(t, m, testutil.Key("right"))
	m = loads(t, m, cmd)
	m, _ = step(t, m, testutil.Key("left"))

	m, cmd = step(t, m, testutil.Key("ctrl+r"))
	m = loads(t, m, cmd)
	m = selectPath(t, m, filepath.Join(root, "r2"))
	_, cmd = step(t, m, testutil.Key("right"))
	loads(t, m, cmd)
}

// The return from a terminal opened in place forgets them too: the user may
// have changed anything under the root.
func TestTheReturnFromATerminalForgetsEveryKeptDirectory(t *testing.T) {
	root := threeRepos(t)
	m := selectPath(t, openedAt(t, root), filepath.Join(root, "r2"))
	m, cmd := step(t, m, testutil.Key("right"))
	m = loads(t, m, cmd)

	m, _ = step(t, m, TerminalExitMsg{})
	if m.listings != nil {
		t.Errorf("kept listings survived the terminal: %d", len(m.listings))
	}
}

// A listing still in flight is never kept under the directory it is not: back
// up before the child's rows land keeps nothing for the child.
func TestRowsOfAnotherDirectoryAreNotKeptUnderTheCurrentOne(t *testing.T) {
	root := threeRepos(t)
	r2 := filepath.Join(root, "r2")
	m := selectPath(t, openedAt(t, root), r2)
	m, _ = step(t, m, testutil.Key("right")) // the child's read is dropped
	m, _ = step(t, m, testutil.Key("left"))
	if _, kept := m.listings[r2]; kept {
		t.Fatal("the root's rows were kept as r2's")
	}
	m = selectPath(t, m, r2)
	_, cmd := step(t, m, testutil.Key("right"))
	loads(t, m, cmd)
}

// A sync that ends while the user is elsewhere updates the kept row, so going
// back shows what the sync read rather than the state before it.
func TestASyncUpdatesTheKeptRowOfItsRepository(t *testing.T) {
	root := threeRepos(t)
	r1 := filepath.Join(root, "r1")
	m := selectPath(t, openedAt(t, root), filepath.Join(root, "r2"))
	m, cmd := step(t, m, testutil.Key("right"))
	m = loads(t, m, cmd)

	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: r1, Status: Entry{IsGitRepo: true, GitBranch: "synced", GitUnpulled: 0}})
	m, _ = step(t, m, testutil.Key("left"))
	for _, e := range m.entries() {
		if e.Path == r1 && e.GitBranch != "synced" {
			t.Errorf("r1 shows branch %q after back up, want the one the sync read", e.GitBranch)
		}
	}
}
