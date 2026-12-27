package gitexec

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-36a (DEVDESK-934, D247): `git stash drop` through the WriteLocal profile, in one shape only:
// `stash drop --end-of-options refs/stash@{<n>}`. git refuses a SHA ("is not a stash reference") and a bare `stash@{n}`
// is read as a branch or a tag when one is named `stash` (measured, git 2.47.3), so the one form that names an entry
// without ambiguity is the full reference with the rank resolved right before the call. The option list is empty: `-q`
// would remove the `Dropped refs/stash@{n} (<sha>)` line the view reads back. `stash clear` is no form of any profile.

// stashStack makes n entries (oldest first), each from an edit of README.md, and returns their SHAs newest first,
// exactly as `git stash list` gives them.
func stashStack(t *testing.T, r *gitrepo.Repo, n int) []string {
	t.Helper()
	for i := 1; i <= n; i++ {
		r.WriteFile("README.md", fmt.Sprintf("edit %d\n", i))
		r.Git("stash", "push", fmt.Sprintf("--message=entry %d", i))
	}
	return stackOf(r)
}

// stackOf is the SHAs of the stack, newest first.
func stackOf(r *gitrepo.Repo) []string {
	list := r.Git("stash", "list", "--format=%H")
	if list == "" {
		return nil
	}
	return strings.Split(list, "\n")
}

// stashDropSpec is the one shape of a drop of the view.
func stashDropSpec(r *gitrepo.Repo, rank int) Spec {
	return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash drop", Revs: []string{fmt.Sprintf("refs/stash@{%d}", rank)}}
}

// The drop is a WriteLocal form and no other profile has it, and the argument list the executor builds is exactly the
// subcommand, `--end-of-options` and the one revision: nothing is added in front of the revision, nothing after it
// (a `--` after it would be read as the end of the revisions and make git ask for a path).
func TestStashDropIsAWriteLocalFormOfOneShape(t *testing.T) {
	if !Allows(WriteLocal, "stash drop") {
		t.Error("WriteLocal does not list `stash drop`")
	}
	for _, p := range []Profile{Read, Network, Commit} {
		if Allows(p, "stash drop") {
			t.Errorf("%s lists `stash drop`: a drop rewrites the stack, it is a WriteLocal form", p)
		}
	}
	s := Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "stash drop", Revs: []string{"refs/stash@{2}"}}
	if err := s.validate(); err != nil {
		t.Fatalf("the one shape is refused: %v", err)
	}
	want := []string{"stash", "drop", "--end-of-options", "refs/stash@{2}"}
	if got := buildArgv(s); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if closesRevs["stash drop"] {
		t.Error("stash drop is in closesRevs: a closing `--` makes git read the revision as a path list")
	}
}

