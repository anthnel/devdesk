package gitview

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-16: the Graph level lists the commits with their references, without the lanes.

// identityEnv is the environment of a raw git command that records an identity: the harness's own
// commands add it themselves, a raw `tag -a` or `commit-tree` needs it.
func identityEnv(r *gitrepo.Repo) []string {
	return append(r.Env(),
		"GIT_AUTHOR_NAME="+gitrepo.AuthorName, "GIT_AUTHOR_EMAIL="+gitrepo.AuthorEmail,
		"GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail,
		"GIT_AUTHOR_DATE=2021-03-04T05:06:07Z", "GIT_COMMITTER_DATE=2021-03-04T05:06:07Z")
}

// rawGit runs a raw git command with an identity and fails the test on an error.
func rawGit(t *testing.T, r *gitrepo.Repo, args ...string) string {
	t.Helper()
	res := r.TryWith(identityEnv(r), args...)
	if res.Err != nil {
		t.Fatalf("git %v: %v\n%s", args, res.Err, res.Stderr)
	}
	return strings.TrimRight(res.Stdout, "\r\n")
}

// rowOf is the row of the Graph table for a commit.
func rowOf(t *testing.T, m Model, hash string) commitRow {
	t.Helper()
	for _, r := range m.graph.Items() {
		if r.Commit.Hash == hash {
			return r
		}
	}
	t.Fatalf("commit %s is not in the table", hash)
	return commitRow{}
}

func TestACommitShowsItsBranchesItsTagsAndHead(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	tip := r.Head()
	r.Git("tag", "v1.0")
	rawGit(t, r, "tag", "-a", "-m", "annotated", "v2.0")
	r.Git("branch", "feature/x")
	m := opened(t, r.Root)

	row := rowOf(t, m, tip)
	for _, want := range []string{"HEAD -> main", "feature/x", "origin/main", "second/main", "tag: v1.0", "tag: v2.0"} {
		if !strings.Contains(row.refNames, want) {
			t.Errorf("the names of the tip %q do not hold %q", row.refNames, want)
		}
	}
	if !strings.HasPrefix(row.refs, "HEAD -> main, ") {
		t.Errorf("the cell %q does not start with HEAD and the branch it is on", row.refs)
	}
	if strings.Count(row.refNames, "main") != 3 { // HEAD -> main, origin/main, second/main
		t.Errorf("the checked out branch is said twice or not at all: %q", row.refNames)
	}
	// every name is short enough, and the cell says how many it left out
	if w := ansi.StringWidth(row.refs); w > maxRefsCells {
		t.Errorf("the cell is %d cells wide, the cap is %d", w, maxRefsCells)
	}
	if !strings.Contains(row.refs, " +") {
		t.Errorf("the cell %q does not say there are more names", row.refs)
	}
	// a commit with no reference has an empty cell
	for _, r := range m.graph.Items() {
		if r.Commit.Hash != tip && r.refs != "" {
			t.Errorf("a commit that no reference ends at shows %q", r.refs)
		}
	}
}

// Rule 122: a cell is plain text; the weight comes from the column's Style, applied after the cut.
func TestTheReferencesAreAPlainTextCellAndTheStyleIsTheColumns(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("tag", "v1.0")
	m := opened(t, r.Root)
	// the cursor is on another row, so the Style is the column's and not the selection's
	m, _ = press(t, m, "down")

	columns := graphColumns()
	var refs = -1
	for i, c := range columns {
		if c.Title == "Refs" {
			refs = i
		}
		for _, row := range m.graph.Items() {
			if cell := c.Cell(row); strings.ContainsRune(cell, '\x1b') {
				t.Errorf("column %q holds an escape sequence: %q", c.Title, cell)
			}
		}
	}
	if refs < 0 || columns[refs].Style == nil {
		t.Fatal("no Refs column with a Style")
	}
	if columns[refs].Cell(m.graph.Items()[0]) == "" {
		t.Fatal("the tip has no references to style")
	}
	frame := m.Render()
	if !strings.Contains(frame, "\x1b[") {
		t.Fatal("the frame has no style at all")
	}
	if !strings.Contains(ansi.Strip(frame), "HEAD -> main") {
		t.Errorf("the references are not on screen: %q", ansi.Strip(frame))
	}
	if bare := testutil.BareCells(frame); len(bare) != 0 {
		t.Errorf("%d bare cells", len(bare))
	}
}

