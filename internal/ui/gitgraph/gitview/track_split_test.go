package gitview

import (
	"context"
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-30 splits runCreate in two without changing what it does (the tests of GG-28 stay green as they are): createChecks
// is everything the creation checks before it makes the branch, in its order, and makeBranch is the one command. The
// tracking composes them with its own steps between and after. These tests hold the two functions on their own.

type calls struct{ name, tip, commit int }

// checksReader is a reader whose three reads are the given answers, counting how often each ran.
func checksReader(c *calls, ok bool, found bool, exists bool, err error) reader {
	return reader{
		branchName: func(context.Context, string, string) (bool, error) { c.name++; return ok, err },
		branchTip: func(context.Context, string, string) (string, bool, error) {
			c.tip++
			return "", found, err
		},
		commitExists: func(context.Context, string, string) (bool, error) { c.commit++; return exists, err },
	}
}

func refusalOf(t *testing.T, err error) *refusalError {
	t.Helper()
	var r *refusalError
	if !errors.As(err, &r) {
		t.Fatalf("the error is %v, want a refusal", err)
	}
	return r
}

func TestCreateChecksAreTheChecksOfTheCreationInTheirOrder(t *testing.T) {
	target := switchTarget{branch: "feat", tip: "1111111111111111111111111111111111111111"}
	t.Run("a name git refuses stops before the other reads", func(t *testing.T) {
		var c calls
		got := refusalOf(t, createChecks(t.Context(), checksReader(&c, false, false, true, nil), "/repo", target))
		if got.refusal.Text != gitgraph.ReasonBranchNameRefused.Text || c.tip != 0 || c.commit != 0 {
			t.Errorf("refusal %q, %+v", got.refusal.Text, c)
		}
	})
	t.Run("a branch that exists is the creation's sentence", func(t *testing.T) {
		var c calls
		got := refusalOf(t, createChecks(t.Context(), checksReader(&c, true, true, true, nil), "/repo", target))
		if got.refusal.Text != gitgraph.BranchExists("feat").Text || got.reread != RereadRefs || c.commit != 0 {
			t.Errorf("refusal %q, reread %v, %+v", got.refusal.Text, got.reread, c)
		}
	})
	t.Run("a branch that exists is the tracking's sentence when a remote branch is tracked", func(t *testing.T) {
		var c calls
		tracked := target
		tracked.create = true
		tracked.track = gitgraph.Track{Remote: "origin", Local: "feat", Upstream: "refs/remotes/origin/feat", Merge: "refs/heads/feat", Tip: target.tip}
		got := refusalOf(t, createChecks(t.Context(), checksReader(&c, true, true, true, nil), "/repo", tracked))
		if got.refusal.Text != "Local branch feat already exists" || got.reread != RereadRefs {
			t.Errorf("refusal %q, reread %v", got.refusal.Text, got.reread)
		}
	})
	t.Run("a commit that is gone is a repository that changed", func(t *testing.T) {
		var c calls
		got := refusalOf(t, createChecks(t.Context(), checksReader(&c, true, false, false, nil), "/repo", target))
		if got.refusal.Text != gitgraph.ReasonRepositoryChanged.Text || got.reread != RereadEverything {
			t.Errorf("refusal %q, reread %v", got.refusal.Text, got.reread)
		}
	})
	t.Run("a read that fails is a check that failed, whichever it is", func(t *testing.T) {
		var c calls
		got := refusalOf(t, createChecks(t.Context(), checksReader(&c, true, false, true, errors.New("boom")), "/repo", target))
		if got.refusal.Text != gitgraph.ReasonCheckFailed.Text || got.cause == nil {
			t.Errorf("refusal %q, cause %v", got.refusal.Text, got.cause)
		}
	})
	t.Run("a context that ended is a cancellation, said before any read", func(t *testing.T) {
		var c calls
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := createChecks(ctx, checksReader(&c, true, false, true, nil), "/repo", target)
		var step *localStepError
		if !errors.As(err, &step) || !errors.Is(err, context.Canceled) || c.name+c.tip+c.commit != 0 {
			t.Errorf("err %v, %+v", err, c)
		}
	})
	t.Run("when everything holds it is nil and nothing was made", func(t *testing.T) {
		var c calls
		if err := createChecks(t.Context(), checksReader(&c, true, false, true, nil), "/repo", target); err != nil {
			t.Fatal(err)
		}
		if c.name != 1 || c.tip != 1 || c.commit != 1 {
			t.Errorf("reads %+v, want each once", c)
		}
	})
}

func TestMakeBranchIsTheOneCommandOfTheCreationAndSetsNoUpstream(t *testing.T) {
	r, tip := trackWorld(t)
	rawGit(t, r, "config", "branch.autoSetupMerge", "always") // a configuration that would make a branch made at a remote one track it
	res, err := makeBranch(t.Context(), r.Root, "feat", tip)
	if err != nil {
		t.Fatalf("%v: %s", err, res.Stderr)
	}
	if !branchExists(r, "feat") || branchOf(r, "feat") != tip {
		t.Errorf("the branch was not made at %s", tip)
	}
	if got := branchConfig(r, "feat"); got != "" || upstreamOf(r, "feat") != "" {
		t.Errorf("the branch has an upstream: %q", got)
	}
	// a second one is git's own refusal, unclassified here: runCreate and the tracking classify it
	_, err = makeBranch(t.Context(), r.Root, "feat", tip)
	var exit *gitexec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, want the executor's exit error", err)
	}
	// nothing but a full hash is a start point: the executor holds it
	if _, err := makeBranch(t.Context(), r.Root, "other", "main"); err == nil {
		t.Error("a start point that is not a full hash was accepted")
	}
}
