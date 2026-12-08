package gitview

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-26c (DEVDESK-928), the view's half (E4): a switch that git cut short is said on TWO footer lines.
//
//   - the footer message (Error, timed like every message) says the cause: `Cannot update d/a.txt`;
//   - the state it left is a DERIVED line, `Switch did not complete: HEAD is on feat, 2 files not updated` (or
//     `..., no file was changed`), computed at every render from what Update kept of the result and of the last
//     reads, with no timer of its own (Rules 110 and 128). It stays while it is true: it is recomputed by every
//     read of HEAD and of the status (ctrl+r, the read that follows the switch) and goes when HEAD leaves the
//     branch the switch was for (or, for `no file was changed`, the branch it started from) or when no file of
//     the switch is left behind. It has a line of its own in the footer, so it is on screen while the message is,
//     and GetFooterHeight counts it.
//
// What the code must provide (nothing here names a symbol of the production code but the ones that exist):
//   - GitOpResultMsg carries the state refusalError.state holds (and, when the refusal itself is a
//     switch-partial or switch-unchanged sentence, that one), and handleOpResult keeps it in the Model together
//     with what NotUpdated needs to recount: the branch the switch was for, the one it started from and its
//     commit, and the paths of the switch (the ChangedSet read before git);
//   - the line is shown on every level of the view, and nowhere else (it is the Model's, and a result of another
//     repository is dropped by handleOpResult as before);
//   - only the partial and the unchanged state are kept: the plain `HEAD is on X — check logs` sentence of an
//     incomplete switch has no count and never gets one later;
//   - when the refusal of a result is itself the state sentence (git said an error nobody measured, so no file is
//     named), that sentence is on one line only, never twice.

const stateLinePrefix = "Switch did not complete: "

// a count of files, or the claim that nothing was changed, in any row of the footer
var countClaim = regexp.MustCompile(`\d+ files? not updated|no file was changed`)

// footerRows are the rows of the footer as they are drawn at the width, without their colours and padding, empty ones left out.
func footerRows(m Model, width int) []string {
	var rows []string
	for _, row := range strings.Split(m.RenderFooter(width), "\n") {
		if s := strings.TrimSpace(ansi.Strip(row)); s != "" {
			rows = append(rows, s)
		}
	}
	return rows
}

// rowsContaining are the footer rows that hold the text.
func rowsContaining(m Model, text string) []string {
	var out []string
	for _, row := range footerRows(m, 80) {
		if strings.Contains(row, text) {
			out = append(out, row)
		}
	}
	return out
}

// stateRow is the one row that says the state of the switch, or "" when none does.
func stateRow(t *testing.T, m Model) string {
	t.Helper()
	var rows []string
	for _, row := range footerRows(m, 80) {
		if strings.HasPrefix(row, stateLinePrefix) {
			rows = append(rows, row)
		}
	}
	if len(rows) > 1 {
		t.Fatalf("the state of the switch is on %d rows: %q", len(rows), rows)
	}
	if len(rows) == 0 {
		return ""
	}
	return rows[0]
}

// expired is the view after the footer message ran out (the timer's own message, built from the ID: the timer
// itself sleeps for real).
func expired(t *testing.T, m Model) Model {
	t.Helper()
	m, _ = feed(t, m, components.ClearFooterMsg{ID: m.footer.ID()})
	if text := footerNow(m); text != "" {
		t.Fatalf("the footer still says %q after its message expired", text)
	}
	return m
}

// settledBoth hands a result to the view as rig.settle does, and keeps the model right after the view took it (the
// message on screen) as well as the one after the reads it asked for ran.
func settledBoth(t *testing.T, g *rig, m Model, res GitOpResultMsg) (shown, after Model) {
	t.Helper()
	g.reg.Apply(res.Transition())
	m = g.broadcast(m)
	shown, cmd := feed(t, m, res)
	return shown, drive(t, shown, cmd)
}

