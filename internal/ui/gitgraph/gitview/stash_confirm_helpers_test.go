package gitview

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-35 (DEVDESK-924), step 5: the confirmation `N` at the Stash level opens before anything is stashed. The contract the
// tests hold (package gitview; red until the story's code exists):
//
//	Model.stashConfirm *stashConfirm   // the open confirmation, nil otherwise; it holds the keyboard (InEditMode)
//
// What it shows, as lines of the frame once the border and the padding are taken away and the blank lines dropped:
//
//	Stash <n> file(s), including <m> untracked?     the FIRST line, exactly; n counts the DISTINCT paths of the Changes level
//	                                                (a file both staged and modified is one), m the untracked ones; components.Plural
//	                                                grammar (`1 file`, `3 files`), `untracked` never takes an s
//	Ignored files are not included.                 the SECOND line
//	<marker> <path>                                 one line per file, the path through components.Printable, a short marker
//	                                                (staged, modified, untracked: three distinct, non-empty ones of at most
//	                                                three cells); at most 20 of them in the frame
//	+<k> more                                       when the list is longer than the frame holds, k being the files not shown
//	... Yes ... No ...                              the buttons, No having the focus
//
// The keys: left and right move between the buttons, enter answers the focused one, esc answers No, up and down (and pgup and
// pgdown) scroll the list and do nothing else (the table of the level under the modal never sees them, Rule 135), space
// answers nothing. The answer is numbered like the other confirmations of the view: one that comes from a confirmation that is
// not the open one does nothing. Yes re-reads the status and compares it with the list shown; only an unchanged list starts
// the write (startWrite(m.stashWrite())). Nothing is written, started or registered before Yes.

// stashWorld is a repository with exactly this many staged files (new ones), modified files (committed, then changed) and
// untracked files, and an ignored file the stash never takes.
func stashWorld(t *testing.T, staged, modified, untracked int) *gitrepo.Repo {
	t.Helper()
	r := stashBase(t)
	for i := 1; i <= modified; i++ {
		commitFileAs(r, fmt.Sprintf("m%02d.txt", i), "base\n")
	}
	for i := 1; i <= modified; i++ {
		r.WriteFile(fmt.Sprintf("m%02d.txt", i), "changed\n")
	}
	for i := 1; i <= staged; i++ {
		name := fmt.Sprintf("s%02d.txt", i)
		r.WriteFile(name, "staged\n")
		literalAdd(t, r, name)
	}
	for i := 1; i <= untracked; i++ {
		r.WriteFile(fmt.Sprintf("u%02d.txt", i), "untracked\n")
	}
	r.WriteFile("debug.log", "ignored\n")
	return r
}

// askStash opens the repository on the Stash level and presses N: the confirmation is open, and nothing else happened.
func askStash(t *testing.T, r *gitrepo.Repo) *flow {
	t.Helper()
	f := onStash(t, r)
	return openStashConfirm(t, f)
}

// openStashConfirm presses N on a flow that is on the Stash level.
func openStashConfirm(t *testing.T, f *flow) *flow {
	t.Helper()
	f.key(keymap.New)
	if f.m.stashConfirm == nil {
		text, level := f.said()
		t.Fatalf("N at the Stash level did not open the confirmation (footer %q at %v, started %v)", text, level, f.started())
	}
	return f
}

// yes moves the focus from No to Yes and answers it.
func (f *flow) yes() *flow { return f.key("left", "enter") }

// resize hands the view a new size.
func (f *flow) resize(width, height int) *flow {
	f.t.Helper()
	f.m, _ = feed(f.t, f.m, tea.WindowSizeMsg{Width: width, Height: height})
	return f
}

