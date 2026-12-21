package gitview

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-28: `N` opens the form that creates a branch (levels Graph and Branches), and the form is the confirmation.
// These tests hold the opening, the keyboard, the validation and the check of the name by git; what the creation
// does is branch_create_test.go and branch_switch_test.go.

// twoCommits is a repository with two more commits than the harness gives, named so that a row is found by its
// subject: the first is the older.
func twoCommits(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := newRepo(t)
	r.CommitFile("alpha.txt", "alpha\n", "add alpha")
	r.CommitFile("beta.txt", "beta\n", "add beta")
	return r
}

func fullHash(r *gitrepo.Repo, rev string) string { return strings.TrimSpace(r.Git("rev-parse", rev)) }

// ── Where the branch starts ─────────────────────────────────────────────────────────────────────────────────

func TestNOnTheGraphStartsAtTheSelectedCommit(t *testing.T) {
	r := twoCommits(t)
	want := fullHash(r, "HEAD~1")
	m := graphRow(t, openedWritable(t, r.Root), "add alpha")

	f := opensTheForm(t, m)
	if got := f.m.branchForm.startRef; got != want {
		t.Fatalf("the branch starts at %s, want the selected commit %s", got, want)
	}
	screen := f.screen()
	if line := "at " + shortOfHash(want) + " add alpha"; !strings.Contains(screen, line) {
		t.Errorf("the form does not say where the branch starts (%q):\n%s", line, screen)
	}
	if strings.Contains(screen, "(HEAD)") {
		t.Errorf("a commit that is not HEAD is said to be HEAD:\n%s", screen)
	}
	// nothing was read or started to open it, and nothing was said
	if f.started() || f.m.Running() {
		t.Error("opening the form started a write")
	}
}

// With the filter on, the commit is the one the filter lets through under the cursor, not the first of the table.
func TestNOnTheGraphWithTheFilterOnStartsAtTheCommitUnderTheCursor(t *testing.T) {
	r := twoCommits(t)
	want := fullHash(r, "HEAD~1")
	m := openedWritable(t, r.Root)
	f := newFlow(t, m)
	f.key("/")
	f.typ("alpha")
	f.key("enter") // the search is confirmed: the keyboard is the table's again
	if f.m.InEditMode() {
		t.Fatal("the filter still holds the keyboard")
	}
	f.key("N")
	if f.m.branchForm == nil || f.m.branchForm.startRef != want {
		t.Fatalf("form %v, want one that starts at %s", f.m.branchForm != nil, want)
	}
}

// The commit whose files are listed is the commit the branch starts at, whatever row of the list the cursor is on.
func TestNWhileTheFilesOfACommitAreListedStartsAtThatCommit(t *testing.T) {
	r := twoCommits(t)
	want := fullHash(r, "HEAD~1")
	m := listed(t, graphRow(t, openedWritable(t, r.Root), "add alpha"))
	if !m.onFiles() {
		t.Fatal("the files are not listed")
	}
	f := opensTheForm(t, m)
	if got := f.m.branchForm.startRef; got != want {
		t.Errorf("the branch starts at %s, want the commit listed, %s", got, want)
	}
	// esc closes the form and leaves the list as it was: one step back, not two
	f.key("esc")
	if f.m.branchForm != nil || !f.m.onFiles() {
		t.Errorf("after esc: form open %v, files listed %v", f.m.branchForm != nil, f.m.onFiles())
	}
}

func TestNOnBranchesStartsAtHead(t *testing.T) {
	r := twoCommits(t)
	r.Git("branch", "spare", "HEAD~2")
	m := onBranches(t, openedWritable(t, r.Root), "spare") // the cursor is on another branch: it plays no part

	f := opensTheForm(t, m)
	if got, want := f.m.branchForm.startRef, r.Head(); got != want {
		t.Fatalf("the branch starts at %s, want HEAD %s", got, want)
	}
	screen := f.screen()
	if line := "at " + shortOfHash(r.Head()) + " add beta"; !strings.Contains(screen, line) || !strings.Contains(screen, "(HEAD)") {
		t.Errorf("the form does not say the branch starts at HEAD:\n%s", screen)
	}
}