// readOnlyFolder is the stand-in of locked files the measurement used: the branch changes every file, they are in
// the directory d and d cannot be written, so git cannot remove the old files and goes on. main holds "main\n" in
// each, feat "feat\n".
func readOnlyFolder(t *testing.T, files ...string) *gitrepo.Repo {
	t.Helper()
	writable(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes in a directory whatever its mode: the scenario needs a user that is refused")
	}
	r := gitrepo.New(t)
	for _, f := range files {
		r.CommitFile(f, "main\n", "main holds "+f)
	}
	r.Git("switch", "-q", "-c", "feat")
	for _, f := range files {
		r.CommitFile(f, "feat\n", "feat changes "+f)
	}
	r.Git("switch", "-q", "main")
	if err := os.Chmod(r.Path("d"), 0o555); err != nil {
		t.Fatalf("the directory cannot be made read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.Path("d"), 0o755) })
	return r
}

// written puts the files of the branch where git could not, which is what a user does when the lock is gone.
func written(t *testing.T, r *gitrepo.Repo, files ...string) {
	t.Helper()
	if err := os.Chmod(r.Path("d"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		r.WriteFile(f, "feat\n")
	}
}

// partial is a switch git cut short, as the view said it.
type partial struct {
	r      *gitrepo.Repo
	g      *rig
	before Model // the view before the key
	shown  Model // the view the moment it took the result: the message is on screen
	after  Model // after the reads the result asked for
	res    GitOpResultMsg
}

// cutShort presses enter on a branch whose files git cannot write and settles the result.
func cutShort(t *testing.T, branch string, files ...string) partial {
	t.Helper()
	writable(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes in a directory whatever its mode: the scenario needs a user that is refused")
	}
	r := gitrepo.New(t)
	for _, f := range files {
		r.CommitFile(f, "main\n", "main holds "+f)
	}
	r.Git("switch", "-q", "-c", branch)
	for _, f := range files {
		r.CommitFile(f, "feat\n", "the branch changes "+f)
	}
	r.Git("switch", "-q", "main")
	if err := os.Chmod(r.Path("d"), 0o555); err != nil {
		t.Fatalf("the directory cannot be made read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.Path("d"), 0o755) })
	return switchedOn(t, r, branch)
}

func switchedOn(t *testing.T, r *gitrepo.Repo, branch string) partial {
	t.Helper()
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, branch)
	if s.f == nil {
		t.Fatalf("nothing started (footer %q)", s.after)
	}
	res, ok := s.f.work().(GitOpResultMsg)
	if !ok {
		t.Fatal("the write did not end with a GitOpResultMsg")
	}
	shown, after := settledBoth(t, s.g, s.m, res)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (footer %q): the scenario is not a failed switch", res.Outcome, footerNow(shown))
	}
	return partial{r: r, g: s.g, before: m, shown: shown, after: after, res: res}
}

// ---- the two lines ----

func TestAPartialSwitchSaysItsStateOnALineOfItsOwnBesideTheCause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		cause string
		state string
	}{
		{"one file", []string{"d/a.txt"}, "Cannot update d/a.txt", "Switch did not complete: HEAD is on feat, 1 file not updated"},
		{"two files", []string{"d/a.txt", "d/b.txt"}, "Cannot update d/a.txt", "Switch did not complete: HEAD is on feat, 2 files not updated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := cutShort(t, "feat", tc.files...)
			if got := head(p.r); got != "refs/heads/feat" {
				t.Fatalf("HEAD = %q: the scenario is the one where git moved it", got)
			}
			base := p.before.GetFooterHeight()
			for when, m := range map[string]Model{"when the result was taken": p.shown, "after the reads it asked for": p.after} {
				if got := stateRow(t, m); got != tc.state {
					t.Errorf("%s: the state row is %q, want %q", when, got, tc.state)
				}
				if got := m.GetFooterHeight(); got != base+1 {
					t.Errorf("%s: the footer is %d lines for the router, want the %d of before and the one of the state", when, got, base)
				}
				if got := strings.Count(m.RenderFooter(80), "\n") + 1; got != m.GetFooterHeight() {
					t.Errorf("%s: the footer is %d lines, GetFooterHeight says %d", when, got, m.GetFooterHeight())
				}
				for i, row := range strings.Split(m.RenderFooter(80), "\n") {
					if w := ansi.StringWidth(row); w > 80 {
						t.Errorf("%s: footer line %d is %d cells wide", when, i, w)
					}
				}
			}
			// the cause is the footer message, an Error, and it says the file; the state line does not
			if got := footerNow(p.shown); got != tc.cause || p.shown.footer.Level() != components.LevelError {
				t.Errorf("the message is %q at %v, want %q at Error", got, p.shown.footer.Level(), tc.cause)
			}
			if rows := rowsContaining(p.shown, tc.cause); len(rows) != 1 || strings.Contains(rows[0], "not updated") {
				t.Errorf("rows with the cause: %q", rows)
			}
			if row := stateRow(t, p.shown); strings.Contains(row, "d/a.txt") || strings.Contains(row, "Cannot update") {
				t.Errorf("the file moved into the state line: %q", row)
			}
			// the log holds git's words with the cause (the state is bounded out of it when the cause is long)
			if log := p.res.LogText(); !strings.Contains(log, "Permission denied") {
				t.Errorf("the log says %q", log)
			}
		})
	}
}

