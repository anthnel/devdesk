package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func readCommits(t *testing.T, r *gitrepo.Repo, req CommitsRequest) CommitPage {
	t.Helper()
	p, err := ReadCommits(t.Context(), r.Root, req)
	if err != nil {
		t.Fatalf("ReadCommits: %v", err)
	}
	return p
}

func hashes(p CommitPage) []string {
	var out []string
	for _, c := range p.Commits {
		out = append(out, c.Hash)
	}
	return out
}

func TestReadCommitsOfARepository(t *testing.T) {
	r := gitrepo.New(t)
	p := readCommits(t, r, CommitsRequest{})
	if len(p.Commits) != 3 || p.More || p.Capped || p.Truncated {
		t.Fatalf("page: %d commits, more=%v capped=%v truncated=%v", len(p.Commits), p.More, p.Capped, p.Truncated)
	}
	if p.Commits[0].Hash != r.Head() || p.Commits[0].Subject != "third" {
		t.Errorf("newest first: %+v", p.Commits[0])
	}
	if got := p.Commits[0].Parents; len(got) != 1 || got[0] != p.Commits[1].Hash {
		t.Errorf("parents: %v", got)
	}
	if len(p.Commits[2].Parents) != 0 || p.Commits[2].Subject != "first" {
		t.Errorf("root: %+v", p.Commits[2])
	}
	c := p.Commits[0]
	if c.Author != gitrepo.AuthorName || c.Time.IsZero() || c.Time.Location() != time.UTC || c.Time.Year() != 2020 {
		t.Errorf("author and time: %+v", c)
	}
}

func TestReadCommitsOfAnEmptyAndAnUnbornRepository(t *testing.T) {
	if p := readCommits(t, gitrepo.Empty(t), CommitsRequest{}); len(p.Commits) != 0 || p.More {
		t.Errorf("empty: %+v", p)
	}
	// HEAD does not resolve, main does: its history is listed
	if p := readCommits(t, gitrepo.Unborn(t), CommitsRequest{}); len(p.Commits) != 3 {
		t.Errorf("unborn: %d commits", len(p.Commits))
	}
}

func TestReadCommitsListsEveryBranchRemoteTagAndHead(t *testing.T) {
	r := gitrepo.New(t)
	main := r.Head()
	// one commit on top of main for each way a commit can be reached, none of them reachable from main
	parent := main
	reach := map[string]string{}
	for _, way := range []string{"branch", "remote", "tag", "head"} {
		r.CommitFile("way-"+way+".txt", "x\n", "reached by a "+way)
		reach[way] = r.Head()
		rawGit(t, r, "reset", "--hard", "-q", parent) // the work tree and main go back
		setRef(t, r, "refs/heads/main", parent)
	}
	setRef(t, r, "refs/heads/other", reach["branch"])
	setRef(t, r, "refs/remotes/origin/feature", reach["remote"])
	rawGit(t, r, "tag", "light", reach["tag"])
	rawGit(t, r, "update-ref", "--no-deref", "HEAD", reach["head"]) // detached on a commit no reference names
	got := hashes(readCommits(t, r, CommitsRequest{}))
	for way, c := range reach {
		if !slices.Contains(got, c) {
			t.Errorf("the commit reached by a %s is missing", way)
		}
	}
	// a reference of another namespace is not read (no --all)
	rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/main")
	rawGit(t, r, "reset", "--hard", "-q", "main")
	r.CommitFile("way-notes.txt", "x\n", "reached by a note")
	toolOnly := r.Head()
	setRef(t, r, "refs/heads/main", main)
	setRef(t, r, "refs/notes/commits", toolOnly)
	setRef(t, r, "refs/pull/1/head", toolOnly)
	if slices.Contains(hashes(readCommits(t, r, CommitsRequest{})), toolOnly) {
		t.Error("a commit only a tool's reference reaches was listed")
	}
}

func TestReadCommitsOnTheShapesOfRepository(t *testing.T) {
	for name, r := range map[string]*gitrepo.Repo{
		"bare":     gitrepo.Bare(t),
		"worktree": gitrepo.Worktree(t),
		"detached": gitrepo.Detached(t),
		"shallow":  gitrepo.Shallow(t),
		"partial":  gitrepo.Partial(t),
	} {
		p, err := ReadCommits(t.Context(), r.Root, CommitsRequest{})
		if err != nil || len(p.Commits) == 0 {
			t.Errorf("%s: %d commits, err %v", name, len(p.Commits), err)
		}
	}
	// a shallow clone: the boundary commit shows no parent
	p := readCommits(t, gitrepo.Shallow(t), CommitsRequest{})
	if len(p.Commits) != 1 || len(p.Commits[0].Parents) != 0 {
		t.Errorf("shallow boundary: %+v", p.Commits)
	}
}