// The revision is `refs/stash@{<n>}` with n 0 or 1 to 6 digits without a leading zero, and nothing else: not a SHA (git
// refuses it), not `stash@{n}` (ambiguous with a branch or a tag named stash), not a date, a negative, a suffix or
// another reference. Each refusal is the executor's own, typed, before git starts, and the stack keeps its entries. The
// control accepts the legal ranks, so no refusal below holds for the wrong reason.
func TestStashDropRefusesEveryShapeButOne(t *testing.T) {
	useGlobalConfig(t, committer)

	for _, rank := range []string{"0", "1", "9", "10", "42", "999999"} {
		s := Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "stash drop", Revs: []string{"refs/stash@{" + rank + "}"}}
		if err := s.validate(); err != nil {
			t.Errorf("refs/stash@{%s} is refused: %v", rank, err)
		}
	}

	type build func(r *gitrepo.Repo, stack []string) Spec
	with := func(mutate func(*Spec)) build {
		return func(r *gitrepo.Repo, _ []string) Spec {
			s := stashDropSpec(r, 1)
			mutate(&s)
			return s
		}
	}
	revs := func(rev ...string) build { return with(func(s *Spec) { s.Revs = rev }) }
	cases := map[string]build{
		"no revision":             revs(),
		"two revisions":           revs("refs/stash@{1}", "refs/stash@{2}"),
		"the same revision twice": revs("refs/stash@{1}", "refs/stash@{1}"),
		"a closing double dash":   revs("refs/stash@{1}", "--"),
		"only a double dash":      revs("--"),
		"an empty revision":       revs(""),
		"a bare stash reference":  revs("stash@{1}"),
		"a bare stash name":       revs("stash"),
		"a full SHA": func(r *gitrepo.Repo, stack []string) Spec {
			s := stashDropSpec(r, 1)
			s.Revs = []string{stack[1]}
			return s
		},
		"an abbreviated SHA": func(r *gitrepo.Repo, stack []string) Spec {
			s := stashDropSpec(r, 1)
			s.Revs = []string{stack[1][:7]}
			return s
		},
		"the reference alone":            revs("refs/stash"),
		"HEAD":                           revs("HEAD"),
		"a leading zero":                 revs("refs/stash@{01}"),
		"a double zero":                  revs("refs/stash@{00}"),
		"a negative rank":                revs("refs/stash@{-1}"),
		"a positive sign":                revs("refs/stash@{+1}"),
		"a date":                         revs("refs/stash@{yesterday}"),
		"a date with digits":             revs("refs/stash@{2026-12-20}"),
		"an empty rank":                  revs("refs/stash@{}"),
		"a rank of seven digits":         revs("refs/stash@{1234567}"),
		"a suffix":                       revs("refs/stash@{1}^"),
		"a parent suffix":                revs("refs/stash@{1}^3"),
		"a tilde suffix":                 revs("refs/stash@{1}~1"),
		"a path suffix":                  revs("refs/stash@{1}:README.md"),
		"another reference":              revs("refs/heads/x@{0}"),
		"the reflog of a branch":         revs("refs/heads/main@{0}"),
		"a leading space":                revs(" refs/stash@{1}"),
		"a trailing space":               revs("refs/stash@{1} "),
		"a trailing newline":             revs("refs/stash@{1}\n"),
		"an embedded newline":            revs("refs/stash@{1\n}"),
		"upper case":                     revs("REFS/STASH@{1}"),
		"a full-width digit":             revs("refs/stash@{１}"),
		"an arabic-indic digit":          revs("refs/stash@{٣}"),
		"a revision that is an option":   revs("--all"),
		"a revision that is a short one": revs("-q"),
		"a NUL":                          revs("refs/stash@{1}\x00"),
		"a path":                         with(func(s *Spec) { s.Paths = []string{"README.md"} }),
		"a path with a glob":             with(func(s *Spec) { s.Paths = []string{"*"} }),
		"a path that is an option":       with(func(s *Spec) { s.Paths = []string{"--all"} }),
		"standard input":                 with(func(s *Spec) { s.Stdin = strings.NewReader("refs/stash@{1}\n") }),
		"empty standard input":           with(func(s *Spec) { s.Stdin = strings.NewReader("") }),
		"--quiet":                        with(func(s *Spec) { s.Opts = []string{"--quiet"} }),
		"-q":                             with(func(s *Spec) { s.Opts = []string{"-q"} }),
		"--index":                        with(func(s *Spec) { s.Opts = []string{"--index"} }),
		"--force":                        with(func(s *Spec) { s.Opts = []string{"--force"} }),
		"--end-of-options":               with(func(s *Spec) { s.Opts = []string{"--end-of-options"} }),
		"a double dash option":           with(func(s *Spec) { s.Opts = []string{"--"} }),
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			// a repository of its own: a refusal that is missing runs the drop, which must not change what the next case sees
			r := newRepo(t)
			stack := stashStack(t, r, 3)
			s := mk(r, stack)
			if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("validate = %v, want ErrInvalidSpec", err)
			}
			calls := recordGit(t, nil)
			res, err := Run(t.Context(), s)
			if !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("Run err = %v, want ErrInvalidSpec\n%s", err, res.Stderr)
			}
			for _, a := range calls.all() {
				if len(a) > 0 && a[0] == "stash" {
					t.Errorf("git was started with %q: the refusal came too late", a)
				}
			}
			if got := stackOf(r); !slices.Equal(got, stack) {
				t.Errorf("the stack changed: %q, was %q", got, stack)
			}
		})
	}
}

