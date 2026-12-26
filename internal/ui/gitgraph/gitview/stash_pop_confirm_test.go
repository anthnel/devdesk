package gitview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// GG-36b (DEVDESK-937, D248), step 4: `enter` at the Stash level on an entry of the view. One reading (popRefusal) for the
// header, the key and the check of startWrite; a confirmation with Cancel focused that names the message, the branch and
// the work tree, and says where the entry will be applied when that is not where it was made.

// ── Lit and greyed ──────────────────────────────────────────────────────────────────────────────────────────

func TestEnterIsLitOnAnEntryOfTheViewWithACleanTree(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r).cursorOn(w.sha)
	if got := reasonOf(f.m, "enter"); got != "" {
		t.Errorf("enter is greyed with %q", got)
	}
	if !testutil.ShortcutEnabled(f.m.GetShortcuts(), "enter") {
		t.Error("the header greys enter on an entry of the view")
	}
}

func TestEnterIsGreyedWithItsReasonAndPostsItWhenPressed(t *testing.T) {
	type world = popWorld
	clean := newPopWorld
	localChange := func(change func(t *testing.T, r *gitrepo.Repo)) func(*testing.T) world {
		return func(t *testing.T) world {
			w := clean(t)
			change(t, w.r)
			return w
		}
	}
	for name, tc := range map[string]struct {
		build func(t *testing.T) world
		want  string
	}{
		"an untracked file only": {localChange(func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("new.txt", "x\n") }),
			gitgraph.ReasonStashLocalChanges.Text},
		"a staged change only": {localChange(func(t *testing.T, r *gitrepo.Repo) {
			r.WriteFile("a.txt", "staged\n")
			literalAdd(t, r, "a.txt")
		}), gitgraph.ReasonStashLocalChanges.Text},
		"an unstaged change only": {localChange(func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("a.txt", "changed\n") }),
			gitgraph.ReasonStashLocalChanges.Text},
		"unmerged files": {func(t *testing.T) world {
			w := newConflictWorld(t)
			if res := w.r.Try("stash", "apply"); res.Err == nil {
				t.Fatal("the raw apply did not conflict")
			}
			return w
		}, gitgraph.ReasonStashLocalChanges.Text},
		"a submodule whose commit moved": {func(t *testing.T) world {
			isolated(t)
			r := withIdentity(gitrepo.WithSubmodule(t))
			r.WriteFile("README.md", "changed\n")
			sha := stashNow(t, r, "main", r.Root, "sub")
			sub := withIdentity(r.Submodules["libs/sub"])
			commitFileAs(sub, "more.txt", "more\n")
			return world{r, sha}
		}, gitgraph.ReasonStashLocalChanges.Text},
		"a rebase in progress": {func(t *testing.T) world {
			w := clean(t)
			if res := w.r.Try("rebase", "--exec", "false", "HEAD~1"); res.Err == nil {
				t.Fatal("the rebase did not stop")
			}
			return w
		}, gitgraph.OperationInProgress(gitlock.OpRebase).Text},
		"a branch with no commit": {func(t *testing.T) world {
			w := clean(t)
			w.r.Git("checkout", "--orphan", "empty-branch")
			return w
		}, gitgraph.ReasonNoCommit.Text},
		"a foreign entry": {func(t *testing.T) world {
			isolated(t)
			r := stashBase(t)
			shas := pushEntries(t, r, "foreign")
			return world{r, shas[0]}
		}, notCreatedByDevDesk},
	} {
		t.Run(name, func(t *testing.T) {
			w := tc.build(t)
			f := openStash(t, w.r).cursorOn(w.sha)
			spies := countStash(t)
			if got := reasonOf(f.m, "enter"); got != tc.want {
				t.Fatalf("enter is greyed with %q, want %q", got, tc.want)
			}
			if !testutil.ShortcutDisabled(f.m.GetShortcuts(), "enter") {
				t.Error("the header does not grey enter")
			}
			f.key("enter")
			text, level := f.said()
			if text != tc.want || level != components.LevelWarning {
				t.Errorf("footer %q at %v, want %q at Warn", text, level, tc.want)
			}
			if popModalOpen(f.m) || f.started() || spies.count() != 0 {
				t.Errorf("a greyed enter acted: modal %v, write %v, %d start(s) of git", popModalOpen(f.m), f.started(), spies.count())
			}
		})
	}
}

