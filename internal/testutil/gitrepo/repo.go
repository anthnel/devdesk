// Package gitrepo builds real, temporary git repositories for tests, cut off
// from the machine they run on (DEVDESK-891, GG-3a). A test that needs a
// repository calls a factory (New, Empty, Unborn, Shallow, Partial, Bare,
// Worktree, WithSubmodule, WithLFS, Locked, Detached, WithRemotes) and gets a
// *Repo under t.TempDir(), driven by the git of the machine.
//
// Isolation. Nothing the machine configures reaches a command: the global and
// system configuration files are an empty one, HOME, USERPROFILE and
// XDG_CONFIG_HOME are a directory of the build, no template directory (so no
// hook the user installs for every new repository), the GIT_*, GCM_* and
// XDG_* variables, the agents and the locale of the machine are dropped, and
// identity and date are fixed (AuthorName, AuthorEmail, BaseDate). The
// environment is a value (Repo.Env) given to each command, never a call to
// os.Setenv, so tests that build repositories can call t.Parallel and
// -count=N finds nothing of the previous run. The one exception is RunIsolated,
// the body of a TestMain for a package whose own code starts git.
//
// Two ways to run git on a Repo. Git and Try are raw: only the isolation
// protects them, so a trap the test armed (SetConfig, WriteHook) fires, which
// is the point of a test that proves a defence. Every other method (CommitFile,
// Clone, Head, Config, the trap helpers, the factories) is a command of the
// harness's own, and what is guaranteed of it is exactly this: it carries
// an empty core.fsmonitor, an empty core.hooksPath, no signing and no automatic
// gc on the command line, which beats the repository's configuration, and it
// runs only commands that apply no clean or smudge filter (CommitFile commits
// with plumbing, never `add` or `commit`). Clone reads a repository through
// git itself and runs nothing of the source's configuration but what git does
// to serve a clone; a test that arms a repository and clones it proves
// nothing about the source's traps.
//
// Repositories are registered (Allowed, Roots, SetRegistrar) so that the
// guard of the single git executor can refuse a command aimed anywhere else,
// the repository of DevDesk first.
//
// The package imports "testing" and starts git itself: it belongs to _test.go
// files only (TestOnlyTestsImportGitrepo). Methods report a failure through the
// testing.TB the factory was given, so call them from that test's goroutine.
// A Repo is not safe for concurrent use.
package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// cmdTimeout bounds one git command: a harness that hangs is worse than one that fails.
const cmdTimeout = 2 * time.Minute

// Repo is one repository of a build.
type Repo struct {
	// Root is the work tree, or the git directory of a bare repository.
	Root string
	// GitDir is the absolute git directory. In a linked worktree it is the
	// private directory under the main repository's git directory, and
	// Root/.git is a file.
	GitDir string
	// Main is the repository a linked worktree hangs from (Worktree).
	Main *Repo
	// Remotes are the repositories this one was cloned from or pushes to, by
	// remote name (Shallow, Partial, WithRemotes).
	Remotes map[string]*Repo
	// Submodules are the checked-out submodules, by path (WithSubmodule).
	Submodules map[string]*Repo

	w *world
}

// Result is what a command answered. The outputs have their final line break
// removed.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Err      error
}

// world is what the repositories of one factory call share: the temporary
// directory they live in, the home directory of the isolation, the command
// environment and the clock.
type world struct {
	t       testing.TB
	dir     string
	home    string
	noHooks string
	env     []string
	clock   atomic.Int64
}

func newWorld(t testing.TB) *world {
	t.Helper()
	Require(t)
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	w := &world{t: t, dir: dir, home: filepath.Join(dir, "home")}
	w.noHooks = filepath.Join(w.home, "no-hooks")
	for _, d := range []string{w.home, filepath.Join(w.home, "templates"), w.noHooks} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("gitrepo: creating %s: %v", d, err)
		}
	}
	if err := setIsolation(w.home, nil, func(string, string) error { return nil }, func(string) error { return nil }); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	w.env = env(w.home, w.dir)
	return w
}

