package gitview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// GG-15: the status of the repository. The branch part of the header, the list of the changed
// files with their state, a detached HEAD, a long list, awkward names and when it is read.

func headerOf(m Model) map[string]string {
	out := map[string]string{}
	for _, h := range m.GetHeaderInfo("ctx") {
		out[h.Key] = h.Value
	}
	return out
}

// A branch with an upstream says the branch, the upstream and `⇡n ⇣m`, from `%(upstream:track)`.
func TestTheHeaderSaysTheUpstreamAndHowFarTheBranchIsFromIt(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	m := opened(t, r.Root)
	h := headerOf(m)
	if h["Branch"] != "main" || h["Upstream"] != "origin/main" || h["Tracking"] != "⇡0 ⇣0" {
		t.Errorf("header of a branch level with its upstream = %v", h)
	}

	r.CommitFile("local.txt", "local\n", "a local commit")
	other := r.Remotes["origin"].Clone("other")
	other.CommitFile("remote-1.txt", "1\n", "first upstream commit")
	other.CommitFile("remote-2.txt", "2\n", "second upstream commit")
	other.Git("push", "origin", "HEAD:main")
	r.Git("fetch", "origin")

	m = opened(t, r.Root)
	h = headerOf(m)
	if h["Upstream"] != "origin/main" || h["Tracking"] != "⇡1 ⇣2" {
		t.Errorf("header of a diverged branch = %v, want origin/main and ⇡1 ⇣2", h)
	}
}

// With no upstream the header says so and counts nothing; an upstream that was deleted says gone.
func TestTheHeaderSaysWhenThereIsNoUpstreamOrItIsGone(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	if h := headerOf(m); h["Upstream"] != "none" || h["Tracking"] != "-" {
		t.Errorf("header with no upstream = %v", h)
	}

	r := gitrepo.WithRemotes(t)
	r.Git("update-ref", "-d", "refs/remotes/origin/main")
	m = opened(t, r.Root)
	if h := headerOf(m); h["Upstream"] != "origin/main (gone)" || h["Tracking"] != "-" {
		t.Errorf("header with a gone upstream = %v", h)
	}
}

// Until the first read answers the header has its lines and a dash on each: it does not move.
func TestTheBranchPartOfTheHeaderIsADashUntilTheFirstReadAnswers(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	h := headerOf(m)
	for _, k := range []string{"Branch", "Upstream", "Tracking"} {
		if h[k] != "-" {
			t.Errorf("%s = %q before any read, want a dash", k, h[k])
		}
	}
}

// When the list of the references does not hold the current branch (a read that failed, or a
// list cut at its cap), the status header names the same branch with its counts.
func TestTheStatusHeaderIsTheSecondSourceOfTheUpstream(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{Head: gitread.HeadInfo{Branch: "main", Commit: strings.Repeat("a", 40)}}})
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: gitread.Status{Branch: gitread.BranchStatus{
		Head: "main", Upstream: "origin/main", HasCounts: true, Ahead: 3, Behind: 4}}})
	if h := headerOf(m); h["Upstream"] != "origin/main" || h["Tracking"] != "⇡3 ⇣4" {
		t.Errorf("header = %v", h)
	}
	// the references, read, win: they hold the current branch
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Branches: []gitread.Ref{
		{Kind: gitread.RefBranch, Name: "main", Full: "refs/heads/main", Current: true, Upstream: "origin/trunk", Track: gitread.Track{Ahead: 1}}}}})
	if h := headerOf(m); h["Upstream"] != "origin/trunk" || h["Tracking"] != "⇡1 ⇣0" {
		t.Errorf("header = %v", h)
	}
}

// The name of an upstream is the repository's own text: it is drawn as plain text.
func TestTheUpstreamNameIsMadeDrawable(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{Head: gitread.HeadInfo{Branch: "main", Commit: strings.Repeat("a", 40)}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Branches: []gitread.Ref{
		{Kind: gitread.RefBranch, Name: "main", Full: "refs/heads/main", Current: true, Upstream: "o/\x1b[31mred\x1b[0m\u202e"}}}})
	got := headerOf(m)["Upstream"]
	if strings.ContainsAny(got, "\x1b\u202e") {
		t.Errorf("the upstream reached the header with a control in it: %q", got)
	}
}

