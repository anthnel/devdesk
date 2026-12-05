package gitrepo

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// committed builds the history every factory starts from: branch main, three
// commits, one file each (README.md, src/a.txt, src/b.txt), a clean tree.
func (w *world) committed(name string) *Repo {
	w.t.Helper()
	r := w.initRepo(name)
	r.CommitFile("README.md", "# "+name+"\n", "first")
	r.CommitFile("src/a.txt", "a\n", "second")
	r.CommitFile("src/b.txt", "b\n", "third")
	return r
}

// initRepo creates an empty repository on branch main.
func (w *world) initRepo(name string) *Repo {
	w.t.Helper()
	root := filepath.Join(w.dir, name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		w.t.Fatalf("gitrepo: %v", err)
	}
	w.must(root, w.env, w.harness("init", "--initial-branch=main")...)
	return w.repo(root)
}

// initBare creates an empty bare repository on branch main.
func (w *world) initBare(name string) *Repo {
	w.t.Helper()
	root := filepath.Join(w.dir, name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		w.t.Fatalf("gitrepo: %v", err)
	}
	w.must(root, w.env, w.harness("init", "--bare", "--initial-branch=main")...)
	return w.repo(root)
}

// fileURL is the URL of a local path. Shallow and partial clones need the URL
// form: a plain path makes git copy the objects and ignore --depth and --filter.
func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if len(p) == 0 || p[0] != '/' {
		p = "/" + p
	}
	return "file://" + p
}

// New is the normal repository: branch main, three linear commits, a clean tree.
func New(t testing.TB) *Repo {
	t.Helper()
	return newWorld(t).committed("repo")
}

// NotARepository is an empty directory the harness made, registered like a repository
// root (so the guard of the git executor lets git be aimed at it) and holding no
// repository: the case of a command that must fail on a directory that is not one. Git
// is not run in it; the build still needs git, so it skips like the factories do.
func NotARepository(t testing.TB) string {
	t.Helper()
	w := newWorld(t)
	dir := filepath.Join(w.dir, "plain")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	t.Cleanup(register(dir))
	return dir
}

// ScratchTemp makes a directory the harness registered the temporary directory of the
// process for the rest of the test (TMPDIR, TMP and TEMP) and returns it: for code under
// test that makes a throwaway repository there (the archive of a remote template), which the
// guard of the git executor would otherwise refuse as a directory no factory made. It
// changes the environment of the process, so it does not combine with t.Parallel.
func ScratchTemp(t testing.TB) string {
	t.Helper()
	dir := NotARepository(t)
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, dir)
	}
	return dir
}

// Empty is a repository that was just initialised: branch main, no commit, no
// file, no ref.
func Empty(t testing.TB) *Repo {
	t.Helper()
	return newWorld(t).initRepo("repo")
}

// Unborn is a repository whose HEAD points at a branch that does not exist yet,
// while another branch has history: `git checkout --orphan unborn` on New. The
// files of the old branch are staged on the new one. HEAD does not resolve;
// refs/heads/main does.
func Unborn(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	r := w.committed("repo")
	w.must(r.Root, w.env, w.harness("checkout", "--orphan", "unborn")...)
	return r
}

// Shallow is a clone cut at depth 1 of a three-commit source, which is
// Remotes["origin"].
func Shallow(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	src := w.committed("source")
	dest := filepath.Join(w.dir, "repo")
	w.must(w.dir, w.env, w.harness("clone", "--depth=1", "--", fileURL(src.Root), dest)...)
	r := w.repo(dest)
	r.Remotes = map[string]*Repo{"origin": src}
	return r
}

// Partial is a clone made with --filter=blob:none of a three-commit source,
// which is Remotes["origin"]: the blobs of the older commits are not in it.
// Nothing leaves the machine; the source allows the filter.
func Partial(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	src := w.committed("source")
	src.SetConfig("uploadpack.allowFilter", "true")
	dest := filepath.Join(w.dir, "repo")
	w.must(w.dir, w.env, w.harness("clone", "--filter=blob:none", "--", fileURL(src.Root), dest)...)
	r := w.repo(dest)
	r.Remotes = map[string]*Repo{"origin": src}
	return r
}

