package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The sync tests run against real repositories on local remotes. A fake would
// have to model exactly the thing under test — what git considers a
// fast-forward, and what it considers dirty — so it would only ever confirm the
// author's idea of those rules.

func TestSyncFastForwardsABehindRepository(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncUpdated {
		t.Errorf("Outcome = %v, want SyncUpdated (reason %q)", result.Outcome, result.Reason)
	}
	if result.Behind != 1 {
		t.Errorf("Behind = %d, want 1", result.Behind)
	}
	if _, err := os.Stat(working.Path("second.txt")); err != nil {
		t.Errorf("the new commit's file is not in the working copy: %v", err)
	}
}

func TestSyncReportsARepositoryAlreadyAtItsUpstream(t *testing.T) {
	_, working := clonePair(t)

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncUpToDate {
		t.Errorf("Outcome = %v, want SyncUpToDate", result.Outcome)
	}
}

// Unpushed commits are not the pull direction's business. A repository with
// local work and nothing incoming is up to date as far as sync is concerned —
// rule 3: sync never pushes.
func TestSyncLeavesUnpushedCommitsAloneAndCallsItUpToDate(t *testing.T) {
	_, working := clonePair(t)
	working.CommitFile("local.txt", "mine\n", "add local.txt")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncUpToDate {
		t.Errorf("Outcome = %v, want SyncUpToDate (reason %q)", result.Outcome, result.Reason)
	}
	if result.Ahead != 1 {
		t.Errorf("Ahead = %d, want the local commit counted", result.Ahead)
	}
}

// Commits on both sides cannot fast-forward, and the alternatives — a merge
// commit, a rebase — are decisions about someone's unpublished work. Refuse.
func TestSyncRefusesADivergedBranch(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("theirs.txt", "them\n", "add theirs.txt")
	working.CommitFile("mine.txt", "me\n", "add mine.txt")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncSkipped {
		t.Fatalf("Outcome = %v, want SyncSkipped", result.Outcome)
	}
	if !strings.Contains(result.Reason, "diverged") {
		t.Errorf("Reason = %q, want it to name the divergence", result.Reason)
	}
	if result.Behind != 1 || result.Ahead != 1 {
		t.Errorf("Behind/Ahead = %d/%d, want 1/1", result.Behind, result.Ahead)
	}
}

func TestSyncRefusesADirtyWorkingTree(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	working.WriteFile("README.md", "# edited\n")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncSkipped {
		t.Fatalf("Outcome = %v, want SyncSkipped", result.Outcome)
	}
	if !strings.Contains(result.Reason, "uncommitted") {
		t.Errorf("Reason = %q, want it to name the uncommitted changes", result.Reason)
	}
	// The refusal must not have cost the user their edit.
	content, err := os.ReadFile(working.Path("README.md"))
	if err != nil || string(content) != "# edited\n" {
		t.Errorf("the working copy's edit did not survive the sync: %q, %v", content, err)
	}
}

// The whole point of D35: the count DevDesk shows comes from the local tracking
// ref, and nothing moved it. A repository it declines must still come out of a
// sync knowing how far behind it is, or the refusal has taught the user nothing.
func TestARefusedSyncStillFetchedAndKnowsHowFarBehindItIs(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("a.txt", "1\n", "add a.txt")
	upstream.CommitFile("b.txt", "2\n", "add b.txt")
	working.WriteFile("README.md", "# edited\n")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Behind != 2 {
		t.Errorf("Behind = %d, want 2 — the fetch runs whatever the tree looks like", result.Behind)
	}
}

