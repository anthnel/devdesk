package gitview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-31 (DEVDESK-923), Rule 114 and Rule 130: the help names the staging, every key it cites does something, and the
// header says what space does on the row under the cursor, the key staying where it is.

func stagingWorld(t *testing.T) Model {
	t.Helper()
	r := repoWith(t, "a.txt", "b.txt")
	r.WriteFile("a.txt", "changed\n")
	r.WriteFile("b.txt", "changed\n")
	literalAdd(t, r, "b.txt")
	r.WriteFile("new.txt", "new\n")
	return onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
}

func TestTheHelpDescribesStagingAndUnstaging(t *testing.T) {
	m := stagingWorld(t)
	c := m.GetHelpContent()
	var body string
	for _, s := range c.Sections {
		if s.Title == "Staging" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("the help has no section `Staging`")
	}
	for _, want := range []string{
		"space", "All changes", "Stage", "Unstage",
		"ignored",  // never forced in
		"conflict", // greyed: resolve it in an editor
		"rename",   // both names go back
		"folder",   // a folder is staged as it is
		"filter",   // a clean filter of the repository refuses
		"version",  // MM: the version staged in between is replaced
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if !strings.Contains(c.Description, "space") {
		t.Errorf("the description does not say space stages: %q", c.Description)
	}
}

// Every key the help cites acts in the view, at Changes, with the confirmation of "stage all" open too (esc, enter and
// the arrows are what the help says about it).
func TestTheHelpOfTheChangesLevelHoldsWithStagingDelivered(t *testing.T) {
	m := stagingWorld(t)
	check := helpCheck(m)
	check.States = append(check.States, testutil.HelpState{
		Name: "the confirmation of stage all",
		Fresh: func(t *testing.T) tea.Model {
			r := repoWith(t, "a.txt")
			r.WriteFile("a.txt", "changed\n")
			return asks(t, r).m
		},
		Render:    func(m tea.Model) string { return screen(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	})
	gitgraphtest.AssertHelp(t, keymap.GitChanges, m.GetHelpContent(), check)
}

// What space does is in the header, on the row under the cursor, and the key is there on every row.
func TestTheHeaderNamesWhatSpaceDoesOnTheRow(t *testing.T) {
	m := stagingWorld(t)
	for _, tc := range []struct {
		row  func(t *testing.T, m Model) Model
		want string
	}{
		{func(t *testing.T, m Model) Model { return allRowAt(t, m) }, "Stage all"},
		{func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaUnstaged, "a.txt") }, "Stage"},
		{func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaUntracked, "new.txt") }, "Stage"},
		{func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaStaged, "b.txt") }, "Unstage"},
	} {
		v := tc.row(t, m)
		var got string
		for _, s := range v.GetShortcuts() {
			if s.Key == keymap.Space {
				got = s.Description
			}
		}
		if got != tc.want {
			t.Errorf("on %s the header says space is %q, want %q", selectedFile(v), got, tc.want)
		}
		if testutil.ShortcutDisabled(v.GetShortcuts(), keymap.Space) {
			t.Errorf("on %s space is greyed: %q", selectedFile(v), reasonOf(v, keymap.Space))
		}
	}
}

// While the confirmation is open the header is the confirmation's: enter, esc and the arrows, and no key of the level.
func TestTheHeaderOfTheConfirmationOfStageAllIsTheConfirmations(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	f := asks(t, r)
	got := f.m.GetShortcuts()
	for _, k := range []string{"enter", "esc"} {
		if !testutil.HasShortcut(got, k) {
			t.Errorf("the header of the confirmation lacks %s: %q", k, testutil.ShortcutKeys(got))
		}
	}
	if testutil.HasShortcut(got, keymap.Space) {
		t.Errorf("the header of the confirmation offers the keys of the level: %q", testutil.ShortcutKeys(got))
	}
}