// The state is derived: it has no timer, so it stays when the message expires, and it is there on every level.
func TestTheStateOfAPartialSwitchOutlivesItsMessageAndShowsOnEveryLevel(t *testing.T) {
	p := cutShort(t, "feat", "d/a.txt")
	const want = "Switch did not complete: HEAD is on feat, 1 file not updated"
	for name, m := range map[string]Model{"the model the view took the result in": p.shown, "the one after its reads": p.after} {
		m = expired(t, m)
		if got := stateRow(t, m); got != want {
			t.Errorf("%s, once the message ran out: %q", name, got)
		}
		if rows := rowsContaining(m, "Cannot update"); len(rows) != 0 {
			t.Errorf("%s: the cause outlived its message: %q", name, rows)
		}
		for _, l := range keymap.GitLevels() {
			lm := onLevel(t, m, l)
			if got := stateRow(t, lm); got != want {
				t.Errorf("%s, on %s: %q", name, l, got)
			}
			if got := strings.Count(lm.RenderFooter(80), "\n") + 1; got != lm.GetFooterHeight() {
				t.Errorf("%s, on %s: the footer is %d lines, GetFooterHeight says %d", name, l, got, lm.GetFooterHeight())
			}
		}
	}
}

// ---- recomputed at every reading ----

func TestTheStateOfAPartialSwitchIsRecomputedByEveryReading(t *testing.T) {
	p := cutShort(t, "feat", "d/a.txt", "d/b.txt")
	m := expired(t, p.after)
	if got := stateRow(t, m); got != "Switch did not complete: HEAD is on feat, 2 files not updated" {
		t.Fatalf("at the start: %q", got)
	}

	written(t, p.r, "d/a.txt")
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != "Switch did not complete: HEAD is on feat, 1 file not updated" {
		t.Errorf("one file written and ctrl+r: %q (the count of the first read was kept)", got)
	}

	written(t, p.r, "d/b.txt")
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != "" {
		t.Errorf("every file written and ctrl+r: %q", got)
	}
	if got, want := m.GetFooterHeight(), p.before.GetFooterHeight(); got != want {
		t.Errorf("the footer is %d lines for the router with nothing to say, want %d", got, want)
	}
	if rows := rowsContaining(m, "not updated"); len(rows) != 0 {
		t.Errorf("%q", rows)
	}
}

// HEAD leaves the branch the switch was for while files are still behind: the state is no longer true, and it goes.
func TestTheStateOfAPartialSwitchGoesWhenHeadLeavesTheBranch(t *testing.T) {
	p := cutShort(t, "feat", "d/a.txt")
	m := expired(t, p.after)
	p.r.Git("branch", "other", "feat")
	p.r.Git("symbolic-ref", "HEAD", "refs/heads/other")
	if out := p.r.Git("status", "--porcelain"); !strings.Contains(out, "d/a.txt") {
		t.Fatalf("the control: the file is no longer behind (%q), the scenario is not the one it claims", out)
	}
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != "" {
		t.Errorf("HEAD is on another branch and the state says %q", got)
	}
	if got, want := m.GetFooterHeight(), p.before.GetFooterHeight(); got != want {
		t.Errorf("the footer is %d lines, want %d", got, want)
	}
}

// ---- HEAD stayed where it was ----