func TestSyncSkipsARepositoryWithNoUpstream(t *testing.T) {
	repo := gitrepo.New(t)

	result, err := Sync(repo.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncSkipped {
		t.Fatalf("Outcome = %v, want SyncSkipped", result.Outcome)
	}
	if !strings.Contains(result.Reason, "upstream") {
		t.Errorf("Reason = %q, want it to name the missing upstream", result.Reason)
	}
}

func TestSyncSkipsADetachedHead(t *testing.T) {
	_, working := clonePair(t)
	working.Git("checkout", "--detach", working.Head())

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncSkipped {
		t.Fatalf("Outcome = %v, want SyncSkipped", result.Outcome)
	}
	if !strings.Contains(result.Reason, "detached") {
		t.Errorf("Reason = %q, want it to name the detached HEAD", result.Reason)
	}
}

// A remote that is gone is an error, not a skip: the difference is whether the
// repository is in the state its owner left it in, or whether DevDesk could not
// find out.
func TestSyncFailsWhenTheRemoteIsUnreachable(t *testing.T) {
	upstream, working := clonePair(t)
	if err := os.RemoveAll(upstream.Root); err != nil {
		t.Fatalf("removing the upstream: %v", err)
	}

	_, err := Sync(working.Root, SyncOptions{})

	if err == nil {
		t.Fatal("Sync() against a missing remote returned no error")
	}
	if strings.HasPrefix(err.Error(), "exit status") {
		t.Errorf("Sync() reported only an exit status: %v", err)
	}
}

// Sync's subprocesses run under the same environment as Clone's. A fetch is a
// network call, and left to itself it reaches the credential helper — the
// console-corrupting, browser-opening failure §3.16 shipped a fix for.
func TestSyncRunsGitNonInteractively(t *testing.T) {
	_, working := clonePair(t)

	// A repository whose remote needs credentials must fail rather than wait.
	// file:// with a path that does not exist is the cheapest stand-in for a
	// remote git cannot reach without asking.
	working.Git("remote", "set-url", "origin", "https://127.0.0.1:1/private.git")

	done := make(chan error, 1)
	go func() {
		_, err := Sync(working.Root, SyncOptions{})
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Error("Sync() against an unreachable private remote returned no error")
		}
	case <-time.After(60 * time.Second):
		t.Fatal("Sync() blocked — something in the git environment is still prompting")
	}
}

// rewriteUpstreamTag moves tag onto a new upstream commit, the way a release
// that was re-cut does.
func rewriteUpstreamTag(upstream *gitrepo.Repo, tag string) {
	upstream.CommitFile("recut.txt", "recut\n", "recut")
	upstream.Git("tag", "-f", tag)
}

// A tag the remote moved keeps the value it has here: the sync forces no tag (the user's decision
// of 2026-12-07, GG-22), and git's own fetch never updates a tag it already has. The branch still
// moves, and nothing says the tag was left behind: it is not a sync's business.
func TestSyncLeavesATagTheRemoteRewroteWhereItWas(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.Git("tag", "v1")
	working.Git("fetch", "--tags")
	before := working.Git("rev-parse", "v1")
	rewriteUpstreamTag(upstream, "v1")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.Outcome != SyncUpdated {
		t.Errorf("Outcome = %v, want SyncUpdated (reason %q)", result.Outcome, result.Reason)
	}
	if got := working.Git("rev-parse", "v1"); got != before {
		t.Errorf("local v1 = %s, want it left on %s: the remote moved it", got, before)
	}
	if upstream.Git("rev-parse", "v1") == before {
		t.Fatal("the control is wrong: the remote did not move the tag")
	}
}

// A repository that asks for every tag (`tagOpt = --tags`) makes git itself refuse a tag the remote
// moved ("would clobber existing tag") and end the fetch with an error, which a plain fetch does
// from a terminal too. The sync says it failed and goes no further: the local tag keeps its value
// and the branch is not fast-forwarded. The remote-tracking branches did move (the fetch had
// already written them when git reported the refusal), which is what the sync is allowed to write.
func TestSyncFailsOnATagTheRemoteRewroteWhenTheRepositoryFetchesEveryTag(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.Git("tag", "v1")
	working.Git("fetch", "--tags")
	working.Git("config", "remote.origin.tagOpt", "--tags")
	before, head := working.Git("rev-parse", "v1"), working.Head()
	rewriteUpstreamTag(upstream, "v1")

	_, err := Sync(working.Root, SyncOptions{})

	if err == nil {
		t.Fatal("Sync() returned no error: git refuses a moved tag when every tag is fetched")
	}
	if got := working.Git("rev-parse", "v1"); got != before {
		t.Errorf("local v1 = %s, want it left on %s", got, before)
	}
	if working.Head() != head {
		t.Error("the branch moved although the fetch failed")
	}
	if got := working.Git("rev-parse", "refs/remotes/origin/main"); got != upstream.Head() {
		t.Errorf("origin/main = %s, want the remote's %s: the branches of the fetch are written", got, upstream.Head())
	}
}

