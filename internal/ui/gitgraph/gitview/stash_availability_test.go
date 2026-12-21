package gitview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-35 (DEVDESK-924), step 4: `N` at the Stash level. One availability for the header, the key and the check startWrite
// makes (Rule 130): the platform first (D211), the state of the repository, then whether the Changes level lists a staged, an
// unstaged or an untracked file (an ignored file is never listed, so it does not count). The reasons are the registry's.

const nothingToStash = "Nothing to stash"

// stashLevel is the repository opened writable on the Stash level.
func stashLevel(t *testing.T, r *gitrepo.Repo) Model {
	t.Helper()
	return onLevel(t, openedWritable(t, r.Root), keymap.GitStash)
}

func TestNAtStashIsLitWhateverKindOfChangeTheTreeHolds(t *testing.T) {
	for name, build := range map[string]func(t *testing.T) *gitrepo.Repo{
		"the three kinds": stashable,
		"only untracked files": func(t *testing.T) *gitrepo.Repo {
			r := stashBase(t)
			r.WriteFile("u.txt", "untracked\n")
			return r
		},
		"only staged files": func(t *testing.T) *gitrepo.Repo {
			r := stashBase(t)
			r.WriteFile("b.txt", "staged b\n")
			literalAdd(t, r, "b.txt")
			return r
		},
		"only unstaged files": func(t *testing.T) *gitrepo.Repo {
			r := stashBase(t)
			r.WriteFile("a.txt", "changed a\n")
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := stashLevel(t, build(t))
			if len(changeFiles(m)) == 0 {
				t.Fatal("the view lists no change: the world of the test is wrong")
			}
			if got := reasonOf(m, keymap.New); got != "" {
				t.Errorf("N is greyed with %q, want it lit", got)
			}
			if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.New) {
				t.Error("the header greys N")
			}
		})
	}
}

func TestNAtStashIsGreyedWhenThereIsNothingToStash(t *testing.T) {
	for name, build := range map[string]func(t *testing.T) *gitrepo.Repo{
		"a clean tree": stashBase,
		"only an ignored file": func(t *testing.T) *gitrepo.Repo {
			r := stashBase(t)
			r.WriteFile("debug.log", "ignored\n")
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := stashLevel(t, build(t))
			if got := reasonOf(m, keymap.New); got != nothingToStash {
				t.Fatalf("N is greyed with %q, want %q", got, nothingToStash)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
				t.Error("the header does not grey N")
			}
			for _, s := range m.GetShortcuts() {
				if s.Key == keymap.New && s.Description != "Stash changes" {
					t.Errorf("a greyed N says %q: it keeps the label of what it would do", s.Description)
				}
			}
			// the key says why, at the level of the registry, and starts nothing
			f := newFlow(t, m)
			f.key(keymap.New)
			if text, level := f.said(); text != nothingToStash || level != components.LevelWarning || f.started() {
				t.Errorf("footer %q at %v, started %v, want %q at Warn and no write", text, level, f.started(), nothingToStash)
			}
		})
	}
}

func TestTheReasonOfNAtStashSurvivesARefresh(t *testing.T) {
	r := stashBase(t)
	f := newFlow(t, stashLevel(t, r))
	f.key("ctrl+r")
	if got := reasonOf(f.m, keymap.New); got != nothingToStash {
		t.Errorf("after a refresh N is greyed with %q, want %q", got, nothingToStash)
	}
	// and a change that a refresh finds lights it
	r.WriteFile("late.txt", "untracked\n")
	f.key("ctrl+r")
	if got := reasonOf(f.m, keymap.New); got != "" {
		t.Errorf("after a refresh that finds an untracked file N is greyed with %q, want it lit", got)
	}
}

// The platform comes first: a tree with changes and a tree with none say the same sentence on a machine that does not write.
func TestNAtStashIsGreyedWhereGitWritesAreNot(t *testing.T) {
	for name, build := range map[string]func(t *testing.T) *gitrepo.Repo{"with changes": stashable, "with none": stashBase} {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			writable(t)
			isolate(t)
			m := sized(New(r.Root))
			m.reads.platform = func() (string, wslenv.Kind) { return "darwin", wslenv.KindNone }
			m = onLevel(t, drive(t, m, m.Init()), keymap.GitStash)
			want := gitgraph.WritesAvailability("darwin", wslenv.KindNone).Reason
			if got := reasonOf(m, keymap.New); got != want {
				t.Fatalf("N is greyed with %q, want %q", got, want)
			}
			f := newFlow(t, m)
			f.key(keymap.New)
			if text, level := f.said(); text != want || level != components.LevelWarning || f.started() {
				t.Errorf("footer %q at %v, started %v", text, level, f.started())
			}
		})
	}
}

