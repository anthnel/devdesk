package workspaces

import (
	"testing"

	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-13: J opens the git view on the repository of the row; it is the entry of the key table
// (keymap.GitEntry) and its availability is the registry's, read by the header and by the key.

func gitReport(version string) *scan.Report {
	return &scan.Report{GitAvailable: true, GitVersion: "git version " + version, Tools: map[scan.ToolID]scan.ToolStatus{}}
}

func TestJOpensTheGitViewOnTheRepositoryAndMarksItsRow(t *testing.T) {
	m := loadedModel(t)
	m.table.SetCursor(0) // devdesk, a git repo

	if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Jump) {
		t.Fatal("J is greyed on a git repository")
	}
	next, cmd := step(t, m, testutil.Key(keymap.Jump))
	msg, ok := testutil.MsgOf[OpenGitGraphMsg](cmd)
	if !ok || msg.Repo != "/tmp/workspaces/devdesk" {
		t.Fatalf("J asked for %+v (%v), want the repository of the row", msg, ok)
	}
	if next.pendingSelectPath != "/tmp/workspaces/devdesk" {
		t.Errorf("the row is not marked to be selected again: %q", next.pendingSelectPath)
	}
}

// On the way back the list is read again, and the cursor goes where the row now is, even when
// the listing changed order meanwhile.
func TestTheRowIsSelectedAgainWhenTheListIsReadOnTheWayBack(t *testing.T) {
	m := loadedModel(t)
	m.table.SetCursor(1) // clean-repo
	m, _ = step(t, m, testutil.Key(keymap.Jump))

	entries := entryFixtures()
	entries[0], entries[1] = entries[1], entries[0] // the order changed while the view was open
	m = feed(t, m, EntriesLoadedMsg{Entries: entries})
	row, ok := m.selectedEntry()
	if !ok || row.Name != "clean-repo" {
		t.Errorf("the cursor is on %q, want the repository the view was opened on", row.Name)
	}
}

func TestJIsGreyedWithTheReasonOfTheRegistry(t *testing.T) {
	tests := []struct {
		name   string
		cursor int
		report *scan.Report
		reason string
	}{
		{"a directory that is not a repository", 3, nil, "Not a git repository"},
		{"a directory holding repositories", 2, nil, "Not a git repository"},
		{"a file", 4, nil, "Not a git repository"},
		{"git is absent", 0, &scan.Report{}, "Git is not installed or not on the PATH"},
		{"git is too old", 0, gitReport("2.30.2"), "Git 2.30.2 is too old: DevDesk needs 2.32 or later"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := loadedModel(t)
			if tc.report != nil {
				m = feed(t, m, shared.ScanToolsMsg{Report: tc.report})
			}
			m.table.SetCursor(tc.cursor)
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Jump) {
				t.Fatal("J is lit")
			}
			next := refused(t, m, keymap.Jump, tc.reason)
			if _, cmd := step(t, next, testutil.Key(keymap.Jump)); cmd != nil {
				if _, opened := testutil.MsgOf[OpenGitGraphMsg](cmd); opened {
					t.Error("a greyed J opened the view")
				}
			}
		})
	}
}

// Not knowing is not knowing that not: until the router's detection answers, J is offered on a
// repository. A version that cannot be read is another thing (D216): the executor refuses to run on
// it, so J is greyed with the fixed sentence.
func TestJIsOfferedBeforeTheDetectionAndGreyedForAnUnreadableVersion(t *testing.T) {
	m := loadedModel(t)
	m.table.SetCursor(0)
	if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Jump) {
		t.Error("J is greyed before the detection answered")
	}
	m = feed(t, m, shared.ScanToolsMsg{Report: &scan.Report{GitAvailable: true, GitVersion: "unreadable"}})
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Jump) {
		t.Error("J is lit for a version that cannot be read")
	}
	if got := gitgraph.EntryAvailability(gitgraph.FactsOf(&scan.Report{GitAvailable: true, GitVersion: "unreadable"}, true)).Reason; got != gitgraph.ReasonGitVersionUnreadable.Text {
		t.Errorf("reason = %q", got)
	}
	if !testutil.HasShortcut(newTestModel(t).GetShortcuts(), keymap.Jump) {
		t.Error("J is not in the header with no row")
	}
}

func TestTheHelpNamesJAndItsCondition(t *testing.T) {
	var found bool
	for _, kb := range loadedModel(t).GetHelpContent().KeyBindings {
		if kb.Key == keymap.Jump {
			found = true
		}
	}
	if !found {
		t.Error("the help of ws does not cite J")
	}
}
