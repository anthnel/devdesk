package gitread

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-29b (DEVDESK-1006): the local branches HEAD already holds, in ONE command, for `P` of the Branches level. The
// contract the tests hold, for the code to be written against (internal/gitread/merged.go):
//
//	var mergedCap = MaxRefs                 // a test lowers it instead of filling it
//	type MergedBranches struct {
//		Branches  []Ref // the local branches whose tip HEAD holds, as ReadRefs gives them (Kind RefBranch, every field), sorted by Full
//		Truncated bool  // more than mergedCap: Branches holds the first mergedCap by name
//	}
//	func ReadMergedBranches(ctx context.Context, repo, head string) (MergedBranches, error)
//
// ONE command of the Read profile (in noFilterForms, 2 processes): `for-each-ref <refsFormat> --sort=refname
// --merged=<head> --count=<mergedCap+1> --end-of-options refs/heads/`. head is the FULL hash of HEAD as the view
// displays it (a name would be read by git as a reference, `HEAD` or a branch included): anything else, and an unborn
// HEAD (""), is ErrInvalidRequest with no command started. "Merged" is exactly what ReadBranchMerge counts as zero
// commits not in HEAD (`rev-list --count <tip> ^<head>` is 0): the current branch and a branch at HEAD are in the
// list. Only refs/heads/ is read: no remote-tracking branch, no tag. Every failure (a head git does not have, a read
// that fails, an output not in the shape, a context that is over) is an error and the zero MergedBranches, never an
// empty list that would read as "nothing to prune". The error is a *ReadError{Op: "merged branches"}.

func headOf(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	return rawGit(t, r, "rev-parse", "HEAD")
}

func mergedOf(t *testing.T, r *gitrepo.Repo) MergedBranches {
	t.Helper()
	m, err := ReadMergedBranches(t.Context(), r.Root, headOf(t, r))
	if err != nil {
		t.Fatalf("ReadMergedBranches: %v", err)
	}
	return m
}

func namesOf(m MergedBranches) []string {
	var out []string
	for _, b := range m.Branches {
		out = append(out, b.Name)
	}
	return out
}

// everyShape is a repository with a branch of every relation to HEAD the deletion of GG-29 tells apart.
func everyShape(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "branch", "at-head")
	rawGit(t, r, "branch", "behind")
	aheadOf(t, r, "two-ahead", 2)
	aheadOf(t, r, "one-ahead", 1)
	// merged: a branch with commits that a merge brought into main
	aheadOf(t, r, "merged-in", 2)
	rawGit(t, r, "merge", "-q", "--no-ff", "-m", "merge merged-in", "merged-in")
	// the commits are in the upstream and not in HEAD
	aheadOf(t, r, "only-upstream", 1)
	rawGit(t, r, "push", "-q", "-u", "origin", "only-upstream")
	// a name that is a directory of another, and one that starts with a dash
	rawGit(t, r, "branch", "feat/sub")
	rawGit(t, r, "branch", "feat/sub2")
	head := headOf(t, r)
	setRef(t, r, "refs/heads/-x", head)
	setRef(t, r, "refs/heads/Z-upper", head)
	// a remote-tracking branch and a tag that HEAD holds: they are not local branches
	setRef(t, r, "refs/remotes/origin/merged-remote", head)
	rawGit(t, r, "tag", "merged-tag")
	r.CommitFile("later.txt", "later\n", "main moves on")
	return r
}

func TestReadMergedBranchesListsWhatReadBranchMergeCallsMerged(t *testing.T) {
	r := everyShape(t)
	m := mergedOf(t, r)
	if m.Truncated {
		t.Fatal("Truncated on a repository of a dozen branches")
	}
	got := namesOf(m)
	want := []string{"-x", "Z-upper", "at-head", "behind", "feat/sub", "feat/sub2", "main", "merged-in"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("merged = %q, want %q", got, want)
	}
	// the oracle: ReadBranchMerge says zero commits not in HEAD for every branch listed, and for no other one
	head := headOf(t, r)
	refs, err := ReadRefs(t.Context(), r.Root, RefsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range refs.Branches {
		oracle, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: b.Name, Tip: b.Commit, Head: head})
		if err != nil {
			t.Fatal(err)
		}
		isMerged := oracle.NotInHead == 0 && !oracle.NotInHeadCapped
		if listed := slices.Contains(got, b.Name); listed != isMerged {
			t.Errorf("%s: listed = %v, ReadBranchMerge says merged = %v (%+v)", b.Name, listed, isMerged, oracle)
		}
	}
	// what is not a local branch is not there, and nothing comes twice
	for _, n := range got {
		if strings.Contains(n, "merged-remote") || n == "merged-tag" || n == "origin/main" {
			t.Errorf("%q is not a local branch", n)
		}
	}
	if slices.Compact(slices.Clone(got)) == nil || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Errorf("a branch is listed twice: %q", got)
	}
}

