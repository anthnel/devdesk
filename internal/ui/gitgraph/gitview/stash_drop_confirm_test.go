package gitview

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-36a (DEVDESK-934), step 5, criterion 4 of the story's gesture: `D` on an entry the view made opens a confirmation that
// says what is about to be lost, with Cancel focused, and nothing is read, started or registered before Drop. The contract the
// tests hold (package gitview; red until the story's code exists), the model being in the state of stash_drop_helpers_test.go:
//
//	D on an entry of the view   a gitgraph.Refusal-free path: no git process, no registry run, a ChoiceModal that holds the
//	                            keyboard (InEditMode) and replaces the frame (Render), buttons `Drop` and `Cancel`, Cancel focused
//	title                       `Drop stash entry <7 digit SHA>?`
//	lines (blank ones dropped)  `Message: <the subject git wrote, made drawable>`, `Date: <UTC YYYY-MM-DD HH:MM> UTC (<TimeAgo>)`
//	                            (H2), `Branch: <the record's branch, or "detached HEAD">`, `Worktree: <the record's work tree>` (H1),
//	                            `SHA: <the full SHA>`, then `This entry cannot be restored by normal means.`
//	every text of it            from the record or from git: made drawable (components.Printable) and cut to the window
//	                            (the confirmation fits 80 columns), the full SHA excepted
//
// One availability for the header, the key and the check startWrite makes (Rule 130): the platform, a bare repository, the
// row, then who made the entry (stash-memory-unread when the record cannot be read, `Not created by DevDesk` for a foreign
// entry): a reason before the row's own, so a bare repository says it is bare whatever the cursor is on.

func TestDIsLitOnAnEntryOfTheViewAndGreyedOnAForeignOne(t *testing.T) {
	w := newDropWorld(t, 3, 1)
	f := openStash(t, w.r)

	f.cursorOn(w.shas[1])
	if got := reasonOf(f.m, keymap.Delete); got != "" {
		t.Errorf("D on an entry of the view is greyed with %q", got)
	}
	if !testutil.ShortcutEnabled(f.m.GetShortcuts(), keymap.Delete) {
		t.Error("the header greys D on an entry of the view")
	}
	f.cursorOn(w.shas[0])
	if got := reasonOf(f.m, keymap.Delete); got != notCreatedByDevDesk {
		t.Errorf("D on a foreign entry is greyed with %q, want %q", got, notCreatedByDevDesk)
	}
	if !testutil.ShortcutDisabled(f.m.GetShortcuts(), keymap.Delete) {
		t.Error("the header does not grey D on a foreign entry")
	}
}

