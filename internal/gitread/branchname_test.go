package gitread

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-28 (DEVDESK-930): the two reads that come before the creation of a branch. The contract the tests hold, for the
// code to be written against:
//
//	func CheckBranchName(ctx context.Context, repo, name string) (bool, error)
//	func ReadCommitExists(ctx context.Context, repo, hash string) (bool, error)
//
// CheckBranchName asks git whether name is a branch name: ONE `check-ref-format --branch <name>` of the Read profile
// (Opts `--branch`, Revs the name, no path), 2 processes. true only when git answers 0 AND what it printed is exactly
// the name and its line feed: with three words git EXPANDS `@{-1}` (the previous branch) and answers 0, and a name git
// expands is not a valid name. A refusal of git (exit 128 or 129) is (false, nil). A name no Spec can carry (empty,
// holding a NUL, or the lone `--`) is (false, nil) and starts nothing. Every other failure (a context that is over, not
// a repository, an exit code git does not use for a refusal) is an error and false: never true by default.
//
// ReadCommitExists asks whether hash, a full 40 or 64 lowercase hex digits, names a commit this repository holds:
// `rev-parse --verify --quiet <hash>^{commit}`. A hash that is not that is ErrInvalidRequest and starts nothing.
// An answer of 1 (git's way to say it does not resolve to a commit: absent, or an object that is not a commit) is
// (false, nil); a failure to read is an error, never "does not exist" guessed. Neither read changes anything under .git.

func recordedChecks(t *testing.T, rec *specs) []gitexec.Spec {
	t.Helper()
	var out []gitexec.Spec
	for _, s := range rec.all() {
		if s.Sub == "check-ref-format" {
			out = append(out, s)
		}
	}
	return out
}

func TestCheckBranchNameAnswersWhatGitSays(t *testing.T) {
	r := gitrepo.New(t)
	for _, name := range []string{"main", "feature/x", "v1.2", "fonctionnalité", "a@b", "Main", "x-", "a/b/c"} {
		rec := recordSpecs(t)
		ok, err := CheckBranchName(t.Context(), r.Root, name)
		if err != nil || !ok {
			t.Errorf("%q: %v, %v, want true", name, ok, err)
		}
		checks := recordedChecks(t, rec)
		if len(checks) != 1 {
			t.Fatalf("%q: %d check-ref-format commands, want 1: %+v", name, len(checks), rec.all())
		}
		s := checks[0]
		if s.Profile != gitexec.Read || !slices.Equal(s.Opts, []string{"--branch"}) || !slices.Equal(s.Revs, []string{name}) || len(s.Paths) != 0 {
			t.Errorf("%q: the Spec is %+v", name, s)
		}
	}
	for _, name := range []string{
		"a b", "a..b", "a~", "a^", "a:b", "a\\b", "a.lock", "a/b.lock", "a@{b", "a//b", ".a", "a/.b", "a.", "/a", "a/",
		"a?b", "a*b", "a[b", "a\x01b", "a\x1bb", "a\nb", "HEAD", "-x", "--branch", "-",
	} {
		ok, err := CheckBranchName(t.Context(), r.Root, name)
		if err != nil || ok {
			t.Errorf("%q: %v, %v, want false and no error (git refuses it)", name, ok, err)
		}
	}
}

// What git expands is not a name. The control is the raw command: it answers 0 and prints another name, which is
// why the read compares the output with the name.
func TestCheckBranchNameRefusesAnExpandedName(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "branch", "other")
	rawGit(t, r, "switch", "-q", "other")
	rawGit(t, r, "switch", "-q", "main")

	if raw := r.Try("check-ref-format", "--branch", "@{-1}"); raw.Err != nil || trim(raw.Stdout) != "other" {
		t.Fatalf("control: git does not expand @{-1} here (%v, %q), the test proves nothing", raw.Err, raw.Stdout)
	}
	for _, name := range []string{"@{-1}", "@{-1}x"} {
		ok, err := CheckBranchName(t.Context(), r.Root, name)
		if ok || err != nil {
			t.Errorf("%q: %v, %v, want false: git expands it and answers 0", name, ok, err)
		}
	}
	// with no previous branch git refuses it
	fresh := gitrepo.New(t)
	if ok, err := CheckBranchName(t.Context(), fresh.Root, "@{-1}"); ok || err != nil {
		t.Errorf("@{-1} with no previous branch: %v, %v", ok, err)
	}
}