func TestNOnBranchesFromADetachedHeadStartsAtTheCommitHeadIsOn(t *testing.T) {
	r := twoCommits(t)
	r.Git("checkout", "-q", "--detach", "HEAD~1")
	f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
	if got, want := f.m.branchForm.startRef, r.Head(); got != want {
		t.Errorf("the branch starts at %s, want the detached commit %s", got, want)
	}
}

// The name of a subject is a repository's own text: it is drawn as plain text.
func TestTheLineOfTheStartDrawsTheSubjectAsPlainText(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("evil.txt", "x\n", "evil \x1b[31mred\x1b[0m subject")
	f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
	if strings.Contains(f.m.Render(), "\x1b[31m") {
		t.Error("an escape sequence of a subject reached the screen")
	}
}

// N at Stash is the stash's since GG-35: lit on a tree with changes, a press opens the confirmation of the stash (not a
// branch form) and starts nothing before its Yes. N at Changes is the commit of GG-32 (commit_form_test.go).
func TestNAtTheStashLevelOpensTheStashConfirmationNotTheBranchForm(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("new.txt", "x\n")
	for _, l := range []keymap.GitLevel{keymap.GitStash} {
		t.Run(string(l), func(t *testing.T) {
			m := onLevel(t, openedWritable(t, r.Root), l)
			if got := m.availability().New.Reason; got != "" {
				t.Fatalf("N at %s is greyed with %q, want it lit: the tree has a file to stash", l, got)
			}
			f := newFlow(t, m)
			f.key("N")
			text, level := f.said()
			if f.m.branchForm != nil || f.m.stashConfirm == nil || f.started() || text == reasonNotYet.Text {
				t.Errorf("N at %s: form %v, confirmation %v, started %v, footer %q at %v", l, f.m.branchForm != nil, f.m.stashConfirm != nil, f.started(), text, level)
			}
		})
	}
}

// ── What greys the key, and what it says ────────────────────────────────────────────────────────────────────

func TestNIsGreyedOnARepositoryWithNoCommit(t *testing.T) {
	for name, build := range map[string]func(*testing.T) *gitrepo.Repo{
		"unborn": func(t *testing.T) *gitrepo.Repo { return gitrepo.Unborn(t) },
		"empty":  func(t *testing.T) *gitrepo.Repo { return gitrepo.Empty(t) },
	} {
		for _, l := range []keymap.GitLevel{keymap.GitGraph, keymap.GitBranches} {
			t.Run(name+"/"+string(l), func(t *testing.T) {
				m := onLevel(t, openedWritable(t, build(t).Root), l)
				if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
					t.Fatal("N is lit on a repository with no commit")
				}
				f := newFlow(t, m)
				f.key("N")
				text, level := f.said()
				if f.m.branchForm != nil || text != gitgraph.ReasonNoCommit.Text || level != components.LevelWarning {
					t.Errorf("form %v, footer %q at %v, want %q at Warn", f.m.branchForm != nil, text, level, gitgraph.ReasonNoCommit.Text)
				}
			})
		}
	}
}

func TestNIsGreyedOnTheGraphWhenNoCommitIsSelected(t *testing.T) {
	m := openedWritable(t, newRepo(t).Root)
	f := newFlow(t, m)
	f.key("/")
	f.typ("no commit has this subject")
	f.key("enter")
	if rows := len(f.m.graph.Visible()); rows != 0 {
		t.Fatalf("the filter left %d rows", rows)
	}
	if !testutil.ShortcutDisabled(f.m.GetShortcuts(), keymap.New) {
		t.Fatal("N is lit with no commit to start at")
	}
	f.key("N")
	text, level := f.said()
	if f.m.branchForm != nil || text == "" || level != components.LevelWarning {
		t.Errorf("form %v, footer %q at %v: a refusal is said, at Warn", f.m.branchForm != nil, text, level)
	}
}

func TestNIsGreyedWhereGitWritesAreNot(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	m.reads.platform = func() (string, wslenv.Kind) { return "darwin", wslenv.KindNone }
	m = drive(t, m, m.Init())
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
		t.Fatal("N is lit where Git writes are not available")
	}
	f := newFlow(t, m)
	f.key("N")
	if text, level := f.said(); f.m.branchForm != nil || text != gitgraph.ReasonWritesNeedLinux.Text || level != components.LevelWarning {
		t.Errorf("form %v, footer %q at %v", f.m.branchForm != nil, text, level)
	}
}