// Bare is a bare repository holding the three commits of New on main.
func Bare(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	src := w.committed("source")
	dest := filepath.Join(w.dir, "repo.git")
	w.must(w.dir, w.env, w.harness("clone", "--bare", "--", src.Root, dest)...)
	return w.repo(dest)
}

// Worktree is a linked worktree on branch feature, created from New's main: its
// .git is a file. Main is the repository it hangs from.
func Worktree(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	main := w.committed("repo")
	dest := filepath.Join(w.dir, "linked")
	w.must(main.Root, w.env, w.harness("worktree", "add", "-b", "feature", "--", dest)...)
	r := w.repo(dest)
	r.Main = main
	return r
}

// WithSubmodule is a repository with one submodule, checked out at libs/sub
// from a local source of a single commit: no network is involved. The
// submodule is Submodules["libs/sub"].
func WithSubmodule(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	src := w.initRepo("sub-source")
	src.CommitFile("lib.txt", "lib\n", "library")
	r := w.initRepo("repo")
	r.CommitFile("README.md", "# super\n", "first")
	// Git refuses the file transport for submodules by default (CVE-2022-39253);
	// the permission is given to this one command, never to the configuration.
	w.must(r.Root, w.env, w.harness("-c", "protocol.file.allow=always", "submodule", "add", "--", src.Root, "libs/sub")...)
	w.must(r.Root, w.datedEnv(), w.harness("commit", "-m", "add the submodule")...)
	r.Submodules = map[string]*Repo{"libs/sub": w.repo(filepath.Join(r.Root, "libs", "sub"))}
	return r
}

// WithLFS is a repository that looks like one using Git LFS, without LFS: the
// .gitattributes routes *.bin to the lfs filter, and assets/model.bin is a
// committed pointer file. No filter driver is configured and git-lfs is not
// needed, so nothing is downloaded or run.
func WithLFS(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	r := w.initRepo("repo")
	r.CommitFile("README.md", "# lfs\n", "first")
	payload := []byte("a large file that is not here\n")
	sum := sha256.Sum256(payload)
	r.WriteFile(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	r.WriteFile("assets/model.bin", fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n",
		hex.EncodeToString(sum[:]), len(payload)))
	w.must(r.Root, w.env, w.harness("add", "--", ".gitattributes", "assets/model.bin")...)
	w.must(r.Root, w.datedEnv(), w.harness("commit", "-m", "add an lfs pointer")...)
	return r
}

// Locked is New with a stale index.lock, as a crashed git leaves it. Anything
// that writes the index fails until it is removed.
func Locked(t testing.TB) *Repo {
	t.Helper()
	r := New(t)
	if err := os.WriteFile(filepath.Join(r.GitDir, "index.lock"), nil, 0o644); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	return r
}

// Detached is New with HEAD detached at the commit before the tip of main.
func Detached(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	r := w.committed("repo")
	w.must(r.Root, w.env, w.harness("checkout", "--detach", "main~1")...)
	return r
}

// WithRemotes is a repository with two local bare remotes that both hold main:
// Remotes["origin"], which main tracks, and Remotes["second"]. A test fetches
// after advancing an upstream through Remotes["origin"].Clone, and pushes to
// either.
func WithRemotes(t testing.TB) *Repo {
	t.Helper()
	w := newWorld(t)
	r := w.committed("repo")
	origin, second := w.initBare("origin.git"), w.initBare("second.git")
	w.must(r.Root, w.env, w.harness("remote", "add", "origin", origin.Root)...)
	w.must(r.Root, w.env, w.harness("remote", "add", "second", second.Root)...)
	w.must(r.Root, w.env, w.harness("push", "--set-upstream", "origin", "main")...)
	w.must(r.Root, w.env, w.harness("push", "second", "main")...)
	r.Remotes = map[string]*Repo{"origin": origin, "second": second}
	return r
}
