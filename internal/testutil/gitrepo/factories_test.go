package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	ai, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	bi, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(ai, bi)
}

func fails(r *Repo, args ...string) bool { return r.Try(args...).Err != nil }

var factories = []struct {
	name  string
	build func(testing.TB) *Repo
	check func(*testing.T, *Repo)
}{
	{"New", New, func(t *testing.T, r *Repo) {
		if r.Git("rev-parse", "--is-bare-repository") != "false" {
			t.Error("a normal repository has a work tree")
		}
	}},
	{"Empty", Empty, func(t *testing.T, r *Repo) {
		if !fails(r, "rev-parse", "--verify", "HEAD") {
			t.Error("an empty repository has no commit")
		}
		if got := r.Git("symbolic-ref", "HEAD"); got != "refs/heads/main" {
			t.Errorf("HEAD = %s, want refs/heads/main", got)
		}
		if got := r.Git("for-each-ref"); got != "" {
			t.Errorf("an empty repository has no ref, got %q", got)
		}
		if got := r.Git("status", "--porcelain"); got != "" {
			t.Errorf("status = %q", got)
		}
	}},
	{"Unborn", Unborn, func(t *testing.T, r *Repo) {
		if !fails(r, "rev-parse", "--verify", "HEAD") {
			t.Error("HEAD must not resolve")
		}
		if got := r.Git("symbolic-ref", "HEAD"); got != "refs/heads/unborn" {
			t.Errorf("HEAD = %s, want refs/heads/unborn", got)
		}
		if fails(r, "rev-parse", "--verify", "refs/heads/main") {
			t.Error("the history of main must be there while HEAD is unborn")
		}
		if r.Git("diff", "--cached", "--name-only") == "" {
			t.Error("the files of the old branch must be staged on the unborn one")
		}
	}},
	{"Shallow", Shallow, func(t *testing.T, r *Repo) {
		if got := r.Git("rev-parse", "--is-shallow-repository"); got != "true" {
			t.Errorf("is-shallow-repository = %s", got)
		}
		if got := r.Git("rev-list", "--count", "HEAD"); got != "1" {
			t.Errorf("commits = %s, want 1", got)
		}
		if _, err := os.Stat(filepath.Join(r.GitDir, "shallow")); err != nil {
			t.Errorf("no shallow file: %v", err)
		}
		origin := r.Remotes["origin"]
		if origin == nil {
			t.Fatal("the source must be reachable as Remotes[origin]")
		}
		if got := origin.Git("rev-list", "--count", "HEAD"); got != "3" {
			t.Errorf("the source holds %s commits, want 3", got)
		}
	}},
	{"Partial", Partial, func(t *testing.T, r *Repo) {
		if got := r.Git("config", "--get", "remote.origin.promisor"); got != "true" {
			t.Errorf("remote.origin.promisor = %q", got)
		}
		if got := r.Git("config", "--get", "remote.origin.partialclonefilter"); got != "blob:none" {
			t.Errorf("partialclonefilter = %q", got)
		}
	}},
	{"Bare", Bare, func(t *testing.T, r *Repo) {
		if got := r.Git("rev-parse", "--is-bare-repository"); got != "true" {
			t.Errorf("is-bare-repository = %s", got)
		}
		if r.Root != r.GitDir {
			t.Errorf("Root = %q, GitDir = %q: a bare repository is its own git directory", r.Root, r.GitDir)
		}
		if got := r.Git("rev-list", "--count", "main"); got != "3" {
			t.Errorf("commits = %s, want 3", got)
		}
	}},
	{"Worktree", Worktree, func(t *testing.T, r *Repo) {
		fi, err := os.Stat(filepath.Join(r.Root, ".git"))
		if err != nil || fi.IsDir() {
			t.Fatalf(".git must be a file in a linked worktree: %v", err)
		}
		if r.Main == nil {
			t.Fatal("Main must be the repository the worktree hangs from")
		}
		if got := r.Git("rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
			t.Errorf("branch = %q", got)
		}
		if !strings.Contains(r.Main.Git("worktree", "list"), filepath.Base(r.Root)) {
			t.Error("the main repository does not list the worktree")
		}
		if !strings.HasPrefix(r.GitDir, r.Main.GitDir) || !strings.Contains(r.GitDir, "worktrees") {
			t.Errorf("GitDir = %q, want a directory under %q/worktrees", r.GitDir, r.Main.GitDir)
		}
	}},
	{"WithSubmodule", WithSubmodule, func(t *testing.T, r *Repo) {
		sub := r.Submodules["libs/sub"]
		if sub == nil {
			t.Fatalf("Submodules = %v, want libs/sub", r.Submodules)
		}
		if _, err := os.Stat(filepath.Join(r.Root, ".gitmodules")); err != nil {
			t.Errorf("no .gitmodules: %v", err)
		}
		if fi, err := os.Stat(filepath.Join(sub.Root, ".git")); err != nil || fi.IsDir() {
			t.Errorf("a checked-out submodule has a .git file: %v", err)
		}
		if got := sub.Git("rev-list", "--count", "HEAD"); got != "1" {
			t.Errorf("submodule commits = %s", got)
		}
		status := r.Git("submodule", "status")
		if !strings.HasPrefix(status, " ") || !strings.Contains(status, "libs/sub") {
			t.Errorf("submodule status = %q, want a checked-out submodule in sync", status)
		}
		if got := r.Git("status", "--porcelain"); got != "" {
			t.Errorf("status = %q", got)
		}
	}},
	{"WithLFS", WithLFS, func(t *testing.T, r *Repo) {
		attrs, err := os.ReadFile(r.Path(".gitattributes"))
		if err != nil || !strings.Contains(string(attrs), "filter=lfs") {
			t.Errorf(".gitattributes = %q, %v", attrs, err)
		}
		ptr, err := os.ReadFile(r.Path("assets", "model.bin"))
		if err != nil || !strings.HasPrefix(string(ptr), "version https://git-lfs.github.com/spec/v1\noid sha256:") {
			t.Errorf("pointer = %q, %v", ptr, err)
		}
		if !strings.Contains(r.Git("ls-files"), "assets/model.bin") {
			t.Error("the pointer must be committed")
		}
		if got := r.Git("status", "--porcelain"); got != "" {
			t.Errorf("status = %q", got)
		}
		if res := r.Try("config", "--get", "filter.lfs.clean"); res.Err == nil {
			t.Error("no filter driver may be configured: git-lfs is simulated, not installed")
		}
	}},
	{"Locked", Locked, func(t *testing.T, r *Repo) {
		if _, err := os.Stat(filepath.Join(r.GitDir, "index.lock")); err != nil {
			t.Fatalf("no index.lock: %v", err)
		}
		r.WriteFile("new.txt", "new\n")
		res := r.Try("add", "new.txt")
		if res.Err == nil || !strings.Contains(res.Stderr, "index.lock") {
			t.Errorf("add under a lock = %v, %q", res.Err, res.Stderr)
		}
	}},
	{"Detached", Detached, func(t *testing.T, r *Repo) {
		if !fails(r, "symbolic-ref", "-q", "HEAD") {
			t.Error("HEAD must be detached")
		}
		if got := r.Git("rev-parse", "HEAD"); got != r.Git("rev-parse", "main~1") {
			t.Errorf("HEAD = %s, want the commit before the tip of main", got)
		}
	}},
	{"WithRemotes", WithRemotes, func(t *testing.T, r *Repo) {
		if got := r.Git("config", "--get", "branch.main.remote"); got != "origin" {
			t.Errorf("branch.main.remote = %q", got)
		}
		if got := r.Git("rev-parse", "@{upstream}"); got != r.Head() {
			t.Errorf("upstream = %s, HEAD = %s", got, r.Head())
		}
		for _, name := range []string{"origin", "second"} {
			remote := r.Remotes[name]
			if remote == nil {
				t.Fatalf("Remotes[%s] missing", name)
			}
			if remote.Git("rev-parse", "--is-bare-repository") != "true" {
				t.Errorf("%s must be bare", name)
			}
			if got := remote.Git("rev-parse", "main"); got != r.Head() {
				t.Errorf("%s main = %s, want %s", name, got, r.Head())
			}
		}
		// fetch: someone else advances the upstream
		other := r.Remotes["origin"].Clone("other")
		other.CommitFile("src/c.txt", "c\n", "fourth")
		other.Git("push", "origin", "main")
		r.Git("fetch", "origin")
		if got := r.Git("rev-list", "--count", "HEAD..@{upstream}"); got != "1" {
			t.Errorf("behind = %s, want 1", got)
		}
		// push: to the second remote, which has no upstream relation
		r.CommitFile("src/d.txt", "d\n", "local")
		r.Git("push", "second", "main")
		if got := r.Remotes["second"].Git("rev-parse", "main"); got != r.Head() {
			t.Errorf("second main = %s, want %s", got, r.Head())
		}
	}},
}

