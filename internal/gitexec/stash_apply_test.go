package gitexec

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-36b (DEVDESK-937, D248): `git stash apply` through the WriteLocal profile, in one shape only:
// `stash apply -q --end-of-options <full SHA>`. The entry is named by its identity, not by its rank, so a stack that
// moves between the read and the call cannot change what is applied. `--index` is not part of the form and `stash pop`
// is no form of any profile: the view drops the entry itself, only after an apply that exited 0.

// applySpec is the one shape of an apply of the view.
func applySpec(r *gitrepo.Repo, sha string) Spec {
	return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash apply", Opts: []string{"-q"}, Revs: []string{sha}}
}

// dirtyEntry stashes the three kinds of change of dirtyForStash and returns the SHA of the entry.
func dirtyEntry(r *gitrepo.Repo) string {
	dirtyForStash(r)
	r.Git("stash", "push", "--include-untracked", "--message="+stashMessage)
	return r.Git("rev-parse", "refs/stash")
}

func assertFile(t *testing.T, r *gitrepo.Repo, rel, want string) {
	t.Helper()
	got, err := os.ReadFile(r.Path(rel))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	if string(got) != want {
		t.Errorf("%s = %q, want %q", rel, got, want)
	}
}

func TestStashApplyIsAWriteLocalFormOfOneShape(t *testing.T) {
	if !Allows(WriteLocal, "stash apply") {
		t.Error("WriteLocal does not list `stash apply`")
	}
	for _, p := range []Profile{Read, Network, Commit} {
		if Allows(p, "stash apply") {
			t.Errorf("%s lists `stash apply`: an apply writes the work tree, it is a WriteLocal form", p)
		}
	}
	for name, sha := range map[string]string{"SHA-1": strings.Repeat("a1", 20), "SHA-256": strings.Repeat("e0", 32)} {
		s := Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "stash apply", Opts: []string{"-q"}, Revs: []string{sha}}
		if err := s.validate(); err != nil {
			t.Fatalf("%s: the one shape is refused: %v", name, err)
		}
		want := []string{"stash", "apply", "-q", "--end-of-options", sha}
		if got := buildArgv(s); !slices.Equal(got, want) {
			t.Errorf("%s: argv = %q, want %q", name, got, want)
		}
	}
	if closesRevs["stash apply"] {
		t.Error("stash apply is in closesRevs: a closing `--` makes git read the revision as a path list")
	}
}

// Everything that is not one full lowercase object name, with no path and no standard input, is the executor's own
// refusal before git starts. The control above accepts the legal shapes.
func TestStashApplyRefusesEveryShapeButOne(t *testing.T) {
	useGlobalConfig(t, committer)

	type mutate func(s *Spec, sha string)
	revs := func(f func(sha string) []string) mutate {
		return func(s *Spec, sha string) { s.Revs = f(sha) }
	}
	rev := func(v string) mutate { return func(s *Spec, _ string) { s.Revs = []string{v} } }
	cases := map[string]mutate{
		"no revision":          revs(func(string) []string { return nil }),
		"two revisions":        revs(func(sha string) []string { return []string{sha, sha} }),
		"a closing dash":       revs(func(sha string) []string { return []string{sha, "--"} }),
		"an empty revision":    rev(""),
		"the full reference":   rev("refs/stash@{0}"),
		"a bare reference":     rev("stash@{0}"),
		"the stash name":       rev("stash"),
		"refs/stash":           rev("refs/stash"),
		"HEAD":                 rev("HEAD"),
		"7 hex digits":         revs(func(sha string) []string { return []string{sha[:7]} }),
		"39 hex digits":        revs(func(sha string) []string { return []string{sha[:39]} }),
		"41 hex digits":        revs(func(sha string) []string { return []string{sha + "a"} }),
		"uppercase":            revs(func(sha string) []string { return []string{strings.ToUpper(sha)} }),
		"not hex":              rev(strings.Repeat("g", 40)),
		"a suffix":             revs(func(sha string) []string { return []string{sha + "^"} }),
		"a parent suffix":      revs(func(sha string) []string { return []string{sha + "^3"} }),
		"a trailing newline":   revs(func(sha string) []string { return []string{sha + "\n"} }),
		"a leading space":      revs(func(sha string) []string { return []string{" " + sha} }),
		"a NUL":                revs(func(sha string) []string { return []string{sha + "\x00"} }),
		"an option":            rev("--index"),
		"a path":               func(s *Spec, _ string) { s.Paths = []string{"README.md"} },
		"standard input":       func(s *Spec, sha string) { s.Stdin = strings.NewReader(sha + "\n") },
		"empty standard input": func(s *Spec, _ string) { s.Stdin = strings.NewReader("") },
		"--index":              func(s *Spec, _ string) { s.Opts = []string{"--index"} },
		"-q and --index":       func(s *Spec, _ string) { s.Opts = []string{"-q", "--index"} },
		"--force":              func(s *Spec, _ string) { s.Opts = []string{"--force"} },
		"--end-of-options":     func(s *Spec, _ string) { s.Opts = []string{"--end-of-options"} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			sha := dirtyEntry(r)
			s := applySpec(r, sha)
			change(&s, sha)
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
		})
	}
}