// A detached HEAD says `HEAD detached at <short sha>` at Warn in the header and in the footer,
// and no branch is marked as the current one.
func TestADetachedHeadIsSaidInTheHeaderAtWarnAndNoBranchIsCurrent(t *testing.T) {
	r := gitrepo.Detached(t)
	m, _ := feed(t, opened(t, r.Root), tea.WindowSizeMsg{Width: 200, Height: testHeight})
	short := r.Head()[:shortHashCells]
	want := "HEAD detached at " + short

	info := m.GetHeaderInfo("ctx")
	var branch string
	for _, h := range info {
		if h.Key == "Branch" {
			branch = h.Value
			if got, want := h.Style.GetForeground(), theme.HeaderWarnValueStyle().GetForeground(); got != want {
				t.Errorf("the detached HEAD is not in the warning colour of the header: %v, want %v", got, want)
			}
		}
	}
	if branch != want {
		t.Errorf("Branch = %q, want %q", branch, want)
	}
	if h := headerOf(m); h["Upstream"] != "-" || h["Tracking"] != "-" {
		t.Errorf("a detached HEAD tracks nothing, header = %v", h)
	}
	if text, level := statusOf(m); !strings.Contains(text, want) || level != components.LevelWarning {
		t.Errorf("footer = %q (%v)", text, level)
	}
	m = onLevel(t, m, keymap.GitBranches)
	for _, row := range m.branches.Items() {
		if row.Ref.Current {
			t.Errorf("%s is marked current on a detached HEAD", row.name)
		}
	}
}

// The header's column is a quarter of the terminal: a sentence that does not fit gives way to a
// shorter wording, never to a cut that hides that the HEAD is detached.
func TestTheDetachedSentenceGivesWayToAShorterWordingWhenItDoesNotFit(t *testing.T) {
	r := gitrepo.Detached(t)
	short := r.Head()[:shortHashCells]
	m := opened(t, r.Root)
	for width, wantPrefix := range map[int]string{200: "HEAD detached at ", 130: "detached at ", 120: "detached " + short, 80: "(detached)"} {
		sizedModel, _ := feed(t, m, tea.WindowSizeMsg{Width: width, Height: 30})
		got := headerOf(sizedModel)["Branch"]
		if !strings.HasPrefix(got, wantPrefix) {
			t.Errorf("at %d cells Branch = %q, want it to start with %q", width, got, wantPrefix)
		}
	}
}

// A repository with a file of each state lists every file with its state.
func TestEveryStateOfAFileIsListedWithItsState(t *testing.T) {
	r := gitrepo.New(t)
	for _, f := range []string{"modified.txt", "deleted.txt", "renamed.txt", "both.txt", "conflict.txt", "moved-edited.txt"} {
		r.CommitFile(f, "base\n", "add "+f)
	}
	// its own content, so git does not read the removal and the move as one rename
	r.CommitFile("removed.txt", "nothing like the others\n", "add removed.txt")
	r.Git("checkout", "-q", "-b", "other")
	r.CommitFile("conflict.txt", "other\n", "other side")
	r.Git("checkout", "-q", "main")
	r.CommitFile("conflict.txt", "main\n", "main side")
	if res := r.Try("merge", "other"); res.Err == nil {
		t.Fatal("the merge did not conflict")
	}
	r.WriteFile("modified.txt", "changed\n")
	if err := os.Remove(r.Path("deleted.txt")); err != nil {
		t.Fatal(err)
	}
	r.Git("mv", "renamed.txt", "moved.txt")
	r.Git("rm", "-q", "removed.txt")
	r.Git("mv", "moved-edited.txt", "moved-edited-new.txt")
	r.WriteFile("moved-edited-new.txt", "edited after the move\n")
	r.WriteFile("both.txt", "staged\n")
	r.Git("add", "both.txt")
	r.WriteFile("both.txt", "staged and then changed\n")
	r.WriteFile("staged-new.txt", "new\n")
	r.Git("add", "staged-new.txt")
	r.WriteFile("untracked.txt", "u\n")

	m := onLevel(t, opened(t, r.Root), keymap.GitChanges)
	got := map[string]string{}
	for _, row := range m.changes.Items() {
		got[row.Area.String()+" "+row.path] = row.what
	}
	want := map[string]string{
		"Unstaged modified.txt":                            "modified",
		"Unstaged deleted.txt":                             "deleted",
		"Staged renamed.txt → moved.txt":                   "renamed",
		"Staged removed.txt":                               "deleted",
		"Staged moved-edited.txt → moved-edited-new.txt":   "renamed",
		"Unstaged moved-edited.txt → moved-edited-new.txt": "modified",
		"Staged both.txt":                                  "modified",
		"Unstaged both.txt":                                "modified",
		"Staged staged-new.txt":                            "added",
		"Untracked untracked.txt":                          "new file",
		"Conflict conflict.txt":                            "both modified",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%q: %q, want %q (rows: %v)", k, got[k], w, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the level lists %d rows, want %d: %v", len(got), len(want), got)
	}
	// every state is on screen, in plain text
	screenText := ansi.Strip(m.Render())
	for _, word := range []string{"Staged", "Unstaged", "Untracked", "Conflict", "moved.txt"} {
		if !strings.Contains(screenText, word) {
			t.Errorf("the table does not show %q:\n%s", word, screenText)
		}
	}
}