// confirmLines are the lines of the frame between the border and the padding, without the blank ones.
func confirmLines(frame string) []string {
	var out []string
	for _, l := range strings.Split(stripANSI(frame), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "┌") || strings.HasPrefix(l, "└") || strings.HasPrefix(l, "╭") || strings.HasPrefix(l, "╰") {
			continue
		}
		if l = strings.TrimSpace(strings.Trim(l, "│")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// buttonsAt is the index of the line that holds the two buttons, -1 when there is none.
func buttonsAt(lines []string) int {
	return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Yes") && strings.Contains(l, "No") })
}

// moreLine says the line is the indicator of the files the list does not show.
func moreLine(l string) bool { return strings.HasPrefix(l, "+") && strings.Contains(l, " more") }

// fileLinesOf are the lines of the list: between the sentence about the ignored files and the buttons, the indicator apart.
func fileLinesOf(t *testing.T, frame string) []string {
	t.Helper()
	lines := confirmLines(frame)
	b := buttonsAt(lines)
	if b < 2 {
		t.Fatalf("the frame has no buttons after two lines of text:\n%s", stripANSI(frame))
	}
	return slices.DeleteFunc(slices.Clone(lines[2:b]), moreLine)
}

var visibleUntracked = regexp.MustCompile(`u\d\d\.txt$`)

// visibleNames are the files u01.txt... the frame lists, in the order they are shown.
func visibleNames(t *testing.T, f *flow) []string {
	t.Helper()
	var out []string
	for _, l := range fileLinesOf(t, f.m.Render()) {
		if name := visibleUntracked.FindString(l); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// lineOf is the line of the list that ends with the path as the view draws it.
func lineOf(lines []string, drawn string) (string, bool) {
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasSuffix(l, drawn) })
	if i < 0 {
		return "", false
	}
	return lines[i], true
}

// markerOf is what stands before the path on its line.
func markerOf(line, drawn string) string { return strings.TrimSpace(strings.TrimSuffix(line, drawn)) }

// stashSentence is the first line the confirmation says.
func stashSentence(files, untracked int) string {
	noun := "files"
	if files == 1 {
		noun = "file"
	}
	return fmt.Sprintf("Stash %d %s, including %d untracked?", files, noun, untracked)
}

const ignoredSentence = "Ignored files are not included."

// noStartYet holds what every "nothing was done" outcome shares: no start of git for the stash, no run in the registry, no
// entry on the stack, nothing in the memory (its directory is not even made), and the repository as it was.
func noStartYet(t *testing.T, f *flow, spies *commitSpies, r *gitrepo.Repo, before string) {
	t.Helper()
	noStartYetOn(t, f, spies, r, before, nil)
}

// noStartYetOn is noStartYet for a repository that held entries before the confirmation opened: the stack is compared with
// the one given (the commits of its entries, newest first), not with an empty one.
func noStartYetOn(t *testing.T, f *flow, spies *commitSpies, r *gitrepo.Repo, before string, stack []string) {
	t.Helper()
	if f.started() || spies.count() != 0 || len(f.g.reg.Snapshot()) != 0 {
		t.Errorf("something started: write %v, %d start(s) of git, %d run(s) in the registry", f.started(), spies.count(), len(f.g.reg.Snapshot()))
	}
	if got := stackOf(r); !slices.Equal(got, stack) {
		t.Errorf("the stack holds %v, want %v", got, stack)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v", got)
	}
	if m, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".devdesk", "data", "git-stash", "*")); len(m) != 0 {
		t.Errorf("the memory wrote %v before the stash was asked for", m)
	}
	if snapshot(t, r) != before {
		t.Error("the repository changed")
	}
}

// readStatus reads the status of the repository the way the view's own read does.
func readStatus(t *testing.T, r *gitrepo.Repo) gitread.Status {
	t.Helper()
	st, err := gitread.ReadStatus(t.Context(), r.Root, gitread.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// outcomeOf is the footer a Yes ended with, and the result of the write when one was started (nil when the view said no
// before starting anything: both designs are the story's, what the user reads is the same).
func outcomeOf(f *flow) (text string, level components.Level, res *GitOpResultMsg) {
	f.t.Helper()
	t, l := f.said()
	if f.started() {
		r := f.result()
		return f.g.footer, f.g.level, &r
	}
	return t, l, nil
}

// assertFrameFilled is the frame check of Rule 115 for a frame that holds a button, the convention of the repository
// (assertFilled of internal/app/cluster_create_test.go): exactly height rows of width cells, none on the terminal's default
// background. testutil.AssertPainted asks every cell for the one background of the theme, which a button, drawn on its own
// background by theme.RenderButton, can never give (stage-all's confirmation fails it the same way).
func assertFrameFilled(t *testing.T, frame string, width, height int) {
	t.Helper()
	rows := testutil.Cells(frame)
	if len(rows) != height {
		t.Errorf("the frame has %d rows, want %d", len(rows), height)
	}
	for r, row := range rows {
		if len(row) != width {
			t.Errorf("row %d has %d cells, want %d (the width of the frame)", r, len(row), width)
			break
		}
	}
	if bare := testutil.BareCells(frame); len(bare) > 0 {
		t.Errorf("%d cells are on the terminal's default background (Rule 115), first %+v", len(bare), bare[0])
	}
}
