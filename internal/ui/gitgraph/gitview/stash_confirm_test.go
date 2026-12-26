package gitview

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-35 (DEVDESK-924), criterion 1 (the confirmation) and criterion 3 (the frozen list). The contract is in
// stash_confirm_helpers_test.go.

// ── The confirmation opens, and nothing is started before Yes ───────────────────────────────────────────────

func TestNAtTheStashLevelOpensAConfirmationAndStartsNothing(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	before := snapshot(t, r)
	f := askStash(t, r)

	if !f.m.InEditMode() {
		t.Error("the confirmation does not hold the keyboard")
	}
	if text, _ := f.said(); text == reasonNotYet.Text {
		t.Errorf("the footer says %q: the confirmation is delivered", text)
	}
	noStartYet(t, f, spies, r, before)
	// the header is the one of a modal: its keys, not the level's (Rule 130: a mode replaces the list)
	keys := testutil.ShortcutKeys(f.m.GetShortcuts())
	if slices.Contains(keys, keymap.New) || !slices.Contains(keys, "esc") || !slices.Contains(keys, "enter") {
		t.Errorf("the header while the confirmation is open lists %v", keys)
	}
}

// The first line says how many files and how many of them are untracked: distinct paths, the grammar of the repository.
func TestTheConfirmationSaysHowManyFilesAndHowManyAreUntracked(t *testing.T) {
	for _, c := range []struct {
		name                        string
		staged, modified, untracked int
		files, untrackedInSentence  int
	}{
		{"one modified file", 0, 1, 0, 1, 0},
		{"one untracked file", 0, 0, 1, 1, 1},
		{"two staged files", 2, 0, 0, 2, 0},
		{"many of the three kinds", 3, 4, 5, 12, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := askStash(t, stashWorld(t, c.staged, c.modified, c.untracked))
			lines := confirmLines(f.m.Render())
			if len(lines) < 2 {
				t.Fatalf("the confirmation has %d lines:\n%s", len(lines), f.screen())
			}
			if want := stashSentence(c.files, c.untrackedInSentence); lines[0] != want {
				t.Errorf("first line %q, want %q", lines[0], want)
			}
			if lines[1] != ignoredSentence {
				t.Errorf("second line %q, want %q", lines[1], ignoredSentence)
			}
			if got := len(fileLinesOf(t, f.m.Render())); got != c.files {
				t.Errorf("the list has %d lines, want one per file (%d)", got, c.files)
			}
		})
	}
}

// In a repository that has an ignored file, the confirmation says the ignored files are not included, lists none of them and
// does not count one.
func TestTheConfirmationSaysIgnoredFilesAreNotIncludedAndNeitherListsNorCountsThem(t *testing.T) {
	r := stashable(t)
	if got := r.Git("status", "--porcelain", "--ignored", "--", "debug.log"); !strings.HasPrefix(strings.TrimSpace(got), "!!") {
		t.Fatalf("debug.log is not an ignored file of the world of the test: %q", got)
	}
	f := askStash(t, r)
	frame := f.m.Render()
	if !strings.Contains(stripANSI(frame), "Ignored files are not included.") {
		t.Errorf("the confirmation does not say the ignored files are not included:\n%s", stripANSI(frame))
	}
	lines := confirmLines(frame)
	if len(lines) < 2 || lines[0] != stashSentence(3, 1) || lines[1] != ignoredSentence {
		t.Errorf("the first two lines are %q, want %q and %q", lines[:min(2, len(lines))], stashSentence(3, 1), ignoredSentence)
	}
	files := fileLinesOf(t, frame)
	if len(files) != 3 {
		t.Errorf("the list has %d lines, want 3 (the ignored file is not counted):\n%s", len(files), strings.Join(files, "\n"))
	}
	if _, ok := lineOf(files, "debug.log"); ok {
		t.Errorf("the ignored file is in the list:\n%s", strings.Join(files, "\n"))
	}
}