// A submodule is listed as one, by the commit it points at: the status never looks inside it.
func TestASubmoduleIsListedAsASubmodule(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	sub := r.Submodules["libs/sub"]
	sub.CommitFile("more.txt", "more\n", "a new commit in the submodule")

	m := onLevel(t, opened(t, r.Root), keymap.GitChanges)
	rows := m.changes.Items()
	if len(rows) != 1 || rows[0].File.Path != "libs/sub" || !rows[0].File.Submodule.Is {
		t.Fatalf("rows = %+v, want the one submodule", rows)
	}
	if rows[0].Area != areaUnstaged || rows[0].what != "submodule: new commits" {
		t.Errorf("the submodule is %v %q", rows[0].Area, rows[0].what)
	}

	r.Git("add", "libs/sub")
	m = onLevel(t, opened(t, r.Root), keymap.GitChanges)
	rows = m.changes.Items()
	if len(rows) != 1 || rows[0].Area != areaStaged || rows[0].what != "submodule modified" {
		t.Errorf("the staged submodule is %+v", rows)
	}
}

func TestTheWordsOfAConflictAndOfASubmodule(t *testing.T) {
	for pair, want := range map[string]string{"DD": "both deleted", "AU": "added by us", "UD": "deleted by them",
		"UA": "added by them", "DU": "deleted by us", "AA": "both added", "UU": "both modified", "XY": "conflict"} {
		f := gitread.StatusFile{Kind: gitread.FileUnmerged, Index: pair[0], Worktree: pair[1]}
		if got := conflictWord(f); got != want {
			t.Errorf("%s: %q, want %q", pair, got, want)
		}
	}
	sub := gitread.StatusFile{Kind: gitread.FileOrdinary, Index: '.', Worktree: 'M',
		Submodule: gitread.Submodule{Is: true, CommitChanged: true, ModifiedContent: true, Untracked: true}}
	if got := changeWord(sub, areaUnstaged); got != "submodule: new commits, modified content, untracked content" {
		t.Errorf("unstaged submodule: %q", got)
	}
	if got := changeWord(gitread.StatusFile{Index: 'D', Submodule: gitread.Submodule{Is: true}}, areaStaged); got != "submodule deleted" {
		t.Errorf("deleted submodule: %q", got)
	}
}

