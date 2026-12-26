package gitview

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-36a (DEVDESK-934), step 4, criterion 1: the Stash level tells the entries the view made from the ones git (or another
// tool) made. The contract the tests hold (package gitview; red until the story's code exists):
//
//   - the record of the entries (internal/stashmem) is read in a Cmd (Rule 110): when the answer about the kind of the
//     repository comes in (it gives the common git directory the record is keyed by) and with every re-read that includes
//     RereadStashes once the state is known. The answer is StashMemoryReadMsg{gen, Owned, Err}; one that is not of the
//     current generation, or that came before the state, is ignored;
//   - an entry is the view's when its commit is in the record AND appears once in the stack read (gitgraph.OwnStashes);
//   - the columns are Entry, Message, Date, Branch, SHA: Branch is the branch the RECORD holds (never read from the subject
//     git wrote, which is hostile text already shown in Message) and is empty for a foreign entry and for a detached HEAD, SHA
//     is the seven digits, for every row (Q1);
//   - `D` and `enter` on a foreign row are greyed with `Not created by DevDesk`; while the record has not answered they are
//     greyed with the reading reason (a `D` only: the plan fixes no other); when the record cannot be read every entry is
//     foreign and both are greyed with the registry's `stash-memory-unread`, which never blames the entry (H5);
//   - the record is a file, not a git process: the opening stays at 8 commands and 16 processes
//     (TestAnOpeningStartsTheProcessesItIsCountedFor holds it, unchanged).

// levelWorld has three entries, newest first: "own three" (recorded, branch main), "own two" (recorded, branch feat/two) and
// "foreign one" (made by git alone, never recorded).
type levelWorld struct {
	r                   *gitrepo.Repo
	three, two, foreign string
}

func newLevelWorld(t *testing.T) levelWorld {
	t.Helper()
	isolated(t)
	r := stashBase(t)
	shas := pushEntries(t, r, "foreign one", "own two", "own three")
	recordOwned(t, r, "feat/two", shas[1])
	recordOwned(t, r, "main", shas[0])
	return levelWorld{r: r, three: shas[0], two: shas[1], foreign: shas[2]}
}

// rowReasons are the reasons `D` and `enter` give on the entry with this commit.
func rowReasons(f *flow, sha string) (del, enter string) {
	f.cursorOn(sha)
	return reasonOf(f.m, keymap.Delete), reasonOf(f.m, "enter")
}

func TestTheStashLevelNamesTheBranchAndTheShortSHAOfEveryEntry(t *testing.T) {
	w := newLevelWorld(t)
	f := openStash(t, w.r)

	titles := headerTitles(t, f.m)
	for _, want := range []string{"Entry", "Message", "Date", "Branch", "SHA"} {
		if !slices.Contains(titles, want) {
			t.Fatalf("the columns are %v, want %q among them", titles, want)
		}
	}
	if i, j := slices.Index(titles, "Branch"), slices.Index(titles, "SHA"); i > j || slices.Index(titles, "Message") > i {
		t.Errorf("the columns are %v, want Message, then Branch, then SHA", titles)
	}

	for _, tc := range []struct {
		needle, entry, branch, sha string
	}{
		{"own three", "stash@{0}", "main", w.three},
		{"own two", "stash@{1}", "feat/two", w.two},
		// Q1: the same columns for every row; the Branch of a foreign entry is empty, not read from the subject
		{"foreign one", "stash@{2}", "", w.foreign},
	} {
		cells := stashCells(t, f.m, tc.needle)
		if cells["Date"] == "" {
			t.Errorf("%s: empty Date cell, want the age of the entry", tc.needle)
		}
		if cells["Entry"] != tc.entry || cells["Branch"] != tc.branch || cells["SHA"] != short7(tc.sha) {
			t.Errorf("%s: cells %q, want Entry %q, Branch %q, SHA %q", tc.needle, cells, tc.entry, tc.branch, short7(tc.sha))
		}
	}
}

// An entry made on a detached HEAD has no branch in the record, and says none.
func TestAnEntryRecordedWithNoBranchShowsAnEmptyBranch(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	shas := pushEntries(t, r, "detached one")
	recordOwned(t, r, "", shas[0])
	f := openStash(t, r)
	if cells := stashCells(t, f.m, "detached one"); cells["Branch"] != "" || cells["SHA"] != short7(shas[0]) {
		t.Errorf("cells %q, want an empty Branch and the SHA", cells)
	}
	if got := reasonOf(f.m, keymap.Delete); got == notCreatedByDevDesk {
		t.Error("an entry recorded with no branch is still the view's")
	}
}

func TestOnlyTheEntriesOfTheViewAreLitAndTheOthersAreGreyedWithTheirReason(t *testing.T) {
	w := newLevelWorld(t)
	f := openStash(t, w.r)

	for name, sha := range map[string]string{"own three": w.three, "own two": w.two} {
		del, enter := rowReasons(f, sha)
		for key, got := range map[string]string{"D": del, "enter": enter} {
			// what is pinned is that an entry of the view is not blamed and the record is not said to be unread (enter
			// has its own reasons, stash_pop_confirm_test.go)
			if got == notCreatedByDevDesk || got == gitgraph.ReasonStashMemoryUnread.Text || got == reasonStateUnread.Text {
				t.Errorf("%s: %s is greyed with %q, which is false for an entry of the view", name, key, got)
			}
		}
	}

	del, enter := rowReasons(f, w.foreign)
	if del != notCreatedByDevDesk || enter != notCreatedByDevDesk {
		t.Fatalf("foreign entry: D is greyed with %q and enter with %q, want %q for both", del, enter, notCreatedByDevDesk)
	}
	if !testutil.ShortcutDisabled(f.m.GetShortcuts(), keymap.Delete) || !testutil.ShortcutDisabled(f.m.GetShortcuts(), "enter") {
		t.Error("the header does not grey D and enter on a foreign entry")
	}
	// the two keys say it when they are pressed, at Warn, and start nothing
	for _, key := range []string{keymap.Delete, "enter"} {
		g := newFlow(t, f.m)
		g.key(key)
		if text, level := g.said(); text != notCreatedByDevDesk || level != components.LevelWarning || g.started() {
			t.Errorf("%s on a foreign entry: footer %q at %v, started %v, want %q at Warn and no write", key, text, level, g.started(), notCreatedByDevDesk)
		}
	}
}

// The set of keys of the header is the same on an entry of the view and on a foreign one (Rule 130: what varies is Disabled).
func TestTheHeaderKeepsItsKeysWhateverEntryTheCursorIsOn(t *testing.T) {
	w := newLevelWorld(t)
	f := openStash(t, w.r)
	f.cursorOn(w.two)
	own := strings.Join(testutil.ShortcutKeys(f.m.GetShortcuts()), " ")
	f.cursorOn(w.foreign)
	if foreign := strings.Join(testutil.ShortcutKeys(f.m.GetShortcuts()), " "); foreign != own {
		t.Errorf("the keys changed with the row: %q and %q", own, foreign)
	}
}

// H3: the same commit twice in the stack (`git stash store` of an existing entry) cannot be told from the one the view made,
// so neither copy is the view's; the entry that appears once stays.
func TestAnEntryThatStandsTwiceInTheStackIsNotTheViews(t *testing.T) {
	w := newLevelWorld(t)
	w.r.Git("stash", "store", "--message=copy", w.two)
	if got := stackOf(w.r); len(got) != 4 || got[0] != w.two {
		t.Fatalf("the stack is %v: the world of the test is wrong", got)
	}
	f := openStash(t, w.r)

	copies := 0
	for i, row := range f.m.stashes.Visible() {
		if row.Entry.Commit != w.two {
			continue
		}
		copies++
		f.m.stashes.SetCursor(i)
		if got := reasonOf(f.m, keymap.Delete); got != notCreatedByDevDesk {
			t.Errorf("copy %d of the entry: D is greyed with %q, want %q", copies, got, notCreatedByDevDesk)
		}
	}
	if copies != 2 {
		t.Fatalf("the level lists %d copies, want 2", copies)
	}
	if del, _ := rowReasons(f, w.three); del == notCreatedByDevDesk {
		t.Error("an entry that appears once was taken for a foreign one because another appears twice")
	}
}

// H5: a record that cannot be read leaves every entry foreign, and the reason is its own: `Not created by DevDesk` would be false.
func TestAnUnreadableRecordMakesEveryEntryForeignWithItsOwnReason(t *testing.T) {
	w := newLevelWorld(t)
	path := memoryFile(t)
	if path == "" {
		t.Fatal("no record was made")
	}
	if err := os.WriteFile(path, []byte("this is not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := openStash(t, w.r)

	for name, sha := range map[string]string{"own three": w.three, "own two": w.two, "foreign one": w.foreign} {
		del, enter := rowReasons(f, sha)
		if del != gitgraph.ReasonStashMemoryUnread.Text || enter != gitgraph.ReasonStashMemoryUnread.Text {
			t.Errorf("%s: D is greyed with %q and enter with %q, want %q for both", name, del, enter, gitgraph.ReasonStashMemoryUnread.Text)
		}
		if cells := stashCells(t, f.m, name); cells["Branch"] != "" {
			t.Errorf("%s: Branch %q: nothing of an unreadable record is shown", name, cells["Branch"])
		}
	}
	g := newFlow(t, f.m)
	g.key(keymap.Delete)
	if text, level := g.said(); text != gitgraph.ReasonStashMemoryUnread.Text || level != components.LevelWarning || g.started() {
		t.Errorf("D: footer %q at %v, started %v, want %q at Warn and no write", text, level, g.started(), gitgraph.ReasonStashMemoryUnread.Text)
	}
	// the file is the user's to look at: reading it never replaces it
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "this is not json" {
		t.Errorf("the record is %q (%v), want it left as it was", raw, err)
	}
}

// No record yet is nothing recorded, not an error: every entry is foreign with the plain reason, and reading made no file.
func TestNoRecordMeansEveryEntryIsForeignAndReadingMakesNothing(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	shas := pushEntries(t, r, "one", "two")
	f := openStash(t, r)
	for _, sha := range shas {
		if del, enter := rowReasons(f, sha); del != notCreatedByDevDesk || enter != notCreatedByDevDesk {
			t.Errorf("D is greyed with %q and enter with %q, want %q", del, enter, notCreatedByDevDesk)
		}
	}
	if _, err := os.Stat(memoryDir()); !os.IsNotExist(err) {
		t.Errorf("reading the record made %s (%v)", memoryDir(), err)
	}
}

// The branch of the record is hostile text: it is shown made drawable, never raw.
func TestAHostileBranchOfTheRecordIsMadeDrawable(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	shas := pushEntries(t, r, "hostile one")
	hostile := "feat\x1b]0;pwned\x07\u202ex\ny"
	recordOwned(t, r, hostile, shas[0])
	f := openStash(t, r)

	raw := f.m.Render()
	for _, bad := range []string{"\x1b]0;", "\x07", "\u202e"} {
		if strings.Contains(raw, bad) {
			t.Errorf("the frame holds %q: the branch reached the screen raw", bad)
		}
	}
	want := components.Printable(hostile)
	if want == hostile {
		t.Fatal("Printable left the branch as it was: the test proves nothing")
	}
	if cells := stashCells(t, f.m, "hostile one"); !strings.HasPrefix(want, strings.TrimSuffix(cells["Branch"], "…")) || cells["Branch"] == "" {
		t.Errorf("Branch cell %q, want the start of %q", cells["Branch"], want)
	}
}

// ── What the view does with the answer of the record ──────────────────────────────────────────────────────────

// The record is read in the Cmd the answer about the kind of the repository returns, and not in Update: a record changed
// between the Update and the run of the Cmd is the one the answer holds (Rule 110).
func TestTheRecordIsReadInACmdAndNotInUpdate(t *testing.T) {
	w := newLevelWorld(t)
	f := openStash(t, w.r)

	m, cmd := feed(t, f.m, StateReadMsg{gen: f.m.gen, State: f.m.facts.State})
	if cmd == nil {
		t.Fatal("the answer about the kind of the repository returned no Cmd")
	}
	// the record changes after Update returned: only a read in the Cmd can see it
	if err := stashmem.RemoveOwned(commonDirOf(w.r), w.two); err != nil {
		t.Fatal(err)
	}
	var got *StashMemoryReadMsg
	for _, msg := range leafMsgs(cmd) {
		if x, ok := msg.(StashMemoryReadMsg); ok {
			got = &x
		}
	}
	if got == nil {
		t.Fatal("no Cmd read the record when the kind of the repository was known")
	}
	if got.gen != m.gen || got.Err != nil {
		t.Errorf("the answer is for generation %d with error %v, want %d and none", got.gen, got.Err, m.gen)
	}
	var shas []string
	for _, e := range got.Owned {
		shas = append(shas, e.SHA)
	}
	if !slices.Equal(shas, []string{w.three}) {
		t.Errorf("the answer holds %v, want only %s: the record was read when the Cmd ran", shas, short7(w.three))
	}
}

// A re-read that includes the stashes reads the record again, with the state already known: a record another gesture
// changed since the opening is the one the level shows after ctrl+r, and after a re-read of the stashes alone.
func TestARereadReadsTheRecordAgain(t *testing.T) {
	for name, reread := range map[string]func(f *flow){
		"ctrl+r": func(f *flow) { f.key("ctrl+r") },
		"the stashes alone": func(f *flow) {
			cmd := f.m.startReread(RereadStashes)
			f.settle(cmd)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLevelWorld(t)
			f := openStash(t, w.r)
			if del, _ := rowReasons(f, w.foreign); del != notCreatedByDevDesk {
				t.Fatalf("the world of the test is wrong: %q", del)
			}
			recordOwned(t, w.r, "main", w.foreign)
			if err := stashmem.RemoveOwned(commonDirOf(w.r), w.two); err != nil {
				t.Fatal(err)
			}
			reread(f)
			if del, _ := rowReasons(f, w.foreign); del == notCreatedByDevDesk {
				t.Error("the entry recorded since the opening is still foreign: the record was not read again")
			}
			if del, _ := rowReasons(f, w.two); del != notCreatedByDevDesk {
				t.Errorf("the entry forgotten since the opening is still the view's (D is %q)", del)
			}
		})
	}
}

// The two answers (the stack and the record) come in either order, and the level ends up the same: the record names only the
// entry git made, and that one is the view's whichever answer came last.
func TestTheStackAndTheRecordMayAnswerInEitherOrder(t *testing.T) {
	w := newLevelWorld(t)
	f := openStash(t, w.r)
	list := gitread.StashList{}
	for _, row := range f.m.stashes.Items() {
		list.Entries = append(list.Entries, row.Entry)
	}
	record := StashMemoryReadMsg{gen: f.m.gen, Owned: []stashmem.Entry{{SHA: w.foreign, Branch: "other", Worktree: ownWorktree}}}
	stack := StashesReadMsg{gen: f.m.gen, List: list}

	for name, order := range map[string][]tea.Msg{"stack then record": {stack, record}, "record then stack": {record, stack}} {
		t.Run(name, func(t *testing.T) {
			m := f.m
			for _, msg := range order {
				m, _ = feed(t, m, msg)
			}
			g := &flow{t: t, g: newRig(t), m: m}
			if del, _ := rowReasons(g, w.foreign); del == notCreatedByDevDesk {
				t.Errorf("the recorded entry is greyed with %q", del)
			}
			for _, sha := range []string{w.three, w.two} {
				if del, _ := rowReasons(g, sha); del != notCreatedByDevDesk {
					t.Errorf("an entry the record no longer names is greyed with %q, want %q", del, notCreatedByDevDesk)
				}
			}
		})
	}
}

// An answer of the record that is of another generation is ignored (the control: the same answer of the current one counts).
func TestAnAnswerOfTheRecordOfAnotherGenerationIsIgnored(t *testing.T) {
	w := newLevelWorld(t)
	f := openStash(t, w.r)
	empty := func(gen int) StashMemoryReadMsg { return StashMemoryReadMsg{gen: gen} }

	stale, _ := feed(t, f.m, empty(f.m.gen-1))
	g := &flow{t: t, g: newRig(t), m: stale}
	if del, _ := rowReasons(g, w.two); del == notCreatedByDevDesk {
		t.Error("an answer of an older generation made the recorded entries foreign")
	}
	unreadStale, _ := feed(t, f.m, StashMemoryReadMsg{gen: f.m.gen - 1, Err: os.ErrInvalid})
	g = &flow{t: t, g: newRig(t), m: unreadStale}
	if del, _ := rowReasons(g, w.two); del == gitgraph.ReasonStashMemoryUnread.Text {
		t.Error("a failure of an older generation made the record unread")
	}

	current, _ := feed(t, f.m, empty(f.m.gen))
	g = &flow{t: t, g: newRig(t), m: current}
	if del, _ := rowReasons(g, w.two); del != notCreatedByDevDesk {
		t.Errorf("control: the same answer of the current generation did not count (D is %q)", del)
	}
}

// Until the record has answered no entry is the view's, and D says the view is still reading: an answer that came before
// the kind of the repository (nobody asked for it yet, the common directory is unknown) is not the answer.
func TestBeforeTheRecordAnswersNoEntryIsTheViewsAndDSaysItIsReading(t *testing.T) {
	w := newLevelWorld(t)
	m := linux(sized(New(w.r.Root)))
	m, _ = feed(t, m, enteredMsg{}) // starts a generation; none of its Cmds is run
	m.level = keymap.GitStash
	list, err := gitread.ReadStashes(t.Context(), w.r.Root)
	if err != nil {
		t.Fatal(err)
	}
	m, _ = feed(t, m, StashesReadMsg{gen: m.gen, List: list})
	m.stashes.SetCursor(0)

	if got := reasonOf(m, keymap.Delete); got != reasonStateUnread.Text {
		t.Fatalf("D is greyed with %q before anything about the record is known, want %q", got, reasonStateUnread.Text)
	}
	m, _ = feed(t, m, StashMemoryReadMsg{gen: m.gen, Owned: []stashmem.Entry{{SHA: w.three, Branch: "main", Worktree: ownWorktree}}})
	if got := reasonOf(m, keymap.Delete); got != reasonStateUnread.Text {
		t.Errorf("an answer nobody asked for was taken: D is greyed with %q, want %q", got, reasonStateUnread.Text)
	}

	// once the kind of the repository is in, the record is asked for, and its answer is the one that counts
	st, err := gitread.ReadState(t.Context(), w.r.Root)
	if err != nil {
		t.Fatal(err)
	}
	m, cmd := feed(t, m, StateReadMsg{gen: m.gen, State: st})
	m = drive(t, m, cmd)
	m.level = keymap.GitStash
	m.stashes.SetCursor(0)
	if got := reasonOf(m, keymap.Delete); got == reasonStateUnread.Text || got == notCreatedByDevDesk {
		t.Errorf("once the record answered, D on the entry of the view is greyed with %q", got)
	}
}
