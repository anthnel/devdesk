package gitread

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func readStatus(t *testing.T, r *gitrepo.Repo, req StatusRequest) Status {
	t.Helper()
	st, err := ReadStatus(t.Context(), r.Root, req)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	return st
}

func byPath(st Status) map[string]StatusFile {
	m := map[string]StatusFile{}
	for _, f := range st.Files {
		m[f.Path] = f
	}
	return m
}

func TestReadStatusOfACleanRepository(t *testing.T) {
	r := gitrepo.New(t)
	st := readStatus(t, r, StatusRequest{})
	if st.Total != 0 || len(st.Files) != 0 || st.Truncated || st.Skipped != 0 {
		t.Errorf("a clean tree: %+v", st)
	}
	if st.Branch.Head != "main" || st.Branch.Commit != r.Head() || st.Branch.Detached || st.Branch.Unborn || st.Branch.Upstream != "" {
		t.Errorf("branch: %+v", st.Branch)
	}
}

func TestReadStatusOfEveryKindOfChange(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", "# changed\n")              // modified in the work tree
	r.WriteFile("staged.txt", "s\n")                     // new and staged
	rawGit(t, r, "add", "--", "staged.txt")              //
	rawGit(t, r, "mv", "src/a.txt", "src/renamed a.txt") // renamed in the index
	rawGit(t, r, "rm", "-q", "--", "src/b.txt")          // deleted in the index
	r.WriteFile("both.txt", "1\n")                       // staged, then modified again
	rawGit(t, r, "add", "--", "both.txt")                //
	r.WriteFile("both.txt", "2\n")                       //
	r.WriteFile("untracked file.txt", "u\n")             // untracked, with a space
	st := readStatus(t, r, StatusRequest{})
	m := byPath(st)
	if f := m["README.md"]; f.Kind != FileOrdinary || f.Index != '.' || f.Worktree != 'M' || f.Staged() || !f.Unstaged() {
		t.Errorf("README.md: %+v", f)
	}
	if f := m["staged.txt"]; f.Index != 'A' || !f.Staged() || f.Unstaged() {
		t.Errorf("staged.txt: %+v", f)
	}
	if f := m["src/renamed a.txt"]; f.Kind != FileRenamed || f.From != "src/a.txt" || f.Index != 'R' || f.Score != 100 {
		t.Errorf("renamed: %+v", f)
	}
	if f := m["src/b.txt"]; f.Index != 'D' || !f.Staged() {
		t.Errorf("deleted: %+v", f)
	}
	if f := m["both.txt"]; !f.Staged() || !f.Unstaged() {
		t.Errorf("a file in both states: %+v", f)
	}
	if f := m["untracked file.txt"]; f.Kind != FileUntracked {
		t.Errorf("untracked: %+v", f)
	}
	if st.Total != 6 || st.Skipped != 0 {
		t.Errorf("total=%d skipped=%d: %+v", st.Total, st.Skipped, st.Files)
	}
}

func TestReadStatusOfAConflict(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	r.CommitFile("c.txt", "base\n", "base c")
	mid := r.Head()
	r.CommitFile("c.txt", "ours\n", "ours")
	setRef(t, r, "refs/heads/theirs", mid)
	rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/theirs")
	rawGit(t, r, "reset", "-q", "--hard", mid)
	r.CommitFile("c.txt", "theirs\n", "theirs")
	rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/main")
	rawGit(t, r, "reset", "-q", "--hard", "main")
	if res := r.TryWith(identity(r), "merge", "-q", "theirs"); res.Err == nil {
		t.Fatal("the merge was meant to conflict")
	}
	_ = base
	st := readStatus(t, r, StatusRequest{})
	f := byPath(st)["c.txt"]
	if f.Kind != FileUnmerged || !f.Conflicted() || f.Index != 'U' || f.Worktree != 'U' {
		t.Errorf("conflict: %+v", f)
	}
}

func TestReadStatusOfTheBranchAndItsUpstream(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	st := readStatus(t, r, StatusRequest{})
	if st.Branch.Upstream != "origin/main" || !st.Branch.HasCounts || st.Branch.Ahead != 0 || st.Branch.Behind != 0 {
		t.Errorf("in sync: %+v", st.Branch)
	}
	r.CommitFile("local.txt", "x\n", "local")
	r.CommitFile("local2.txt", "x\n", "local 2")
	// the remote moves on: a clone pushes, this repository fetches
	c := r.Remotes["origin"].Clone("pusher")
	c.CommitFile("remote.txt", "x\n", "remote")
	rawGit(t, c, "push", "-q", "origin", "HEAD:main")
	rawGit(t, r, "fetch", "-q", "origin")
	st = readStatus(t, r, StatusRequest{})
	if !st.Branch.HasCounts || st.Branch.Ahead != 2 || st.Branch.Behind != 1 {
		t.Errorf("ahead 2 behind 1: %+v", st.Branch)
	}
}