// A drop of rank 2 in a stack of four removes exactly the entry that stood there, the three others stay in the order they
// had, and git says what it did on its standard output: that line, `Dropped refs/stash@{2} (<full sha>)`, is what the
// view reads to know which entry went.
func TestStashDropRemovesExactlyTheEntryAtThatRank(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	stack := stashStack(t, r, 4)

	res := mustRun(t, stashDropSpec(r, 2))

	want := []string{stack[0], stack[1], stack[3]}
	if got := stackOf(r); !slices.Equal(got, want) {
		t.Errorf("stack after the drop = %q, want %q", got, want)
	}
	if got, line := strings.TrimSpace(res.Stdout), "Dropped refs/stash@{2} ("+stack[2]+")"; got != line {
		t.Errorf("stdout = %q, want %q", got, line)
	}
	if got := r.Git("rev-parse", "refs/stash"); got != stack[0] {
		t.Errorf("refs/stash = %s, want the newest entry %s", got, stack[0])
	}
}

// The drop of the newest entry moves the head of the stack, and the drop of the last one removes the reference: the stack
// is then empty, which `stash list` says by printing nothing.
func TestStashDropOfTheNewestAndOfTheLastEntry(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	stack := stashStack(t, r, 2)

	mustRun(t, stashDropSpec(r, 0))
	if got := stackOf(r); !slices.Equal(got, stack[1:]) {
		t.Fatalf("stack after the first drop = %q, want %q", got, stack[1:])
	}
	res := mustRun(t, stashDropSpec(r, 0))
	if got, line := strings.TrimSpace(res.Stdout), "Dropped refs/stash@{0} ("+stack[1]+")"; got != line {
		t.Errorf("stdout = %q, want %q", got, line)
	}
	if got := stackOf(r); len(got) != 0 {
		t.Errorf("the stack is not empty: %q", got)
	}
	if out := r.Try("rev-parse", "--verify", "-q", "refs/stash"); out.Err == nil {
		t.Error("refs/stash still exists after the last drop")
	}
}

// A branch AND a tag named `stash` make `stash@{n}` ambiguous for git (measured: `refname 'stash' is ambiguous`, then "not a
// stash reference"), and git refuses a SHA outright. The full reference form works in that repository and removes the entry
// asked for, never a commit of the branch or the tag.
func TestStashDropWorksWithABranchAndATagNamedStash(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	stack := stashStack(t, r, 4)
	r.Git("branch", "stash")
	r.Git("tag", "stash")
	branch, tag := r.Git("rev-parse", "refs/heads/stash"), r.Git("rev-parse", "refs/tags/stash")

	// the control: the bare form the view never sends fails in this repository, so the success below is the form's
	if out := r.Try("stash", "drop", "stash@{1}"); out.Err == nil {
		t.Fatal("git accepted `stash drop stash@{1}` next to a branch and a tag named stash: the case does not show anything")
	}
	if got := stackOf(r); !slices.Equal(got, stack) {
		t.Fatalf("the control changed the stack: %q, was %q", got, stack)
	}

	mustRun(t, stashDropSpec(r, 1))

	want := []string{stack[0], stack[2], stack[3]}
	if got := stackOf(r); !slices.Equal(got, want) {
		t.Errorf("stack after the drop = %q, want %q", got, want)
	}
	if got := r.Git("rev-parse", "refs/heads/stash"); got != branch {
		t.Errorf("the branch named stash moved: %s, was %s", got, branch)
	}
	if got := r.Git("rev-parse", "refs/tags/stash"); got != tag {
		t.Errorf("the tag named stash moved: %s, was %s", got, tag)
	}
}

