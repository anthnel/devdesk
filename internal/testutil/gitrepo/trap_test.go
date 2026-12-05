package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func TestConfigHelpersSetAddAndUnsetALocalKey(t *testing.T) {
	r := New(t)
	r.SetConfig("core.pager", "first")
	r.SetConfig("core.pager", "second")
	if got := r.Config("core.pager"); got != "second" {
		t.Errorf("SetConfig must replace: %q", got)
	}
	r.AddConfig("credential.helper", "one")
	r.AddConfig("credential.helper", "two")
	if got := r.Git("config", "--local", "--get-all", "credential.helper"); got != "one\ntwo" {
		t.Errorf("AddConfig must append: %q", got)
	}
	r.UnsetConfig("credential.helper")
	if res := r.Try("config", "--local", "--get-all", "credential.helper"); res.Err == nil {
		t.Errorf("UnsetConfig must remove every value, %q left", res.Stdout)
	}
	r.UnsetConfig("core.never.set") // not an error
	if got := r.Config("core.nothing"); got != "" {
		t.Errorf("an absent key reads as empty, got %q", got)
	}
	// the value lands in the repository's own file and nowhere else
	data, err := os.ReadFile(filepath.Join(r.GitDir, "config"))
	if err != nil || !strings.Contains(string(data), "second") {
		t.Errorf(".git/config = %q, %v", data, err)
	}
}

func TestWriteHookWritesAnExecutableFileInTheRightDirectory(t *testing.T) {
	skip.OnWindows(t, "the executable bit does not exist on Windows; Git for Windows runs hooks through its own shell")
	r := New(t)
	path := r.WriteHook("pre-commit", "#!/bin/sh\nexit 0\n")
	if want := filepath.Join(r.GitDir, "hooks", "pre-commit"); !sameFile2(t, path, want) {
		t.Errorf("hook written to %s, want %s", path, want)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode()&0o111 == 0 {
		t.Errorf("hook must be executable: %v %v", fi, err)
	}

	// in a linked worktree the hooks belong to the common directory
	w := Worktree(t)
	wpath := w.WriteHook("post-checkout", "#!/bin/sh\n")
	if want := filepath.Join(w.Main.GitDir, "hooks", "post-checkout"); !sameFile2(t, wpath, want) {
		t.Errorf("worktree hook written to %s, want %s", wpath, want)
	}
}

func sameFile2(t *testing.T, a, b string) bool {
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

// Trapping a repository arms it; it must not make the harness's own commands
// run the trap. A test asks for the trap by running git itself.
func TestTrapsStayDormantUntilTheTestRunsGit(t *testing.T) {
	skip.OnWindows(t, "the marker scripts are POSIX shell")
	r := New(t)
	marker := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\n: > '" + marker + "'\n"
	r.WriteHook("pre-commit", script)
	r.WriteHook("post-commit", script)
	fsmonitor := filepath.Join(t.TempDir(), "fsmonitor.sh")
	if err := os.WriteFile(fsmonitor, []byte(script+"exit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("core.fsmonitor", fsmonitor)
	r.SetConfig("commit.gpgsign", "true")
	r.SetConfig("gpg.program", fsmonitor)

	r.CommitFile("trap.txt", "x\n", "through the harness")
	r.WriteFile("trap.txt", "y\n")
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a command of the harness ran a trap: hook, fsmonitor or gpg.program")
	}

	// the same trap is armed for a command the test runs itself
	r.SetConfig("commit.gpgsign", "false")
	r.Git("add", "trap.txt")
	r.Git("commit", "-m", "raw")
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the raw commit must run the hook, or the trap proves nothing: %v", err)
	}
}

// A filter is a vector too: `git add` and `git commit` run filter.<x>.clean on
// a file a .gitattributes names, so CommitFile builds the commit with plumbing
// that applies no filter (hash-object --no-filters, update-index, write-tree,
// commit-tree, update-ref) and never runs `add` or `commit`.
func TestCommitFileRunsNoFilterAndStoresTheContentAsWritten(t *testing.T) {
	skip.OnWindows(t, "the marker script is POSIX shell")
	r := New(t)
	r.CommitFile(".gitattributes", "*.txt filter=trap\n", "attributes")

	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "filter.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n: > '"+marker+"'\nsed 's/^/FILTERED /'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"filter.trap.clean", "filter.trap.smudge"} {
		r.SetConfig(key, script)
	}
	r.SetConfig("filter.trap.required", "true")

	before := r.Head()
	sha := r.CommitFile("data.txt", "content\n", "through a filtered path")

	if _, err := os.Stat(marker); err == nil {
		t.Fatal("CommitFile ran a filter")
	}
	if sha == before || sha != r.Head() {
		t.Errorf("CommitFile returned %s, HEAD is %s, was %s", sha, r.Head(), before)
	}
	if got := r.Git("cat-file", "-p", "HEAD:data.txt"); got != "content" {
		t.Errorf("the blob holds %q, want the content as written", got)
	}
	if got := r.Git("rev-parse", "HEAD~1"); got != before {
		t.Errorf("the parent is %s, want %s", got, before)
	}

	// armed for a command the test runs itself
	r.WriteFile("other.txt", "x\n")
	r.Git("add", "other.txt")
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("a raw add must run the filter, or the trap proves nothing: %v", err)
	}
}

func TestCommitFileWorksOnAnUnbornBranchAndInAWorktree(t *testing.T) {
	for name, build := range map[string]func(testing.TB) *Repo{"empty": Empty, "unborn": Unborn, "worktree": Worktree, "detached": Detached} {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			sha := r.CommitFile("x/new.txt", "new\n", "added")
			if r.Head() != sha {
				t.Errorf("HEAD = %s, want %s", r.Head(), sha)
			}
			if got := r.Git("log", "-1", "--format=%an|%s"); got != AuthorName+"|added" {
				t.Errorf("log = %q", got)
			}
			if got := r.Git("status", "--porcelain"); strings.Contains(got, "new.txt") {
				t.Errorf("the committed file is reported by status: %q", got)
			}
		})
	}
}