// A file that is staged and changed again is two rows of the Changes level and one file of the stash.
func TestAFileBothStagedAndModifiedIsCountedOnce(t *testing.T) {
	r := stashBase(t)
	r.WriteFile("b.txt", "staged\n")
	literalAdd(t, r, "b.txt")
	r.WriteFile("b.txt", "staged, then changed\n")
	r.WriteFile("a.txt", "changed a\n")
	r.WriteFile("u.txt", "untracked\n")
	r.WriteFile("v.txt", "untracked\n")
	f := onStash(t, r)
	if rows := changeFiles(f.m); len(rows) != 5 {
		t.Fatalf("the Changes level lists %d rows, want 5 (b.txt twice): the world of the test is wrong", len(rows))
	}
	openStashConfirm(t, f)
	lines := confirmLines(f.m.Render())
	if want := stashSentence(4, 2); lines[0] != want {
		t.Errorf("first line %q, want %q", lines[0], want)
	}
	files := fileLinesOf(t, f.m.Render())
	if n := len(slices.DeleteFunc(slices.Clone(files), func(l string) bool { return !strings.HasSuffix(l, "b.txt") })); n != 1 {
		t.Errorf("b.txt is on %d lines of the list, want 1:\n%s", n, strings.Join(files, "\n"))
	}
}

// The footer after the stash counts the same way as the confirmation did.
func TestTheFooterAfterAStashCountsDistinctFilesLikeTheConfirmation(t *testing.T) {
	r := stashBase(t)
	r.WriteFile("b.txt", "staged\n")
	literalAdd(t, r, "b.txt")
	r.WriteFile("b.txt", "staged, then changed\n")
	r.WriteFile("a.txt", "changed a\n")
	r.WriteFile("u.txt", "untracked\n")
	r.WriteFile("v.txt", "untracked\n")
	f := askStash(t, r).yes()
	if !f.started() {
		text, level := f.said()
		t.Fatalf("Yes started no write (footer %q at %v)", text, level)
	}
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if want := gitgraph.StashedSentence(4, short7(stackHead(r))); f.g.footer != want || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, want)
	}
}

// Every file is on a line of its own with a short marker that tells the three kinds apart; the ignored one is not there.
func TestTheConfirmationListsEveryFileWithAMarkerOfItsKind(t *testing.T) {
	f := askStash(t, stashable(t))
	frame := f.m.Render()
	files := fileLinesOf(t, frame)
	if len(files) != 3 {
		t.Fatalf("the list has %d lines, want 3:\n%s", len(files), stripANSI(frame))
	}
	markers := map[string]string{}
	for _, path := range []string{"b.txt", "a.txt", "u.txt"} {
		line, ok := lineOf(files, path)
		if !ok {
			t.Fatalf("no line for %s:\n%s", path, strings.Join(files, "\n"))
		}
		m := markerOf(line, path)
		if m == "" || ansi.StringWidth(m) > 3 {
			t.Errorf("the marker of %s is %q: want a short, non-empty one", path, m)
		}
		markers[path] = m
	}
	if markers["b.txt"] == markers["a.txt"] || markers["b.txt"] == markers["u.txt"] || markers["a.txt"] == markers["u.txt"] {
		t.Errorf("staged, modified and untracked share a marker: %v", markers)
	}
	if strings.Contains(stripANSI(frame), "debug.log") {
		t.Error("the ignored file is listed")
	}
	if slices.ContainsFunc(confirmLines(frame), moreLine) {
		t.Error("a list that fits says there are more files")
	}
}

// ── The list is capped and scrolls ──────────────────────────────────────────────────────────────────────────