// Pages are cut where the request says and put end to end they are the one list a single read
// gives; the lanes of each page continue the lanes of the one before.
func TestReadCommitsPagesAreOneHistory(t *testing.T) {
	r := gitrepo.New(t)
	branched(t, r)
	manyCommits(t, r, 9)
	all := readCommits(t, r, CommitsRequest{})
	if len(all.Commits) < 15 {
		t.Fatalf("only %d commits", len(all.Commits))
	}
	var paged []Commit
	var rows []gitgraph.Row
	var state gitgraph.LaneState
	req := CommitsRequest{PageSize: 4}
	for pages := 0; ; pages++ {
		if pages > 20 {
			t.Fatal("never ends")
		}
		p := readCommits(t, r, req)
		if len(p.Commits) > 4 {
			t.Fatalf("a page of %d", len(p.Commits))
		}
		paged = append(paged, p.Commits...)
		var pageRows []gitgraph.Row
		pageRows, state = gitgraph.Layout(p.GraphCommits(), state)
		rows = append(rows, pageRows...)
		if !p.More {
			break
		}
		req.Cursor = p.Next
	}
	if !slices.EqualFunc(paged, all.Commits, func(a, b Commit) bool { return a.Hash == b.Hash && slices.Equal(a.Parents, b.Parents) }) {
		t.Errorf("pages differ from one read:\n%v\n%v", hashes(CommitPage{Commits: paged}), hashes(all))
	}
	whole, wholeState := gitgraph.Layout(all.GraphCommits(), gitgraph.LaneState{})
	if len(rows) != len(whole) || len(state.Pending()) != len(wholeState.Pending()) {
		t.Fatalf("rows %d vs %d, pending %v vs %v", len(rows), len(whole), state.Pending(), wholeState.Pending())
	}
	for i := range rows {
		if rows[i].Hash != whole[i].Hash || rows[i].Column != whole[i].Column || rows[i].Width != whole[i].Width {
			t.Errorf("row %d: %+v vs %+v", i, rows[i], whole[i])
		}
	}
}

func TestReadCommitsCursorsAreCheckedAgainstTheHistory(t *testing.T) {
	r := gitrepo.New(t)
	manyCommits(t, r, 6)
	p1 := readCommits(t, r, CommitsRequest{PageSize: 3})
	if !p1.More || p1.Next.Skip != 3 || p1.Next.Last != p1.Commits[2].Hash || p1.Next.First() {
		t.Fatalf("cursor: %+v", p1.Next)
	}
	// a new commit on main moves every commit one place down: the page would repeat one
	r.CommitFile("new.txt", "x\n", "arrives")
	if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{PageSize: 3, Cursor: p1.Next}); !errors.Is(err, ErrStaleCursor) {
		t.Errorf("a moved history: %v, want ErrStaleCursor", err)
	}
	// a history that shrank under the cursor
	rawGit(t, r, "reset", "--hard", "-q", "HEAD~7")
	if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{PageSize: 3, Cursor: p1.Next}); !errors.Is(err, ErrStaleCursor) {
		t.Errorf("a shorter history: %v, want ErrStaleCursor", err)
	}
	for name, c := range map[string]Cursor{
		"negative skip":     {Skip: -1},
		"last not a hash":   {Skip: 3, Last: "main"},
		"skip with no last": {Skip: 3},
		"last with no skip": {Last: strings.Repeat("a", 40)},
	} {
		if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{Cursor: c}); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s: %v, want ErrInvalidCursor", name, err)
		}
	}
}

