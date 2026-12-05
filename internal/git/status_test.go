package git

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// A repository that has just been initialised has no commit, so every question
// about HEAD fails on it — and it is the state in which a repository has nothing
// *but* untracked files. Gating the read on one of those questions reported it
// as having none, which is the opposite of true.
func TestARepositoryWithNoCommitStillReportsItsFiles(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("README.md", "# hello\n")

	status, err := ReadStatus(r.Root)
	if err != nil {
		t.Fatalf("ReadStatus on a fresh repository: %v", err)
	}

	if status.Untracked != 1 {
		t.Errorf("untracked = %d, want the one file that was written", status.Untracked)
	}
	if status.Branch == "" {
		t.Error("branch is empty — symbolic-ref answers for an unborn HEAD even though rev-parse does not")
	}
	if status.HasUpstream {
		t.Error("has_upstream = true for a repository with no remote")
	}
}

// Ahead and Behind at zero mean both "in step" and "there is nothing to be in
// step with", so HasUpstream is what tells a caller which it is looking at.
func TestABranchWithNoUpstreamSaysSo(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("a.txt", "a\n")
	commitAll(t, r)

	status, err := ReadStatus(r.Root)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}

	if status.HasUpstream {
		t.Error("has_upstream = true with no remote configured")
	}
	if status.Modified != 0 || status.Untracked != 0 {
		t.Errorf("a committed tree reports %d modified / %d untracked, want none",
			status.Modified, status.Untracked)
	}
}

func TestModifiedAndUntrackedAreCountedApart(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("tracked.txt", "one\n")
	commitAll(t, r)
	r.WriteFile("tracked.txt", "two\n")
	r.WriteFile("new.txt", "new\n")

	status, err := ReadStatus(r.Root)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}

	if status.Modified != 1 {
		t.Errorf("modified = %d, want the one tracked file that changed", status.Modified)
	}
	if status.Untracked != 1 {
		t.Errorf("untracked = %d, want the one file git has never seen", status.Untracked)
	}
}

func TestAPathThatIsNotARepositoryIsAnError(t *testing.T) {
	if _, err := ReadStatus(gitrepo.NotARepository(t)); err == nil {
		t.Error("ReadStatus accepted a directory that is not a repository")
	}
}

// One commit often carries a whole version family. describe picks one of them,
// and which one is not reliable; every tag on that commit is listed, highest
// version first — annotated ones included, through --points-at's peeling.
func TestEveryTagOnTheNearestTaggedCommitIsListed(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("a.txt", "a\n")
	commitAll(t, r)
	r.Git("tag", "old")
	r.WriteFile("a.txt", "b\n")
	commitAll(t, r)
	r.Git("tag", "2")
	r.Git("tag", "2.4.2")
	r.Git("tag", "-a", "2.4", "-m", "annotated")
	// A commit after the tagged one: the tags are the nearest *reachable*
	// ones, not those on HEAD itself.
	r.WriteFile("a.txt", "c\n")
	commitAll(t, r)

	status, err := ReadStatus(r.Root)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	want := []string{"2.4.2", "2.4", "2"}
	if !slices.Equal(status.LastTags, want) {
		t.Errorf("LastTags = %q, want %q", status.LastTags, want)
	}
}

func TestAnUntaggedRepositoryHasNoLastTags(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("a.txt", "a\n")
	commitAll(t, r)

	status, err := ReadStatus(r.Root)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.LastTags != nil {
		t.Errorf("LastTags = %q, want nil", status.LastTags)
	}
}

// A folder of a repository is read as the repository: a scan target is often one, and git
// answers for the whole of it from there.
func TestAFolderOfARepositoryIsReadAsTheRepository(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("svc/api/Dockerfile", "FROM alpine\n")
	commitAll(t, r)
	r.WriteFile("svc/api/Dockerfile", "FROM alpine:3\n")
	r.WriteFile("elsewhere.txt", "x\n")

	status, err := ReadStatus(r.Path("svc", "api"))
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Branch != "main" || status.Modified != 1 || status.Untracked != 1 {
		t.Errorf("status = %+v, want branch main, one modified, one untracked", status)
	}
}

// A detached HEAD is a branch named HEAD, which is what the column has always shown.
func TestADetachedHeadIsNamedHEAD(t *testing.T) {
	r := gitrepo.Detached(t)

	status, err := ReadStatus(r.Root)
	if err != nil || status.Branch != "HEAD" {
		t.Errorf("Branch = %q, %v; want HEAD", status.Branch, err)
	}
}

// The remote is `origin` as it is stored, and what a clone tracks is read.
func TestAClonedRepositoryReportsItsRemoteAndItsDivergence(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("theirs.txt", "t\n", "theirs")
	working.CommitFile("mine.txt", "m\n", "mine")
	working.Git("fetch")

	status, err := ReadStatus(working.Root)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Remote != upstream.Root || !status.HasUpstream || status.Ahead != 1 || status.Behind != 1 {
		t.Errorf("status = %+v, want remote %q, upstream, 1 ahead, 1 behind", status, upstream.Root)
	}
}

// A submodule is compared by the commit it points at: its content is read by a git started in
// it, with a configuration nobody read. A modified file inside one is not a change of the
// repository's, as it was before the migration; a moved pointer is.
func TestASubmoduleIsReadByItsCommitAndNotByItsContent(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	sub := r.Submodules["libs/sub"]
	sub.WriteFile("README.md", "edited inside the submodule\n")

	status, err := ReadStatus(r.Root)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Modified != 0 {
		t.Errorf("Modified = %d: a change inside a submodule counted", status.Modified)
	}

	sub.Git("add", "-A")
	sub.Git("commit", "--quiet", "-m", "move the pointer")
	status, err = ReadStatus(r.Root)
	if err != nil || status.Modified != 1 {
		t.Errorf("Modified = %d, %v; want the moved pointer counted once", status.Modified, err)
	}
}