// Another run that holds the repository (a sync of `ws`, another write) refuses the key with the registry's
// sentence, and no form opens over an operation that is going to change what the form is about.
func TestNIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)
	f := &flow{t: t, g: g, m: m}
	f.key("N")
	text, level := f.said()
	if f.m.branchForm != nil || f.started() || text != gitgraph.ReasonOperationRunning.Text || level != components.LevelWarning {
		t.Errorf("form %v, footer %q at %v, want %q at Warn", f.m.branchForm != nil, text, level, gitgraph.ReasonOperationRunning.Text)
	}
}

// ── The keyboard ────────────────────────────────────────────────────────────────────────────────────────────

func TestTheFormHoldsTheKeyboard(t *testing.T) {
	r := newRepo(t)
	f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
	if !f.m.InEditMode() {
		t.Fatal("the open form does not hold the keyboard: a letter would be a key")
	}
	level := f.m.Level()
	// every one of these is text in the field: none is the quit of the router, a help, an action of the table
	f.typHeld("q?:DFZN/")
	f.held = nil
	if f.m.branchForm == nil || f.m.Level() != level || f.started() {
		t.Fatalf("a letter acted as a key: form open %v, level %s, started %v", f.m.branchForm != nil, f.m.Level(), f.started())
	}
	if !strings.Contains(f.screen(), "q?:DFZN/") {
		t.Errorf("what was typed is not in the field:\n%s", f.screen())
	}
	// tab and shift+tab do nothing: no level change, no move of the focus, the text is kept
	before := f.screen()
	f.key("tab")
	f.key("shift+tab")
	if f.m.Level() != level || f.m.branchForm == nil || f.screen() != before {
		t.Errorf("tab acted: level %s, form %v", f.m.Level(), f.m.branchForm != nil)
	}
}

// esc cancels from the field and from every button, launches nothing and leaves the view where it was.
func TestEscClosesTheFormAndLaunchesNothing(t *testing.T) {
	for name, keys := range map[string][]string{"the field": nil, "Create": {"down"}, "Create and switch": {"down", "right"}, "Cancel": {"down", "right", "right"}} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
			f.typ("feat")
			f.key(keys...)
			msgs := leafMsgs(f.pressCmd("esc"))
			if f.m.branchForm != nil || f.started() || f.m.Running() {
				t.Fatalf("form open %v, started %v", f.m.branchForm != nil, f.started())
			}
			if hasLeave(msgs) {
				t.Error("esc left the view: it closes the form first")
			}
			if branchExists(r, "feat") || f.m.Level() != keymap.GitBranches {
				t.Error("a branch was made, or the level changed")
			}
			if len(f.g.reg.Snapshot()) != 0 {
				t.Error("a run was registered")
			}
		})
	}
	t.Run("a second esc leaves the view as before", func(t *testing.T) {
		f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		f.key("esc")
		if !hasLeave(leafMsgs(f.pressCmd("esc"))) {
			t.Error("esc with no form open did not leave the view")
		}
	})
}

// ── The header of the form ──────────────────────────────────────────────────────────────────────────────────

func TestTheHeaderOfTheForm(t *testing.T) {
	f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
	f.typ("feat")
	keysOfTheField := testutil.ShortcutKeys(f.m.GetShortcuts())
	for _, k := range []string{"enter", "esc", "←→"} {
		if !testutil.HasShortcut(f.m.GetShortcuts(), k) {
			t.Errorf("the header lacks %q: %v", k, keysOfTheField)
		}
	}
	// the keys of the table are not the form's: they are text here, and nothing of the level is offered
	for _, k := range []string{"tab", keymap.New, keymap.Delete, keymap.Fetch, keymap.Publish, keymap.Space, "/", "ctrl+r", "?"} {
		if testutil.HasShortcut(f.m.GetShortcuts(), k) {
			t.Errorf("the header of the form lists %q", k)
		}
	}
	// ←→ choose a button: greyed in the field, where they move the cursor
	if !testutil.ShortcutDisabled(f.m.GetShortcuts(), "←→") {
		t.Error("←→ is lit in the field")
	}
	enterOn := map[string]string{"Create": "down", "Create and switch": "right", "Cancel": "right"}
	for _, want := range []string{"Create", "Create and switch", "Cancel"} {
		f.key(enterOn[want])
		sc := f.m.GetShortcuts()
		if got := strings.Join(testutil.ShortcutKeys(sc), " "); got != strings.Join(keysOfTheField, " ") {
			t.Errorf("on %s the header lists %q, want the keys of the field, %q: the set of keys does not change inside a screen", want, got, keysOfTheField)
		}
		if !testutil.ShortcutEnabled(sc, "←→") {
			t.Errorf("←→ is greyed on the button %s", want)
		}
		for _, s := range sc {
			if s.Key == "enter" && s.Description != want {
				t.Errorf("on %s enter says %q", want, s.Description)
			}
			if s.Description == "" || !unicode.IsUpper([]rune(s.Description)[0]) {
				t.Errorf("%q: the description %q does not start with a capital (Rule 137)", s.Key, s.Description)
			}
		}
	}
}