// A name that no Spec can carry starts nothing and is not a name.
func TestCheckBranchNameForANameNoSpecCanCarryStartsNothing(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	var seen []string
	stop := Observe(func(e Event) { seen = append(seen, e.Sub) })
	defer stop()
	for _, name := range []string{"", "a\x00b", "--"} {
		ok, err := CheckBranchName(t.Context(), r.Root, name)
		if ok || err != nil {
			t.Errorf("%q: %v, %v, want false and no error", name, ok, err)
		}
	}
	stop()
	if n := len(rec.all()) + len(seen); n != 0 {
		t.Errorf("%d commands were started for names no Spec can carry", n)
	}
}

// Fail closed: an answer git could not give is an error with false, never true.
func TestCheckBranchNameFailsClosed(t *testing.T) {
	r := gitrepo.New(t)
	t.Run("a context that is over", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		ok, err := CheckBranchName(ctx, r.Root, "feature/x")
		if ok || !errors.Is(err, context.Canceled) {
			t.Errorf("%v, %v", ok, err)
		}
	})
	t.Run("not a repository", func(t *testing.T) {
		ok, err := CheckBranchName(t.Context(), gitrepo.NotARepository(t), "feature/x")
		if ok || err == nil {
			t.Errorf("%v, %v", ok, err)
		}
		var re *ReadError
		if !errors.As(err, &re) {
			t.Errorf("the error is not a *ReadError: %T %v", err, err)
		}
	})
	t.Run("a folder that is not the top of a repository", func(t *testing.T) {
		ok, err := CheckBranchName(t.Context(), r.Path("src"), "feature/x")
		if ok || err == nil {
			t.Errorf("%v, %v", ok, err)
		}
	})
	t.Run("the text of the error holds no word of git's", func(t *testing.T) {
		_, err := CheckBranchName(t.Context(), gitrepo.NotARepository(t), "secret-branch-name")
		if err != nil && strings.Contains(err.Error(), "secret-branch-name") {
			t.Errorf("the error holds the name: %q", err)
		}
	})
}

// One command and two processes (check-ref-format reads no listing of the configuration), and a hostile
// name, kept literal, never changes what is asked.
func TestCheckBranchNameCostsOneCommandAndTwoProcesses(t *testing.T) {
	r := gitrepo.New(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	if ok, err := CheckBranchName(t.Context(), r.Root, "feature/x"); err != nil || !ok {
		t.Fatalf("%v, %v", ok, err)
	}
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"check-ref-format"}) || ProcessCount(events) != 2 {
		t.Errorf("commands %q, %d processes, want [check-ref-format] and 2", subs, ProcessCount(events))
	}
}

// A file called like the name, or like a revision, is not read: the name is a name.
func TestCheckBranchNameIsNotReadFromTheWorkTree(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("feature", "a file\n")
	r.WriteFile("HEAD", "a file called HEAD\n")
	if ok, err := CheckBranchName(t.Context(), r.Root, "feature"); err != nil || !ok {
		t.Errorf("feature: %v, %v", ok, err)
	}
	if ok, err := CheckBranchName(t.Context(), r.Root, "HEAD"); err != nil || ok {
		t.Errorf("HEAD: %v, %v", ok, err)
	}
}