func TestADetachedHeadIsLabelledAndNoBranchTakesIt(t *testing.T) {
	r := gitrepo.Detached(t)
	head := r.Head()
	m := opened(t, r.Root)
	if got := rowOf(t, m, head).refs; got != "HEAD" {
		t.Errorf("the detached commit shows %q, want HEAD", got)
	}
	for _, row := range m.graph.Items() {
		if strings.Contains(row.refs, "HEAD ->") {
			t.Errorf("a branch is said to be checked out: %q", row.refs)
		}
	}
	// main is one commit ahead of the detached HEAD and keeps its own name
	if got := m.graph.Items()[0].refs; !strings.Contains(got, "main") || strings.Contains(got, "HEAD") {
		t.Errorf("the tip shows %q", got)
	}
}

func TestAnUnbornHeadLabelsNoCommit(t *testing.T) {
	h := strings.Repeat("a", 40)
	d := decorator{
		byCommit:   map[string][]gitread.Ref{h: {{Kind: gitread.RefBranch, Name: "other", Commit: h}}},
		headBranch: "main", // unborn: a branch name and no commit
	}
	for _, hash := range []string{"", h} {
		for _, n := range d.names(hash) {
			if strings.Contains(n, "HEAD") {
				t.Errorf("an unborn HEAD labels commit %q with %q", hash, n)
			}
		}
	}
	if got := d.names(h); len(got) != 1 || got[0] != "other" {
		t.Errorf("names = %q", got)
	}
}

// A symbolic reference is an alias of a name that is listed itself: it is not a name of the commit.
func TestASymbolicReferenceIsNotANameOfTheCommit(t *testing.T) {
	h := strings.Repeat("a", 40)
	refs := gitread.RefList{Remotes: []gitread.Ref{
		{Kind: gitread.RefRemote, Name: "origin/HEAD", Full: "refs/remotes/origin/HEAD", Symbolic: "refs/remotes/origin/main", Commit: h},
		{Kind: gitread.RefRemote, Name: "origin/main", Full: "refs/remotes/origin/main", Commit: h},
	}}
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: gitread.CommitPage{Commits: []gitread.Commit{{Hash: h, Subject: "s"}}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: refs})
	row := m.graph.Items()[0]
	if row.refs != "origin/main" || strings.Contains(row.refNames, "origin/HEAD") {
		t.Errorf("the commit shows %q (names %q), want origin/main alone", row.refs, row.refNames)
	}
}

func TestEveryKindOfRepositoryListsItsCommitsWithoutFailing(t *testing.T) {
	for name, build := range map[string]func(testing.TB) *gitrepo.Repo{
		"empty": gitrepo.Empty, "unborn": gitrepo.Unborn, "shallow": gitrepo.Shallow, "bare": gitrepo.Bare,
		"worktree": gitrepo.Worktree, "partial": gitrepo.Partial, "detached": gitrepo.Detached,
	} {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			m := opened(t, r.Root)
			if m.levelFail[levelIndex(keymap.GitGraph)] != nil || m.repoFail != nil {
				t.Fatalf("the read failed: %+v %+v", m.levelFail, m.repoFail)
			}
			if name != "empty" && name != "unborn" && len(m.graph.Items()) == 0 {
				t.Error("no commit listed")
			}
			for _, row := range m.graph.Items() {
				if len(row.refs) > 0 && ansi.StringWidth(row.refs) > maxRefsCells {
					t.Errorf("a cell of %d cells", ansi.StringWidth(row.refs))
				}
			}
		})
	}
}