// ── Moving in the form ──────────────────────────────────────────────────────────────────────────────────────

func TestEnterInTheFieldMovesToCreateAndLaunchesNothing(t *testing.T) {
	r := newRepo(t)
	f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
	f.typ("feat")
	f.key("enter")
	if f.started() || branchExists(r, "feat") || f.m.branchForm == nil {
		t.Fatalf("enter in the field started something (started %v)", f.started())
	}
	// the focus is on Create now: the next enter creates
	f.key("enter")
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("enter on Create started nothing (footer %q)", text)
	}
}

func TestTheFocusWalksFromTheFieldToTheButtonsAndBack(t *testing.T) {
	f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
	f.typ("feat")
	f.key("down", "up")
	f.typ("2") // the field has the focus again: the text goes there
	if !strings.Contains(f.screen(), "feat2") {
		t.Errorf("after down and up the typed text did not reach the field:\n%s", f.screen())
	}
	// ← and → move the cursor of the field, they do not leave it
	f.key("left", "left")
	f.typ("X")
	if !strings.Contains(f.screen(), "feaXt2") {
		t.Errorf("← and → left the field or did nothing:\n%s", f.screen())
	}
	if f.m.branchForm == nil {
		t.Fatal("the form closed")
	}
	// on the buttons ← and → choose, and enter on Cancel closes the form with nothing made
	f.key("down", "right", "right")
	f.key("left", "right")
	f.key("enter")
	if f.m.branchForm != nil || f.started() {
		t.Errorf("enter on Cancel: form open %v, started %v", f.m.branchForm != nil, f.started())
	}
}

// No letter answers a button (Rule 135): y, n, c and s are text in the field and nothing on a button.
func TestNoLetterAnswersAButton(t *testing.T) {
	f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
	f.typ("feat")
	f.key("down")
	for _, k := range []string{"y", "n", "c", "s", "space"} {
		f.key(k)
		if f.m.branchForm == nil || f.started() {
			t.Fatalf("%q answered a button (form open %v, started %v)", k, f.m.branchForm != nil, f.started())
		}
	}
}

// ── Validation (Rule 140) ───────────────────────────────────────────────────────────────────────────────────

// A name the local rule refuses is said at once, with the sentence of the rule, at Error, and underlined; Create
// refuses it, starts nothing and keeps the text; git is not asked about it.
func TestAnInvalidNameIsUnderlinedAndStartsNoCommand(t *testing.T) {
	long := strings.Repeat("a", 256)
	names := []string{"a b", "a..b", "a~b", "a^b", "a:b", "a?b", "a*b", "a[b", `a\b`, "a@{b", "x.lock", "a/.hidden", "a//b", "a/", "/a", "end.", "@", "HEAD",
		"refs/heads/x", "FETCH_HEAD", "-x", "--force", "-", "a\u202eb", "a\u200bb", long}
	for _, name := range names {
		t.Run(shorten(name), func(t *testing.T) {
			sentence, problem := gitgraph.BranchNameProblem(name)
			if !problem {
				t.Fatalf("the rule of the view accepts %q", name)
			}
			r := newRepo(t)
			m := branchesAt(t, openedWritable(t, r.Root))
			asked := 0
			m.reads.branchName = func(context.Context, string, string) (bool, error) { asked++; return true, nil }
			f := opensTheForm(t, m)
			f.pasteText(name)
			f.key("down", "enter") // Create
			text, level := f.said()
			if text != sentence || level != components.LevelError {
				t.Errorf("footer %q at %v, want %q at Error", text, level, sentence)
			}
			if !strings.Contains(f.m.Render(), curlyUnderline) {
				t.Error("the field is not underlined (Rule 140)")
			}
			if f.started() || f.busy != nil || len(f.g.reg.Snapshot()) != 0 {
				t.Error("a write was started for a name the rule refuses")
			}
			if asked != 0 {
				t.Errorf("git was asked %d times about a name the local rule refuses", asked)
			}
			if f.m.branchForm == nil {
				t.Error("the form closed on an error: the input would be lost")
			}
			if got := namedBranches(r); got != "main" {
				t.Errorf("branches = %q", got)
			}
		})
	}
	t.Run("a leading dash says so and is never an option", func(t *testing.T) {
		f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		f.typ("-x")
		if text, _ := f.said(); text != "Branch names cannot start with -" {
			t.Errorf("footer %q", text)
		}
	})
}