func TestDOnAnEntryOfTheViewOpensAConfirmationThatNamesWhatWillBeLost(t *testing.T) {
	w := newDropWorld(t, 3, 1)
	before := memoryBytes(t)
	f := openStash(t, w.r)
	spies := countStash(t) // the opening reads through gitread; nothing of the drop starts git
	f.askDrop(w.shas[1])

	if spies.count() != 0 || f.started() || len(f.g.reg.Snapshot()) != 0 {
		t.Errorf("D started something: %d start(s) of git, write %v, %d run(s)", spies.count(), f.started(), len(f.g.reg.Snapshot()))
	}
	if got := stackOf(w.r); !slices.Equal(got, w.shas) {
		t.Errorf("the stack is %v, want it untouched", got)
	}
	if memoryBytes(t) != before {
		t.Error("the record changed")
	}

	entry := f.m.stashes.Items()[1].Entry
	if entry.Commit != w.shas[1] {
		t.Fatalf("the world of the test is wrong: rank 1 is %s", entry.Commit)
	}
	lines := confirmLines(f.m.Render())
	if len(lines) == 0 || lines[0] != "Drop stash entry "+short7(w.shas[1])+"?" {
		t.Fatalf("the title is %q, want %q\n%s", lines, "Drop stash entry "+short7(w.shas[1])+"?", stripANSI(f.m.Render()))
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
	// H2: the absolute date in UTC, then how long ago
	if want := "Date: " + entry.Time.UTC().Format("2006-01-02 15:04") + " UTC"; !strings.HasPrefix(lines[date], want) || !strings.Contains(lines[date], theme.TimeAgo(entry.Time)) {
		t.Errorf("%q, want it to start with %q and say %q", lines[date], want, theme.TimeAgo(entry.Time))
	}
	if lines[branch] != "Branch: main" || lines[tree] != "Worktree: "+ownWorktree || lines[sha] != "SHA: "+w.shas[1] {
		t.Errorf("branch %q, work tree %q, SHA %q", lines[branch], lines[tree], lines[sha])
	}
	if i := at("This entry cannot be restored by normal means."); i < sha || lines[i] != "This entry cannot be restored by normal means." {
		t.Errorf("the sentence is at line %d, want it after the SHA", i)
	}
	buttons := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Drop") && strings.Contains(l, "Cancel") })
	if buttons < 0 {
		t.Errorf("no line holds the buttons Drop and Cancel:\n%s", strings.Join(lines, "\n"))
	}
	keys := testutil.ShortcutKeys(f.m.GetShortcuts())
	if slices.Contains(keys, keymap.New) || !slices.Contains(keys, "esc") || !slices.Contains(keys, "enter") {
		t.Errorf("the header while the confirmation is open lists %v: a mode replaces the list (Rule 130)", keys)
	}
}

// A detached HEAD leaves no branch in the record: the confirmation says so in words.
func TestTheConfirmationSaysDetachedHeadForAnEntryRecordedWithNoBranch(t *testing.T) {
	w := newDropWorld(t, 2)
	recordOwned(t, w.r, "", w.shas[0])
	f := openStash(t, w.r).askDrop(w.shas[0])
	if lines := confirmLines(f.m.Render()); !slices.Contains(lines, "Branch: detached HEAD") {
		t.Errorf("no line says `Branch: detached HEAD`:\n%s", strings.Join(lines, "\n"))
	}
}

// Cancel has the focus: enter right away, esc, and space (which answers nothing) never drop. Nothing started, nothing changed.
func TestTheConfirmationDefaultsToCancelAndEscCancels(t *testing.T) {
	for name, keys := range map[string][]string{"enter": {"enter"}, "esc": {"esc"}, "space then enter": {keymap.Space, "enter"}} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			f := openStash(t, w.r)
			spies := countStash(t)
			before := memoryBytes(t)
			f.askDrop(w.shas[1]).key(keys...)

			if f.m.InEditMode() || dropModalOpen(f.m) {
				t.Error("the confirmation is still open")
			}
			if f.started() || len(f.g.reg.Snapshot()) != 0 || len(writeSpecs(spies)) != 0 {
				t.Errorf("something was written or registered: write %v, %d run(s), %v", f.started(), len(f.g.reg.Snapshot()), writeSpecs(spies))
			}
			if got := stackOf(w.r); !slices.Equal(got, w.shas) {
				t.Errorf("the stack is %v, want it untouched", got)
			}
			if memoryBytes(t) != before {
				t.Error("the record changed")
			}
		})
	}
}

// The confirmation shows text of the repository and of the record, which is hostile: it never reaches the screen raw, and the
// whole frame stays inside an 80 column window.
func TestTheConfirmationMakesEveryTextDrawableAndFitsEightyColumns(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	evil := "evil \x1b]0;pwned\x07\u202e message"
	shas := pushEntries(t, r, evil)
	if err := stashmem.AddOwned(commonDirOf(r), stashmem.Entry{
		SHA:      shas[0],
		Branch:   "feat\x1b]0;pwned\x07\u202ex\ny" + strings.Repeat("b", 300),
		Worktree: "/w/\x1b]0;pwned\x07\u202e" + strings.Repeat("w", 300),
	}); err != nil {
		t.Fatal(err)
	}
	f := openStash(t, r).resize(80, 24).askDrop(shas[0])

	raw := f.m.Render()
	for _, bad := range []string{"\x1b]0;", "\x07", "\u202e"} {
		if strings.Contains(raw, bad) {
			t.Errorf("the frame holds %q: text of the repository reached the screen raw", bad)
		}
	}
	for i, row := range strings.Split(raw, "\n") {
		if w := ansi.StringWidth(row); w > 80 {
			t.Errorf("row %d is %d cells wide in an 80 column window", i, w)
		}
	}
	if lines := confirmLines(raw); !slices.ContainsFunc(lines, func(l string) bool { return l == "SHA: "+shas[0] }) {
		t.Errorf("the full SHA is not on a line of its own:\n%s", strings.Join(lines, "\n"))
	}
}