// A history with merges lists every commit once, newest first, with the names where they end.
func TestAHistoryWithMergesIsListedOnceWithItsReferences(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	r.Git("branch", "side", base)
	r.CommitFile("m1.txt", "m1\n", "m1")
	r.Git("checkout", "-q", "side")
	r.CommitFile("s1.txt", "s1\n", "s1")
	side := r.Head()
	r.Git("checkout", "-q", "main")
	rawGit(t, r, "merge", "-q", "--no-ff", "-m", "merge side", "side")
	r.Git("tag", "release")
	m := opened(t, r.Root)

	seen := map[string]bool{}
	for _, row := range m.graph.Items() {
		if seen[row.Commit.Hash] {
			t.Errorf("%s is listed twice", row.short)
		}
		seen[row.Commit.Hash] = true
	}
	if got := len(m.graph.Items()); got != 6 { // three of the factory, m1, s1 and the merge
		t.Errorf("%d commits", got)
	}
	if got := m.graph.Items()[0]; !strings.Contains(got.refNames, "HEAD -> main") || !strings.Contains(got.refNames, "tag: release") {
		t.Errorf("the merge shows %q", got.refNames)
	}
	if got := rowOf(t, m, side).refs; got != "side" {
		t.Errorf("the side branch tip shows %q", got)
	}
}

// The reads answer one by one: the references join the commits whichever comes first, and the
// cursor stays on its commit when they do.
func TestTheReferencesJoinTheCommitsInAnyOrderAndTheCursorStays(t *testing.T) {
	hash := func(c byte) string { return strings.Repeat(string(c), 40) }
	page := gitread.CommitPage{Commits: []gitread.Commit{{Hash: hash('a'), Subject: "a"}, {Hash: hash('b'), Subject: "b"}}}
	refs := gitread.RefList{
		Branches: []gitread.Ref{{Kind: gitread.RefBranch, Name: "main", Commit: hash('a'), Current: true}, {Kind: gitread.RefBranch, Name: "old", Commit: hash('b')}},
		Tags:     []gitread.Ref{{Kind: gitread.RefTag, Name: "v1", Commit: hash('b')}},
	}
	head := gitread.HeadInfo{Branch: "main", Full: "refs/heads/main", Commit: hash('a')}
	cases := map[string]func(g int) []tea.Msg{
		"commits, refs, head": func(g int) []tea.Msg {
			return []tea.Msg{CommitsReadMsg{gen: g, Page: page}, RefsReadMsg{gen: g, Refs: refs}, HeadReadMsg{gen: g, Head: head}}
		},
		"head, refs, commits": func(g int) []tea.Msg {
			return []tea.Msg{HeadReadMsg{gen: g, Head: head}, RefsReadMsg{gen: g, Refs: refs}, CommitsReadMsg{gen: g, Page: page}}
		},
		"refs, commits, head": func(g int) []tea.Msg {
			return []tea.Msg{RefsReadMsg{gen: g, Refs: refs}, CommitsReadMsg{gen: g, Page: page}, HeadReadMsg{gen: g, Head: head}}
		},
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			m := sized(New("/repo"))
			m, _ = feed(t, m, enteredMsg{})
			for _, msg := range order(m.gen) {
				m, _ = feed(t, m, msg)
			}
			items := m.graph.Items()
			if len(items) != 2 || items[0].refs != "HEAD -> main" || items[1].refs != "old, tag: v1" {
				t.Errorf("rows: %q / %q", items[0].refs, items[1].refs)
			}
		})
	}

	// the cursor is on the second commit when the references answer
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: page})
	m, _ = press(t, m, "down")
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: refs})
	if row, ok := m.graph.Selected(); !ok || row.Commit.Hash != hash('b') {
		t.Errorf("the cursor moved off its commit: %+v", row.Commit)
	}
}