func TestASwitchThatChangedNothingKeepsSayingNoFileWasChanged(t *testing.T) {
	r := gitrepo.New(t)
	skipIfTheMachineDeclaresLFS(t, r)
	branchAddingPath(t, r, "feat", "README.md", x300())
	writable(t)
	p := switchedOn(t, r, "feat")
	const want = "Switch did not complete: HEAD is on main, no file was changed"

	if got := head(r); got != "refs/heads/main" {
		t.Fatalf("HEAD = %q: git did not stop before it changed anything, the scenario is not the measured one", got)
	}
	if got := footerNow(p.shown); !strings.HasPrefix(got, "Cannot update ") || !strings.HasSuffix(got, ": its path is too long for this system") {
		t.Errorf("the cause is %q", got)
	}
	m := expired(t, p.after)
	if got := stateRow(t, m); got != want {
		t.Errorf("the state is %q, want %q", got, want)
	}
	if got := stateRow(t, p.shown); got != want {
		t.Errorf("with the message still on screen: %q", got)
	}
	if rows := rowsContaining(m, " not updated"); len(rows) != 0 {
		t.Errorf("a count was said for a switch that changed nothing: %q", rows)
	}
	// a reading that finds HEAD where it was says the same
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != want {
		t.Errorf("after ctrl+r: %q", got)
	}
	// HEAD moves to another branch: the state is no longer about the repository
	r.Git("branch", "other")
	r.Git("symbolic-ref", "HEAD", "refs/heads/other")
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != "" {
		t.Errorf("HEAD is on another branch and the state says %q", got)
	}
}

// ---- what is never counted ----

// An incomplete switch, one whose files nobody could count, says no count: not when it happens and not later, when a
// reading would be able to count them.
func TestAnIncompleteSwitchNeverGetsACountLater(t *testing.T) {
	r := readOnlyFolder(t, "d/a.txt")
	m := openedWritable(t, r.Root)
	ran := afterGit(t, unmeasuredError)
	m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		if ran.Load() {
			return gitread.Status{}, errors.New("unreadable")
		}
		return gitReads.status(ctx, repo, req)
	}
	s := pressEnterOn(t, m, "feat")
	res := s.f.work().(GitOpResultMsg)
	ran.Store(false) // the reads that follow the result are the view's, not the check's
	shown, after := settledBoth(t, s.g, s.m, res)

	if got := footerNow(shown); got != "Switch did not complete: HEAD is on feat — check logs" {
		t.Fatalf("the message is %q", got)
	}
	if out := r.Git("status", "--porcelain"); !strings.Contains(out, "d/a.txt") {
		t.Fatalf("the control: the file is not behind (%q)", out)
	}
	for name, v := range map[string]Model{"on screen": shown, "after its reads": after, "after the message": expired(t, after)} {
		if rows := footerRowsMatching(v, countClaim); len(rows) != 0 {
			t.Errorf("%s: a count on an incomplete switch: %q", name, rows)
		}
	}
	// the status can be read now, and the file is still behind: the answer is still no count
	again := pressed(t, expired(t, after), keymap.Refresh)
	if rows := footerRowsMatching(again, countClaim); len(rows) != 0 {
		t.Errorf("a reading gave an incomplete switch a count: %q", rows)
	}
}

func footerRowsMatching(m Model, re *regexp.Regexp) []string {
	var out []string
	for _, row := range footerRows(m, 80) {
		if re.MatchString(row) {
			out = append(out, row)
		}
	}
	return out
}

// When git said something nobody measured and the status shows the file left behind, the refusal IS the state
// sentence: it is said once, as the message, and it stays when the message is gone. It is never on two rows.
func TestAStateSentenceThatIsTheMessageIsOnOneRowAndOutlivesIt(t *testing.T) {
	r := readOnlyFolder(t, "d/a.txt")
	m := openedWritable(t, r.Root)
	afterGit(t, unmeasuredError)
	s := pressEnterOn(t, m, "feat")
	res := s.f.work().(GitOpResultMsg)
	shown, after := settledBoth(t, s.g, s.m, res)
	const want = "Switch did not complete: HEAD is on feat, 1 file not updated"

	if got := footerNow(shown); got != want || shown.footer.Level() != components.LevelError {
		t.Fatalf("the message is %q at %v", got, shown.footer.Level())
	}
	if rows := rowsContaining(shown, "not updated"); len(rows) != 1 {
		t.Errorf("the state is on %d rows while its message shows: %q", len(rows), rows)
	}
	gone := expired(t, after)
	if rows := rowsContaining(gone, "not updated"); len(rows) != 1 || rows[0] != want {
		t.Errorf("once the message ran out the state is %q", rows)
	}
}