func shorten(s string) string {
	s = strings.NewReplacer("/", "|", "\\", "_").Replace(s)
	if len(s) > 24 {
		s = s[:24]
	}
	if s == "" {
		return "empty"
	}
	return s
}

// An empty field is no error until a Create was refused for it (Rule 140: nothing is invalid before the first
// refused submit), and then it is underlined and said, and typing a name clears both.
func TestAnEmptyNameIsNoErrorUntilCreateIsRefused(t *testing.T) {
	f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
	if text, level := f.said(); level == components.LevelError || strings.Contains(strings.ToLower(text), "enter a branch name") {
		t.Errorf("the empty form is already an error: %q at %v", text, level)
	}
	if strings.Contains(f.m.Render(), curlyUnderline) {
		t.Error("the empty field is underlined before any Create")
	}
	f.key("enter", "enter")
	if text, level := f.said(); text != "Enter a branch name" || level != components.LevelError {
		t.Errorf("footer %q at %v", text, level)
	}
	if !strings.Contains(f.m.Render(), curlyUnderline) || f.started() {
		t.Errorf("underlined %v, started %v", strings.Contains(f.m.Render(), curlyUnderline), f.started())
	}
	// a correction removes the underline and the sentence
	f.key("up")
	f.typ("feat")
	if text, level := f.said(); level == components.LevelError || strings.Contains(strings.ToLower(text), "enter a branch name") || strings.Contains(f.m.Render(), curlyUnderline) {
		t.Errorf("after the correction: footer %q at %v, underlined %v", text, level, strings.Contains(f.m.Render(), curlyUnderline))
	}
}

// An error never erases what was typed: the text stays for the next try, whichever way the name was refused.
func TestAnErrorKeepsTheInput(t *testing.T) {
	r := newRepo(t)
	f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
	f.typ("a b")
	f.key("down", "enter")
	if !strings.Contains(f.screen(), "a b") {
		t.Errorf("the refused text is gone:\n%s", f.screen())
	}
	// fixing the text in place makes it valid again, with the error gone
	f.key("up", "left", "backspace")
	f.typ("-")
	if text, level := f.said(); level == components.LevelError || strings.Contains(text, "spaces") {
		t.Errorf("a corrected name still says %q at %v", text, level)
	}
	if !strings.Contains(f.screen(), "a-b") {
		t.Errorf("the text is not the corrected one:\n%s", f.screen())
	}
	// a name that exists is refused by the creation and the form keeps its text too
	f2 := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
	f2.typ("main")
	f2.key("down", "enter")
	if f2.started() || !strings.Contains(f2.screen(), "main") || f2.m.branchForm == nil {
		t.Errorf("a name that exists: started %v, form %v", f2.started(), f2.m.branchForm != nil)
	}
}

// ── A paste (Rule 111) ──────────────────────────────────────────────────────────────────────────────────────