// Fetching the tags is git's own default: a tag the remote has and this repository does not is
// brought, and a tag made here and never pushed is not the sync's to touch.
func TestSyncBringsANewTagAndKeepsATagOnlyTheWorkingCopyHas(t *testing.T) {
	upstream, working := clonePair(t)
	working.Git("tag", "local-only")
	upstream.Git("tag", "v2")

	if _, err := Sync(working.Root, SyncOptions{}); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if out := working.Git("tag", "--list", "local-only"); out != "local-only" {
		t.Error("the sync deleted a tag the remote does not have")
	}
	if out := working.Git("tag", "--list", "v2"); out != "v2" {
		t.Error("a new upstream tag was not fetched")
	}
}

// A global `fetch.prune = true` makes git delete the local tags a tag refspec does not list, and
// `fetch.pruneTags = true` adds refs/tags/* to a pruning fetch (DEVDESK-135). The sync prunes
// nothing whatever the configuration says, and the options are set on the repository so the suite
// catches it on every machine.
func TestSyncPrunesNothingWhateverTheConfigurationSays(t *testing.T) {
	for name, key := range map[string]string{"fetch.prune": "fetch.prune", "fetch.pruneTags": "fetch.pruneTags", "remote.origin.prune": "remote.origin.prune"} {
		t.Run(name, func(t *testing.T) {
			upstream, working := clonePair(t)
			upstream.Git("branch", "gone")
			working.Git("fetch")
			working.Git("config", key, "true")
			working.Git("config", "fetch.prune", "true")
			working.Git("tag", "local-only")
			upstream.Git("branch", "-D", "gone")
			upstream.Git("tag", "v2")

			if _, err := Sync(working.Root, SyncOptions{}); err != nil {
				t.Fatalf("Sync() error = %v", err)
			}
			if out := working.Git("tag", "--list", "local-only"); out != "local-only" {
				t.Error("the configuration made the sync delete a tag the remote does not have")
			}
			if working.Try("rev-parse", "--verify", "--quiet", "refs/remotes/origin/gone").Err != nil {
				t.Error("the configuration made the sync prune the remote-tracking branch of a deleted branch")
			}
		})
	}
}

// The remote-tracking branch of a branch the remote deleted is kept: the sync deletes no
// reference (the user's decision of 2026-12-07, GG-22).
func TestSyncKeepsTheRemoteTrackingBranchesTheRemoteDeleted(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.Git("branch", "gone")
	working.Git("fetch")
	if working.Try("rev-parse", "--verify", "--quiet", "refs/remotes/origin/gone").Err != nil {
		t.Fatal("the remote-tracking branch was not there to begin with")
	}
	upstream.Git("branch", "-D", "gone")

	if _, err := Sync(working.Root, SyncOptions{}); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if working.Try("rev-parse", "--verify", "--quiet", "refs/remotes/origin/gone").Err != nil {
		t.Error("the remote-tracking branch of a deleted branch did not survive the sync")
	}
}

// The branch the repository tracks decides the remote the sync fetches: a repository whose
// branch pulls from another remote than origin is synced from it, as a plain `git fetch`
// does.
func TestSyncFetchesTheRemoteTheBranchTracks(t *testing.T) {
	upstream, working := clonePair(t)
	working.Git("remote", "rename", "origin", "elsewhere")
	upstream.CommitFile("second.txt", "two\n", "add second.txt")

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil || result.Outcome != SyncUpdated {
		t.Fatalf("Sync = %v, %v (reason %q); want SyncUpdated", result.Outcome, err, result.Reason)
	}
	if result.Upstream != "elsewhere/main" {
		t.Errorf("Upstream = %q", result.Upstream)
	}
}

// What the user sees of a failed fetch is git's own reason, as it always was.
func TestAFailedSyncReportsGitsReasonAndNotTheExecutorsWords(t *testing.T) {
	_, working := clonePair(t)
	working.Git("remote", "set-url", "origin", filepath.Join(filepath.Dir(working.Root), "no-such-remote"))

	_, err := Sync(working.Root, SyncOptions{})

	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), "gitexec") || strings.HasPrefix(err.Error(), "git fetch failed") || strings.HasPrefix(err.Error(), "exit status") {
		t.Errorf("the error is not git's reason: %v", err)
	}
}

// The executor acts on the top of a repository and nothing else. A sync of a folder of one is
// an error that says so, not a repository with nothing to fetch.
func TestSyncOfAFolderOfARepositoryIsAnError(t *testing.T) {
	_, working := clonePair(t)

	_, err := Sync(working.Path("src"), SyncOptions{})

	if err == nil {
		t.Fatal("Sync() of a folder of a repository returned no error")
	}
}