func TestTheListIsCappedAtTwentyLinesAndScrollsWithoutTouchingWhatIsUnderneath(t *testing.T) {
	for _, c := range []struct{ name, down, up string }{{"arrows", "down", "up"}, {"pages", "pgdown", "pgup"}} {
		t.Run(c.name, func(t *testing.T) {
			r := stashBase(t)
			// two entries of the Stash level, so that a key that reached its table would move its cursor
			for _, e := range []string{"e1.txt", "e2.txt"} {
				r.WriteFile(e, "earlier\n")
				r.Git("stash", "push", "-u", "-m", "another tool "+e)
			}
			for i := 1; i <= 45; i++ {
				r.WriteFile(fmt.Sprintf("u%02d.txt", i), "untracked\n")
			}
			spies := countStash(t)
			before := snapshot(t, r)
			f := onStash(t, r).resize(120, 50)
			cursor := f.m.stashes.Cursor()
			stack := stackOf(r) // the two entries of the other tool: scrolling must leave them alone and add none
			openStashConfirm(t, f)

			first := visibleNames(t, f)
			if len(first) < 1 || len(first) > 20 {
				t.Fatalf("the first frame lists %d files, want at most 20 (and some):\n%s", len(first), f.screen())
			}
			if want := fmt.Sprintf("+%d more", 45-len(first)); !strings.Contains(stripANSI(f.m.Render()), want) {
				t.Errorf("the frame does not say %q:\n%s", want, stripANSI(f.m.Render()))
			}
			seen := map[string]bool{}
			for _, n := range first {
				seen[n] = true
			}
			for range 60 {
				f.key(c.down)
				if got := visibleNames(t, f); len(got) > 20 {
					t.Fatalf("a frame lists %d files, more than the cap", len(got))
				}
				for _, n := range visibleNames(t, f) {
					seen[n] = true
				}
				if lines := confirmLines(f.m.Render()); lines[0] != stashSentence(45, 45) || buttonsAt(lines) < 0 {
					t.Fatalf("scrolling lost the sentence or the buttons:\n%s", f.screen())
				}
			}
			if len(seen) != 45 {
				t.Errorf("scrolling down showed %d of the 45 files", len(seen))
			}
			for range 60 {
				f.key(c.up)
			}
			if got := visibleNames(t, f); !slices.Equal(got, first) {
				t.Errorf("scrolling back up shows %v, want the first frame %v", got, first)
			}
			if f.m.stashConfirm == nil || f.m.stashes.Cursor() != cursor {
				t.Errorf("the confirmation is open %v, the cursor of the level moved from %d to %d", f.m.stashConfirm != nil, cursor, f.m.stashes.Cursor())
			}
			// the arrows did not move the focus to Yes: enter is still No
			f.key("enter")
			if f.m.stashConfirm != nil {
				t.Error("enter after the scrolling did not answer No")
			}
			noStartYetOn(t, f, spies, r, before, stack)
		})
	}
}

// ── No, esc and the keys that answer nothing ────────────────────────────────────────────────────────────────

func TestNoAndEscCloseTheConfirmationAndStartNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string
	}{
		{"esc", []string{"esc"}},
		{"enter, No having the focus", []string{"enter"}},
		{"back on No", []string{"left", "right", "enter"}},
		{"space moves nothing", []string{keymap.Space, "enter"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := stashable(t)
			spies := countStash(t)
			before := snapshot(t, r)
			f := askStash(t, r)
			f.key(c.keys...)
			if f.m.stashConfirm != nil {
				t.Errorf("the confirmation is still open after %v", c.keys)
			}
			noStartYet(t, f, spies, r, before)
			// asked again, it is the same confirmation with the same default
			openStashConfirm(t, f).key("enter")
			if f.m.stashConfirm != nil {
				t.Error("the second confirmation did not default to No")
			}
			noStartYet(t, f, spies, r, before)
		})
	}
}

// Space never answers a confirmation (Rule 135); a key of the level does not act while it is open.
func TestTheConfirmationHoldsTheKeyboard(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	before := snapshot(t, r)
	f := askStash(t, r)
	for _, k := range []string{keymap.Space, "tab", "shift+tab", keymap.Delete, keymap.Prune, keymap.Fetch, keymap.Publish, "ctrl+r", "/"} {
		f.key(k)
		if f.m.stashConfirm == nil || f.m.Level() != keymap.GitStash || f.started() {
			t.Fatalf("%q answered or left the confirmation (open %v, level %s, started %v)", k, f.m.stashConfirm != nil, f.m.Level(), f.started())
		}
	}
	noStartYet(t, f, spies, r, before)
}

// An answer that comes from a confirmation that is not the open one does nothing.
func TestAStaleAnswerOfTheStashConfirmationDoesNothing(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	before := snapshot(t, r)
	f := askStash(t, r)
	// Yes is pressed on the first confirmation and its answer is held back
	var cmd tea.Cmd
	f.m, _ = press(t, f.m, "left")
	f.m, cmd = press(t, f.m, "enter")
	stale := leafMsgs(cmd)
	if len(stale) == 0 {
		t.Fatal("enter on Yes answered nothing")
	}
	f.key("esc")
	openStashConfirm(t, f)
	f.feedAll(stale...)
	if f.m.stashConfirm == nil {
		t.Error("the answer of the first confirmation closed the second")
	}
	noStartYet(t, f, spies, r, before)
}

// ── Yes ─────────────────────────────────────────────────────────────────────────────────────────────────────