func TestReadStatusOfDetachedAndUnbornHeads(t *testing.T) {
	d := gitrepo.Detached(t)
	st := readStatus(t, d, StatusRequest{})
	if !st.Branch.Detached || st.Branch.Head != "" || st.Branch.Commit != d.Head() {
		t.Errorf("detached: %+v", st.Branch)
	}
	e := gitrepo.Empty(t)
	e.WriteFile("new.txt", "x\n")
	st = readStatus(t, e, StatusRequest{})
	if !st.Branch.Unborn || st.Branch.Head != "main" || st.Branch.Commit != "" || st.Total != 1 {
		t.Errorf("unborn: %+v", st)
	}
}

func TestReadStatusKeepsEveryNameExact(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := gitrepo.New(t)
	var names []string
	for _, n := range []string{"new\nline.txt", "tab\there", " leading space", "-dash", "--output=x", "unié\u202e.txt", "esc\x1b[31m.txt", "bad\xff\xfeutf8", ":(top)x", "*", "a b  c"} {
		// a name the file system refuses (not UTF-8 on APFS) is dropped; the others are still checked (DEVDESK-1057)
		if r.TryWriteFile(n, "x\n") {
			names = append(names, n)
		}
	}
	st := readStatus(t, r, StatusRequest{})
	m := byPath(st)
	for _, n := range names {
		if f, ok := m[n]; !ok || f.Kind != FileUntracked {
			t.Errorf("%q is not in the status as itself", n)
		}
	}
	if st.Total != len(names) {
		t.Errorf("total = %d, want %d", st.Total, len(names))
	}
}

func TestReadStatusCapsTheFilesAndSaysHowManyMore(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 30; i++ {
		r.WriteFile("u/f"+strconv.Itoa(i), "x\n")
	}
	st := readStatus(t, r, StatusRequest{MaxFiles: 10})
	if len(st.Files) != 1 || st.Total != 1 || st.Files[0].Path != "u/" {
		t.Fatalf("normal mode folds a directory: %+v", st.Files)
	}
	st = readStatus(t, r, StatusRequest{MaxFiles: 10, Untracked: UntrackedAll})
	if len(st.Files) != 10 || st.Total != 30 || st.Hidden() != 20 || st.Truncated {
		t.Errorf("files=%d total=%d hidden=%d truncated=%v", len(st.Files), st.Total, st.Hidden(), st.Truncated)
	}
	if st := readStatus(t, r, StatusRequest{Untracked: UntrackedNo}); st.Total != 0 {
		t.Errorf("no untracked files asked: %d", st.Total)
	}
}

func TestReadStatusOfTenThousandUntrackedFiles(t *testing.T) {
	r := gitrepo.New(t)
	dir := r.Path("many")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10000; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%05d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := readStatus(t, r, StatusRequest{Untracked: UntrackedAll})
	if st.Total != 10000 || len(st.Files) != MaxFiles || st.Hidden() != 10000-MaxFiles || st.Truncated {
		t.Errorf("total=%d files=%d hidden=%d truncated=%v", st.Total, len(st.Files), st.Hidden(), st.Truncated)
	}
}

// git stopped at the cap on its output: what was read is said not to be the whole status
func TestReadStatusOutputCap(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 200; i++ {
		r.WriteFile("u/f"+strconv.Itoa(i), "x\n")
	}
	old := maxStatusOutput
	t.Cleanup(func() { maxStatusOutput = old })
	maxStatusOutput = 1000
	st := readStatus(t, r, StatusRequest{Untracked: UntrackedAll})
	if !st.Truncated || st.Total == 0 || st.Total >= 200 {
		t.Errorf("truncated=%v total=%d", st.Truncated, st.Total)
	}
	for _, f := range st.Files {
		if len(f.Path) < len("u/f0") || f.Path[:3] != "u/f" {
			t.Errorf("a half-read path: %q", f.Path)
		}
	}
}