func TestTheNamesOfAFailedReadingOfTheReferencesAreNotInvented(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	h := strings.Repeat("a", 40)
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: gitread.CommitPage{Commits: []gitread.Commit{{Hash: h, Subject: "s"}}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Err: gitread.ErrUnexpectedOutput})
	if got := m.graph.Items()[0].refs; got != "" {
		t.Errorf("the cell says %q with no reference read", got)
	}
	if m.levelFail[levelIndex(keymap.GitBranches)] == nil {
		t.Error("the failure is not kept for the Branches level")
	}
}

func TestRefsLabel(t *testing.T) {
	cases := []struct {
		name   string
		names  []string
		budget int
		want   string
	}{
		{"none", nil, 32, ""},
		{"one", []string{"main"}, 32, "main"},
		{"all fit", []string{"HEAD -> main", "origin/main"}, 32, "HEAD -> main, origin/main"},
		{"the rest is counted", []string{"HEAD -> main", "origin/main", "tag: v1.0"}, 28, "HEAD -> main, origin/main +1"},
		{"only the first fits", []string{"HEAD -> main", "origin/main", "tag: v1.0"}, 17, "HEAD -> main +2"},
		{"the first alone is cut", []string{"feature/" + strings.Repeat("x", 60), "main"}, 20, "feature/xxxxxxxx… +1"},
		{"the first alone is cut and nothing follows", []string{strings.Repeat("y", 60)}, 10, "yyyyyyyyy…"},
		{"wide characters count two cells", []string{"ブランチ", "ブランチ2"}, 20, "ブランチ, ブランチ2"},
		{"an emoji with a variation selector is two cells", []string{"feature/❤️❤️❤️❤️❤️❤️", "main"}, 20, "feature/❤️❤️❤️❤️… +1"},
		{"wide characters are cut by cells", []string{"ブランチ", "ブランチ2"}, 15, "ブランチ +1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := refsLabel(c.names, c.budget)
			if got != c.want {
				t.Errorf("refsLabel = %q, want %q", got, c.want)
			}
			if w := ansi.StringWidth(got); w > c.budget {
				t.Errorf("%d cells wide for a budget of %d", w, c.budget)
			}
		})
	}
}

// The text of a commit is whatever its author wrote: escape sequences, line breaks and control
// characters never reach the terminal, and a long subject ends in an ellipsis.
func TestASubjectIsMadeDrawableAndCut(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	hostile := "fix\x1b[31m red\x1b[0m\nsecond line\r\x07bell\ttab\u202eevil"
	long := strings.Repeat("é", 201)
	page := gitread.CommitPage{Commits: []gitread.Commit{
		{Hash: strings.Repeat("a", 40), Subject: hostile, Author: hostile},
		{Hash: strings.Repeat("b", 40), Subject: long},
		{Hash: strings.Repeat("c", 40), Subject: strings.Repeat("é", 200)},
	}}
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: page})
	items := m.graph.Items()

	for _, text := range []string{items[0].subject, items[0].author} {
		for _, bad := range []string{"\x1b", "\n", "\r", "\x07", "\t", "\u202e"} {
			if strings.Contains(text, bad) {
				t.Errorf("%q still holds %q", text, bad)
			}
		}
	}
	out := m.Render()
	for _, bad := range []string{"\x1b[31m", "\u202e", "\x07"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q reached the frame", bad)
		}
	}
	if got := items[1].subject; !strings.HasSuffix(got, "…") || ansi.StringWidth(got) != maxSubjectCells {
		t.Errorf("a subject of 201 characters is %q (%d cells)", got[len(got)-8:], ansi.StringWidth(got))
	}
	if got := items[2].subject; strings.HasSuffix(got, "…") || got != strings.Repeat("é", 200) {
		t.Error("a subject of exactly 200 characters was cut")
	}
}

