package gitread

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The commands the reads share: the state is the one `rev-parse` that checks the repository and
// says what it is, the commit list is one `log` and the references are one `for-each-ref`. Each
// command keeps its own check of the repository and its own machine format; only the number of
// commands is lower, and what the reads answer is what they answered with more of them.

// forEachRefSpecs are the for-each-ref commands a read started.
func forEachRefSpecs(rec *specs) []gitexec.Spec {
	var out []gitexec.Spec
	for _, s := range rec.all() {
		if s.Sub == "for-each-ref" {
			out = append(out, s)
		}
	}
	return out
}

// richRefs is a repository with every kind of reference the read tells apart.
func richRefs(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.WithRemotes(t)
	head := r.Head()
	rawGit(t, r, "tag", "light")
	rawGit(t, r, "tag", "-a", "-m", "annotated", "ann")
	setRef(t, r, "refs/tags/of-tree", rawGit(t, r, "write-tree"))
	r.CommitFile("local.txt", "x\n", "ahead")
	setRef(t, r, "refs/heads/side", head)
	for _, n := range []string{"-p", "--output=x", "unié", "a/b/c"} {
		setRef(t, r, "refs/heads/"+n, head)
	}
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	return r
}

func TestReadRefsStartsOneCommandOverTheThreeNamespaces(t *testing.T) {
	r := richRefs(t)
	rec := recordSpecs(t)
	l := readRefs(t, r, RefsRequest{})
	got := forEachRefSpecs(rec)
	if len(got) != 1 {
		t.Fatalf("%d for-each-ref commands, want one: %v", len(got), got)
	}
	if want := []string{"refs/heads/", "refs/remotes/", "refs/tags/"}; !slices.Equal(got[0].Revs, want) {
		t.Errorf("namespaces %v, want %v", got[0].Revs, want)
	}
	// never every reference of the repository: the namespaces are the three of the view
	for _, o := range got[0].Opts {
		if strings.HasPrefix(o, "--all") || strings.Contains(o, "%D") {
			t.Errorf("option %q", o)
		}
	}
	if len(l.Branches) == 0 || len(l.Remotes) == 0 || len(l.Tags) == 0 || l.Skipped != 0 || !l.TotalExact {
		t.Errorf("list: %+v", l)
	}
}