// Each record is the Ref ReadRefs gives for the same branch, field by field: the view decides on the upstream, the
// track, the work tree and the tip, and a second reading of them would be a second chance to disagree.
func TestReadMergedBranchesGivesTheRefsOfReadRefs(t *testing.T) {
	r := everyShape(t)
	refs, err := ReadRefs(t.Context(), r.Root, RefsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Ref{}
	for _, b := range refs.Branches {
		byName[b.Name] = b
	}
	m := mergedOf(t, r)
	if len(m.Branches) == 0 {
		t.Fatal("nothing merged")
	}
	for _, b := range m.Branches {
		if b.Kind != RefBranch || !strings.HasPrefix(b.Full, "refs/heads/") || b.Full != "refs/heads/"+b.Name || b.Commit == "" {
			t.Errorf("not the record of a local branch: %+v", b)
		}
		if want, ok := byName[b.Name]; !ok || !reflect.DeepEqual(b, want) {
			t.Errorf("%s: %+v, ReadRefs has %+v", b.Name, b, want)
		}
	}
	// the sort is by the whole name, in bytes
	if !slices.IsSortedFunc(m.Branches, func(a, b Ref) int { return strings.Compare(a.Full, b.Full) }) {
		t.Errorf("not sorted by name: %q", namesOf(m))
	}
	// the current branch carries its upstream and its track
	for _, b := range m.Branches {
		if b.Name == "main" && (!b.Current || b.Upstream != "origin/main" || b.UpstreamRemote != "origin") {
			t.Errorf("main: %+v", b)
		}
	}
}

func TestReadMergedBranchesOfADetachedHeadIsWhatThatCommitHolds(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "branch", "at-first")
	r.CommitFile("two.txt", "two\n", "second")
	rawGit(t, r, "branch", "at-second")
	rawGit(t, r, "switch", "-q", "--detach", "at-first")
	m := mergedOf(t, r)
	if got := namesOf(m); !slices.Equal(got, []string{"at-first"}) {
		t.Errorf("merged into the commit of at-first = %q, want only it (main and at-second hold a commit it lacks)", got)
	}
	for _, b := range m.Branches {
		if b.Current {
			t.Errorf("HEAD is detached: no branch is the current one: %+v", b)
		}
	}
}

// The branch of another work tree is listed, with where it is checked out: the view protects it, the read does not
// hide it; the branch of this work tree is the current one.
func TestReadMergedBranchesSaysWhereABranchIsCheckedOut(t *testing.T) {
	w := gitrepo.Worktree(t)
	m := mergedOf(t, w)
	byName := map[string]Ref{}
	for _, b := range m.Branches {
		byName[b.Name] = b
	}
	if b, ok := byName["feature"]; !ok || !b.Current || b.Worktree != "" {
		t.Errorf("feature is the branch of this work tree: %+v", b)
	}
	if b, ok := byName["main"]; !ok || b.Current || !samePath(b.Worktree, w.Main.Root) {
		t.Errorf("main is checked out in the main work tree (%s): %+v", w.Main.Root, b)
	}
}

// A branch HEAD does not hold is not there whatever its upstream says: the commits being in the remote is no reason.
func TestReadMergedBranchesIgnoresWhatOnlyTheUpstreamHolds(t *testing.T) {
	r := everyShape(t)
	for _, n := range namesOf(mergedOf(t, r)) {
		if n == "only-upstream" || n == "one-ahead" || n == "two-ahead" {
			t.Errorf("%s holds a commit HEAD does not and was listed as merged", n)
		}
	}
}

