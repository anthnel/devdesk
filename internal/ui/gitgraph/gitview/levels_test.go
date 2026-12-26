package gitview

import (
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// A view built with no repository (the router builds one to check its contract, and a context
// switch rebuilds every view) goes back to the workspaces list when it is entered.
func TestAViewWithNoRepositoryGoesBackWhenEntered(t *testing.T) {
	isolate(t)
	m := New("")
	m, cmd := feed(t, m, enteredMsg{})
	if _, left := testutil.MsgOf[LeaveMsg](cmd); !left {
		t.Error("a view with no repository stays on screen")
	}
	if m.reading() {
		t.Error("a view with no repository started a read")
	}
}

// A file changed in the index and in the work tree is two rows, one per area, so a later action
// acts on the area of the row and never guesses it.
func TestAFileInBothAreasIsTwoRows(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("both.txt", "v1\n", "add both")
	r.WriteFile("both.txt", "v2\n")
	r.Git("add", "both.txt")
	r.WriteFile("both.txt", "v3\n")
	m := openedOnLinux(t, r.Root)

	var areas []area
	for _, row := range changeFiles(m) {
		if row.File.Path == "both.txt" {
			areas = append(areas, row.Area)
		}
	}
	if len(areas) != 2 || areas[0] != areaStaged || areas[1] != areaUnstaged {
		t.Errorf("both.txt is in the areas %v, want staged then unstaged", areas)
	}
	m = onLevel(t, m, keymap.GitChanges)
	// GG-31 delivered the key: with a file to stage the "All changes" row at the top is lit (stage_test.go holds the rest)
	if got := reasonOf(m, keymap.Space); got != "" {
		t.Errorf("space is greyed on Changes (%q) although the repository has changes to stage", got)
	}
}

// A renamed file shows its old and its new path.
func TestARenameShowsBothPaths(t *testing.T) {
	rows := onlyFiles(changeRows([]gitread.StatusFile{{Kind: gitread.FileRenamed, Index: 'R', Worktree: '.', Path: "new.txt", From: "old.txt"}}))
	if len(rows) != 1 || rows[0].path != "old.txt → new.txt" {
		t.Errorf("rows = %+v", rows)
	}
}

// A conflict is its own area, listed once.
func TestAConflictIsListedOnce(t *testing.T) {
	rows := onlyFiles(changeRows([]gitread.StatusFile{{Kind: gitread.FileUnmerged, Index: 'U', Worktree: 'U', Path: "c.txt"}}))
	if len(rows) != 1 || rows[0].Area != areaConflict {
		t.Errorf("rows = %+v", rows)
	}
}