func TestAPasteIsValidatedWithoutANewline(t *testing.T) {
	t.Run("a newline is not kept", func(t *testing.T) {
		f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		f.pasteText("feat\nx")
		if strings.Contains(f.screen(), "feat\nx") {
			t.Error("a newline is in the field")
		}
		if text, level := f.said(); text != "Branch names cannot contain spaces" || level != components.LevelError {
			t.Errorf("footer %q at %v: the pasted line break is a space, and a space is refused", text, level)
		}
	})
	t.Run("the blanks at the edges of a paste are trimmed, the rest is unchanged", func(t *testing.T) {
		for paste, want := range map[string]string{
			"feat/x\n":          "feat/x", // the line break a copied name usually carries
			"\r\n  feat/x \t\n": "feat/x",
			" feat/x":           "feat/x",
		} {
			r := newRepo(t)
			f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
			f.pasteText(paste)
			if got := f.m.branchForm.name(); got != want {
				t.Errorf("%q: the field holds %q, want %q", paste, got, want)
			}
			if text, level := f.said(); level == components.LevelError {
				t.Errorf("%q: the footer says %q", paste, text)
			}
		}
		// typed blanks are the user's own: only a paste is trimmed
		f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		f.typ("feat ")
		if text, level := f.said(); text != "Branch names cannot contain spaces" || level != components.LevelError {
			t.Errorf("a typed space says %q at %v", text, level)
		}
		// a paste of blanks only adds nothing, and one is appended to what is there as it was
		g := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		g.typ("feat")
		g.pasteText("\n  ")
		if got := g.m.branchForm.name(); got != "feat" {
			t.Errorf("a paste of blanks changed the field to %q", got)
		}
	})
	t.Run("a paste is text and fires no key", func(t *testing.T) {
		r := newRepo(t)
		f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
		f.pasteText("DqFZN")
		if f.m.branchForm == nil || f.started() || f.m.Level() != keymap.GitBranches || !strings.Contains(f.screen(), "DqFZN") {
			t.Errorf("form %v, started %v, level %s", f.m.branchForm != nil, f.started(), f.m.Level())
		}
	})
	t.Run("a valid paste is checked and accepted", func(t *testing.T) {
		r := newRepo(t)
		f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
		f.pasteText("feature/pasted")
		if text, level := f.said(); level == components.LevelError {
			t.Fatalf("a valid name is an error: %q", text)
		}
		f.key("down", "enter")
		if !f.started() {
			text, _ := f.said()
			t.Fatalf("Create did nothing after a valid paste (footer %q)", text)
		}
	})
	t.Run("a paste on a button goes nowhere", func(t *testing.T) {
		f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		f.typ("feat")
		f.key("down")
		f.pasteText("zzz")
		if strings.Contains(f.screen(), "zzz") || f.m.branchForm == nil || f.started() {
			t.Errorf("a paste reached something that is not the field:\n%s", f.screen())
		}
	})
	t.Run("a very long paste is bounded and refused as too long", func(t *testing.T) {
		f := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
		f.pasteText(strings.Repeat("a", 5000))
		if text, level := f.said(); text != "Branch names are at most 255 bytes" || level != components.LevelError {
			t.Errorf("footer %q at %v", text, level)
		}
	})
}

// ── The check by git: one at a time, the latest value, never another form's ─────────────────────────────────

func TestOnlyTheLatestNameIsChecked(t *testing.T) {
	r := newRepo(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	var asked []string
	m.reads.branchName = func(_ context.Context, _, name string) (bool, error) { asked = append(asked, name); return true, nil }
	f := opensTheForm(t, m)

	// four keystrokes before git answers: one check is in flight, for the first value
	f.typHeld("feat")
	answers := f.answers()
	if len(asked) != 1 || asked[0] != "f" {
		t.Fatalf("checked %q, want only the first value while it is in flight", asked)
	}
	if len(answers) != 1 {
		t.Fatalf("%d answers, want the one of the check in flight", len(answers))
	}
	// its answer is for a value that is not the current one: it verifies nothing, and the check goes again, for the last
	var cmd tea.Cmd
	f.m, cmd = feed(t, f.m, answers[0])
	f.key("down", "enter") // Create, before the second check ran
	if f.started() {
		t.Fatal("the answer for \"f\" let \"feat\" through")
	}
	if text, level := f.said(); !strings.Contains(text, "Checking the name") || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q said at Warn", text, level, "Checking the name...")
	}
	f.settle(cmd)
	if len(asked) != 2 || asked[1] != "feat" {
		t.Fatalf("checked %q, want [f feat]: no keystroke in between", asked)
	}
	f.key("enter")
	if !f.started() {
		text, _ := f.said()
		t.Errorf("Create did nothing once the verdict covers the value (footer %q)", text)
	}
}