// AC: the column of the lanes is the first of the table and draws a commit on every row; the body
// is the table whether it is loading or loaded, and the state is the footer's.
func TestTheGraphColumnIsFirstAndDrawsEveryCommit(t *testing.T) {
	isolate(t)
	loading := sized(New(newRepo(t).Root))
	loading, _ = feed(t, loading, enteredMsg{})
	if body := ansi.Strip(loading.Render()); !strings.Contains(body, "Graph") || !strings.Contains(body, "Refs") {
		t.Errorf("the table is not there while loading: %q", body)
	}

	m := opened(t, newRepo(t).Root)
	var graph = -1
	for i, c := range graphColumns() {
		if c.Title == "Graph" {
			graph = i
		}
	}
	if graph != 0 {
		t.Fatalf("the Graph column is at %d, want first", graph)
	}
	if len(m.graph.Items()) == 0 {
		t.Fatal("the repository lists no commit")
	}
	for _, row := range m.graph.Items() {
		if cell := graphColumns()[graph].Cell(row); cell == "" {
			t.Errorf("a commit is drawn with no lane: %q", row.Commit.Hash)
		}
	}
	body := ansi.Strip(m.Render())
	if !strings.Contains(body, "Graph") || !strings.Contains(body, "Commit") {
		t.Errorf("the loaded table has no Graph column: %q", body)
	}
	if st := m.status(); st.Activity || strings.Contains(strings.ToLower(body), "loading") {
		t.Errorf("a loaded table says it is loading: %+v", st)
	}
}

// AC: with 500 commits or more the first page is one `git log`, and the list says the history goes on.
func TestAHistoryOfMoreThanOnePageShowsThePageAndSaysTheRest(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a history of more than 500 commits")
	}
	skip.OnWindows(t, "starts about 500 git processes to build the history; the page-size test below runs everywhere")
	r := gitrepo.New(t)
	tree := rawGit(t, r, "write-tree")
	parent := r.Head()
	for i := 0; i < gitread.PageSize+5; i++ {
		parent = rawGit(t, r, "commit-tree", tree, "-p", parent, "-m", "commit "+strconv.Itoa(i))
	}
	rawGit(t, r, "update-ref", "refs/heads/main", parent)
	rawGit(t, r, "reset", "-q", "--hard", "main")
	r.Git("tag", "newest")

	isolate(t)
	var mu sync.Mutex
	logs := 0
	stop := gitread.Observe(func(e gitread.Event) {
		if e.Sub == "log" && !e.Done {
			mu.Lock()
			logs++
			mu.Unlock()
		}
	})
	m := sized(New(r.Root))
	m = live(t, m, m.Init())
	stop()

	if got := len(m.graph.Items()); got != gitread.PageSize {
		t.Fatalf("%d commits, want the first page of %d", got, gitread.PageSize)
	}
	mu.Lock()
	if logs != 1 {
		t.Errorf("%d `git log` for the first page, want one", logs)
	}
	mu.Unlock()
	if got := m.graph.Items()[0].refs; got != "HEAD -> main, tag: newest" {
		t.Errorf("the newest commit shows %q", got)
	}
	if !m.page.More || m.paging.next.Skip != gitread.PageSize {
		t.Errorf("the page does not offer the next one: %+v, cursor %+v", m.page, m.paging.next)
	}
	if got, _ := statusOf(m); strings.Contains(got, "truncated") {
		t.Errorf("the footer says %q while the next page is one key away", got)
	}
	if got := m.GetHeaderInfo("")[4]; got.Key != "Commits" || got.Value != strconv.Itoa(gitread.PageSize) {
		t.Errorf("the header counts %+v", got)
	}
	// the other levels do not say it
	if got, _ := statusOf(onLevel(t, m, keymap.GitStash)); strings.Contains(got, "History truncated") {
		t.Errorf("the Stash level says %q", got)
	}
}