func TestReadCommitsStopsAtTheCap(t *testing.T) {
	r := gitrepo.New(t)
	manyCommits(t, r, 9) // 12 commits
	p1 := readCommits(t, r, CommitsRequest{PageSize: 5, MaxCommits: 7})
	if len(p1.Commits) != 5 || !p1.More || p1.Capped {
		t.Fatalf("page 1: %d more=%v capped=%v", len(p1.Commits), p1.More, p1.Capped)
	}
	p2 := readCommits(t, r, CommitsRequest{PageSize: 5, MaxCommits: 7, Cursor: p1.Next})
	if len(p2.Commits) != 2 || p2.More || !p2.Capped {
		t.Fatalf("page 2 reaches the cap: %d more=%v capped=%v", len(p2.Commits), p2.More, p2.Capped)
	}
	// asking past it reads nothing
	got := recordSpecs(t)
	p3 := readCommits(t, r, CommitsRequest{PageSize: 5, MaxCommits: 7, Cursor: Cursor{Skip: 7, Last: p2.Commits[1].Hash}})
	if len(p3.Commits) != 0 || !p3.Capped || p3.More {
		t.Errorf("past the cap: %+v", p3)
	}
	for _, s := range got.all() {
		if s.Sub == "log" {
			t.Errorf("a log was started past the cap")
		}
	}
	// a request never raises the cap
	if p := readCommits(t, r, CommitsRequest{PageSize: 100000, MaxCommits: 100000}); len(p.Commits) != 12 || p.More {
		t.Errorf("large request: %d", len(p.Commits))
	}
	if capOr(100000, PageSize) != PageSize || capOr(0, PageSize) != PageSize || capOr(3, PageSize) != 3 {
		t.Error("capOr")
	}
}

// A page that git was stopped on is short and says so, and the cursor continues where it
// ended: reading with the same cap until the end gives the whole history.
func TestReadCommitsOutputCap(t *testing.T) {
	r := gitrepo.New(t)
	manyCommits(t, r, 9)
	all := readCommits(t, r, CommitsRequest{})

	old := maxLogOutput
	t.Cleanup(func() { maxLogOutput = old })
	maxLogOutput = 3000 // a few records of about 700 bytes
	var got []string
	req := CommitsRequest{}
	sawTruncated := false
	for i := 0; i < 40; i++ {
		p, err := ReadCommits(t.Context(), r.Root, req)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		sawTruncated = sawTruncated || p.Truncated
		if p.Truncated && !p.More {
			t.Fatal("a cut page must say there is more")
		}
		got = append(got, hashes(p)...)
		if !p.More {
			break
		}
		req.Cursor = p.Next
	}
	if !sawTruncated {
		t.Error("the cap was never reached")
	}
	if !slices.Equal(got, hashes(all)) {
		t.Errorf("read under a cap:\n%v\n%v", got, hashes(all))
	}
	// a record that alone is over the cap cannot be read at all, and is not read as a short page
	maxLogOutput = 100
	if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{}); !errors.Is(err, ErrRecordTooLarge) {
		t.Errorf("a record over the cap: %v", err)
	}
}

func TestReadCommitsKeepsWhatTheRepositoryWroteAndBoundsIt(t *testing.T) {
	r := gitrepo.New(t)
	// a subject of five megabytes, an escape sequence in a name, a message with a body
	huge := strings.Repeat("sub ject ", 600000)
	r.CommitFile("h.txt", "x\n", "placeholder")
	c := commitOnTree(t, r, huge+"\n\nbody line\n", r.Head())
	setRef(t, r, "refs/heads/main", c)
	p := readCommits(t, r, CommitsRequest{})
	if p.Truncated || p.Commits[0].Hash != c {
		t.Fatalf("a huge subject: truncated=%v first=%q", p.Truncated, p.Commits[0].Hash)
	}
	if n := len(p.Commits[0].Subject); n == 0 || n > 4096 {
		t.Errorf("the subject is %d bytes: git was meant to cut it", n)
	}

	skip.OnWindows(t, "control characters are not valid in a Windows environment variable")
	r2 := gitrepo.New(t)
	env := append(identity(r2), "GIT_AUTHOR_NAME=esc\x1b[31m\u202ebidi\xffraw", "GIT_COMMITTER_NAME=x")
	tree := rawGit(t, r2, "write-tree")
	res := r2.TryWith(env, "commit-tree", tree, "-p", r2.Head(), "-m", "sub\x1b[2Jject\ttab")
	if res.Err != nil {
		t.Skipf("this git refuses the identity: %v", res.Err)
	}
	setRef(t, r2, "refs/heads/main", trim(res.Stdout))
	got := readCommits(t, r2, CommitsRequest{}).Commits[0]
	if !strings.Contains(got.Author, "\x1b[31m") || !strings.Contains(got.Subject, "\x1b[2J") {
		t.Errorf("the escape sequences are kept raw for the view to make drawable: %q %q", got.Author, got.Subject)
	}
}