// A file of the work tree named like the revision changes nothing: the executor gives git the revision after
// `--end-of-options` and git reads it as a reference, so the entry asked for goes and the file stays.
func TestStashDropIgnoresAFileNamedLikeTheRevision(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	stack := stashStack(t, r, 3)
	r.WriteFile("refs/stash@{1}", "a file, not a reference\n")
	if !exists(t, r.Path("refs", "stash@{1}")) {
		t.Fatal("the file is not in the work tree: the case is not set up")
	}

	mustRun(t, stashDropSpec(r, 1))

	want := []string{stack[0], stack[2]}
	if got := stackOf(r); !slices.Equal(got, want) {
		t.Errorf("stack after the drop = %q, want %q", got, want)
	}
	if !exists(t, r.Path("refs", "stash@{1}")) {
		t.Error("the file named like the revision was removed")
	}
}

// A rank past the end of the stack is git's failure, typed as an exit error and never a success, and it changes nothing;
// the view reads the stack again to tell "that entry is gone" from any other failure.
func TestStashDropOfAMissingRankFailsAndChangesNothing(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	stack := stashStack(t, r, 3)

	res, err := Run(t.Context(), stashDropSpec(r, 9))
	if errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("a legal rank is refused instead of run: %v", err)
	}
	var exit *ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, stdout %q, want the exit of git", err, res.Stdout)
	}
	if got := stackOf(r); !slices.Equal(got, stack) {
		t.Errorf("the stack changed: %q, was %q", got, stack)
	}
}

// A drop runs none of the hooks of the repository, wherever they are armed. The control is the raw command on an identical
// repository: the reference it writes (and deletes, for the last entry) is an event of `reference-transaction`, which
// fires from git and stays silent from Run. The drops are the newest entry and then the last one, the two shapes of the
// reference update.
func TestStashDropRunsNoHookOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	useGlobalConfig(t, committer)
	hooks := []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-push", "post-checkout",
		"post-merge", "reference-transaction", "post-index-change", "pre-auto-gc"}
	build := func(t *testing.T, name string) (*gitrepo.Repo, *gitrepo.Sentinel) {
		t.Helper()
		r := newRepo(t)
		stashStack(t, r, 2)
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		s.Reset()
		return r, s
	}
	controlFired := false
	for _, name := range hooks {
		t.Run(name, func(t *testing.T) {
			cr, cs := build(t, name)
			cr.Try("stash", "drop", "--end-of-options", "refs/stash@{0}")
			cr.Try("stash", "drop", "--end-of-options", "refs/stash@{0}")
			controlFired = controlFired || len(cs.Calls()) > 0

			r, s := build(t, name)
			mustRun(t, stashDropSpec(r, 0))
			mustRun(t, stashDropSpec(r, 0))
			s.NoSentinel(t)
			if got := stackOf(r); len(got) != 0 {
				t.Errorf("the stack still holds %q: the drops did not run", got)
			}
		})
	}
	if !controlFired {
		t.Fatal("no hook fired on the raw command: the traps are dead, the silence above proves nothing")
	}
}

// `stash clear` empties the whole stack at once and is no form of any profile: no list names it, no rule starts with
// it, and Run refuses it before it starts git, so the entries survive the attempt. The view has no way to ask for it.
func TestStashClearIsNoFormOfAnyProfile(t *testing.T) {
	profiles := []Profile{Read, WriteLocal, Network, Commit}
	for _, p := range profiles {
		if Allows(p, "stash clear") {
			t.Errorf("%s lists `stash clear`", p)
		}
		for sub := range rules[p] {
			if sub == "stash clear" || strings.HasPrefix(sub, "stash clear ") {
				t.Errorf("a rule of the %s profile is %q", p, sub)
			}
		}
	}

	useGlobalConfig(t, committer)
	r := newRepo(t)
	stack := stashStack(t, r, 2)
	for _, p := range profiles {
		for _, s := range []Spec{
			{Repo: r.Root, Profile: p, Sub: "stash clear"},
			{Repo: r.Root, Profile: p, Sub: "stash drop clear"},
			{Repo: r.Root, Profile: p, Sub: "stash  clear"},
		} {
			if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("Run(%s %q) err = %v, want ErrInvalidSpec", p, s.Sub, err)
			}
		}
	}
	if got := stackOf(r); !slices.Equal(got, stack) {
		t.Errorf("the stack changed: %q, was %q", got, stack)
	}
}