func TestYesStartsTheStashOnTheListThatWasShown(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	f := askStash(t, r).yes()
	if f.m.stashConfirm != nil {
		t.Error("the confirmation is still open after Yes")
	}
	if !f.started() {
		text, level := f.said()
		t.Fatalf("Yes started no write (footer %q at %v)", text, level)
	}
	res := f.result()
	if res.Outcome != OutcomeDone || res.Op != keymap.ActStash {
		t.Fatalf("outcome %v (refusal %+v), footer %q", res.Outcome, res.Refusal, f.g.footer)
	}
	// the three starts of the story, and no more: the read of the status for the check is the view's, not stashRun's
	if specs := spies.all(); len(specs) != 3 {
		t.Fatalf("git was started %d times through the stash seam, want 3: %+v", len(specs), specs)
	}
	sha := stackHead(r)
	if want := gitgraph.StashedSentence(3, short7(sha)); f.g.footer != want || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, want)
	}
	if rows := changeFiles(f.m); len(rows) != 0 {
		t.Errorf("the Changes level still lists %d files", len(rows))
	}
	if want := []stashmem.Entry{{SHA: sha, Branch: "main", Worktree: r.Root}}; !slices.Equal(ownedOf(t, r), want) {
		t.Errorf("the memory holds %+v, want %+v", ownedOf(t, r), want)
	}
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" {
		t.Errorf("the entry holds %v as untracked files, want u.txt", got)
	}
}

// Once git has started the stash cannot be stopped, as the help says: esc says so and the write goes on to its end.
func TestEscAfterYesSaysTheStashCannotBeStoppedAndItGoesOn(t *testing.T) {
	r := stashable(t)
	f := askStash(t, r).yes()
	if !f.started() {
		t.Fatal("Yes started no write")
	}
	f.key("esc")
	if text, level := f.said(); text != "Stashing can't be interrupted once started" || level != components.LevelWarning {
		t.Errorf("footer %q at %v after esc", text, level)
	}
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Errorf("outcome %v: esc stopped the stash", res.Outcome)
	}
	if got := stackOf(r); len(got) != 1 {
		t.Errorf("the stack holds %v, want the entry", got)
	}
}

// The help and the keys of the level say what the confirmation does.
func TestTheHelpAndTheKeyTableAgreeWithTheConfirmation(t *testing.T) {
	m := stashLevel(t, stashable(t))
	var n string
	for _, b := range m.GetHelpContent().KeyBindings {
		if b.Key == keymap.New {
			n = b.Description
		}
	}
	if !strings.Contains(n, "confirmation") || !strings.Contains(n, "untracked") {
		t.Errorf("the key table says %q for N at the Stash level", n)
	}
	body := stashHelpBody(t, m)
	f := askStash(t, stashable(t))
	// what the help promises of the confirmation is what the confirmation shows
	frame := stripANSI(f.m.Render())
	for _, want := range []string{"untracked", "Ignored files are not included", "u.txt", "a.txt", "b.txt"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the confirmation does not show %q:\n%s", want, frame)
		}
	}
	if !strings.Contains(body, "confirmation that lists them") {
		t.Errorf("the help does not say the confirmation lists the files:\n%s", body)
	}
}

// ── The list is frozen when the confirmation opens ──────────────────────────────────────────────────────────

// The repository changed under the confirmation, in a way the view has not read: the paths or the kind of one of them
// are not those that were shown, so Yes starts nothing, and the files are where they were.
func TestYesStartsNothingWhenTheRepositoryChangedSinceTheConfirmationOpened(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, r *gitrepo.Repo)
	}{
		{"a file appeared", func(t *testing.T, r *gitrepo.Repo) {
			r.WriteFile("late.txt", "appeared while the confirmation was open\n")
		}},
		{"a file went", func(t *testing.T, r *gitrepo.Repo) {
			if err := os.Remove(r.Path("u.txt")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a staged file was unstaged", func(t *testing.T, r *gitrepo.Repo) {
			r.Git("restore", "--staged", "--", "b.txt")
		}},
		{"a changed file was staged", func(t *testing.T, r *gitrepo.Repo) {
			r.Git("add", "--", "a.txt")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := stashable(t)
			spies := countStash(t)
			f := askStash(t, r)
			c.change(t, r)
			after := snapshot(t, r)

			f.yes()
			text, level, res := outcomeOf(f)
			if res != nil && (res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged) {
				t.Errorf("outcome %v, refusal %+v, want a refusal of the registry: repository-changed", res.Outcome, res.Refusal)
			}
			if text != gitgraph.ReasonRepositoryChanged.Text || level != components.LevelWarning {
				t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonRepositoryChanged.Text)
			}
			if f.m.stashConfirm != nil {
				t.Error("the confirmation is still open")
			}
			noStartYet(t, f, spies, r, after)
		})
	}
}