// An answer that belongs to a form that was closed and opened again is ignored, even for the same name.
func TestAnAnswerOfAnotherFormIsIgnored(t *testing.T) {
	r := newRepo(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	asked := 0
	m.reads.branchName = func(context.Context, string, string) (bool, error) { asked++; return true, nil }
	f := opensTheForm(t, m)
	f.typHeld("feat")
	old := f.answers() // the first form's answer, kept
	f.key("esc")

	f.key("N")
	f.typHeld("feat")
	fresh := f.answers()
	if len(old) != 1 || len(fresh) != 1 {
		t.Fatalf("answers: %d and %d, want one each (checks: %d)", len(old), len(fresh), asked)
	}
	f.m, _ = feed(t, f.m, old[0])
	f.key("down", "enter")
	if f.started() {
		t.Fatal("the answer of the first form verified the name of the second")
	}
	f.feedAll(fresh[0])
	f.key("enter")
	if !f.started() {
		text, _ := f.said()
		t.Errorf("the answer of the second form did not verify its name (footer %q)", text)
	}
}

// Create waits for a verdict about the value it would create, and says so.
func TestCreateWaitsForTheVerdictOnTheCurrentValue(t *testing.T) {
	r := newRepo(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	f := opensTheForm(t, m)
	f.typHeld("feat")
	f.key("down", "enter")
	text, level := f.said()
	if f.started() || !strings.Contains(text, "Checking the name") || level != components.LevelWarning {
		t.Fatalf("started %v, footer %q at %v", f.started(), text, level)
	}
	if !strings.Contains(f.screen(), "Checking the name") {
		t.Errorf("the button does not say it is waiting:\n%s", f.screen())
	}
	if branchExists(r, "feat") {
		t.Error("a branch was made before the verdict")
	}
}

// What git says about the name is the last word: a refusal is said, underlined, and starts nothing.
func TestAGitVerdictOfNoIsSaidAndStartsNothing(t *testing.T) {
	r := newRepo(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	m.reads.branchName = func(context.Context, string, string) (bool, error) { return false, nil }
	f := opensTheForm(t, m)
	f.typ("feat")
	f.key("down", "enter")
	text, level := f.said()
	if text != gitgraph.GitRefusesThisName || level != components.LevelError || !strings.Contains(f.m.Render(), curlyUnderline) {
		t.Errorf("footer %q at %v, underlined %v", text, level, strings.Contains(f.m.Render(), curlyUnderline))
	}
	if f.started() || branchExists(r, "feat") {
		t.Error("a branch was started for a name git refuses")
	}
}

// A check that cannot be made is never a yes: nothing starts.
func TestACheckThatFailsIsNeverAYes(t *testing.T) {
	r := newRepo(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	m.reads.branchName = func(context.Context, string, string) (bool, error) { return false, errors.New("boom") }
	f := opensTheForm(t, m)
	f.typ("feat")
	f.key("down", "enter")
	if text, _ := f.said(); f.started() || text == "" || strings.Contains(text, "boom") {
		t.Errorf("started %v, footer %q: a failed check is said in fixed words, never started", f.started(), text)
	}
	if branchExists(r, "feat") {
		t.Error("a branch was made on a check that failed")
	}
}

// ── What it costs ───────────────────────────────────────────────────────────────────────────────────────────

func TestOpeningTheFormStartsNoGitAndACheckOfTheNameStartsTwoProcesses(t *testing.T) {
	r := newRepo(t)
	m := branchesAt(t, openedWritable(t, r.Root))

	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	f := opensTheForm(t, m)
	stop()
	if len(events) != 0 {
		t.Errorf("opening the form ran %d git commands: %+v", len(events), events)
	}

	events = nil
	stop = gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	f.pasteText("feature/x")
	stop()
	if n, cmds := gitread.ProcessCount(events), len(events)/2; n != 2 || cmds != 1 {
		t.Errorf("one check cost %d processes in %d commands, want 2 in 1", n, cmds)
	}
}

// ── The production reader holds the reads of the form ───────────────────────────────────────────────────────

func TestTheProductionReaderHoldsTheReadsOfTheForm(t *testing.T) {
	if gitReads.branchName == nil || gitReads.commitExists == nil {
		t.Fatal("the reader of production lacks the check of a branch name or the check of a start point: a nil one is a silent skip for a test only")
	}
}
