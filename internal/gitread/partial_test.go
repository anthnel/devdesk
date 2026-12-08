package gitread

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// missingObjects counts the objects a partial clone does not hold. It asks with GIT_NO_LAZY_FETCH, so
// that counting downloads nothing either.
func missingObjects(t *testing.T, r *gitrepo.Repo) int {
	t.Helper()
	res := r.TryWith(append(r.Env(), "GIT_NO_LAZY_FETCH=1"), "rev-list", "--objects", "--missing=print", "--all")
	n := 0
	for _, l := range strings.Split(res.Stdout, "\n") {
		if strings.HasPrefix(l, "?") {
			n++
		}
	}
	return n
}

// A read of a partial clone downloads nothing (GG-14 criterion 6, from GG-8): on git 2.44 and later
// the executor sets GIT_NO_LAZY_FETCH, so a diff that needs an object that is not there fails, with the
// error of git, instead of reaching the remote. ErrWouldFetch is the answer of the caller's own check
// (LazyFetchRisk) on a git older than that, which has no such variable.
func TestAReadOfAPartialCloneDownloadsNothing(t *testing.T) {
	r := gitrepo.Partial(t)
	out := rawGit(t, r, "version")
	v, err := gitversion.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if LazyFetchRisk(RepoState{Partial: true}, v) {
		t.Skipf("git %s has no GIT_NO_LAZY_FETCH: the caller refuses with ErrWouldFetch", v)
	}
	// the source moves on and the clone fetches: the new commit's blob is not downloaded
	src := r.Remotes["origin"]
	src.CommitFile("README.md", "# edited at the source\n", "edit the readme")
	rawGit(t, r, "fetch", "-q", "origin")
	commit := rawGit(t, r, "rev-parse", "refs/remotes/origin/main")
	leaveOrphan(t, r)
	before := missingObjects(t, r)
	if before == 0 {
		t.Fatal("control: the clone holds every object; this test proves nothing")
	}
	state, err := ReadState(t.Context(), r.Root)
	if err != nil || !state.Partial {
		t.Fatalf("state %+v %v", state, err)
	}

	readEverything(t, r)
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffCommit, Commit: commit}); err == nil {
		t.Error("a diff that needs a missing object succeeded: something downloaded it")
	}
	// the whole file of that commit needs the same objects and no more: it fails the same way
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffCommit, Commit: commit, WholeFile: true}); err == nil {
		t.Error("a whole-file diff that needs a missing object succeeded: something downloaded it")
	}
	if after := missingObjects(t, r); after != before {
		t.Errorf("the reads downloaded objects: %d missing before, %d after", before, after)
	}

	// the control: a plain git shows the commit and downloads what it needs
	rawGit(t, r, "show", "--stat", commit)
	if after := missingObjects(t, r); after >= before {
		t.Errorf("control: a plain git show did not download anything (%d, %d)", before, after)
	}
}