// The display moved under the confirmation (a read of the status landed): the list the user was shown is not the display any
// more, and Yes says so without a process.
func TestYesStartsNothingWhenTheDisplayChangedSinceTheConfirmationOpened(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	f := askStash(t, r)
	r.WriteFile("late.txt", "appeared\n")
	after := snapshot(t, r)
	f.feedAll(StatusReadMsg{gen: f.m.gen, Status: readStatus(t, r)})
	if f.m.stashConfirm == nil {
		t.Fatal("a read of the status closed the confirmation: Yes has nothing to answer")
	}

	f.yes()
	text, level := f.said()
	if text != gitgraph.ReasonRepositoryChanged.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonRepositoryChanged.Text)
	}
	if f.m.stashConfirm != nil {
		t.Error("the confirmation is still open")
	}
	noStartYet(t, f, spies, r, after)
}

// The tree became clean while the confirmation was open: Yes says there is nothing to stash, whether the view had read the
// clean tree already or finds it when it re-reads the status for Yes.
func TestYesSaysNothingToStashWhenTheTreeBecameClean(t *testing.T) {
	for _, c := range []struct {
		name string
		read bool
	}{{"the display had read it", true}, {"found when Yes re-reads", false}} {
		t.Run(c.name, func(t *testing.T) {
			r := stashable(t)
			spies := countStash(t)
			f := askStash(t, r)
			r.Git("reset", "--hard", "-q")
			r.Git("clean", "-fdq")
			after := snapshot(t, r)
			if c.read {
				f.feedAll(StatusReadMsg{gen: f.m.gen, Status: readStatus(t, r)})
				if f.m.stashConfirm == nil {
					t.Fatal("a read of the status closed the confirmation: Yes has nothing to answer")
				}
			}

			f.yes()
			text, level, res := outcomeOf(f)
			if text != gitgraph.ReasonNothingToStash.Text || level != components.LevelWarning {
				t.Errorf("footer %q at %v (result %+v), want %q at Warn", text, level, res, gitgraph.ReasonNothingToStash.Text)
			}
			if f.m.stashConfirm != nil {
				t.Error("the confirmation is still open")
			}
			noStartYet(t, f, spies, r, after)
		})
	}
}

// Another operation took the repository while the confirmation was open: Yes says so with the registry's sentence.
func TestYesIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	before := snapshot(t, r)
	f := askStash(t, r)
	f.m, _ = f.g.holder(f.m, jobs.KindSync, r.Root)

	f.yes()
	if text, level := f.said(); text != gitgraph.ReasonOperationRunning.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonOperationRunning.Text)
	}
	if f.started() || spies.count() != 0 || snapshot(t, r) != before {
		t.Errorf("started %v, %d start(s) of git", f.started(), spies.count())
	}
}

// ── N greyed: no confirmation, the reason it had ────────────────────────────────────────────────────────────

func TestNOpensNoConfirmationWhereItIsGreyed(t *testing.T) {
	for name, c := range map[string]struct {
		build func(t *testing.T) *flow
		want  string
	}{
		"nothing to stash": {func(t *testing.T) *flow { return onStash(t, stashBase(t)) }, "Nothing to stash"},
		"another operation": {func(t *testing.T) *flow {
			r := stashable(t)
			f := onStash(t, r)
			f.m, _ = f.g.holder(f.m, jobs.KindSync, r.Root)
			return f
		}, gitgraph.ReasonOperationRunning.Text},
	} {
		t.Run(name, func(t *testing.T) {
			f := c.build(t)
			spies := countStash(t)
			f.key(keymap.New)
			if text, level := f.said(); f.m.stashConfirm != nil || f.m.InEditMode() || text != c.want || level != components.LevelWarning {
				t.Errorf("confirmation open %v, footer %q at %v, want none and %q at Warn", f.m.stashConfirm != nil, text, level, c.want)
			}
			if f.started() || spies.count() != 0 {
				t.Error("something started")
			}
		})
	}
}

// ── The frame ───────────────────────────────────────────────────────────────────────────────────────────────