// ---- 80 columns, whatever the name of the branch ----

func TestTheStateOfAPartialSwitchFitsEightyColumnsWhateverTheBranch(t *testing.T) {
	branch := "feature/" + strings.Repeat("a-long-branch-name-", 5)
	p := cutShort(t, branch, "d/a.txt", "d/b.txt")
	for name, m := range map[string]Model{"the message on screen": p.shown, "the message gone": expired(t, p.after)} {
		rows := footerRows(m, 80)
		var state string
		for _, row := range rows {
			if strings.HasPrefix(row, stateLinePrefix) {
				state = row
			}
		}
		if state == "" || !strings.HasSuffix(state, ", 2 files not updated") || !strings.Contains(state, "…") {
			t.Errorf("%s: the state is %q (the end must say the count and the branch be cut)", name, state)
		}
		for i, row := range strings.Split(m.RenderFooter(80), "\n") {
			if w := ansi.StringWidth(row); w > 80 {
				t.Errorf("%s: footer line %d is %d cells wide", name, i, w)
			}
		}
	}
}

// ---- where it is not ----

// The state is the model's: the result of a switch of another repository is not taken, and a view of another
// repository says nothing of it.
func TestTheStateOfAPartialSwitchIsNoOtherRepositorys(t *testing.T) {
	p := cutShort(t, "feat", "d/a.txt")
	other := gitrepo.New(t)
	om := openedWritable(t, other.Root)
	if got := stateRow(t, om); got != "" {
		t.Fatalf("a view that switched nothing says %q", got)
	}
	om, _ = feed(t, om, p.res)
	if got := stateRow(t, om); got != "" {
		t.Errorf("the result of another repository's switch was taken: %q", got)
	}
	if got, want := om.GetFooterHeight(), p.before.GetFooterHeight(); got != want {
		t.Errorf("the footer is %d lines, want %d", got, want)
	}
	// and a view built again for the same repository (the router builds one at every entry from `ws`) starts clean
	fresh := openedWritable(t, p.r.Root)
	if got := stateRow(t, fresh); got != "" {
		t.Errorf("a new view of the repository says %q", got)
	}
}

// ---- the help (Rule 114) ----

// The help of the Branches level in the state a cut short switch leaves holds: every key it cites still acts, and the
// keys of the level are all there.
func TestTheHelpHoldsWhileTheStateOfAPartialSwitchIsShown(t *testing.T) {
	p := cutShort(t, "feat", "d/a.txt")
	m := onLevel(t, expired(t, p.after), keymap.GitBranches)
	if stateRow(t, m) == "" {
		t.Fatal("the scenario is not the one where the state is shown")
	}
	gitgraphtest.AssertHelp(t, keymap.GitBranches, m.GetHelpContent(), helpCheck(m))
}

// The section "Switching branches" says what the footer now says: a switch git cut short is a failure (git can exit
// 0 for it), the cause is the message, the state is the line that stays, ctrl+r reads it again, and it is not
// counted when it cannot be. The current text only says "a switch that fails half way says where HEAD is".
func TestTheHelpSaysWhatAnUnfinishedSwitchLooksLike(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	var body string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Switching branches" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("no section Switching branches")
	}
	for _, want := range []string{
		"Switch did not complete", // the line, by its words
		"not updated",             // what it counts
		"no file was changed",     // the other state
		keymap.Refresh,            // the line is recomputed by the reading the key makes
		gitgraph.SwitchFileFailed("x").Text[:len("Cannot update")], // the cause the message says
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the help of the switch does not say %q", want)
		}
	}
	if strings.Contains(body, "a switch that fails half way says where HEAD is and what git said is in the log") {
		t.Error("the help still describes the old single sentence")
	}
}