// 10 000 untracked files in a repository whose index is locked: the status is read in a Cmd,
// takes no lock, shows the first 5 000 and says how many more there are.
func TestTenThousandUntrackedFilesAreReadOffTheInterfaceWithoutALockAndCapped(t *testing.T) {
	r := gitrepo.Locked(t)
	const total = 10000
	for i := range total {
		r.WriteFile(fmt.Sprintf("u%05d.txt", i), "x\n")
	}
	lock := filepath.Join(r.GitDir, "index.lock")
	isolate(t)
	c := counting()
	m := sized(withReader(New(r.Root), c.reader))

	m, cmd := feed(t, m, enteredMsg{})
	if c.reads.Load() != 0 {
		t.Fatal("Update read the repository itself")
	}
	m = drive(t, m, cmd)

	if _, err := os.Stat(lock); err != nil {
		t.Errorf("the lock a crashed git left is gone: %v", err)
	}
	if got := len(m.changes.Items()); got != gitread.MaxFiles {
		t.Errorf("the level lists %d rows, want the cap of %d", got, gitread.MaxFiles)
	}
	m = onLevel(t, m, keymap.GitChanges)
	want := fmt.Sprintf("and %d more files not shown", total-gitread.MaxFiles)
	if text, _ := statusOf(m); !strings.Contains(text, want) {
		t.Errorf("footer = %q, want it to say %q", text, want)
	}
	if got := headerOf(m)["Changes"]; got != fmt.Sprint(gitread.MaxFiles) {
		t.Errorf("the header counts %s changes", got)
	}
}

// A name with a space, a letter that is not ASCII, a line feed or a leading dash is exact in the
// row (it comes from the NUL-separated output) and plain text on screen.
func TestAwkwardFileNamesAreExactInTheRowsAndPlainOnScreen(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold a line feed there")
	names := []string{"with space.txt", "naïve-ブランチ.txt", "line\nbreak.txt", "-dash.txt", "esc\x1b[31mred.txt"}
	r := gitrepo.New(t)
	for _, n := range names {
		r.WriteFile(n, "x\n")
	}
	m := onLevel(t, opened(t, r.Root), keymap.GitChanges)

	exact := map[string]bool{}
	for _, row := range m.changes.Items() {
		exact[row.File.Path] = true
	}
	out := ansi.Strip(m.Render())
	for _, n := range names {
		if !exact[n] {
			t.Errorf("%q is not in the rows as it is", n)
		}
		if shown := components.Printable(n); !strings.Contains(out, shown) {
			t.Errorf("%q is not on screen as %q:\n%s", n, shown, out)
		}
	}
	raw := m.Render()
	for _, bad := range []string{"\x1b[31m", "line\nbreak"} {
		if strings.Contains(raw, bad) {
			t.Errorf("%q reached the screen", bad)
		}
	}
}

// The status is read when the view opens, on ctrl+r and when the terminal gets the focus back,
// and by nothing else.
func TestTheStatusIsReadOnEntryOnCtrlRAndOnTheReturnOfTheFocusOnly(t *testing.T) {
	r := newRepo(t)
	isolate(t)
	c := counting()
	m := sized(withReader(New(r.Root), c.reader))
	m = drive(t, m, m.Init())
	if c.reads.Load() == 0 {
		t.Fatal("entering the view read nothing")
	}

	statusReads := func(msg tea.Msg) (Model, int) {
		before := c.reads.Load()
		next, cmd := feed(t, m, msg)
		drive(t, next, cmd)
		return next, int(c.reads.Load() - before)
	}
	for name, msg := range map[string]tea.Msg{
		"a blur":                       shared.TerminalFocusMsg{Focused: false},
		"a focus that follows no blur": shared.TerminalFocusMsg{Focused: true},
		"the animation frame":          jobs.FrameMsg{Blink: true},
		"a window size":                tea.WindowSizeMsg{Width: 100, Height: 30},
	} {
		if _, n := statusReads(msg); n != 0 {
			t.Errorf("%s read the repository (%d reads)", name, n)
		}
	}
	if _, n := statusReads(shared.TerminalFocusMsg{Focused: true, Resume: true}); n == 0 {
		t.Error("the return of the focus did not read the repository again")
	}
	if _, n := statusReads(testutil.Key("ctrl+r")); n == 0 {
		t.Error("ctrl+r did not read the repository again")
	}
}

// A file changed while the terminal was away is there when it comes back.
func TestAChangeMadeWhileTheTerminalWasAwayShowsOnReturn(t *testing.T) {
	r := newRepo(t)
	m := onLevel(t, opened(t, r.Root), keymap.GitChanges)
	if len(m.changes.Items()) != 0 {
		t.Fatal("the repository is not clean")
	}
	r.WriteFile("later.txt", "x\n")
	m, cmd := feed(t, m, shared.TerminalFocusMsg{Focused: true, Resume: true})
	m = drive(t, m, cmd)
	if rows := m.changes.Items(); len(rows) != 1 || rows[0].File.Path != "later.txt" {
		t.Errorf("rows = %+v", rows)
	}
}

