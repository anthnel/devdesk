package gitview

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923), criterion 3: `space` on `All changes (n)` asks, naming the number of files, and then stages exactly
// the paths it listed, never forcing an ignored file. The confirmation is frozen when it opens and numbered by a counter
// of the package, as the ones of GG-26a to GG-30 are (stageAllGeneration).

// stageAllWorld has five things to stage (two changes, a deletion, two untracked folders), one staged file, and an
// ignored one: the confirmation says 5.
func stageAllWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	r.CommitFile(".gitignore", "*.log\n", "ignore logs")
	for _, n := range []string{"a.txt", "b.txt", "gone.txt", "s.txt"} {
		commitFileAs(r, n, "base "+n+"\n")
	}
	r.WriteFile("a.txt", "changed a\n")
	r.WriteFile("b.txt", "changed b\n")
	if err := os.Remove(r.Path("gone.txt")); err != nil {
		t.Fatal(err)
	}
	r.WriteFile("s.txt", "staged\n")
	literalAdd(t, r, "s.txt")
	r.WriteFile("d1/x.txt", "x\n")
	r.WriteFile("d2/y.txt", "y\n")
	r.WriteFile("d2/skip.log", "ignored inside a folder\n")
	r.WriteFile("ignored.log", "ignored\n")
	return r
}

var stageAllPaths = []string{"a.txt", "b.txt", "d1/", "d2/", "gone.txt"}

// asks opens the confirmation and returns the flow with it open.
func asks(t *testing.T, r *gitrepo.Repo) *flow {
	t.Helper()
	f := newFlow(t, allRowAt(t, openedWritable(t, r.Root)))
	f.key(keymap.Space)
	if f.m.stageAll == nil {
		text, level := f.said()
		t.Fatalf("space on All changes did not open the confirmation (footer %q at %v)", text, level)
	}
	return f
}

func TestStageAllAsksWithTheNumberOfFilesAndCancelStartsNothing(t *testing.T) {
	r := stageAllWorld(t)
	spies := countStages(t)
	before := snapshot(t, r)
	f := asks(t, r)

	if !f.m.InEditMode() {
		t.Error("the confirmation does not hold the keyboard")
	}
	screen := f.screen()
	for _, want := range []string{
		"Stage 5 files?",
		"2 of them are folders: everything in them that is not ignored is staged",
		"1 of them is a deletion",
		"Cancel",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, screen)
		}
	}
	if f.started() || spies.count() != 0 || len(f.g.reg.Snapshot()) != 0 {
		t.Fatal("something started before the user answered")
	}

	// Cancel has the focus: no letter answers, and enter cancels
	for _, k := range []string{"y", "n", "s", "S", "space"} {
		f.key(k)
		if f.m.stageAll == nil || f.started() {
			t.Fatalf("%q answered the confirmation", k)
		}
	}
	f.key("enter")
	if f.m.stageAll != nil || f.started() || spies.count() != 0 {
		t.Errorf("enter on Cancel: confirmation open %v, started %v, %d start(s) of git", f.m.stageAll != nil, f.started(), spies.count())
	}
	if len(f.g.reg.Snapshot()) != 0 || snapshot(t, r) != before {
		t.Error("a registry run or a change of the repository for a cancelled confirmation")
	}
	// esc leaves it too, from the other focus
	f = asks(t, r)
	f.key("left", "esc")
	if f.m.stageAll != nil || f.started() {
		t.Error("esc did not cancel the confirmation")
	}
}

// The confirmation fits 80 x 24 with its lines whole.
func TestTheConfirmationOfStageAllFitsEightyByTwentyFour(t *testing.T) {
	r := stageAllWorld(t)
	f := asks(t, r)
	f.m, _ = feed(t, f.m, tea.WindowSizeMsg{Width: 80, Height: 24})
	frame := stripANSI(f.m.Render())
	lines := strings.Split(frame, "\n")
	if len(lines) > 24 {
		t.Errorf("the frame is %d lines", len(lines))
	}
	for _, l := range lines {
		if w := ansi.StringWidth(l); w > 80 {
			t.Errorf("a line is %d cells wide: %q", w, l)
		}
	}
	for _, want := range []string{"Stage 5 files?", "folders", "deletion"} {
		if !strings.Contains(frame, want) {
			t.Errorf("at 80x24 the confirmation lost %q:\n%s", want, frame)
		}
	}
}

func TestStageAllStagesExactlyTheFrozenPaths(t *testing.T) {
	r := stageAllWorld(t)
	spies := countStages(t)
	f := asks(t, r)
	f.key("left", "enter") // Cancel has the focus: left moves to Stage
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("Stage did not start the write (footer %q)", text)
	}
	res := f.result()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q), refusal %+v", res.Outcome, res.Detail, res.Refusal)
	}
	specs := spies.all()
	if len(specs) != 1 || specs[0].Sub != "add" || len(specs[0].Opts) != 0 || len(specs[0].Revs) != 0 {
		t.Fatalf("git was started with %+v, want one `add -- <paths>`", specs)
	}
	if got := slices.Sorted(slices.Values(specs[0].Paths)); !slices.Equal(got, stageAllPaths) {
		t.Errorf("the paths are %q, want %q (the staged file, the ignored ones and nothing else are left out)", got, stageAllPaths)
	}
	want := []string{"M  a.txt", "M  b.txt", "A  d1/x.txt", "A  d2/y.txt", "D  gone.txt", "M  s.txt"}
	if got := stagedOf(t, r); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Errorf("staged = %q, want %q", got, want)
	}
	if f.g.footer != "Staged 5 files" || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, "Staged 5 files")
	}
	if f.g.footer != gitgraph.StagedAllSentence(5) {
		t.Errorf("the footer is not the registry's sentence: %q", gitgraph.StagedAllSentence(5))
	}
}