// `stash pop` drops the entry inside git, with no chance to check which one: it is no form of any profile.
func TestStashPopIsNoFormOfAnyProfile(t *testing.T) {
	profiles := []Profile{Read, WriteLocal, Network, Commit}
	for _, p := range profiles {
		if Allows(p, "stash pop") {
			t.Errorf("%s lists `stash pop`", p)
		}
		if _, ok := rules[p]["stash pop"]; ok {
			t.Errorf("a rule of the %s profile is `stash pop`", p)
		}
	}

	useGlobalConfig(t, committer)
	r := newRepo(t)
	sha := dirtyEntry(r)
	for _, p := range profiles {
		s := Spec{Repo: r.Root, Profile: p, Sub: "stash pop"}
		if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("Run(%s stash pop) err = %v, want ErrInvalidSpec", p, err)
		}
	}
	if got := stackOf(r); !slices.Equal(got, []string{sha}) {
		t.Errorf("the stack changed: %q, want %q", got, sha)
	}
}

// M1, M4: an apply by SHA puts back the tracked changes and the untracked file, under the executor's environment
// (GIT_LITERAL_PATHSPECS included), and keeps the entry.
func TestStashApplyBySHARestoresTrackedAndUntracked(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	sha := dirtyEntry(r)
	// a newer entry, so that the SHA is not the one at rank 0
	r.WriteFile("newer.txt", "newer\n")
	r.Git("stash", "push", "--include-untracked", "--message=newer")
	before := stackOf(r)

	mustRun(t, applySpec(r, sha))

	assertFile(t, r, "README.md", "edited\n")
	assertFile(t, r, "staged.txt", "staged\n")
	assertFile(t, r, "untracked.txt", "untracked\n")
	if exists(t, r.Path("newer.txt")) {
		t.Error("the newer entry was applied too")
	}
	if got := stackOf(r); !slices.Equal(got, before) {
		t.Errorf("the stack changed: %q, was %q", got, before)
	}
}

// M2: a branch named exactly like the SHA of the entry does not take its place: the object wins.
func TestStashApplyWithABranchNamedLikeTheSHA(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	sha := dirtyEntry(r)
	r.Git("update-ref", "refs/heads/"+sha, "HEAD")

	mustRun(t, applySpec(r, sha))

	assertFile(t, r, "README.md", "edited\n")
	assertFile(t, r, "untracked.txt", "untracked\n")
}

// M5: a conflict is the exit 1 of git, the entry stays and the untracked file is back.
func TestStashApplyConflictIsAnExitErrorAndKeepsTheEntry(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	sha := dirtyEntry(r)
	r.CommitFile("README.md", "another edit\n", "a change that collides")

	res, err := Run(t.Context(), applySpec(r, sha))
	var exit *ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, stdout %q, want the exit of git", err, res.Stdout)
	}
	if exit.Code != 1 {
		t.Errorf("exit code = %d, want 1", exit.Code)
	}
	if got := r.Git("ls-files", "--unmerged"); got == "" {
		t.Error("no unmerged file: the case shows no conflict")
	}
	assertFile(t, r, "untracked.txt", "untracked\n")
	if got := stackOf(r); !slices.Equal(got, []string{sha}) {
		t.Errorf("the stack changed: %q, want %q", got, sha)
	}
}