// Every factory builds under its own temporary directory, hands out a root it
// registered, and leaves nothing behind. The subtests run in parallel: the
// environment travels with each command, so they cannot disturb each other.
func TestFactories(t *testing.T) {
	Require(t) // the subtests are counted: skip the whole test, not each one
	roots := make(chan string, 64)
	t.Run("build", func(t *testing.T) {
		for _, f := range factories {
			t.Run(f.name, func(t *testing.T) {
				t.Parallel()
				r := f.build(t)
				if !Allowed(r.Root) {
					t.Errorf("%s: the root %s is not registered", f.name, r.Root)
				}
				if !filepath.IsAbs(r.Root) || !filepath.IsAbs(r.GitDir) {
					t.Errorf("%s: Root %q and GitDir %q must be absolute", f.name, r.Root, r.GitDir)
				}
				f.check(t, r)
				roots <- r.Root
			})
		}
	})
	close(roots)
	n := 0
	for root := range roots {
		n++
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Errorf("%s still exists after its test: %v", root, err)
		}
		if Allowed(root) {
			t.Errorf("%s is still registered after its test", root)
		}
	}
	if n != len(factories) {
		t.Errorf("%d factories finished, want %d", n, len(factories))
	}
}

func TestCloneOfARepositoryIsARegisteredSibling(t *testing.T) {
	src := New(t)
	c := src.Clone("copy")
	if filepath.Dir(c.Root) != filepath.Dir(src.Root) || filepath.Base(c.Root) != "copy" {
		t.Errorf("clone at %s, want a sibling of %s named copy", c.Root, src.Root)
	}
	if c.Head() != src.Head() || !Allowed(c.Root) {
		t.Error("the clone must have the history and be registered")
	}
	bare := Bare(t)
	if bare.Clone("work").Head() != bare.Git("rev-parse", "main") {
		t.Error("a bare repository can be cloned")
	}
}
