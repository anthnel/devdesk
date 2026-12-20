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

// GG-32 (DEVDESK-933), Rule 114 and Rule 130: the help names the commit and what refuses it, every key it cites does
// something, and the header says what N does at the Changes level, the keys staying where they are.

func commitHelpBody(t *testing.T, m Model) string {
	t.Helper()
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Committing" {
			return s.Body
		}
	}
	t.Fatal("the help has no section `Committing`")
	return ""
}

func TestTheHelpDescribesTheCommit(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	body := commitHelpBody(t, m)
	for _, want := range []string{
		"N", "enter", "esc",
		"staged",      // only what is staged is committed
		"one line",    // the message
		"identity",    // user.name and user.email must be set
		"environment", // and the environment does not count (Q3)
		"hook",        // the hooks a commit runs are named in the field (GG-33a); only an unknown probe refuses
		"sign",        // and one that signs (Q2)
		"terminal",    // where to commit those
		"detached",    // the question (Q13)
		"draft",       // esc keeps what was typed (criterion 7)
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if !strings.Contains(m.GetHelpContent().Description, "commit") {
		t.Errorf("the description does not say N commits: %q", m.GetHelpContent().Description)
	}
}

// Every key the help cites acts in the view, at Changes, with the form of a commit open and with the question of a detached
// HEAD open (enter, esc and the arrows are what the help says about them).
func TestTheHelpOfTheChangesLevelHoldsWithTheCommitDelivered(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	check := helpCheck(m)
	state := func(name string, fresh func(t *testing.T) Model) testutil.HelpState {
		return testutil.HelpState{
			Name:      name,
			Fresh:     func(t *testing.T) tea.Model { return fresh(t) },
			Render:    func(m tea.Model) string { return screen(m.(Model)) },
			Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
		}
	}
	check.States = append(check.States,
		state("the commit form", func(t *testing.T) Model { return formOpen(t, committable(t)).m }),
		state("the question of a detached HEAD", func(t *testing.T) Model { return asksDetached(t, detachedWorld(t), "msg").m }),
	)
	gitgraphtest.AssertHelp(t, keymap.GitChanges, m.GetHelpContent(), check)
}

// The set of keys of the header does not change from one state of the screen to another: greyed or lit, N is there.
func TestTheHeaderKeepsItsKeysWhetherNIsLitOrGreyed(t *testing.T) {
	lit := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	grey := onLevel(t, openedWritable(t, nothingStagedWorld(t).Root), keymap.GitChanges)
	if !testutil.ShortcutEnabled(lit.GetShortcuts(), keymap.New) || !testutil.ShortcutDisabled(grey.GetShortcuts(), keymap.New) {
		t.Fatal("N is not lit in the one and greyed in the other")
	}
	if a, b := strings.Join(testutil.ShortcutKeys(lit.GetShortcuts()), " "), strings.Join(testutil.ShortcutKeys(grey.GetShortcuts()), " "); a != b {
		t.Errorf("the keys changed with the state: %q and %q", a, b)
	}
	for _, s := range grey.GetShortcuts() {
		if s.Key == keymap.New && s.Description != "Commit" {
			t.Errorf("a greyed N says %q: it keeps the label of what it would do", s.Description)
		}
	}
}

// What N does is the same word whether the commit is possible or not, and the other levels keep theirs.
func TestTheHeaderOfEachLevelStillSaysWhatNDoes(t *testing.T) {
	m := openedWritable(t, committable(t).Root)
	for l, want := range map[keymap.GitLevel]string{
		keymap.GitGraph: "Create branch", keymap.GitChanges: "Commit", keymap.GitBranches: "Create branch", keymap.GitStash: "Stash changes",
	} {
		if got := onLevel(t, m, l).actionWords().create; got != want {
			t.Errorf("N at %s says %q, want %q", l, got, want)
		}
	}
}

// GG-34 (DEVDESK-936): the help said a repository that signs its commits is refused (`those commits are made from a terminal`) and
// that no signing program starts. Both are wrong now: a commit signs with the user's own key when the configuration says so, the
// agent must be unlocked, a passphrase nobody can type is a refusal that names what to do, and the program a repository names is
// the one thing refused. Rule 114: the help changes with the feature.
func TestTheHelpSaysWhatASignedCommitNeeds(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	var all strings.Builder
	for _, s := range m.GetHelpContent().Sections {
		all.WriteString(s.Title + "\n" + s.Body + "\n")
	}
	help := all.String()
	for _, want := range []string{
		"key agent",  // the key agent must be unlocked: the one thing the user does before enter
		"passphrase", // a passphrase nobody can type is refused, and the sentence says so
		"signing program",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("the help does not mention %q", want)
		}
	}
	for _, stale := range []string{
		"when the repository signs its commits (commit.gpgSign)", // a signing repository is no refusal of N any more
		"no editor, pager or signing program starts",             // the user's own signing program does
	} {
		if strings.Contains(help, stale) {
			t.Errorf("the help still says %q", stale)
		}
	}
}