// The same mechanism on every platform, with a page of 20 commits instead of 500: the first page,
// one `log`, the references on the newest commit and the cursor of the next page.
func TestAHistoryOfMoreThanAPageIsCutAndSaidWithASmallPage(t *testing.T) {
	r := gitrepo.New(t)
	tree := rawGit(t, r, "write-tree")
	parent := r.Head()
	for i := 0; i < 25; i++ {
		parent = rawGit(t, r, "commit-tree", tree, "-p", parent, "-m", "commit "+strconv.Itoa(i))
	}
	rawGit(t, r, "update-ref", "refs/heads/main", parent)
	rawGit(t, r, "reset", "-q", "--hard", "main")

	isolate(t)
	m := sized(New(r.Root))
	base := m.reads.commits
	logs := 0
	m.reads.commits = func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
		logs++
		req.PageSize = 20
		return base(ctx, repo, req)
	}
	m = drive(t, m, m.Init())
	if got := len(m.graph.Items()); got != 20 {
		t.Fatalf("%d commits, want the first page of 20", got)
	}
	if logs != 1 {
		t.Errorf("the page was read %d times", logs)
	}
	if got := m.graph.Items()[0].refs; got != "HEAD -> main" {
		t.Errorf("the newest commit shows %q", got)
	}
	if !m.page.More || m.paging.next.Skip != 20 {
		t.Errorf("the page does not offer the next one: %+v, cursor %+v", m.page, m.paging.next)
	}
}

func TestAShortHistoryDoesNotSaySheIsTruncated(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	if got, _ := statusOf(m); strings.Contains(got, "truncated") {
		t.Errorf("the footer says %q", got)
	}
}

// AC: a branch or a tag whose name starts with a dash restricts the list as any other text: the
// filter is a local one, it starts no git and writes no file, and finds the commit by the name.
func TestARestrictionToANameThatLooksLikeAnOptionIsLiteralAndWritesNothing(t *testing.T) {
	r := gitrepo.New(t)
	first := r.Head()
	r.CommitFile("later.txt", "x\n", "later")
	for _, name := range []string{"refs/heads/--output=pwned", "refs/tags/-rf"} {
		rawGit(t, r, "update-ref", name, first)
	}
	cwd, _ := os.Getwd()
	before := dirNames(t, r.Root, cwd)

	queries := []string{"--output=pwned", "-rf"}
	models := make([]Model, len(queries))
	for i := range queries {
		models[i] = opened(t, r.Root)
	}
	if got := rowOf(t, models[0], first).refNames; !strings.Contains(got, "--output=pwned") || !strings.Contains(got, "tag: -rf") {
		t.Fatalf("the names are not shown as they are: %q", got)
	}

	var mu sync.Mutex
	started := 0
	stop := gitread.Observe(func(e gitread.Event) {
		mu.Lock()
		started++
		mu.Unlock()
	})
	defer stop()
	for i, query := range queries {
		m := models[i]
		m, _ = press(t, m, "/")
		for _, msg := range testutil.Type(query) {
			m, _ = feed(t, m, msg)
		}
		visible := m.graph.Visible()
		if len(visible) != 1 || visible[0].Commit.Hash != first {
			t.Errorf("%q: the list holds %d commits, want the one the name ends at", query, len(visible))
		}
		m, _ = press(t, m, "enter")
	}
	mu.Lock()
	if started != 0 {
		t.Errorf("restricting the list started %d git commands", started)
	}
	mu.Unlock()
	if after := dirNames(t, r.Root, cwd); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("files appeared:\nbefore %v\nafter  %v", before, after)
	}
}

func dirNames(t *testing.T, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() == ".git" {
				continue
			}
			out = append(out, filepath.Join(d, e.Name()))
		}
	}
	return out
}