// Another operation on the repository (a sync of ws, a write of the view): N says so with the registry's sentence and starts
// nothing, as every write of the view does. The header does not blink with it (Rule 130, operation in progress).
func TestNAtStashIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	r := stashable(t)
	m := stashLevel(t, r)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)
	f := &flow{t: t, g: g, m: m}
	f.key(keymap.New)
	if text, level := f.said(); text != gitgraph.ReasonOperationRunning.Text || level != components.LevelWarning || f.started() {
		t.Errorf("footer %q at %v, started %v, want %q at Warn and no write", text, level, f.started(), gitgraph.ReasonOperationRunning.Text)
	}
}

// ── The kinds of repository: what N at Stash meets follows the registry ─────────────────────────────────────────

func TestNAtStashOnTheKindsOfRepository(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) *gitrepo.Repo
		want  string // the reason, "" for lit
	}{
		{"a bare repository", func(t *testing.T) *gitrepo.Repo { return gitrepo.Bare(t) }, gitgraph.ReasonBareRepository.Text},
		{"a branch with no commit", func(t *testing.T) *gitrepo.Repo { return withIdentity(gitrepo.Unborn(t)) }, gitgraph.ReasonNoCommit.Text},
		{"an empty repository with a file", func(t *testing.T) *gitrepo.Repo {
			r := withIdentity(gitrepo.Empty(t))
			r.WriteFile("todo.txt", "untracked\n")
			return r
		}, gitgraph.ReasonNoCommit.Text},
		{"a detached HEAD", func(t *testing.T) *gitrepo.Repo {
			r := withIdentity(gitrepo.Detached(t))
			r.WriteFile("u.txt", "untracked\n")
			return r
		}, ""},
		{"a linked worktree", func(t *testing.T) *gitrepo.Repo {
			r := withIdentity(gitrepo.Worktree(t))
			r.WriteFile("u.txt", "untracked\n")
			return r
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := stashLevel(t, tc.build(t))
			if got := reasonOf(m, keymap.New); got != tc.want {
				t.Errorf("N is greyed with %q, want %q", got, tc.want)
			}
			if lit := testutil.ShortcutEnabled(m.GetShortcuts(), keymap.New); lit != (tc.want == "") {
				t.Errorf("the header lights N %v, want %v", lit, tc.want == "")
			}
		})
	}
}

// ── Rule 114 and Rule 130: the help and the header ──────────────────────────────────────────────────────────────

func stashHelpBody(t *testing.T, m Model) string {
	t.Helper()
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Stashing" {
			return s.Body
		}
	}
	t.Fatal("the help has no section `Stashing`")
	return ""
}

func TestTheHelpDescribesTheStash(t *testing.T) {
	m := stashLevel(t, stashable(t))
	body := stashHelpBody(t, m)
	for _, want := range []string{
		"N", "confirmation",
		"untracked",       // the untracked files are taken
		"ignored",         // and the ignored ones never
		"SHA",             // the entry is recognized by it
		nothingToStash,    // what greys the key
		"recorded",        // an entry the view cannot call its own is said, not hidden
		"another process", // the push may race with another tool's: the entry is then foreign
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if !strings.Contains(strings.ToLower(m.GetHelpContent().Description), "stash") || strings.Contains(m.GetHelpContent().Description, "no stash") {
		t.Errorf("the description does not say N stashes: %q", m.GetHelpContent().Description)
	}
}

// Every key the help cites acts in the view at the Stash level, whether N is lit or greyed (the model test of a level's help).
func TestTheHelpOfTheStashLevelHoldsWhetherNIsLitOrGreyed(t *testing.T) {
	for name, build := range map[string]func(t *testing.T) *gitrepo.Repo{"lit": stashable, "greyed": stashBase} {
		t.Run(name, func(t *testing.T) {
			m := stashLevel(t, build(t))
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
				state("N lit", func(t *testing.T) Model { return stashLevel(t, stashable(t)) }),
				state("N greyed", func(t *testing.T) Model { return stashLevel(t, stashBase(t)) }),
			)
			gitgraphtest.AssertHelp(t, keymap.GitStash, m.GetHelpContent(), check)
			// the help lists N with the state the tree is in: the grey reason is in it
			if body := stashHelpBody(t, m); !strings.Contains(body, nothingToStash) {
				t.Errorf("the help does not give the reason %q of the greyed N:\n%s", nothingToStash, body)
			}
		})
	}
}

// The set of keys of the header does not change from one state of the screen to another: lit or greyed, N is there.
func TestTheHeaderKeepsItsKeysWhetherTheStashIsPossibleOrNot(t *testing.T) {
	lit, grey := stashLevel(t, stashable(t)), stashLevel(t, stashBase(t))
	if !testutil.ShortcutEnabled(lit.GetShortcuts(), keymap.New) || !testutil.ShortcutDisabled(grey.GetShortcuts(), keymap.New) {
		t.Fatal("N is not lit in the one and greyed in the other")
	}
	if a, b := strings.Join(testutil.ShortcutKeys(lit.GetShortcuts()), " "), strings.Join(testutil.ShortcutKeys(grey.GetShortcuts()), " "); a != b {
		t.Errorf("the keys changed with the state: %q and %q", a, b)
	}
}