// harness returns the arguments that put in front of a command of the
// harness's own, so no vector of execution a trap could use is left on: the
// file system monitor, the hooks (an empty directory the harness made, not the
// null device, which does not exist on Windows), signing and maintenance.
func (w *world) harness(args ...string) []string {
	return append([]string{
		"-c", "core.fsmonitor=", // empty: "false" is a hook program before git 2.36
		"-c", "core.hooksPath=" + w.noHooks,
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgsign=false",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
	}, args...)
}

// datedEnv is the environment of a commit of the harness: the clock advances
// one minute, so the history of a build has an order a graph can show.
func (w *world) datedEnv() []string {
	date := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(w.clock.Add(1)) * time.Minute).Format(time.RFC3339)
	return append(append([]string(nil), w.env...), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
}

func (w *world) run(dir string, env []string, args ...string) Result {
	return w.runWith(dir, env, nil, nil, args...)
}

// runWith is run with a standard input, and with a hook that may rewire the command
// (the pseudo-terminal of a pager trap) before it starts.
func (w *world) runWith(dir string, env []string, stdin io.Reader, prepare func(*exec.Cmd) (func(), error), args ...string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if prepare != nil {
		done, perr := prepare(cmd)
		if perr != nil {
			return Result{ExitCode: -1, Err: perr}
		}
		defer done()
	}
	err := cmd.Run()
	res := Result{
		Stdout: strings.TrimRight(stdout.String(), "\r\n"),
		Stderr: strings.TrimRight(stderr.String(), "\r\n"),
		Err:    err,
	}
	if err != nil {
		res.ExitCode = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
		}
	}
	return res
}

// must runs a command of the harness in dir and ends the test on a failure.
func (w *world) must(dir string, env []string, args ...string) string {
	w.t.Helper()
	res := w.run(dir, env, args...)
	if res.Err != nil {
		w.t.Fatalf("gitrepo: git %s (in %s): %v\n%s", strings.Join(args, " "), dir, res.Err, res.Stderr)
	}
	return res.Stdout
}

// repo describes the repository at root, which must exist, and registers it
// until the test ends.
func (w *world) repo(root string) *Repo {
	w.t.Helper()
	r := &Repo{Root: filepath.Clean(root), w: w}
	gitDir := w.must(root, w.env, w.harness("rev-parse", "--absolute-git-dir")...)
	r.GitDir = filepath.Clean(filepath.FromSlash(gitDir))
	w.t.Cleanup(register(r.Root))
	return r
}

// Git runs git in the repository with the isolation only and returns what it
// printed on the standard output, without the final line break. A failure ends
// the test. Nothing is switched off: a trap armed on the repository fires.
func (r *Repo) Git(args ...string) string {
	r.w.t.Helper()
	return r.w.must(r.Root, r.w.env, args...)
}

// Try is Git that reports instead of ending the test: for a command that is
// expected to fail, or whose failure is the thing tested.
func (r *Repo) Try(args ...string) Result {
	r.w.t.Helper()
	return r.w.run(r.Root, r.w.env, args...)
}

// TryWith is Try with another environment (start from Env and change it): for a raw
// command that needs a variable the harness sets to be absent, such as the pager of a
// pager trap.
func (r *Repo) TryWith(env []string, args ...string) Result {
	r.w.t.Helper()
	return r.w.run(r.Root, env, args...)
}

// EnvWithout returns Env without the named variables.
func (r *Repo) EnvWithout(names ...string) []string {
	var out []string
	for _, kv := range r.w.env {
		k, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(names, k) {
			out = append(out, kv)
		}
	}
	return out
}

// Env returns a copy of the environment the commands of this repository run
// with, for a test that starts the code under test (or git) itself.
func (r *Repo) Env() []string { return append([]string(nil), r.w.env...) }