// The dirty content of a submodule is never touched by a stash: it is not a local change.
func TestTheDirtyContentOfASubmoduleDoesNotGreyEnter(t *testing.T) {
	isolated(t)
	r := withIdentity(gitrepo.WithSubmodule(t))
	r.WriteFile("README.md", "changed\n")
	sha := stashNow(t, r, "main", r.Root, "sub")
	r.Submodules["libs/sub"].WriteFile("lib.txt", "dirty\n")
	f := openStash(t, r).cursorOn(sha)
	if got := reasonOf(f.m, "enter"); got != "" {
		t.Errorf("enter is greyed with %q", got)
	}
}

// Ignored files are not local changes: they are looked at against the entry, at the moment of the write.
func TestAnIgnoredFileAloneDoesNotGreyEnter(t *testing.T) {
	w := newPopWorld(t)
	w.r.WriteFile("debug.log", "ignored\n")
	f := openStash(t, w.r).cursorOn(w.sha)
	if got := reasonOf(f.m, "enter"); got != "" {
		t.Errorf("enter is greyed with %q", got)
	}
}

// openStashWith opens the Stash level with the reader changed before anything is read.
func openStashWith(t *testing.T, r *gitrepo.Repo, change func(m *Model)) *flow {
	t.Helper()
	m := linux(sized(New(r.Root)))
	change(&m)
	f := newFlow(t, onLevel(t, drive(t, m, m.Init()), keymap.GitStash))
	return f.resize(160, 30)
}

// A status read only in part is not knowing the tree is clean.
func TestEnterIsGreyedWhenTheStatusIsCutShort(t *testing.T) {
	w := newPopWorld(t)
	f := openStashWith(t, w.r, func(m *Model) {
		status := m.reads.status
		m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
			st, err := status(ctx, repo, req)
			st.Truncated = true
			return st, err
		}
	}).cursorOn(w.sha)
	if got := reasonOf(f.m, "enter"); got != gitgraph.ReasonStashLocalChanges.Text {
		t.Errorf("enter is greyed with %q, want %q", got, gitgraph.ReasonStashLocalChanges.Text)
	}
}

// Not knowing is not knowing it is a no.
func TestEnterStaysLitWhenTheStatusWasNotRead(t *testing.T) {
	w := newPopWorld(t)
	f := openStashWith(t, w.r, func(m *Model) {
		m.reads.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
			return gitread.Status{}, errors.New("boom")
		}
	}).cursorOn(w.sha)
	if got := reasonOf(f.m, "enter"); got != "" {
		t.Errorf("enter is greyed with %q before the status is known", got)
	}
}

func TestEnterOnABareRepositoryIsGreyedWithTheBareReason(t *testing.T) {
	isolated(t)
	f := openStash(t, gitrepo.Bare(t))
	if got := reasonOf(f.m, "enter"); got != gitgraph.ReasonBareRepository.Text {
		t.Errorf("enter is greyed with %q, want %q", got, gitgraph.ReasonBareRepository.Text)
	}
}

func TestTheHeaderKeepsItsKeysWhetherEnterIsLitOrGreyed(t *testing.T) {
	w := newPopWorld(t)
	lit := openStash(t, w.r).cursorOn(w.sha)
	w.r.WriteFile("late.txt", "x\n")
	grey := openStash(t, w.r).cursorOn(w.sha)
	if !testutil.ShortcutEnabled(lit.m.GetShortcuts(), "enter") || !testutil.ShortcutDisabled(grey.m.GetShortcuts(), "enter") {
		t.Fatal("enter is not lit in the one and greyed in the other")
	}
	if a, b := strings.Join(testutil.ShortcutKeys(lit.m.GetShortcuts()), " "), strings.Join(testutil.ShortcutKeys(grey.m.GetShortcuts()), " "); a != b {
		t.Errorf("the keys changed with the state: %q and %q", a, b)
	}
}

// ── The confirmation ────────────────────────────────────────────────────────────────────────────────────────

