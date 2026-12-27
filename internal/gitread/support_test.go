package gitread

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// worktreesSince is the release that has `worktree list -z`.
var worktreesSince = gitversion.Version{Major: 2, Minor: 36}

// oldGitCannotListWorktrees reports whether err is the answer of a git older than 2.36 to the
// list of worktrees, and fails the test when it is that answer from a git that has the form, or
// the wrong release: it is the only error a read of the worktrees may answer for a reason of version.
func oldGitCannotListWorktrees(t *testing.T, err error) bool {
	t.Helper()
	needs, have, ok := NeedsNewerGit(err)
	if !ok {
		return false
	}
	if needs != worktreesSince {
		t.Errorf("the list of worktrees needs %v, want %v", needs, worktreesSince)
	}
	if local := gitrepo.GitVersion(t); !local.Less(worktreesSince) {
		t.Errorf("git %v has `worktree list -z` and the read says it needs a newer git (%v)", local, have)
	}
	return true
}

// worktreesOrSkip reads the worktrees; a git older than 2.36 skips the test with the reason,
// after the read said so with the typed error.
func worktreesOrSkip(t *testing.T, repo string) WorktreeList {
	t.Helper()
	l, err := ReadWorktrees(t.Context(), repo)
	if oldGitCannotListWorktrees(t, err) {
		t.Skipf("absent before git %s: this git is %s, the read says it needs 2.36", worktreesSince.MajorMinor(), gitrepo.GitVersion(t))
	}
	if err != nil {
		t.Fatalf("ReadWorktrees: %v", err)
	}
	return l
}

// readWorktreesIfThereIsTheForm is the read of the worktrees inside a sweep of every read: a
// git older than 2.36 answers its typed error and the sweep goes on without it.
func readWorktreesIfThereIsTheForm(t *testing.T, ctx context.Context, repo string) error {
	t.Helper()
	_, err := ReadWorktrees(ctx, repo)
	if oldGitCannotListWorktrees(t, err) {
		return nil
	}
	return err
}

// identity is the environment of a raw git command that records an identity (the harness's own
// commands add it themselves; a raw `commit-tree`, `merge` or `tag -a` needs it).
func identity(r *gitrepo.Repo) []string {
	return append(r.Env(),
		"GIT_AUTHOR_NAME="+gitrepo.AuthorName, "GIT_AUTHOR_EMAIL="+gitrepo.AuthorEmail,
		"GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail,
		"GIT_AUTHOR_DATE=2021-03-04T05:06:07Z", "GIT_COMMITTER_DATE=2021-03-04T05:06:07Z")
}

// rawGit runs raw git with an identity and fails the test on an error.
func rawGit(t *testing.T, r *gitrepo.Repo, args ...string) string {
	t.Helper()
	res := r.TryWith(identity(r), args...)
	if res.Err != nil {
		t.Fatalf("git %v: %v\n%s", args, res.Err, res.Stderr)
	}
	return trim(res.Stdout)
}

func trim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

// commitOnTree records a commit of the tree the index holds, with the given message (written to
// a file, so that it can be of any size) and parents, and returns its hash. It moves no
// reference.
func commitOnTree(t *testing.T, r *gitrepo.Repo, message string, parents ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "message")
	if err := os.WriteFile(file, []byte(message), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"commit-tree", rawGit(t, r, "write-tree"), "-F", file}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	return rawGit(t, r, args...)
}

// orphans holds, by repository root, the commit leaveOrphan made: readEverything reads it too, so that the
// `log --max-count=1 --format=%s -z` of ReadUnreachable (which runs only when a commit is on no reference) is
// started by every sweep and every comparison of the git directory that calls it.
var orphans sync.Map

// leaveOrphan records a commit that no reference carries, a child of HEAD on HEAD's tree, with plumbing: no
// reference moves, no index is read and no hook or filter has anything to run. It must be called before a test
// takes a snapshot of the git directory (it adds one object) and before it arms a sentinel. The subject holds an
// escape sequence, which the read keeps raw.
func leaveOrphan(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	head := rawGit(t, r, "rev-parse", "HEAD")
	tree := rawGit(t, r, "rev-parse", "HEAD^{tree}")
	hash := rawGit(t, r, "commit-tree", tree, "-p", head, "-m", "an orphan \x1b[31mthe sweep reads")
	orphans.Store(r.Root, hash)
	t.Cleanup(func() { orphans.Delete(r.Root) })
	return hash
}

func setRef(t *testing.T, r *gitrepo.Repo, ref, hash string) {
	t.Helper()
	rawGit(t, r, "update-ref", ref, hash)
}

// manyCommits adds n commits to the current branch, one file each.
func manyCommits(t *testing.T, r *gitrepo.Repo, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		r.CommitFile("many/"+strconv.Itoa(i)+".txt", strconv.Itoa(i)+"\n", "commit number "+strconv.Itoa(i))
	}
}

// branched is a history with a merge: main has the three commits of the factory plus m1 and m2,
// side leaves main at its second commit and has s1 and s2, and the merge joins them on main.
// It returns the hashes by name.
func branched(t *testing.T, r *gitrepo.Repo) map[string]string {
	t.Helper()
	h := map[string]string{}
	h["base"] = r.Head()
	r.CommitFile("m1.txt", "m1\n", "m1")
	h["m1"] = r.Head()
	r.CommitFile("m2.txt", "m2\n", "m2")
	h["m2"] = r.Head()
	setRef(t, r, "refs/heads/side", h["base"])
	rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/side")
	rawGit(t, r, "reset", "--hard", "-q", "side") // the index and the work tree follow: side does not hold m1 and m2
	r.CommitFile("s1.txt", "s1\n", "s1")
	h["s1"] = r.Head()
	r.CommitFile("s2.txt", "s2\n", "s2")
	h["s2"] = r.Head()
	rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/main")
	rawGit(t, r, "reset", "--hard", "-q", "main") // back on main: the work tree follows
	rawGit(t, r, "merge", "-q", "--no-ff", "-m", "merge side", "side")
	h["merge"] = r.Head()
	return h
}

// specs records every Spec the reads start while a test runs, and still runs them.
type specs struct {
	mu   sync.Mutex
	list []gitexec.Spec
}

func recordSpecs(t *testing.T) *specs {
	t.Helper()
	s := &specs{}
	old := run
	run = func(ctx context.Context, sp gitexec.Spec) (gitexec.Result, error) {
		s.mu.Lock()
		s.list = append(s.list, sp)
		s.mu.Unlock()
		return old(ctx, sp)
	}
	t.Cleanup(func() { run = old })
	return s
}

func (s *specs) all() []gitexec.Spec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]gitexec.Spec(nil), s.list...)
}

func removeAll(path string) error { return os.RemoveAll(path) }

// samePath compares two paths that may differ by a link or by case of the drive.
func samePath(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	ib, err := os.Stat(b)
	return err == nil && os.SameFile(ia, ib)
}

// gitDirCondition is the git directory of r as git itself writes it, for an `includeIf "gitdir:..."` that must hold. The
// pattern is matched with wildmatch, where `\` escapes, so r.GitDir does not hold on Windows (its separators are `\`, and
// the temporary folder may be the short 8.3 name); `rev-parse --absolute-git-dir` is the text git compares (DEVDESK-1066).
func gitDirCondition(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	return rawGit(t, r, "rev-parse", "--absolute-git-dir")
}