// An apply runs none of the hooks of the repository. The control is the raw command on an identical repository.
func TestStashApplyRunsNoHookOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	useGlobalConfig(t, committer)
	hooks := []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-push", "post-checkout",
		"post-merge", "reference-transaction", "post-index-change", "pre-auto-gc"}
	build := func(t *testing.T, name string) (*gitrepo.Repo, string, *gitrepo.Sentinel) {
		t.Helper()
		r := newRepo(t)
		sha := dirtyEntry(r)
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		s.Reset()
		return r, sha, s
	}
	controlFired := false
	for _, name := range hooks {
		t.Run(name, func(t *testing.T) {
			cr, csha, cs := build(t, name)
			cr.Try("stash", "apply", "-q", "--end-of-options", csha)
			controlFired = controlFired || len(cs.Calls()) > 0

			r, sha, s := build(t, name)
			mustRun(t, applySpec(r, sha))
			s.NoSentinel(t)
			assertFile(t, r, "untracked.txt", "untracked\n")
		})
	}
	if !controlFired {
		t.Fatal("no hook fired on the raw command: the traps are dead, the silence above proves nothing")
	}
}

// merge-ort guesses that a new file of one side belongs where the other side moved its folder, and writes it there: a
// path no one looked at, where an ignored file is overwritten. An apply forces merge.directoryRenames=false over the
// repository's and the user's own value.
func TestStashApplyNeverFollowsADirectoryRename(t *testing.T) {
	// the entry adds dir/b, HEAD renamed dir/ to newdir/
	headRenamed := func(t *testing.T, r *gitrepo.Repo) (sha, ignored, wantAt string) {
		t.Helper()
		r.CommitFile("dir/a", "a\n", "add dir")
		r.WriteFile("dir/b", "entry\n")
		r.Git("add", "--", "dir/b")
		sha = dirtyStash(r)
		r.Git("mv", "dir", "newdir")
		r.Git("commit", "-q", "-m", "rename")
		return sha, "newdir/b", "dir/b"
	}
	// the entry renames old/ to new/, HEAD added old/y
	entryRenamed := func(t *testing.T, r *gitrepo.Repo) (sha, ignored, wantAt string) {
		t.Helper()
		r.CommitFile("old/x", "x\n", "add old")
		r.Git("mv", "old", "new")
		sha = dirtyStash(r)
		r.CommitFile("old/y", "head\n", "add y")
		return sha, "new/y", "old/y"
	}
	for name, build := range map[string]func(*testing.T, *gitrepo.Repo) (string, string, string){
		"HEAD renamed the folder": headRenamed, "the entry renamed the folder": entryRenamed,
	} {
		for where, global := range map[string]string{"local": committer, "global": committer + "[merge]\n\tdirectoryRenames = true\n"} {
			t.Run(name+", "+where+" true", func(t *testing.T) {
				useGlobalConfig(t, global)
				r := newRepo(t)
				sha, ignored, wantAt := build(t, r)
				if where == "local" {
					r.Git("config", "merge.directoryRenames", "true")
				}
				r.WriteFile(".git/info/exclude", ignored+"\n")
				r.WriteFile(ignored, "precious\n")

				mustRun(t, applySpec(r, sha))

				assertFile(t, r, ignored, "precious\n")
				if !exists(t, r.Path(wantAt)) {
					t.Errorf("%s is not there", wantAt)
				}
			})
		}
	}
}

// dirtyStash stashes what the work tree holds, untracked files included.
func dirtyStash(r *gitrepo.Repo) string {
	r.Git("stash", "push", "--include-untracked", "--message="+stashMessage)
	return r.Git("rev-parse", "refs/stash")
}