func TestEnterOpensAConfirmationThatNamesTheEntryAndStartsNothing(t *testing.T) {
	w := newPopWorld(t)
	before := memoryBytes(t)
	f := openStash(t, w.r)
	spies := countStash(t)
	f.askPop(w.sha)

	if spies.count() != 0 || f.started() || len(f.g.reg.Snapshot()) != 0 {
		t.Errorf("enter started something: %d start(s) of git, write %v", spies.count(), f.started())
	}
	if memoryBytes(t) != before || !slices.Equal(stackOf(w.r), []string{w.sha}) {
		t.Error("the stack or the record changed")
	}
	entry := f.m.stashes.Items()[0].Entry
	lines := confirmLines(f.m.Render())
	if len(lines) == 0 || lines[0] != popTitle+" "+short7(w.sha)+"?" {
		t.Fatalf("the title is %q, want %q", lines, popTitle+" "+short7(w.sha)+"?")
	}
	at := func(prefix string) int {
		i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, prefix) })
		if i < 0 {
			t.Fatalf("no line starts with %q:\n%s", prefix, strings.Join(lines, "\n"))
		}
		return i
	}
	msg, date, branch, tree, sha := at("Message:"), at("Date:"), at("Branch:"), at("Worktree:"), at("SHA:")
	if msg >= date || date >= branch || branch >= tree || tree >= sha {
		t.Errorf("the lines are not in the order Message, Date, Branch, Worktree, SHA:\n%s", strings.Join(lines, "\n"))
	}
	if want := "Message: " + components.Printable(entry.Message); lines[msg] != want {
		t.Errorf("%q, want %q", lines[msg], want)
	}
	if want := "Date: " + entry.Time.UTC().Format("2006-01-02 15:04") + " UTC"; !strings.HasPrefix(lines[date], want) || !strings.Contains(lines[date], theme.TimeAgo(entry.Time)) {
		t.Errorf("%q, want it to start with %q and say the age", lines[date], want)
	}
	if lines[branch] != "Branch: main" || lines[sha] != "SHA: "+w.sha {
		t.Errorf("branch %q, SHA %q", lines[branch], lines[sha])
	}
	body := strings.Join(lines, " ")
	for _, want := range []string{
		"Staged changes come back unstaged; new files stay staged.",
		"The entry is dropped only if it applies without conflict.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	// made here, on this branch: no line says otherwise
	if strings.Contains(body, "Made in another worktree") || strings.Contains(body, "Made on ") {
		t.Errorf("an entry made here says it was made elsewhere:\n%s", strings.Join(lines, "\n"))
	}
	if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "Apply") && strings.Contains(l, "Cancel") }) {
		t.Errorf("no line holds the buttons Apply and Cancel:\n%s", strings.Join(lines, "\n"))
	}
	keys := testutil.ShortcutKeys(f.m.GetShortcuts())
	if slices.Contains(keys, keymap.New) || !slices.Contains(keys, "esc") || !slices.Contains(keys, "enter") {
		t.Errorf("the header while the confirmation is open lists %v: a mode replaces the list (Rule 130)", keys)
	}
}

func TestTheConfirmationSaysWhereAnEntryMadeElsewhereWillBeApplied(t *testing.T) {
	for name, tc := range map[string]struct {
		build func(t *testing.T) (*gitrepo.Repo, string)
		on    string
	}{
		"another branch": {func(t *testing.T) (*gitrepo.Repo, string) {
			w := newPopWorld(t)
			w.r.Git("switch", "-c", "other")
			return w.r, w.sha
		}, "other"},
		"a detached HEAD": {func(t *testing.T) (*gitrepo.Repo, string) {
			w := newPopWorld(t)
			w.r.Git("switch", "--detach")
			return w.r, w.sha
		}, "detached HEAD"},
	} {
		t.Run(name, func(t *testing.T) {
			r, sha := tc.build(t)
			f := openStash(t, r).askPop(sha)
			lines := confirmLines(f.m.Render())
			if want := "Made on main: it will be applied on " + tc.on; !slices.Contains(lines, want) {
				t.Errorf("no line says %q:\n%s", want, strings.Join(lines, "\n"))
			}
			if strings.Contains(strings.Join(lines, " "), "Made in another worktree") {
				t.Errorf("the same work tree is called another one:\n%s", strings.Join(lines, "\n"))
			}
		})
	}
}

// popFromLinked is a linked worktree (branch feature) and an entry made in the main one (branch main).
func popFromLinked(t *testing.T) (linked *gitrepo.Repo, sha string) {
	t.Helper()
	isolated(t)
	linked = withIdentity(gitrepo.Worktree(t))
	main := withIdentity(linked.Main)
	main.WriteFile("from-main.txt", "made in main\n")
	return linked, stashNow(t, main, "main", main.Root, "made in main")
}