// AC: names that are not ASCII keep every column where it belongs: the rows are as wide as the
// table (the width a terminal draws, not the width in bytes or runes).
func TestNamesThatAreNotASCIIKeepTheColumnsWide(t *testing.T) {
	isolate(t)
	for _, width := range []int{80, 100, 160} {
		m := sized(New("/repo"))
		m, _ = feed(t, m, tea.WindowSizeMsg{Width: width, Height: 12})
		m, _ = feed(t, m, enteredMsg{})
		h := func(c byte) string { return strings.Repeat(string(c), 40) }
		page := gitread.CommitPage{Commits: []gitread.Commit{
			{Hash: h('a'), Subject: "日本語の件名 and accents éèà", Author: "山田 太郎"},
			{Hash: h('b'), Subject: "Zoë Müller — naïve façade", Author: "Zoë Müller-Łukasiewicz"},
			{Hash: h('c'), Subject: "plain", Author: "ascii"},
		}}
		refs := gitread.RefList{
			Branches: []gitread.Ref{{Kind: gitread.RefBranch, Name: "ブランチ/機能", Commit: h('a'), Current: true}},
			Remotes:  []gitread.Ref{{Kind: gitread.RefRemote, Name: "origin/ブランチ/機能", Commit: h('a')}},
			Tags:     []gitread.Ref{{Kind: gitread.RefTag, Name: "版本-1.0-ça", Commit: h('b')}, {Kind: gitread.RefTag, Name: "feature/❤️❤️❤️❤️❤️❤️❤️❤️", Commit: h('c')}},
		}
		m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: page})
		m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: refs})

		frame := m.Render()
		lines := strings.Split(frame, "\n")
		want := ansi.StringWidth(lines[0])
		if want < width-2 {
			t.Errorf("width %d: the header is %d cells wide", width, want)
		}
		for i, line := range lines {
			if got := ansi.StringWidth(line); got != want {
				t.Errorf("width %d: row %d is %d cells wide, the header %d", width, i, got, want)
			}
		}
		if bare := testutil.BareCells(frame); len(bare) != 0 {
			t.Errorf("width %d: %d bare cells", width, len(bare))
		}
		if got := m.graph.Items()[0].refs; ansi.StringWidth(got) > maxRefsCells {
			t.Errorf("a cell of %d cells for a cap of %d: %q", ansi.StringWidth(got), maxRefsCells, got)
		}
	}
}

// The filter finds a commit by a reference that the cell left out for want of room.
func TestTheFilterSeesTheNamesTheCellCutOff(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	h := strings.Repeat("a", 40)
	var tags []gitread.Ref
	for i := 0; i < 8; i++ {
		tags = append(tags, gitread.Ref{Kind: gitread.RefTag, Name: "release-" + strconv.Itoa(i), Commit: h})
	}
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: gitread.CommitPage{Commits: []gitread.Commit{{Hash: h, Subject: "s"}, {Hash: strings.Repeat("b", 40), Subject: "t"}}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Tags: tags}})
	if cell := m.graph.Items()[0].refs; strings.Contains(cell, "release-7") || !strings.Contains(cell, " +") {
		t.Fatalf("the cell %q was not cut", cell)
	}
	m, _ = press(t, m, "/")
	for _, msg := range testutil.Type("release-7") {
		m, _ = feed(t, m, msg)
	}
	if got := len(m.graph.Visible()); got != 1 {
		t.Errorf("the filter kept %d commits", got)
	}
}

// BenchmarkTheGraphLevelWithAFullPage measures what the view does with a page of commits that
// carry references: the rows, the labels and one render of the table.
func BenchmarkTheGraphLevelWithAFullPage(b *testing.B) {
	m := sized(New("/repo"))
	page := gitread.CommitPage{More: true}
	var refs gitread.RefList
	for i := 0; i < gitread.PageSize; i++ {
		h := strconv.FormatInt(int64(i)+1<<40, 16)
		h = strings.Repeat("0", 40-len(h)) + h
		page.Commits = append(page.Commits, gitread.Commit{Hash: h, Author: "Author Name", Subject: "a subject of ordinary length for a commit " + strconv.Itoa(i)})
		if i%3 == 0 {
			refs.Branches = append(refs.Branches, gitread.Ref{Kind: gitread.RefBranch, Name: "feature/" + strconv.Itoa(i), Commit: h})
		}
		if i%7 == 0 {
			refs.Tags = append(refs.Tags, gitread.Ref{Kind: gitread.RefTag, Name: "v" + strconv.Itoa(i), Commit: h})
		}
	}
	m.refs = refs
	b.ReportAllocs()
	for b.Loop() {
		m.setCommits(page)
		_ = m.Render()
	}
}