// What is asked of git, by structure: the Read profile, ONE command, the hash glued to its option, the namespace as the
// only revision, never a name as an option, never `--all`, `--no-merged`, `--contains` or a path.
func TestReadMergedBranchesAsksGitTheRightQuestion(t *testing.T) {
	r := everyShape(t)
	head := headOf(t, r)
	rec := recordSpecs(t)
	if _, err := ReadMergedBranches(t.Context(), r.Root, head); err != nil {
		t.Fatal(err)
	}
	got := rec.all()
	if len(got) != 1 {
		t.Fatalf("%d commands, want one: %+v", len(got), got)
	}
	s := got[0]
	if s.Profile != gitexec.Read || s.Sub != "for-each-ref" || s.Repo != r.Root || len(s.Paths) != 0 {
		t.Errorf("%+v", s)
	}
	if !slices.Equal(s.Revs, []string{"refs/heads/"}) {
		t.Errorf("revisions %v, want the namespace of the local branches alone", s.Revs)
	}
	for _, want := range []string{refsFormat, "--merged=" + head, "--count=" + strconv.Itoa(MaxRefs+1), "--sort=refname"} {
		if !slices.Contains(s.Opts, want) {
			t.Errorf("options %v lack %q", s.Opts, want)
		}
	}
	for _, o := range s.Opts {
		if o == "--all" || o == "--no-merged" || o == "--contains" || o == "--no-contains" || o == "--points-at" || strings.Contains(o, "main") {
			t.Errorf("asks for %s", o)
		}
	}
}

// The read replaces what the deletion asks of each branch (`rev-list --count <tip> ^<head>`): it holds the same
// answer on every shape of history a repository can have, which the test checks branch by branch on real ones.
func TestReadMergedBranchesEqualsTheCountOfCommitsNotInHead(t *testing.T) {
	shapes := map[string]func(t *testing.T) *gitrepo.Repo{
		"every relation": everyShape,
		"a history with merges": func(t *testing.T) *gitrepo.Repo {
			r := gitrepo.New(t)
			h := branched(t, r)
			setRef(t, r, "refs/heads/base", h["base"])
			setRef(t, r, "refs/heads/m1", h["m1"])
			setRef(t, r, "refs/heads/s-tip", rawGit(t, r, "rev-parse", "side"))
			return r
		},
		"a shallow clone": func(t *testing.T) *gitrepo.Repo { return gitrepo.Shallow(t) },
		"a partial clone": func(t *testing.T) *gitrepo.Repo { return gitrepo.Partial(t) },
		"a bare repository": func(t *testing.T) *gitrepo.Repo {
			return gitrepo.Bare(t)
		},
	}
	for name, build := range shapes {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			head := rawGit(t, r, "rev-parse", "HEAD")
			got, err := ReadMergedBranches(t.Context(), r.Root, head)
			if err != nil {
				t.Fatal(err)
			}
			refs, err := ReadRefs(t.Context(), r.Root, RefsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range refs.Branches {
				out := rawGit(t, r, "rev-list", "--count", b.Commit, "^"+head)
				merged := out == "0"
				if listed := slices.Contains(namesOf(got), b.Name); listed != merged {
					t.Errorf("%s: listed = %v, rev-list --count says %s commits not in HEAD", b.Name, listed, out)
				}
			}
		})
	}
}

func TestReadMergedBranchesOfARepositoryWithNothingMergedButTheCurrentOne(t *testing.T) {
	r := gitrepo.New(t)
	aheadOf(t, r, "a", 1)
	aheadOf(t, r, "b", 2)
	m := mergedOf(t, r)
	if got := namesOf(m); !slices.Equal(got, []string{"main"}) || m.Truncated {
		t.Errorf("%q (truncated %v), want main alone", got, m.Truncated)
	}
}

// The cost, from what the command reports: one command of the Read profile, two processes (the check of the repository
// and the command: the form reads no listing of the configuration).
func TestReadMergedBranchesCostsOneCommandAndTwoProcesses(t *testing.T) {
	r := everyShape(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	mergedOf(t, r)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"for-each-ref"}) || ProcessCount(events) != 2 {
		t.Errorf("%q, %d processes, want one for-each-ref and 2", subs, ProcessCount(events))
	}
}

func TestReadMergedBranchesSaysTruncatedPastItsCap(t *testing.T) {
	if mergedCap != MaxRefs {
		t.Errorf("mergedCap = %d, want MaxRefs (%d)", mergedCap, MaxRefs)
	}
	old := mergedCap
	mergedCap = 3
	t.Cleanup(func() { mergedCap = old })
	for n, want := range map[int]struct {
		names     []string
		truncated bool
	}{
		2: {[]string{"b0", "main"}, false}, // main plus one
		3: {[]string{"b0", "b1", "main"}, false},
		4: {[]string{"b0", "b1", "b2"}, true},
		7: {[]string{"b0", "b1", "b2"}, true},
	} {
		t.Run(strconv.Itoa(n)+" branches", func(t *testing.T) {
			r := gitrepo.New(t)
			for i := 0; i < n-1; i++ {
				rawGit(t, r, "branch", "b"+strconv.Itoa(i))
			}
			rec := recordSpecs(t)
			m := mergedOf(t, r)
			if got := namesOf(m); !slices.Equal(got, want.names) || m.Truncated != want.truncated {
				t.Errorf("%q (truncated %v), want %q (%v): the first ones by name", got, m.Truncated, want.names, want.truncated)
			}
			if s := rec.all(); len(s) != 1 || !slices.Contains(s[0].Opts, "--count=4") {
				t.Errorf("git was not told to stop at the cap plus one: %+v", s)
			}
		})
	}
}