// One command and one command per kind give the same list: kinds, order, totals, labels.
func TestReadRefsOfOneCommandIsTheListOfOneCommandPerKind(t *testing.T) {
	repos := map[string]*gitrepo.Repo{
		"rich":     richRefs(t),
		"ordinary": gitrepo.New(t),
		"empty":    gitrepo.Empty(t),
		"bare":     gitrepo.Bare(t),
		"worktree": gitrepo.Worktree(t),
		"detached": gitrepo.Detached(t),
	}
	for name, r := range repos {
		t.Run(name, func(t *testing.T) {
			whole, err := ReadRefs(t.Context(), r.Root, RefsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			each, err := readEachKind(t.Context(), r.Root, MaxRefs)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(whole, each) {
				t.Errorf("one command: %+v\none per kind: %+v", whole, each)
			}
			if !reflect.DeepEqual(whole.ByCommit(), each.ByCommit()) {
				t.Error("the labels of the commits differ")
			}
		})
	}
}

// A kind with more than it keeps, the count of the others and the hidden numbers are the ones a
// command per kind gave: the three commands are the fallback, and the count of a kind follows.
func TestReadRefsPastTheCapOfAKindReadsEachKindOnItsOwn(t *testing.T) {
	r := gitrepo.New(t)
	for i := range 4 {
		setRef(t, r, fmt.Sprintf("refs/heads/b%d", i), r.Head())
	}
	rawGit(t, r, "tag", "only")
	rec := recordSpecs(t)
	l := readRefs(t, r, RefsRequest{MaxPerKind: 3})
	got := forEachRefSpecs(rec)
	// the one command, one per kind, and the count of the branches, which are more than are kept
	if len(got) != 5 {
		t.Fatalf("%d for-each-ref commands, want 5 (all, three kinds, the count): %v", len(got), got)
	}
	if len(got[0].Revs) != 3 {
		t.Errorf("the first command is not the one over the three namespaces: %v", got[0].Revs)
	}
	if len(l.Branches) != 3 || l.TotalBranches != 5 || !l.TotalExact || len(l.Tags) != 1 || l.TotalTags != 1 {
		t.Errorf("branches %d of %d, tags %d of %d, exact %v", len(l.Branches), l.TotalBranches, len(l.Tags), l.TotalTags, l.TotalExact)
	}
	if hb, hr, ht := l.Hidden(); hb != 2 || hr != 0 || ht != 0 {
		t.Errorf("hidden = %d %d %d", hb, hr, ht)
	}
	each, err := readEachKind(t.Context(), r.Root, 3)
	if err != nil || !reflect.DeepEqual(l, each) {
		t.Errorf("%+v differs from the list of one command per kind %+v (%v)", l, each, err)
	}
}

// A kind that has exactly what it may keep is whole: one command.
func TestReadRefsOfExactlyTheCapIsOneCommand(t *testing.T) {
	r := gitrepo.New(t)
	setRef(t, r, "refs/heads/b1", r.Head())
	setRef(t, r, "refs/heads/b2", r.Head())
	rawGit(t, r, "tag", "t1")
	rec := recordSpecs(t)
	l := readRefs(t, r, RefsRequest{MaxPerKind: 3})
	if got := forEachRefSpecs(rec); len(got) != 1 {
		t.Errorf("%d commands, want one", len(got))
	}
	if l.TotalBranches != 3 || len(l.Branches) != 3 || l.TotalTags != 1 {
		t.Errorf("%+v", l)
	}
	// one more branch than may be kept: the other way
	setRef(t, r, "refs/heads/b3", r.Head())
	rec2 := recordSpecs(t)
	readRefs(t, r, RefsRequest{MaxPerKind: 3})
	if got := forEachRefSpecs(rec2); len(got) < 4 {
		t.Errorf("%d commands for a kind past its cap, want the fallback", len(got))
	}
}

// An output the cap on the output cut is not taken for the whole: each kind is read again with its own.
func TestReadRefsOfACutOutputReadsEachKindOnItsOwn(t *testing.T) {
	r := gitrepo.New(t)
	for i := range 50 {
		setRef(t, r, fmt.Sprintf("refs/heads/b%02d", i), r.Head())
	}
	rawGit(t, r, "tag", "the-tag")
	old, oldCount := maxRefsOutput, maxRefsCountBytes
	t.Cleanup(func() { maxRefsOutput, maxRefsCountBytes = old, oldCount })
	// the tag is one record, which fits, where the 51 records of the one command do not
	maxRefsOutput, maxRefsCountBytes = 1000, 40
	rec := recordSpecs(t)
	l := readRefs(t, r, RefsRequest{})
	if got := forEachRefSpecs(rec); len(got) < 4 {
		t.Errorf("%d commands for an output that was cut, want the one over the namespaces and one per kind", len(got))
	}
	if l.TotalExact || len(l.Branches) == 0 || len(l.Tags) != 1 || l.TotalTags != 1 {
		t.Errorf("a cut output was taken for the whole: %+v", l)
	}
}

// A record the namespace does not place, or that holds no valid object, is skipped and counted,
// whichever command read it.
func TestReadRefsSkipsWhatIsNoReferenceOfTheNamespaces(t *testing.T) {
	records := func(names ...string) string {
		var sb strings.Builder
		for _, n := range names {
			fmt.Fprintf(&sb, "%s\x00%s\x00commit\x00\x00\x00\x00\x00 \x00\x00\x00\x00\x00\x00\x00\n", n, strings.Repeat("a", 40))
		}
		return sb.String()
	}
	out := records("refs/heads/a", "refs/pull/1", "refs/remotes/", "refs/tags/v1", "refs/remotes/o/b")
	recs, err := splitRefs(out, false)
	if err != nil || len(recs) != 5 {
		t.Fatalf("%d records (%v)", len(recs), err)
	}
	var kept, skipped int
	for _, f := range recs {
		if kind, ok := kindOf(f[0]); ok {
			if _, ok := refOf(kind, f); ok {
				kept++
				continue
			}
		}
		skipped++
	}
	if kept != 3 || skipped != 2 {
		t.Errorf("kept %d skipped %d, want 3 and 2", kept, skipped)
	}
	// a record that is not whole on an output that was not cut is not a shorter one
	if _, err := splitRefs(strings.TrimSuffix(out, "\x00\n"), false); !errors.Is(err, ErrUnexpectedOutput) {
		t.Errorf("a record that is not whole: %v", err)
	}
}

// ---- the commit list: one `log`, HEAD named in it ----

func TestReadCommitsStartsOneLogAndNothingElse(t *testing.T) {
	r := gitrepo.New(t)
	manyCommits(t, r, 9)
	rec := recordSpecs(t)
	p1 := readCommits(t, r, CommitsRequest{PageSize: 5})
	readCommits(t, r, CommitsRequest{PageSize: 5, Cursor: p1.Next})
	got := rec.all()
	if len(got) != 2 {
		t.Fatalf("%d commands for two pages, want two logs: %v", len(got), got)
	}
	for _, s := range got {
		if s.Sub != "log" || !slices.Equal(s.Revs, []string{"HEAD"}) || !slices.Contains(s.Opts, "--ignore-missing") {
			t.Errorf("%s %v %v: not the one log that names HEAD and leaves out what does not resolve", s.Sub, s.Opts, s.Revs)
		}
		for _, bad := range []string{"--all", "--ignore-submodules"} {
			if slices.Contains(s.Opts, bad) {
				t.Errorf("option %s", bad)
			}
		}
	}
}

// oldCommits is what the commit list was before it named HEAD in its one command: ask whether HEAD
// resolves to a commit, name it only when it does. The raw git of the harness runs it.
func oldCommits(t *testing.T, r *gitrepo.Repo, max int) []string {
	t.Helper()
	args := []string{"log", "--topo-order", "-z", logFormat, "--branches", "--remotes", "--tags", "--max-count=" + strconv.Itoa(max)}
	if res := r.Try("rev-parse", "--verify", "--quiet", "HEAD^{commit}"); res.Err == nil {
		args = append(args, "--end-of-options", "HEAD", "--")
	}
	res := r.TryWith(identity(r), args...)
	if res.Err != nil {
		t.Fatalf("git %v: %v\n%s", args, res.Err, res.Stderr)
	}
	commits, err := parseLog(res.Stdout, false)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range commits {
		out = append(out, c.Hash)
	}
	return out
}

// The list is the same where HEAD resolves, where it does not (an empty repository, a branch with no
// commit while others have some, a branch that does not exist) and where it names an object the
// repository lost: the same hashes in the same order, and the same errors.
func TestReadCommitsOfAHeadThatDoesNotResolveIsWhatItWas(t *testing.T) {
	dangling := func(t *testing.T) *gitrepo.Repo {
		r := gitrepo.New(t)
		third := r.Head()
		rawGit(t, r, "checkout", "-q", "--detach", third)
		rawGit(t, r, "branch", "-q", "-D", "main")
		obj := filepath.Join(r.GitDir, "objects", third[:2], third[2:])
		if err := os.Remove(obj); err != nil {
			t.Skip("the object is not a loose one here:", err)
		}
		return r
	}
	nowhere := func(t *testing.T) *gitrepo.Repo {
		r := gitrepo.WithRemotes(t)
		rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/does-not-exist")
		return r
	}
	shapes := map[string]func(t *testing.T) *gitrepo.Repo{
		"ordinary":                 func(t *testing.T) *gitrepo.Repo { return gitrepo.New(t) },
		"empty":                    func(t *testing.T) *gitrepo.Repo { return gitrepo.Empty(t) },
		"unborn branch":            func(t *testing.T) *gitrepo.Repo { return gitrepo.Unborn(t) },
		"detached":                 func(t *testing.T) *gitrepo.Repo { return gitrepo.Detached(t) },
		"shallow":                  func(t *testing.T) *gitrepo.Repo { return gitrepo.Shallow(t) },
		"partial":                  func(t *testing.T) *gitrepo.Repo { return gitrepo.Partial(t) },
		"bare":                     func(t *testing.T) *gitrepo.Repo { return gitrepo.Bare(t) },
		"worktree":                 func(t *testing.T) *gitrepo.Repo { return gitrepo.Worktree(t) },
		"remotes":                  func(t *testing.T) *gitrepo.Repo { return gitrepo.WithRemotes(t) },
		"a branch that is not":     nowhere,
		"a head that names a lost": dangling,
	}
	for name, build := range shapes {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			want := oldCommits(t, r, MaxCommits+1)
			page, err := ReadCommits(t.Context(), r.Root, CommitsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got := hashes(page); !slices.Equal(got, want) {
				t.Errorf("hashes %v, want %v", got, want)
			}
			// the pages after the first read the commit before them, and stay correct
			if len(want) >= 3 {
				p1 := readCommits(t, r, CommitsRequest{PageSize: 1})
				p2 := readCommits(t, r, CommitsRequest{PageSize: 1, Cursor: p1.Next})
				if got := append(hashes(p1), hashes(p2)...); !slices.Equal(got, want[:2]) {
					t.Errorf("two pages of one: %v, want %v", got, want[:2])
				}
				stale := Cursor{Skip: 1, Last: strings.Repeat("0", 40)}
				if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{PageSize: 1, Cursor: stale}); !errors.Is(err, ErrStaleCursor) {
					t.Errorf("a cursor of another history: %v, want ErrStaleCursor", err)
				}
			}
		})
	}
}