// A submodule is compared by the commit it points at: nothing inside it is asked, so its own
// configuration is never read and none of its programs runs.
func TestReadStatusDoesNotLookInsideASubmodule(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	sub := r.Submodules["libs/sub"]
	sub.WriteFile("lib.txt", "edited inside the submodule\n")
	sub.WriteFile("untracked-in-sub.txt", "x\n")
	st := readStatus(t, r, StatusRequest{})
	if st.Total != 0 {
		t.Errorf("a dirty submodule shows nothing: %+v", st.Files)
	}
	sub.CommitFile("lib2.txt", "x\n", "a new commit inside")
	st = readStatus(t, r, StatusRequest{})
	f := byPath(st)["libs/sub"]
	if !f.Submodule.Is || !f.Submodule.CommitChanged || f.Submodule.ModifiedContent || f.Submodule.Untracked {
		t.Errorf("submodule at a new commit: %+v", f)
	}
}

// the refresh of the index is an optional write: it is not made, so no lock is taken
func TestReadStatusDoesNotRewriteTheIndex(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", "# README changed\n")
	index := r.Path(".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	// the control: a plain git status does refresh the index on disk
	rawGit(t, r, "status", "--porcelain")
	refreshed, _ := os.ReadFile(index)
	if bytes.Equal(before, refreshed) {
		t.Fatal("control: a git status that is allowed to write left the index as it was; this test proves nothing")
	}
	// a file that is the same but has a new date needs its entry refreshed: the write a plain
	// status would make
	later := time.Now().Add(time.Hour)
	touch := func() {
		r.WriteFile("src/a.txt", "a\n")
		if err := os.Chtimes(r.Path("src", "a.txt"), later, later); err != nil {
			t.Fatal(err)
		}
	}
	touch()
	before, _ = os.ReadFile(index)
	for i := 0; i < 3; i++ {
		readStatus(t, r, StatusRequest{})
	}
	after, _ := os.ReadFile(index)
	if !bytes.Equal(before, after) {
		t.Error("ReadStatus rewrote the index")
	}
	rawGit(t, r, "status", "--porcelain")
	if again, _ := os.ReadFile(index); bytes.Equal(before, again) {
		t.Error("control: the same state refreshed by a plain git status left the index as it was")
	}
	if _, err := os.Stat(r.Path(".git", "index.lock")); err == nil {
		t.Error("an index.lock is left")
	}
}

// while another git command holds the index lock, every read goes on (GG-10, criterion 4)
func TestReadsGoOnWhileTheIndexLockIsHeld(t *testing.T) {
	r := gitrepo.Locked(t)
	lock := r.Path(".git", "index.lock")
	before, err := os.Stat(lock)
	if err != nil {
		t.Fatal(err)
	}
	r.WriteFile("README.md", "# changed while locked\n")
	st := readStatus(t, r, StatusRequest{})
	if len(st.Files) != 1 {
		t.Errorf("status under a lock: %+v", st.Files)
	}
	if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{}); err != nil {
		t.Errorf("commits under a lock: %v", err)
	}
	if _, err := ReadRefs(t.Context(), r.Root, RefsRequest{}); err != nil {
		t.Errorf("refs under a lock: %v", err)
	}
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffWorktree}); err != nil {
		t.Errorf("diff under a lock: %v", err)
	}
	if _, err := ReadStashes(t.Context(), r.Root); err != nil {
		t.Errorf("stashes under a lock: %v", err)
	}
	after, err := os.Stat(lock)
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the lock of the other command was touched: %v %v", after, err)
	}
}

func TestReadStatusOfABareRepositoryIsAnError(t *testing.T) {
	if _, err := ReadStatus(t.Context(), gitrepo.Bare(t).Root, StatusRequest{}); err == nil {
		t.Error("a bare repository has no status")
	}
}

// the settings of the repository and of the user do not change what a status says
func TestReadStatusIgnoresTheStatusSettings(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("status.renames", "false")
	r.SetConfig("diff.renames", "false")
	r.SetConfig("status.showUntrackedFiles", "no")
	r.SetConfig("status.branch", "false")
	r.SetConfig("status.short", "true")
	rawGit(t, r, "mv", "src/a.txt", "src/moved.txt")
	r.WriteFile("untracked.txt", "x\n")
	st := readStatus(t, r, StatusRequest{})
	m := byPath(st)
	if f := m["src/moved.txt"]; f.Kind != FileRenamed || f.From != "src/a.txt" {
		t.Errorf("rename: %+v", f)
	}
	if f := m["untracked.txt"]; f.Kind != FileUntracked {
		t.Errorf("untracked: %+v", f)
	}
	if st.Branch.Head != "main" {
		t.Errorf("branch: %+v", st.Branch)
	}
}