// Criterion 3: an ignored file is never forced in, inside a folder or at the top, and no form of the command could.
func TestStageAllNeverForcesAnIgnoredFile(t *testing.T) {
	r := stageAllWorld(t)
	spies := countStages(t)
	f := asks(t, r)
	f.key("left", "enter")
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	for _, s := range spies.all() {
		if len(s.Opts) != 0 {
			t.Errorf("git was given the options %q", s.Opts)
		}
		for _, p := range s.Paths {
			if strings.HasSuffix(p, ".log") {
				t.Errorf("the ignored file %q was named", p)
			}
		}
	}
	for _, e := range stagedOf(t, r) {
		if strings.HasSuffix(e, ".log") {
			t.Errorf("an ignored file was staged: %q", e)
		}
	}
	if got := r.Git("status", "--porcelain", "--ignored", "--", "ignored.log"); !strings.HasPrefix(got, "!!") {
		t.Errorf("ignored.log is %q, want it still ignored", got)
	}
}

// Criterion 5 for the lot: what the confirmation showed is not what is in the repository any more, so nothing is staged.
func TestStageAllIsRefusedWhenTheStatusChangedSinceTheConfirmationOpened(t *testing.T) {
	r := stageAllWorld(t)
	spies := countStages(t)
	f := asks(t, r)
	r.WriteFile("late.txt", "appeared while the confirmation was open\n")
	before := indexOf(t, r)

	f.key("left", "enter")
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("the pick did not start the check (footer %q)", text)
	}
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged {
		t.Fatalf("outcome %v, refusal %+v, want repository-changed", res.Outcome, res.Refusal)
	}
	if spies.count() != 0 || indexOf(t, r) != before {
		t.Errorf("git started %d time(s) or the index changed", spies.count())
	}
}

// The display moved under the confirmation (a read of the status landed): the target the user was shown is not the
// display any more, and the pick says so without a process.
func TestStageAllIsRefusedWhenTheDisplayChangedSinceTheConfirmationOpened(t *testing.T) {
	r := stageAllWorld(t)
	spies := countStages(t)
	f := asks(t, r)
	r.WriteFile("late.txt", "appeared\n")
	st, err := gitread.ReadStatus(t.Context(), r.Root, gitread.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	f.feedAll(StatusReadMsg{gen: f.m.gen, Status: st})
	if f.m.stageAll == nil {
		t.Skip("the confirmation closed by itself when the list changed: nothing left to compare")
	}
	f.key("left", "enter")
	text, level := f.said()
	if f.started() || spies.count() != 0 || f.m.stageAll != nil {
		t.Errorf("started %v, %d start(s) of git, confirmation open %v", f.started(), spies.count(), f.m.stageAll != nil)
	}
	if text != gitgraph.ReasonRepositoryChanged.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonRepositoryChanged.Text)
	}
}

// The answer of a confirmation that is not the open one does nothing: it is numbered.
func TestAStaleAnswerOfTheStageAllConfirmationDoesNothing(t *testing.T) {
	r := stageAllWorld(t)
	spies := countStages(t)
	f := asks(t, r)
	f.key("esc")
	f.key(keymap.Space)
	if f.m.stageAll == nil {
		t.Fatal("the second confirmation did not open")
	}
	stale := int(stageAllGeneration.Load()) - 1
	f.feedAll(stageAllPickedMsg{gen: stale, label: stageAllLabel})
	if f.started() || spies.count() != 0 || f.m.stageAll == nil {
		t.Errorf("a stale answer started %v, %d start(s) of git, confirmation open %v", f.started(), spies.count(), f.m.stageAll != nil)
	}
	f.feedAll(stageAllCancelledMsg{gen: stale})
	if f.m.stageAll == nil {
		t.Error("a stale cancellation closed the open confirmation")
	}
}

// Q9: after the lot the cursor is on the first Staged row.
func TestTheCursorGoesToTheFirstStagedRowAfterStageAll(t *testing.T) {
	r := stageAllWorld(t)
	f := asks(t, r)
	f.key("left", "enter")
	f.result()
	rows := f.m.changes.Visible()
	got, ok := f.m.changes.Selected()
	if !ok || got.all || got.Area != areaStaged || got.File.Path != rows[1].File.Path || rows[1].Area != areaStaged {
		t.Errorf("the cursor is on %q, want the first Staged row %q", selectedFile(f.m), rows[1].File.Path)
	}
}

// What the lot cannot see is not asked of git as one: with the status listing more than the cap, "stage all" is a
// refusal, not a lot of what was listed.
func TestStageAllNeverMeansAPartOfTheChanges(t *testing.T) {
	r := stageAllWorld(t)
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	st, err := gitread.ReadStatus(t.Context(), r.Root, gitread.StatusRequest{MaxFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	if st.Hidden() == 0 && !st.Truncated {
		t.Fatal("the lowered cap did not cut the status")
	}
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: st})
	spies := countStages(t)
	f := newFlow(t, allRowAt(t, m))
	f.key(keymap.Space)
	text, level := f.said()
	if f.m.stageAll != nil || f.started() || spies.count() != 0 {
		t.Errorf("a confirmation opened or a write started for a cut status (footer %q)", text)
	}
	if text != gitgraph.ReasonStageStatusIncomplete.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonStageStatusIncomplete.Text)
	}
}
