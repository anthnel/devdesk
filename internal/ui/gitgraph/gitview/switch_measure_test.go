package gitview

import (
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// branchAddingPath makes the local branch `name` one commit above HEAD that adds the file `rel` (a
// slash-separated path, as long as the test needs) holding the content of `from`, a file git already
// knows in the work tree. It never touches the work tree or the index of the repository: the commit is
// built in a throwaway index with plumbing, so a path the file system cannot hold is no obstacle and no
// clean or smudge filter runs. The measurements of a switch that is cut short need exactly that: a branch
// whose files the work tree cannot take.
func branchAddingPath(t *testing.T, r *gitrepo.Repo, name, from, rel string) {
	t.Helper()
	blob := r.Git("hash-object", "-w", "--no-filters", "--", from)
	env := append(r.Env(), "GIT_INDEX_FILE="+filepath.Join(t.TempDir(), "index"))
	run := func(args ...string) string {
		t.Helper()
		res := r.TryWith(env, args...)
		if res.Err != nil {
			t.Fatalf("a branch adding %d bytes of path cannot be made: git %s: %v\n%s", len(rel), args[0], res.Err, res.Stderr)
		}
		return res.Stdout
	}
	run("read-tree", "HEAD")
	run("update-index", "--add", "--cacheinfo", "100644,"+blob+","+rel)
	tree := run("write-tree")
	commit := run("commit-tree", tree, "-p", "HEAD", "-m", "adds a path")
	run("update-ref", "refs/heads/"+name, commit)
}