// A read under way when the focus returns is replaced: the answer of the older one is dropped.
func TestTheReturnOfTheFocusReplacesAReadUnderWay(t *testing.T) {
	r := newRepo(t)
	isolate(t)
	m := sized(New(r.Root))
	m, first := feed(t, m, enteredMsg{})
	gen := m.gen
	m, second := feed(t, m, shared.TerminalFocusMsg{Focused: true, Resume: true})
	if m.gen == gen || second == nil {
		t.Fatal("the focus did not start a new generation")
	}
	late := drive(t, m, first)
	if late.pending != partFacts {
		t.Errorf("the answer of the older generation settled a read of the new one (pending %v)", late.pending)
	}
}

// What the level shows is read in a Cmd with the status as git prints it: a measure of the
// price of drawing the cap of 5 000 rows, kept as a benchmark.
func BenchmarkTheChangesLevelWithTheCapOfRows(b *testing.B) {
	files := make([]gitread.StatusFile, gitread.MaxFiles)
	for i := range files {
		files[i] = gitread.StatusFile{Kind: gitread.FileUntracked, Path: fmt.Sprintf("dir/untracked-%05d.txt", i)}
	}
	st := gitread.Status{Files: files, Total: len(files)}
	m := New("/repo")
	m.resize(100, 30)
	b.ResetTimer()
	for range b.N {
		m.setStatus(st)
		_ = m.changes.View()
	}
}

// Each atypical repository of the harness has a status level that reads and says what is true of
// it: the branch, the upstream, the files, with no row made up for a state the repository lacks.
func TestTheStatusOfEveryAtypicalRepository(t *testing.T) {
	type check struct {
		name   string
		repo   func(t testing.TB) *gitrepo.Repo
		touch  func(r *gitrepo.Repo)
		branch string
		// files are the rows of Changes, as "Area path what"
		files []string
	}
	untracked := func(r *gitrepo.Repo) { r.WriteFile("new.txt", "x\n") }
	for _, c := range []check{
		{"empty", gitrepo.Empty, untracked, "main (no commits)", []string{"Untracked new.txt new file"}},
		// the files of the old branch are staged on the new one
		{"unborn branch", gitrepo.Unborn, nil, "unborn (no commits)",
			[]string{"Staged README.md added", "Staged src/a.txt added", "Staged src/b.txt added"}},
		{"shallow", gitrepo.Shallow, untracked, "main", []string{"Untracked new.txt new file"}},
		{"bare", gitrepo.Bare, nil, "main", nil},
		{"linked worktree", gitrepo.Worktree, untracked, "feature", []string{"Untracked new.txt new file"}},
		{"partial clone", gitrepo.Partial, untracked, "main", []string{"Untracked new.txt new file"}},
		{"detached", gitrepo.Detached, untracked, "", []string{"Untracked new.txt new file"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.repo(t)
			if c.touch != nil {
				c.touch(r)
			}
			m := onLevel(t, opened(t, r.Root), keymap.GitChanges)
			if m.repoFail != nil || m.levelFail[levelIndex(keymap.GitChanges)] != nil {
				t.Fatalf("the status could not be read: %+v %+v", m.repoFail, m.levelFail)
			}
			var got []string
			for _, row := range m.changes.Items() {
				got = append(got, row.Area.String()+" "+row.path+" "+row.what)
			}
			if strings.Join(got, "|") != strings.Join(c.files, "|") {
				t.Errorf("Changes = %v, want %v", got, c.files)
			}
			h := headerOf(m)
			if c.branch != "" && h["Branch"] != c.branch {
				t.Errorf("Branch = %q, want %q", h["Branch"], c.branch)
			}
			if c.name == "detached" && !strings.Contains(h["Branch"], "detached") {
				t.Errorf("Branch = %q", h["Branch"])
			}
			if h["Changes"] != fmt.Sprint(len(c.files)) {
				t.Errorf("the header counts %s changes, want %d", h["Changes"], len(c.files))
			}
			if h["Upstream"] == "" || h["Tracking"] == "" {
				t.Errorf("the branch part of the header has an empty line: %v", h)
			}
		})
	}
}