// Path joins elements to the root of the work tree.
func (r *Repo) Path(elem ...string) string {
	return filepath.Join(append([]string{r.Root}, elem...)...)
}

// WriteFile writes a file of the work tree (slash-separated path), creating its
// directories. It does not stage it.
func (r *Repo) WriteFile(rel, content string) {
	r.w.t.Helper()
	if !r.TryWriteFile(rel, content) {
		r.w.t.Skipf("gitrepo: this file system refuses the file name %q, so the repository the test asked for cannot exist", rel)
	}
}

// TryWriteFile is WriteFile for a test that writes several hostile names: it returns false, with nothing written, when
// the file system refuses the name itself (APFS on macOS refuses a name that is not valid UTF-8, NTFS one with a line
// feed, `*` or `:`), so the test drops that name and still checks the others (DEVDESK-1057). Any other error fails
// the test.
func (r *Repo) TryWriteFile(rel, content string) bool {
	r.w.t.Helper()
	path := r.Path(filepath.FromSlash(rel))
	// the refused name may be a folder's: `:/x` is a folder called `:` on NTFS too, refused at the MkdirAll (DEVDESK-1066)
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = os.WriteFile(path, []byte(content), 0o644)
	}
	if err != nil {
		if nameRefused(err) {
			r.w.t.Logf("gitrepo: this file system refuses the file name %q: %v", rel, err)
			return false
		}
		r.w.t.Fatalf("gitrepo: %v", err)
	}
	return true
}

// CommitFile writes a file, records it in a new commit with the fixed identity at
// the next minute of the build's clock, and returns the commit. It is a command
// of the harness and runs none of the repository's execution vectors: it never
// calls `git add` or `git commit`, which would run a clean filter, a hook, the
// file system monitor or a signing program configured on the repository, but
// the plumbing that applies none of them (hash-object --no-filters,
// update-index --cacheinfo, write-tree, commit-tree, update-ref). The content is
// stored as written, with no conversion; the file is left in the work tree and
// the new commit extends HEAD, whatever branch or detached state that is.
func (r *Repo) CommitFile(rel, content, message string) string {
	r.w.t.Helper()
	r.WriteFile(rel, content)
	blob := r.w.must(r.Root, r.w.env, r.w.harness("hash-object", "-w", "--no-filters", "--", rel)...)
	r.w.must(r.Root, r.w.env, r.w.harness("update-index", "--add", "--cacheinfo", "100644,"+blob+","+rel)...)
	tree := r.w.must(r.Root, r.w.env, r.w.harness("write-tree")...)

	args := []string{"commit-tree", tree}
	old := r.w.run(r.Root, r.w.env, r.w.harness("rev-parse", "--verify", "--quiet", "HEAD")...)
	if old.Err == nil {
		args = append(args, "-p", old.Stdout)
	}
	commit := r.w.must(r.Root, r.w.datedEnv(), r.w.harness(append(args, "-m", message)...)...)

	update := []string{"update-ref", "-m", "gitrepo: commit", "HEAD", commit}
	if old.Err == nil {
		update = append(update, old.Stdout)
	}
	r.w.must(r.Root, r.w.env, r.w.harness(update...)...)
	return commit
}

// Head returns the commit HEAD points at.
func (r *Repo) Head() string {
	r.w.t.Helper()
	return r.w.must(r.Root, r.w.env, r.w.harness("rev-parse", "HEAD")...)
}

// Clone clones this repository, bare or not, into a sibling directory of the
// build and registers it. The clone's `origin` is this repository, which is how
// a test advances an upstream: commit in the clone, push.
func (r *Repo) Clone(name string) *Repo {
	r.w.t.Helper()
	dest := filepath.Join(filepath.Dir(r.Root), name)
	r.w.must(filepath.Dir(r.Root), r.w.env, r.w.harness("clone", "--", r.Root, dest)...)
	return r.w.repo(dest)
}