// ---- the state: one rev-parse that is also the check ----

func TestReadStateIsOneRevParseAndOneConfig(t *testing.T) {
	r := gitrepo.New(t)
	tr := observed(t)
	if _, err := ReadState(t.Context(), r.Root); err != nil {
		t.Fatal(err)
	}
	var each []string
	for _, e := range tr.all() {
		if e.Done {
			each = append(each, fmt.Sprintf("%s:%d", e.Sub, e.Processes))
		}
	}
	slices.Sort(each)
	// the facts and the check of the repository are ONE process; the partial clone's keys cost
	// the check and the command, as every other command of the Read profile does
	if want := []string{"config:2", "rev-parse:1"}; !slices.Equal(each, want) {
		t.Errorf("commands %v, want %v", each, want)
	}
}

// The check that moved into the state's one command refuses what every command refuses.
func TestReadStateRefusesARepositoryThatIsNotTheOneAskedFor(t *testing.T) {
	r := gitrepo.New(t)
	redirected := gitrepo.New(t)
	redirected.SetConfig("core.worktree", filepath.Join(redirected.Root, "src"))
	for name, dir := range map[string]string{
		"a subdirectory":        r.Path("src"),
		"a git directory":       r.GitDir,
		"a redirected worktree": redirected.Root,
		"no repository":         gitrepo.NotARepository(t),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadState(t.Context(), dir)
			if !errors.Is(err, gitexec.ErrWrongRepository) {
				t.Errorf("err = %v, want ErrWrongRepository", err)
			}
			if err != nil && strings.Contains(err.Error(), dir) {
				t.Errorf("the sentence holds the path: %v", err)
			}
		})
	}
}