// The references speak for HEAD only when they name its branch: a list left over from before a
// switch (the read of the references failed after it) must not give the new branch the old one's
// upstream, in the header or in the availability of F and Z.
func TestAListOlderThanHeadDoesNotSpeakForTheNewBranch(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{Head: gitread.HeadInfo{Branch: "main", Commit: strings.Repeat("a", 40)}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Branches: []gitread.Ref{
		{Kind: gitread.RefBranch, Name: "main", Full: "refs/heads/main", Current: true, Upstream: "origin/main", Track: gitread.Track{Ahead: 2}}}}})
	if h := headerOf(m); h["Upstream"] != "origin/main" || h["Tracking"] != "⇡2 ⇣0" {
		t.Fatalf("header = %v", h)
	}
	// HEAD moves to feature; the references are not read again
	m.facts.Head.Branch = "feature"
	if h := headerOf(m); h["Upstream"] != "-" || h["Tracking"] != "-" {
		t.Errorf("the old list spoke for the new branch: %v", h)
	}
	if up, known := m.currentUpstream(); known || up != "" {
		t.Errorf("currentUpstream = %q, %v", up, known)
	}
	// the status header names the new branch: that is the source then
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: gitread.Status{Branch: gitread.BranchStatus{
		Head: "feature", Upstream: "origin/feature", HasCounts: true, Behind: 1}}})
	if h := headerOf(m); h["Upstream"] != "origin/feature" || h["Tracking"] != "⇡0 ⇣1" {
		t.Errorf("header = %v", h)
	}
}

// References that were read but do not hold the current branch (a list cut at its cap) leave the
// answer to the status header, for the header and for F and Z.
func TestAListThatDoesNotHoldTheCurrentBranchFallsBackToTheStatus(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{Head: gitread.HeadInfo{Branch: "zeta", Commit: strings.Repeat("a", 40)}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{TotalBranches: 9000, Branches: []gitread.Ref{
		{Kind: gitread.RefBranch, Name: "alpha", Full: "refs/heads/alpha"}}}})
	if up, known := m.currentUpstream(); known {
		t.Fatalf("the upstream is known (%q) before any source holds the branch", up)
	}
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: gitread.Status{Branch: gitread.BranchStatus{
		Head: "zeta", Upstream: "origin/zeta", HasCounts: true, Ahead: 5}}})
	if h := headerOf(m); h["Upstream"] != "origin/zeta" || h["Tracking"] != "⇡5 ⇣0" {
		t.Errorf("header = %v", h)
	}
	if got := reasonOf(m, keymap.Fetch); got == gitgraph.ReasonNoUpstream.Text {
		t.Errorf("F says there is no upstream for a branch that has one")
	}
}

// F and Z read the upstream from the same place as the header: no upstream greys both with the
// registry's reason, and the same branch with one does not.
func TestFetchAndPublishFollowTheUpstreamTheHeaderShows(t *testing.T) {
	noUpstream := opened(t, newRepo(t).Root)
	for _, key := range []string{keymap.Fetch, keymap.Publish} {
		if got := reasonOf(noUpstream, key); got != gitgraph.ReasonNoUpstream.Text {
			t.Errorf("%s with no upstream: %q, want %q", key, got, gitgraph.ReasonNoUpstream.Text)
		}
	}
	tracked := opened(t, gitrepo.WithRemotes(t).Root)
	for _, key := range []string{keymap.Fetch, keymap.Publish} {
		if got := reasonOf(tracked, key); got == gitgraph.ReasonNoUpstream.Text {
			t.Errorf("%s with an upstream says there is none", key)
		}
	}
}

// An upstream that is gone reads the same from either source.
func TestAGoneUpstreamReadsTheSameFromEitherSource(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("update-ref", "-d", "refs/remotes/origin/main")
	m := opened(t, r.Root)
	fromRefs := headerOf(m)

	m.refsRead = false
	fromStatus := headerOf(m)
	if fromRefs["Upstream"] != "origin/main (gone)" || fromStatus["Upstream"] != fromRefs["Upstream"] || fromStatus["Tracking"] != "-" {
		t.Errorf("from the references %v, from the status %v", fromRefs, fromStatus)
	}
}
