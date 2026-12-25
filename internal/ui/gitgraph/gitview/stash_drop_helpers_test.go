package gitview

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-36a (DEVDESK-934, D247): the helpers of the tests of the Stash level (step 4) and of `D` (step 5). The contract of
// production they hold, besides the one in the header of each test file (package gitview, red until the story's code exists):
//
//	StashMemoryReadMsg{gen, Owned, Err}   // an Answer: the record of the entries of the view, read in a Cmd (stub: stash_drop_stub.go)
//	var stashForget = stashmem.RemoveOwned // the seam of the one call that forgets a dropped entry (stub: same file)
//	parseStashDropped(stdout) (rank, sha, ok) // reads `Dropped refs/stash@{n} (<sha>)` (stub: same file)
//
// A test of these files never calls isolate() twice (the second call would move HOME and lose the record the first one
// wrote): isolated() is called first, the entries are made and recorded, and only then is the view opened, with
// openKeepingHome. Everything that is global here (the seams stashRun, stashForget, the clock) is replaced for the
// duration of one test, so none of these tests calls t.Parallel.

// ownWorktree is the work tree the record gives the entries the view made: a short path, so that a confirmation shows it whole.
const ownWorktree = "/w/devdesk-a"

// notCreatedByDevDesk is the reason of `D` and `enter` on an entry the view did not make (Q1).
const notCreatedByDevDesk = "Not created by DevDesk"

// isolated is the one call that moves HOME (isolate) and skips where the writes of the view are greyed (D211).
func isolated(t *testing.T) {
	t.Helper()
	writable(t)
	isolate(t)
}

// pushEntries makes one entry per message with the raw command, oldest first, each from a file of its own, and returns the
// commits of the entries NEWEST FIRST, the order of the stash list. The work tree is clean at the end.
func pushEntries(t *testing.T, r *gitrepo.Repo, messages ...string) []string {
	t.Helper()
	var shas []string
	for i, msg := range messages {
		r.WriteFile(fmt.Sprintf("entry-%d.txt", i), msg+"\n")
		r.Git("stash", "push", "--include-untracked", "--message="+msg)
		sha := stackHead(r)
		if sha == "" || slices.Contains(shas, sha) {
			t.Fatalf("the stash of %q made no new entry", msg)
		}
		shas = append([]string{sha}, shas...)
	}
	return shas
}

// recordOwned records the entries as the view's, with the branch and the short work tree path of the helpers.
func recordOwned(t *testing.T, r *gitrepo.Repo, branch string, shas ...string) {
	t.Helper()
	for _, sha := range shas {
		if err := stashmem.AddOwned(commonDirOf(r), stashmem.Entry{SHA: sha, Branch: branch, Worktree: ownWorktree}); err != nil {
			t.Fatalf("recording %s: %v", short7(sha), err)
		}
	}
}

// openKeepingHome opens the repository writable, on the platform of the writes, with the HOME isolated() set.
func openKeepingHome(t *testing.T, repo string) Model {
	t.Helper()
	m := linux(sized(New(repo)))
	return drive(t, m, m.Init())
}

// openStash is the flow of a view opened on the Stash level, wide enough to hold every column.
func openStash(t *testing.T, r *gitrepo.Repo) *flow {
	t.Helper()
	f := newFlow(t, onLevel(t, openKeepingHome(t, r.Root), keymap.GitStash))
	return f.resize(160, 30)
}

// cursorOn puts the cursor of the Stash level on the entry with this commit.
func (f *flow) cursorOn(sha string) *flow {
	f.t.Helper()
	for i, row := range f.m.stashes.Visible() {
		if row.Entry.Commit == sha {
			f.m.stashes.SetCursor(i)
			return f
		}
	}
	f.t.Fatalf("the Stash level does not list %s", short7(sha))
	return f
}

// commitsListed are the commits the Stash level lists, in the order it lists them.
func commitsListed(m Model) []string {
	var out []string
	for _, row := range m.stashes.Items() {
		out = append(out, row.Entry.Commit)
	}
	return out
}

// memoryDir is where the record of the entries lives under the isolated HOME.
func memoryDir() string { return filepath.Join(os.Getenv("HOME"), ".devdesk", "data", "git-stash") }