var hostileNames = []string{
	"esc\x1b[31mred\x1b[0m.txt",
	"clear\x1b[2Jscreen\x1b]0;pwned\x07.txt",
	"bidi\u202eevil.txt",
	"new\nline.txt",
	"tab\there.txt",
	"wide漢字漢字漢字.txt",
	"bad\xff\xfeutf8.txt",
	"long_" + strings.Repeat("x", 200) + ".txt",
}

// A name that comes from the repository is text, never a command: every path goes through components.Printable, a name with a
// line feed stays on its line, and nothing a terminal would act on survives.
func TestHostileFileNamesAreDrawnAsPlainTextInTheConfirmation(t *testing.T) {
	r := stashBase(t)
	var hostile []string
	for _, n := range hostileNames {
		// a name the file system refuses (not UTF-8 on APFS) is dropped; the others are still checked (DEVDESK-1057)
		if r.TryWriteFile(n, "hostile\n") {
			hostile = append(hostile, n)
		}
	}
	f := askStash(t, r)
	for _, size := range [][2]int{{100, 30}, {60, 20}} {
		f.resize(size[0], size[1])
		raw := f.m.Render()
		plain := stripANSI(raw)
		lines := confirmLines(raw)
		if want := stashSentence(len(hostile), len(hostile)); lines[0] != want {
			t.Errorf("%dx%d: first line %q, want %q", size[0], size[1], lines[0], want)
		}
		files := fileLinesOf(t, raw)
		for _, n := range hostile {
			drawn := components.Printable(n)
			if strings.HasPrefix(n, "long_") {
				drawn = drawn[:12]
			}
			if size[1] >= 30 && !slices.ContainsFunc(files, func(l string) bool { return strings.Contains(l, drawn) }) {
				t.Errorf("%dx%d: no line shows %q:\n%s", size[0], size[1], drawn, strings.Join(files, "\n"))
			}
		}
		if size[1] >= 30 {
			if n := len(slices.DeleteFunc(slices.Clone(files), func(l string) bool { return !strings.Contains(l, "new?line.txt") })); n != 1 {
				t.Errorf("the name with a line feed is on %d lines, want 1", n)
			}
			if slices.ContainsFunc(files, func(l string) bool { return strings.HasSuffix(l, "line.txt") && !strings.Contains(l, "new?line.txt") }) {
				t.Error("the line feed of a name started a line of its own")
			}
		}
		if !utf8.ValidString(raw) {
			t.Errorf("%dx%d: the frame is not valid UTF-8", size[0], size[1])
		}
		for _, bad := range []string{"\x1b[2J", "\x1b]", "\x07", "pwned", "\u202e"} {
			if strings.Contains(raw, bad) || strings.Contains(plain, bad) {
				t.Errorf("%dx%d: the frame carries %q from a file name", size[0], size[1], bad)
			}
		}
		for _, r := range plain {
			if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
				t.Errorf("%dx%d: the frame has the character %U", size[0], size[1], r)
				break
			}
		}
		for _, l := range strings.Split(plain, "\n") {
			if w := ansi.StringWidth(l); w > size[0] {
				t.Errorf("%dx%d: a line is %d cells wide: %q", size[0], size[1], w, l)
			}
		}
	}
}

// The confirmation fills its whole frame, at every size down to a narrow terminal, and is never wider than it.
func TestTheConfirmationPaintsItsWholeFrameAtEverySize(t *testing.T) {
	r := stashWorld(t, 2, 2, 30)
	r.WriteFile("wide漢字漢字.txt", "wide\n")
	r.WriteFile("long_"+strings.Repeat("y", 200)+".txt", "long\n")
	f := askStash(t, r)
	files := 2 + 2 + 30 + 2
	for _, size := range [][2]int{{120, 40}, {100, 30}, {80, 24}, {60, 20}, {50, 16}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			f.resize(size[0], size[1])
			frame := f.m.Render()
			assertFrameFilled(t, frame, f.m.width, f.m.height)
			for _, l := range strings.Split(stripANSI(frame), "\n") {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("a line is %d cells wide, the terminal %d: %q", w, size[0], l)
				}
			}
			lines := confirmLines(frame)
			if len(lines) < 3 || lines[0] != stashSentence(files, 32) || lines[1] != ignoredSentence || buttonsAt(lines) < 0 {
				t.Errorf("the sentence, the ignored line or the buttons are lost:\n%s", stripANSI(frame))
			}
			if got := len(fileLinesOf(t, frame)); got < 1 || got > 20 {
				t.Errorf("the list shows %d files, want between 1 and 20", got)
			}
		})
	}
}