// ── The reasons D is greyed with, in the order of the one availability ─────────────────────────────────────────

func TestDIsGreyedWhereGitWritesAreNot(t *testing.T) {
	w := newDropWorld(t, 2, 0)
	m := sized(New(w.r.Root))
	m.reads.platform = func() (string, wslenv.Kind) { return "darwin", wslenv.KindNone }
	m = onLevel(t, drive(t, m, m.Init()), keymap.GitStash)
	want := gitgraph.WritesAvailability("darwin", wslenv.KindNone).Reason
	if got := reasonOf(m, keymap.Delete); got != want {
		t.Fatalf("D is greyed with %q, want %q", got, want)
	}
	f := newFlow(t, m)
	f.key(keymap.Delete)
	if text, level := f.said(); text != want || level != components.LevelWarning || f.started() || dropModalOpen(f.m) {
		t.Errorf("footer %q at %v, started %v, want %q at Warn and nothing started", text, level, f.started(), want)
	}
}

func TestDOnABareRepositoryIsGreyedWithTheBareReason(t *testing.T) {
	isolated(t)
	f := openStash(t, gitrepo.Bare(t))
	if got := reasonOf(f.m, keymap.Delete); got != gitgraph.ReasonBareRepository.Text {
		t.Errorf("D is greyed with %q, want %q", got, gitgraph.ReasonBareRepository.Text)
	}
}

func TestDWithNoEntryAtAllIsGreyedWithNothingSelected(t *testing.T) {
	isolated(t)
	f := openStash(t, stashBase(t))
	if got := reasonOf(f.m, keymap.Delete); got != reasonNothingSelected.Text {
		t.Errorf("D is greyed with %q, want %q", got, reasonNothingSelected.Text)
	}
}

// Another operation on the repository: D says so with the registry's sentence and opens nothing, as every write does.
func TestDIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	w := newDropWorld(t, 2, 0)
	f := openStash(t, w.r)
	holder, _ := f.g.holder(f.m, jobs.KindSync, w.r.Root)
	f.m = holder
	f.cursorOn(w.shas[0]).key(keymap.Delete)
	if text, level := f.said(); text != gitgraph.ReasonOperationRunning.Text || level != components.LevelWarning || f.started() || dropModalOpen(f.m) {
		t.Errorf("footer %q at %v, started %v, want %q at Warn and no confirmation", text, level, f.started(), gitgraph.ReasonOperationRunning.Text)
	}
}

// The availability of the key is one computation: what the header greys, the key refuses with the same words (the shortcut
// carries the reason), and `enter` (the apply of GG-36b, not delivered) keeps its own.
func TestTheHeaderAndTheKeyAgreeOnWhyDIsGreyed(t *testing.T) {
	w := newDropWorld(t, 2)
	f := openStash(t, w.r).cursorOn(w.shas[0])
	var d *shortcut.Shortcut
	for _, s := range f.m.GetShortcuts() {
		if s.Key == keymap.Delete {
			s := s
			d = &s
		}
	}
	if d == nil || !d.Disabled {
		t.Fatalf("D is %+v in the header, want it there and greyed", d)
	}
	f.key(keymap.Delete)
	if text, _ := f.said(); text != reasonOf(f.m, keymap.Delete) {
		t.Errorf("the key says %q and the header %q", text, reasonOf(f.m, keymap.Delete))
	}
}