// Fail closed: a request no read can answer starts nothing, and an answer git could not give is an error with the zero
// value, never an empty list that would pass for "nothing to prune".
func TestReadMergedBranchesFailsClosed(t *testing.T) {
	r := everyShape(t)
	head := headOf(t, r)
	t.Run("a request that is refused starts nothing", func(t *testing.T) {
		rec := recordSpecs(t)
		for name, h := range map[string]string{
			"an unborn HEAD":         "",
			"a branch name":          "main",
			"HEAD":                   "HEAD",
			"a short hash":           head[:7],
			"an upper-case hash":     strings.ToUpper(head),
			"an option":              "--no-merged",
			"a hash and an option":   head + " --all",
			"a hash and a line feed": head + "\n",
			"a negated hash":         "^" + head,
			"a hash and a glued id":  head + "=x",
			"a revision":             head + "~1",
			"a range":                head + ".." + head,
		} {
			m, err := ReadMergedBranches(t.Context(), r.Root, h)
			if !errors.Is(err, ErrInvalidRequest) || m.Branches != nil || m.Truncated {
				t.Errorf("%s: (%+v, %v), want ErrInvalidRequest and the zero value", name, m, err)
			}
		}
		if n := len(rec.all()); n != 0 {
			t.Errorf("%d commands were started for requests that are refused", n)
		}
	})
	t.Run("a commit git does not have", func(t *testing.T) {
		m, err := ReadMergedBranches(t.Context(), r.Root, strings.Repeat("a", 40))
		var re *ReadError
		if !errors.As(err, &re) || re.Op != "merged branches" || !errors.Is(err, ErrUnreadableRepository) || m.Branches != nil || m.Truncated {
			t.Errorf("%+v, %v", m, err)
		}
		if err != nil && strings.Contains(err.Error(), strings.Repeat("a", 40)) {
			t.Errorf("the text of the error holds a word of git's: %q", err)
		}
	})
	t.Run("a context that is over", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		m, err := ReadMergedBranches(ctx, r.Root, head)
		if !errors.Is(err, context.Canceled) || m.Branches != nil {
			t.Errorf("%+v, %v", m, err)
		}
	})
	t.Run("not a repository", func(t *testing.T) {
		m, err := ReadMergedBranches(t.Context(), gitrepo.NotARepository(t), head)
		if err == nil || m.Branches != nil {
			t.Errorf("%+v, %v", m, err)
		}
	})
}

// An output that is not in the shape, on a read that succeeded, is ErrUnexpectedOutput and the zero value.
func TestReadMergedBranchesRefusesAnOutputThatIsNotInTheShape(t *testing.T) {
	r := everyShape(t)
	head := headOf(t, r)
	real := run
	for name, out := range map[string]string{
		"garbage":              "not a record",
		"a record cut short":   "refs/heads/main\x00" + head + "\x00",
		"a missing terminator": "refs/heads/main\x00" + head + "\x00commit\x00\x00\x00\x00\x00*\x00\x00\x00\x00\x00\x00\x00\x00x",
	} {
		run = func(ctx context.Context, sp gitexec.Spec) (gitexec.Result, error) {
			return gitexec.Result{Stdout: out}, nil
		}
		m, err := ReadMergedBranches(t.Context(), r.Root, head)
		run = real
		if err == nil || errors.Is(err, context.Canceled) || m.Branches != nil || m.Truncated {
			t.Errorf("a list that is %s: (%+v, %v)", name, m, err)
		}
	}
	// a record of a reference that is not a local branch (git was asked for refs/heads/ only) is not taken for one
	run = func(ctx context.Context, sp gitexec.Spec) (gitexec.Result, error) {
		rec := "refs/remotes/origin/x\x00" + head + "\x00commit\x00\x00\x00\x00\x00 \x00\x00\x00\x00\x00\x00\x00s\x00\n"
		return gitexec.Result{Stdout: rec}, nil
	}
	m, err := ReadMergedBranches(t.Context(), r.Root, head)
	run = real
	if err == nil && len(m.Branches) != 0 {
		t.Errorf("a remote-tracking record came back as a branch: %+v", m)
	}
}
