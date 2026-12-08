package gitview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// helpCheck tries each key the help cites in the view, at the level the help is of.
func helpCheck(base Model) testutil.HelpCheck {
	state := func(name string, fresh func(t *testing.T) Model) testutil.HelpState {
		return testutil.HelpState{
			Name:      name,
			Fresh:     func(t *testing.T) tea.Model { return fresh(t) },
			Render:    func(m tea.Model) string { return screen(m.(Model)) },
			Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
		}
	}
	at := func(*testing.T) Model { return base }
	return testutil.HelpCheck{
		States: []testutil.HelpState{
			state("the level", at),
			// the form of a branch (GG-28): enter, esc and ←→ are the header of the form, which the help cites
			state("the branch form", func(t *testing.T) Model {
				return opensTheForm(t, branchesAt(t, at(t))).m
			}),
			{
				Name: "the filter", Typing: true,
				Fresh:     func(t *testing.T) tea.Model { m, _ := press(t, at(t), "/"); return m },
				Render:    func(m tea.Model) string { return screen(m.(Model)) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
			},
		},
		Exempt: map[string]string{keymap.CommandMode: "the router opens the command palette from every view"},
	}
}

// Rule 114: the help of each level names every key of the key table at that level, with its
// action, and the greyed cells with their reasons, and only keys the view acts on.
func TestTheHelpOfEveryLevelIsTheTableAndOnlyKeysTheViewActsOn(t *testing.T) {
	for _, l := range keymap.GitLevels() {
		t.Run(string(l), func(t *testing.T) {
			m := onLevel(t, opened(t, newRepo(t).Root), l)
			gitgraphtest.AssertHelp(t, l, m.GetHelpContent(), helpCheck(m))
		})
	}
}

// The files of a commit are a state of the Graph level: its help is the same, and the keys it cites act there
// too (esc closes the list, enter opens a diff).
func TestTheHelpOfTheGraphLevelHoldsWhileTheFilesOfACommitAreOpen(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("src/c.txt", "c\n")
	commitAll(t, r, "adds c")
	m := listed(t, opened(t, r.Root))
	if !m.onFiles() {
		t.Fatal("the files are not open")
	}
	gitgraphtest.AssertHelp(t, keymap.GitGraph, m.GetHelpContent(), helpCheck(m))
}

func TestTheHelpSaysWhatIsNotDeliveredAndNamesNoKeyOfWs(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	c := m.GetHelpContent()
	var text strings.Builder
	text.WriteString(c.Description)
	for _, s := range c.Sections {
		text.WriteString(s.Body)
	}
	if !strings.Contains(c.Description, "greyed") {
		t.Error("the help does not say the actions are greyed for now")
	}
	for _, kb := range c.KeyBindings {
		if kb.Key == keymap.Jump {
			t.Errorf("the help of the view cites %q, which is the key of ws", kb.Key)
		}
	}
	var _ help.Provider = m
}