func TestReadCommitsOfAnOctopusMerge(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	parents := []string{base}
	for i := 0; i < 40; i++ {
		r.CommitFile("o/"+strings.Repeat("x", i+1), "x\n", "leaf")
		parents = append(parents, r.Head())
		setRef(t, r, "refs/heads/leaf"+strings.Repeat("x", i+1), r.Head())
	}
	m := commitOnTree(t, r, "octopus", parents...)
	setRef(t, r, "refs/heads/main", m)
	p := readCommits(t, r, CommitsRequest{})
	if len(p.Commits[0].Parents) != 41 {
		t.Errorf("parents = %d", len(p.Commits[0].Parents))
	}
}

// a revision in a repository is never an option and never a file: a branch called -p, a branch
// that looks like an option with a value, and files called HEAD and main
func TestReadCommitsIsNotMisledByNamesOfTheRepository(t *testing.T) {
	r := gitrepo.New(t)
	// a relative file, which git would write in the folder it runs in (the repository): an absolute path cannot be part
	// of a reference name on Windows, where it holds a `:` and a `\` (DEVDESK-1066)
	const outName = "devdesk-log-output"
	out := r.Path(outName)
	setRef(t, r, "refs/heads/-p", r.Head())
	setRef(t, r, "refs/heads/--output="+outName, r.Head())
	setRef(t, r, "refs/tags/--stat", r.Head())
	r.CommitFile("HEAD", "a file\n", "a file called HEAD")
	r.CommitFile("main", "a file\n", "a file called main")
	p := readCommits(t, r, CommitsRequest{})
	if len(p.Commits) != 5 {
		t.Errorf("commits = %d", len(p.Commits))
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("%s was created", out)
	}
}

func TestReadCommitsReadsATagThatIsNotACommit(t *testing.T) {
	r := gitrepo.New(t)
	tree := rawGit(t, r, "write-tree")
	setRef(t, r, "refs/tags/of-tree", tree)
	p, err := ReadCommits(t.Context(), r.Root, CommitsRequest{})
	if err != nil || len(p.Commits) != 3 {
		t.Errorf("%d commits, %v", len(p.Commits), err)
	}
}

func TestReadCommitsRefusesARepositoryThatIsNotOne(t *testing.T) {
	if _, err := ReadCommits(t.Context(), gitrepo.NotARepository(t), CommitsRequest{}); err == nil {
		t.Error("no error")
	}
}

// A repository that sets the output encoding of the log to UTF-16, or a commit that declares one, does
// not change the shape of the records: the text is UTF-8, so a NUL in a subject can neither end a field nor
// forge a record.
func TestReadCommitsIsNotMisledByAnEncoding(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("i18n.logOutputEncoding", "UTF-16")
	p := readCommits(t, r, CommitsRequest{})
	if len(p.Commits) != 3 || p.Commits[0].Subject != "third" {
		t.Errorf("logOutputEncoding=UTF-16: %+v", p.Commits)
	}
	if st, err := ReadStashes(t.Context(), r.Root); err != nil || len(st.Entries) != 0 {
		t.Errorf("stashes: %+v %v", st, err)
	}

	// a commit that declares UTF-16LE and whose message, read as UTF-16, holds NULs and a forged record
	r2 := gitrepo.New(t)
	forged := strings.Repeat("f", 40)
	injected := "X\x00" + forged + "\x00\x00EVIL\x001\x00FORGED"
	var msg []byte
	for _, c := range injected {
		msg = append(msg, byte(c), 0)
	}
	body := "tree " + rawGit(t, r2, "rev-parse", "HEAD^{tree}") + "\nparent " + r2.Head() +
		"\nauthor A <a@b> 1 +0000\ncommitter A <a@b> 1 +0000\nencoding UTF-16LE\n\n"
	file := filepath.Join(t.TempDir(), "commit")
	if err := os.WriteFile(file, append([]byte(body), msg...), 0o644); err != nil {
		t.Fatal(err)
	}
	setRef(t, r2, "refs/heads/encoded", rawGit(t, r2, "hash-object", "-t", "commit", "-w", "--literally", file))
	page, err := ReadCommits(t.Context(), r2.Root, CommitsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page.Commits {
		if c.Hash == forged {
			t.Error("a record was forged through the encoding of a commit")
		}
	}
	if len(page.Commits) != 4 {
		t.Errorf("commits = %d, want 4", len(page.Commits))
	}
}