// memoryFile is the one file of the record, "" when there is none.
func memoryFile(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(memoryDir(), "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) > 1 {
		t.Fatalf("the record is in %d files: %v", len(files), files)
	}
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

// memoryBytes is everything the record holds, file names and bytes, so that "nothing changed" is compared whole (a rewrite
// with the same entries moves nothing here, a rewrite with other ones does).
func memoryBytes(t *testing.T) string {
	t.Helper()
	entries, err := os.ReadDir(memoryDir())
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(memoryDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s: %s\n", name, raw)
	}
	return b.String()
}

// recordedSHAs are the commits the record names, newest first.
func recordedSHAs(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	var out []string
	for _, e := range ownedOf(t, r) {
		out = append(out, e.SHA)
	}
	return out
}

// stashTitles are the columns of the Stash level in the order the header draws them, as the header says them.
var stashTitles = []string{"Entry", "Message", "Date", "Branch", "SHA"}

// stashCells reads, from what the view draws, the cell of each column of the row whose line holds needle: the header gives
// where every column starts, and the row is cut there. A column the width of the window dropped is absent from the result.
func stashCells(t *testing.T, m Model, needle string) map[string]string {
	t.Helper()
	lines := strings.Split(stripANSI(m.Render()), "\n")
	header := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Entry") && strings.Contains(l, "Message") })
	if header < 0 {
		t.Fatalf("no header of the Stash level in the frame:\n%s", strings.Join(lines, "\n"))
	}
	var row string
	for _, l := range lines[header+1:] {
		if strings.Contains(l, needle) {
			row = l
			break
		}
	}
	if row == "" {
		t.Fatalf("no row holds %q:\n%s", needle, strings.Join(lines, "\n"))
	}
	type col struct {
		title string
		x     int
	}
	var cols []col
	for _, title := range stashTitles {
		if i := strings.Index(lines[header], title); i >= 0 {
			cols = append(cols, col{title, ansi.StringWidth(lines[header][:i])})
		}
	}
	out := map[string]string{}
	for i, c := range cols {
		end := ansi.StringWidth(row)
		if i+1 < len(cols) {
			end = cols[i+1].x
		}
		out[c.title] = strings.TrimSpace(strings.Trim(strings.TrimSpace(ansi.Cut(row, c.x, end)), "│"))
	}
	return out
}

// headerTitles are the titles of the Stash level, in the order the header draws them.
func headerTitles(t *testing.T, m Model) []string {
	t.Helper()
	for _, l := range strings.Split(stripANSI(m.Render()), "\n") {
		if !strings.Contains(l, "Entry") || !strings.Contains(l, "Message") {
			continue
		}
		type at struct {
			title string
			x     int
		}
		var found []at
		for _, title := range stashTitles {
			if i := strings.Index(l, title); i >= 0 {
				found = append(found, at{title, i})
			}
		}
		sort.Slice(found, func(a, b int) bool { return found[a].x < found[b].x })
		var out []string
		for _, f := range found {
			out = append(out, f.title)
		}
		return out
	}
	t.Fatal("no header of the Stash level in the frame")
	return nil
}

// ── step 5: the drop ────────────────────────────────────────────────────────────────────────────────────────

// dropWorld is a repository with n entries "entry 1" (the oldest) to "entry n" (the newest), shas[i] being the commit at
// rank i (stash@{i}), and the ranks in own recorded as the view's, branch main.
type dropWorld struct {
	r    *gitrepo.Repo
	shas []string
}

func newDropWorld(t *testing.T, n int, own ...int) dropWorld {
	t.Helper()
	isolated(t)
	r := stashBase(t)
	messages := make([]string, n)
	for i := range messages {
		messages[i] = fmt.Sprintf("entry %d", i+1)
	}
	w := dropWorld{r: r, shas: pushEntries(t, r, messages...)}
	for _, rank := range own {
		recordOwned(t, r, "main", w.shas[rank])
	}
	return w
}

// without is the stack with the commit gone, in the same order.
func without(stack []string, sha string) []string {
	return slices.DeleteFunc(slices.Clone(stack), func(s string) bool { return s == sha })
}

// pushLate makes one more entry the way another terminal would: it becomes stash@{0} and moves every other one down. The
// work tree is clean again at the end.
func pushLate(t *testing.T, r *gitrepo.Repo, name string) string {
	t.Helper()
	r.WriteFile(name+".txt", name+"\n")
	r.Git("stash", "push", "--include-untracked", "--message="+name)
	return stackHead(r)
}

// dropModalOpen says the confirmation of a drop is on screen and holds the keyboard.
func dropModalOpen(m Model) bool {
	return m.InEditMode() && strings.Contains(stripANSI(m.Render()), "Drop stash entry")
}

// askDrop puts the cursor on the entry and presses D: the confirmation must open.
func (f *flow) askDrop(sha string) *flow {
	f.t.Helper()
	f.cursorOn(sha).key(keymap.Delete)
	if !dropModalOpen(f.m) {
		text, level := f.said()
		f.t.Fatalf("D on %s did not open the confirmation (footer %q at %v, started %v)", short7(sha), text, level, f.started())
	}
	return f
}

// pickDrop moves the focus from Cancel to Drop and answers it.
func (f *flow) pickDrop() *flow { return f.key("left", "enter") }

// dropSpecs are the Specs of the drop among the starts of git a seam kept.
func dropSpecs(spies *commitSpies) []string {
	var out []string
	for _, s := range spies.all() {
		if s.Sub == "stash drop" {
			out = append(out, strings.Join(s.Revs, " "))
		}
	}
	return out
}

// writeSpecs are the subcommands of the Specs that write (the WriteLocal profile): what a drop must keep to one.
func writeSpecs(spies *commitSpies) []string {
	var out []string
	for _, s := range spies.all() {
		if s.Profile == gitexec.WriteLocal {
			out = append(out, s.Sub)
		}
	}
	return out
}

// afterExpiry is the footer after the message of the last write expired: only what is kept stays.
func afterExpiry(t *testing.T, m Model) string {
	t.Helper()
	m, _ = feed(t, m, components.ClearFooterMsg{ID: m.footer.ID()})
	return footerText(m)
}
