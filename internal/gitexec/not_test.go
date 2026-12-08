package gitexec

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-27: the commits of a detached HEAD that no reference carries are counted by ONE
// `rev-list --count`, and its only way to say "reachable from HEAD and from none of the
// branches, tags and remote branches" is the revision toggle `--not`. It is a plain flag of the
// `Read` rev-list: it takes no value (`--not=x` is refused, which keeps the next element from
// being swallowed as one), and `--all` stays out of the list because it names every work
// tree's HEAD, HEAD itself included, so nothing would ever be left behind.

func notSpec(opts []string, revs ...string) Spec {
	return Spec{Profile: Read, Sub: "rev-list", Opts: opts, Revs: revs}
}

// the options of the count: both toggles around the three namespaces that keep a commit
var leftBehindOpts = []string{"--count", "--max-count=1001", "--not", "--branches", "--tags", "--remotes", "--not"}

func TestRevListTakesNotAsAFlagAndNothingElseOfItsKind(t *testing.T) {
	spec, ok := rules[Read]["rev-list"].opts["--not"]
	if !ok || spec.kind != optFlag {
		t.Fatalf("--not in the rev-list of Read: present=%v kind=%v, want a flag", ok, spec.kind)
	}
	for _, opts := range [][]string{{"--not"}, leftBehindOpts} {
		s := notSpec(opts, "HEAD")
		s.Repo = absentRepo
		if err := s.validate(); err != nil {
			t.Errorf("%q is refused: %v", opts, err)
		}
	}
	for _, bad := range [][]string{{"--not=x"}, {"--not=--branches"}, {"--no"}, {"--n"}, {"--all"}, {"--glob=refs/stash"}, {"--exclude=refs/heads/x"}, {"--reflog"}} {
		s := notSpec(bad, "HEAD")
		s.Repo = absentRepo
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%q was accepted: %v", bad, err)
		}
	}
}

// --not is not given to the other forms by this change: `log` keeps its own list, which has no toggle.
func TestNotIsOnlyInTheRevListOfRead(t *testing.T) {
	for p, subs := range rules {
		for sub, rl := range subs {
			if _, has := rl.opts["--not"]; has && (p != Read || sub != "rev-list") {
				t.Errorf("%s %s lists --not", p, sub)
			}
		}
	}
}

func identityEnv(r *gitrepo.Repo) []string {
	return append(r.Env(),
		"GIT_AUTHOR_NAME="+gitrepo.AuthorName, "GIT_AUTHOR_EMAIL="+gitrepo.AuthorEmail,
		"GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail)
}

func countLeftBehind(t *testing.T, r *gitrepo.Repo, revs ...string) (string, error) {
	t.Helper()
	s := notSpec(leftBehindOpts, revs...)
	s.Repo, s.Timeout = r.Root, 20*time.Second
	res, err := Run(context.Background(), s)
	return res.Stdout, err
}

// The real command, on real repositories: the toggle survives `--end-of-options`, the three namespaces
// keep what they carry, a stash entry (given as a negated revision) keeps what it holds, and a negated
// object that is not there fails the command instead of counting zero.
func TestTheCountOfTheCommitsOnNoReferenceIsWhatGitSays(t *testing.T) {
	detached := func(t *testing.T, orphans int) (*gitrepo.Repo, string) {
		t.Helper()
		r := gitrepo.New(t)
		r.Git("checkout", "-q", "--detach", "HEAD")
		for i := 0; i < orphans; i++ {
			r.CommitFile("orphan.txt", strings.Repeat("x", i+1)+"\n", "orphan")
		}
		return r, r.Head()
	}
	t.Run("two commits on no reference", func(t *testing.T) {
		r, head := detached(t, 2)
		// the control: git itself, with the same words, says two (the toggle survives --end-of-options)
		if out := r.Git("rev-list", "--count", "--max-count=1001", "--not", "--branches", "--tags", "--remotes", "--not", "--end-of-options", head, "--"); out != "2" {
			t.Fatalf("control: git counted %q", out)
		}
		if out, err := countLeftBehind(t, r, head); err != nil || out != "2\n" {
			t.Fatalf("count = %q, %v", out, err)
		}
	})
	t.Run("the cap stops the count", func(t *testing.T) {
		r, head := detached(t, 3)
		s := notSpec([]string{"--count", "--max-count=1", "--not", "--branches", "--tags", "--remotes", "--not"}, head)
		s.Repo = r.Root
		res, err := Run(context.Background(), s)
		if err != nil || res.Stdout != "1\n" {
			t.Fatalf("count = %q, %v", res.Stdout, err)
		}
	})
	t.Run("carried by a branch, a tag or a remote branch", func(t *testing.T) {
		for name, carry := range map[string]func(r *gitrepo.Repo, head string){
			"a branch":        func(r *gitrepo.Repo, head string) { r.Git("branch", "keep", head) },
			"a tag":           func(r *gitrepo.Repo, head string) { r.Git("tag", "keep", head) },
			"a remote branch": func(r *gitrepo.Repo, head string) { r.Git("update-ref", "refs/remotes/origin/keep", head) },
		} {
			t.Run(name, func(t *testing.T) {
				r, head := detached(t, 2)
				carry(r, head)
				if out, err := countLeftBehind(t, r, head); err != nil || out != "0\n" {
					t.Fatalf("count = %q, %v", out, err)
				}
			})
		}
	})
	t.Run("HEAD itself carries nothing", func(t *testing.T) {
		// the reason `--all` is not in the list: it names HEAD, so the count would always be zero
		r, head := detached(t, 2)
		s := notSpec([]string{"--count", "--not", "--all"}, head)
		s.Repo = r.Root
		if _, err := Run(context.Background(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Fatalf("--all was accepted: %v", err)
		}
		if out := r.Git("rev-list", "--count", "HEAD", "--not", "--all"); out != "0" {
			t.Fatalf("control: the raw --all counted %q, the premise of the story is gone", out)
		}
	})
	t.Run("a stash entry carries what it holds", func(t *testing.T) {
		r, head := detached(t, 2)
		r.WriteFile("README.md", "changed\n")
		if res := r.TryWith(identityEnv(r), "stash", "push"); res.Err != nil {
			t.Fatalf("stash: %v\n%s", res.Err, res.Stderr)
		}
		stash := r.Git("rev-parse", "refs/stash")
		if out, err := countLeftBehind(t, r, head); err != nil || out != "2\n" {
			t.Fatalf("without the stash given: %q, %v", out, err)
		}
		if out, err := countLeftBehind(t, r, head, "^"+stash); err != nil || out != "0\n" {
			t.Fatalf("with the stash given as a negated revision: %q, %v", out, err)
		}
	})
	t.Run("a negated object that is not there fails", func(t *testing.T) {
		r, head := detached(t, 1)
		out, err := countLeftBehind(t, r, head, "^"+strings.Repeat("a", 40))
		if err == nil || errors.Is(err, ErrInvalidSpec) || strings.TrimSpace(out) == "0" {
			t.Fatalf("count = %q, %v: a missing object must be an error, never a zero", out, err)
		}
	})
}
