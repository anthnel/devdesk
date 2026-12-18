package gitview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-33a (DEVDESK-935), step 5: a commit that named hooks is proved made by ONE read of the commit HEAD is on and its
// parents (gitread.ReadHeadCommit, reader.headCommit), never by looking for the new HEAD in a page of the commit list: that
// list is ordered by date among the tips of every branch, so the commit a hook-running commit just made can be past the
// first page, and the view said `commit-not-made` about a commit that existed.

// newerSideBranch gives the repository another branch of n commits, all dated far after any commit made now, so that the
// commit list (topological, newest tip first) shows them before the commit HEAD will be on.
func newerSideBranch(t *testing.T, r *gitrepo.Repo, n int) {
	t.Helper()
	env := append(r.Env(),
		"GIT_AUTHOR_NAME="+gitrepo.AuthorName, "GIT_AUTHOR_EMAIL="+gitrepo.AuthorEmail,
		"GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail,
		"GIT_AUTHOR_DATE=2099-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2099-01-01T00:00:00Z")
	git := func(args ...string) string {
		res := r.TryWith(env, args...)
		if res.Err != nil {
			t.Fatalf("git %v: %v\n%s", args, res.Err, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout)
	}
	tip := git("rev-parse", "HEAD")
	tree := git("rev-parse", "HEAD^{tree}")
	for range n {
		tip = git("commit-tree", tree, "-p", tip, "-m", "side")
	}
	git("update-ref", "refs/heads/side", tip)
}

func TestACommitIsProvedMadeEvenWhenTheCommitListDoesNotShowItInItsFirstPage(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
	newerSideBranch(t, r, 70)
	before := r.Head()
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v): the commit was made", res.Outcome, res.Refusal)
	}
	after := r.Head()
	if after == before {
		t.Fatal("control: HEAD did not move")
	}
	// the control of the scenario: the first page of the list is the old way's reach, and the commit is not in it
	page, err := gitread.ReadCommits(context.Background(), r.Root, gitread.CommitsRequest{PageSize: 64})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(page.Commits, func(c gitread.Commit) bool { return c.Hash == after }) {
		t.Fatal("control: the new commit is in the first page of the history; this test proves nothing")
	}
	if want := "Committed " + short7(after) + " on main"; !strings.HasPrefix(f.g.footer, want) {
		t.Errorf("footer %q, want it to start with %q", f.g.footer, want)
	}
	if res.Refusal.Code == gitgraph.CodeCommitNotMade {
		t.Errorf("the commit that exists is said not made: %+v", res.Refusal)
	}
}

// The proof does not come from the commit list any more: the Cmd of the commit never calls it (the reread the result
// triggers afterwards does, and is not what is looked at here), and its logs cost 2 processes each.
func TestTheProofOfACommitDoesNotReadTheCommitList(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
	f := typed(t, r, "msg")
	var listed atomic.Int32
	f.m.reads.commits = func(context.Context, string, gitread.CommitsRequest) (gitread.CommitPage, error) {
		listed.Add(1)
		return gitread.CommitPage{}, errors.New("not read")
	}
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	res, subs := sortedSubs(t, f)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if n := listed.Load(); n != 0 {
		t.Errorf("the commit list was read %d time(s) to prove a commit", n)
	}
	// the logs of the Cmd are the commit HEAD is on and the files of the new commit, 2 processes each
	for _, sub := range subs {
		if strings.HasPrefix(sub, "log:") && sub != "log:2" {
			t.Errorf("a log of %s in %q: a read of the commit HEAD is on costs 2 processes", sub, subs)
		}
	}
}

// Not proved is not made: a reader with no read of the commit, or one that fails, leaves a commit git made unproved, which is
// the sentence that tells the user to look (never a guess that it was made, never that it was not).
func TestACommitWhoseHeadCannotBeReadIsNotProved(t *testing.T) {
	for name, headCommit := range map[string]func(context.Context, string) (gitread.HeadCommit, error){
		"no read": nil,
		"a read that fails": func(context.Context, string) (gitread.HeadCommit, error) {
			return gitread.HeadCommit{}, errors.New("boom")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
			f := typed(t, r, "msg")
			f.m.reads.headCommit = headCommit
			f.key("enter")
			if !f.started() {
				t.Fatal("the commit did not start")
			}
			res := f.result()
			if res.Outcome == OutcomeDone {
				t.Fatalf("a commit nobody proved is said made: %+v", res)
			}
			if res.Refusal.Code != gitgraph.CodeCommitNotMade {
				t.Errorf("refusal %q, want %q", res.Refusal.Code, gitgraph.CodeCommitNotMade)
			}
		})
	}
}