func TestReadCommitExistsAnswersWhatTheRepositoryHolds(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	orphan := leaveOrphan(t, r)
	blob := rawGit(t, r, "rev-parse", "HEAD:README.md")
	tree := rawGit(t, r, "rev-parse", "HEAD^{tree}")
	tag := r.Head()
	rawGit(t, r, "tag", "-a", "-m", "annotated", "annotated", tag)
	annotated := rawGit(t, r, "rev-parse", "refs/tags/annotated")
	for name, tc := range map[string]struct {
		hash string
		want bool
	}{
		"the commit HEAD is on":                 {r.Head(), true},
		"a commit no reference carries":         {orphan, true},
		"a commit that is not there":            {strings.Repeat("a", 40), false},
		"a sha256-sized hash that is not there": {strings.Repeat("a", 64), false},
		"a blob":                                {blob, false},
		"a tree":                                {tree, false},
		"an annotated tag, which peels to one":  {annotated, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ReadCommitExists(t.Context(), r.Root, tc.hash)
			if err != nil || got != tc.want {
				t.Errorf("%v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestReadCommitExistsAsksGitTheRightQuestion(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	if ok, err := ReadCommitExists(t.Context(), r.Root, r.Head()); err != nil || !ok {
		t.Fatalf("%v, %v", ok, err)
	}
	all := rec.all()
	if len(all) != 1 {
		t.Fatalf("%d commands, want 1: %+v", len(all), all)
	}
	s := all[0]
	if s.Profile != gitexec.Read || s.Sub != "rev-parse" || !slices.Contains(s.Opts, "--verify") || !slices.Contains(s.Opts, "--quiet") ||
		!slices.Equal(s.Revs, []string{r.Head() + "^{commit}"}) || len(s.Paths) != 0 {
		t.Errorf("the Spec is %+v", s)
	}
	for _, o := range s.Opts {
		if o == "--all" || strings.HasPrefix(o, "--glob") {
			t.Errorf("the option %q", o)
		}
	}
}

// A request no read can answer starts nothing and says so; a read that fails says it failed.
func TestReadCommitExistsFailsClosed(t *testing.T) {
	r := gitrepo.New(t)
	head := r.Head()
	t.Run("a hash that is not a full lower-case hash starts nothing", func(t *testing.T) {
		rec := recordSpecs(t)
		for _, bad := range []string{"", "HEAD", "main", head[:7], head[:39], head + "0", strings.ToUpper(head), head + "\n", "^" + head,
			head + "^{commit}", head + "~1", "--output=x", "refs/heads/main", strings.Repeat("g", 40)} {
			ok, err := ReadCommitExists(t.Context(), r.Root, bad)
			if ok || !errors.Is(err, ErrInvalidRequest) {
				t.Errorf("%q: %v, %v, want false and ErrInvalidRequest", bad, ok, err)
			}
		}
		if n := len(rec.all()); n != 0 {
			t.Errorf("%d commands were started for requests that are refused", n)
		}
	})
	t.Run("a context that is over is an error, not an absent commit", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		ok, err := ReadCommitExists(ctx, r.Root, head)
		if ok || !errors.Is(err, context.Canceled) {
			t.Errorf("%v, %v", ok, err)
		}
	})
	t.Run("not a repository is an error, not an absent commit", func(t *testing.T) {
		ok, err := ReadCommitExists(t.Context(), gitrepo.NotARepository(t), head)
		var re *ReadError
		if ok || !errors.As(err, &re) || re.Op == "" {
			t.Errorf("%v, %v", ok, err)
		}
	})
}

// A partial clone: asking for an object it does not hold downloads nothing (the executor sets GIT_NO_LAZY_FETCH where
// git has it), and the answer is never "this is a commit".
func TestReadCommitExistsInAPartialCloneDownloadsNothing(t *testing.T) {
	r := gitrepo.Partial(t)
	src := r.Remotes["origin"]
	src.CommitFile("README.md", "# edited at the source\n", "edit the readme")
	rawGit(t, r, "fetch", "-q", "origin")
	missingBlob := ""
	res := r.TryWith(append(r.Env(), "GIT_NO_LAZY_FETCH=1"), "rev-list", "--objects", "--missing=print", "--all")
	for _, l := range strings.Split(res.Stdout, "\n") {
		if h, ok := strings.CutPrefix(l, "?"); ok {
			missingBlob = h
			break
		}
	}
	if missingBlob == "" {
		t.Fatal("control: the clone holds every object; this test proves nothing")
	}
	before := missingObjects(t, r)
	for _, hash := range []string{missingBlob, rawGit(t, r, "rev-parse", "refs/remotes/origin/main")} {
		if ok, err := ReadCommitExists(t.Context(), r.Root, hash); ok && hash == missingBlob {
			t.Errorf("a missing blob is a commit: %v, %v", ok, err)
		}
	}
	if after := missingObjects(t, r); after != before {
		t.Errorf("the read downloaded objects: %d missing before, %d after", before, after)
	}
}

// Neither read takes a lock or rewrites anything under .git (the sweep above has them too; this is the minimal case).
func TestTheBranchReadsChangeNothingUnderTheGitDirectory(t *testing.T) {
	r := staleSplitIndex(t)
	before := gitDirState(t, r.GitDir)
	if _, err := CheckBranchName(t.Context(), r.Root, "feature/x"); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCommitExists(t.Context(), r.Root, r.Head()); err != nil {
		t.Fatal(err)
	}
	if d := changedBetween(before, gitDirState(t, r.GitDir)); len(d) > 0 {
		t.Errorf("the reads changed the git directory:\n%s", strings.Join(d, "\n"))
	}
}