func TestTheConfirmationOfAnEntryMadeInAnotherWorktreeSaysSo(t *testing.T) {
	linked, sha := popFromLinked(t)
	f := openStash(t, linked).resize(200, 30).askPop(sha)
	lines := confirmLines(f.m.Render())
	i := slices.IndexFunc(lines, func(l string) bool {
		return strings.HasPrefix(l, "Made in another worktree: it will be applied in ")
	})
	if i < 0 {
		t.Fatalf("no line says the entry was made in another worktree:\n%s", strings.Join(lines, "\n"))
	}
	shown := strings.TrimRight(strings.TrimPrefix(lines[i], "Made in another worktree: it will be applied in "), ".…")
	if shown == "" || !strings.HasPrefix(linked.Root, shown) {
		t.Errorf("the line names %q, want the current work tree %q", shown, linked.Root)
	}
	if want := "Made on main: it will be applied on feature"; !slices.Contains(lines, want) {
		t.Errorf("no line says %q:\n%s", want, strings.Join(lines, "\n"))
	}
	// the work tree the entry was made in is named too, cut like any long path
	w := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Worktree: ") })
	if w < 0 {
		t.Fatalf("no line names the work tree of origin:\n%s", strings.Join(lines, "\n"))
	}
	origin := strings.TrimRight(strings.TrimPrefix(lines[w], "Worktree: "), ".…")
	if !strings.HasPrefix(linked.Main.Root, origin) || len(origin) == 0 {
		t.Errorf("the line names %q, want the work tree of origin %q", origin, linked.Main.Root)
	}
}

func TestThePopConfirmationMakesEveryTextDrawableAndFitsEightyColumns(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	evil := "evil \x1b]0;pwned\x07\u202e message"
	sha := pushEntries(t, r, evil)[0]
	if err := stashmem.AddOwned(commonDirOf(r), stashmem.Entry{
		SHA:      sha,
		Branch:   "feat\x1b]0;pwned\x07\u202ex\ny" + strings.Repeat("b", 300),
		Worktree: "/w/\x1b]0;pwned\x07\u202e" + strings.Repeat("w", 300),
	}); err != nil {
		t.Fatal(err)
	}
	f := openStash(t, r).resize(80, 24).askPop(sha)

	raw := f.m.Render()
	for _, bad := range []string{"\x1b]0;", "\x07", "\u202e"} {
		if strings.Contains(raw, bad) {
			t.Errorf("the frame holds %q", bad)
		}
	}
	if lines := confirmLines(raw); !slices.Contains(lines, "SHA: "+sha) {
		t.Errorf("the full SHA is not on a line of its own:\n%s", strings.Join(lines, "\n"))
	}
	assertFrameFilled(t, raw, 80, len(strings.Split(raw, "\n")))
}

// Cancel has the focus: enter right away, esc and space never apply.
func TestThePopConfirmationDefaultsToCancel(t *testing.T) {
	for name, keys := range map[string][]string{"enter": {"enter"}, "esc": {"esc"}, "space then enter": {keymap.Space, "enter"}} {
		t.Run(name, func(t *testing.T) {
			w := newPopWorld(t)
			f := openStash(t, w.r)
			spies := countStash(t)
			before := memoryBytes(t)
			f.askPop(w.sha).key(keys...)

			if f.m.InEditMode() || popModalOpen(f.m) {
				t.Error("the confirmation is still open")
			}
			if f.started() || len(writeSpecs(spies)) != 0 {
				t.Errorf("something was written: %v", writeSpecs(spies))
			}
			if memoryBytes(t) != before || !slices.Equal(stackOf(w.r), []string{w.sha}) {
				t.Error("the stack or the record changed")
			}
			if got := readFileOf(t, w.r, "a.txt"); got != "base a\n" {
				t.Errorf("a.txt is %q", got)
			}
		})
	}
}

// An answer of a confirmation that was closed does nothing, to the view or to the one opened after it.
func TestAnAnswerOfAClosedPopConfirmationDoesNothing(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r)
	spies := countStash(t)
	f.askPop(w.sha).key("left")
	cmd := f.pressCmd("enter")
	if cmd == nil {
		t.Fatal("Apply answered nothing")
	}
	stale := cmd()
	f.key("esc")
	f.askPop(w.sha)
	f.feedAll(stale)

	if !popModalOpen(f.m) {
		t.Error("a stale answer closed the new confirmation")
	}
	if f.started() || len(writeSpecs(spies)) != 0 {
		t.Errorf("a stale answer wrote: %v", writeSpecs(spies))
	}
	f.key("esc")
	if popModalOpen(f.m) || f.started() {
		t.Error("esc did not only close")
	}
}
