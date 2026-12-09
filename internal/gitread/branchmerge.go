package gitread

import (
	"context"
	"strconv"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// What the view must know about a local branch right before it deletes it (GG-29): whether it still exists, what it
// is (the current branch, one another work tree has, its upstream and how far it is from it) and how many commits it
// holds that HEAD does not. Both facts come fresh, in two commands, so a decision is never taken on a list the view
// displayed a while ago.

// MaxUnmerged is the count past which the read stops. The sentence of the refusal says "more than 1000 commits", so
// the number is part of what the user reads.
const MaxUnmerged = 1000

// unmergedCap is the cap in force, a variable so that a test lowers it instead of filling it.
var unmergedCap = MaxUnmerged

// BranchMergeRequest asks about one local branch against the commit the view froze.
type BranchMergeRequest struct {
	// Branch is the short name of a local branch, a name a reference can have.
	Branch string
	// Tip is the full hash of the commit the view displayed for the branch.
	Tip string
	// Head is the full hash of HEAD as the view displayed it; empty for an unborn HEAD.
	Head string
}

// BranchMerge is what ReadBranchMerge found.
type BranchMerge struct {
	// Found says the branch exists now: an exact match of refs/heads/<Branch>, never a directory of it.
	Found bool
	// Tip is the commit the branch is on now.
	Tip string
	// Current says the branch is checked out in this work tree.
	Current bool
	// Worktree is the path of another work tree that has the branch checked out.
	Worktree string
	// Upstream, UpstreamFull and UpstreamRemote are as in Ref.
	Upstream, UpstreamFull, UpstreamRemote string
	// Track is how far the branch is from its upstream.
	Track Track
	// NotInHead is the number of commits of Tip that Head does not hold; the cap when NotInHeadCapped. It is
	// zero when the branch moved since the request: the count would be of a commit the user never saw.
	NotInHead int
	// NotInHeadCapped says there are more than the cap.
	NotInHeadCapped bool
}

// ReadBranchMerge reads the branch and counts what HEAD does not hold. The first command is `for-each-ref` of
// refs/heads/<Branch>, matched on the whole name since git also lists the branches under it; a branch that is not
// there is the zero BranchMerge and no error. The second, only when the branch is still on req.Tip, is `rev-list
// --count --max-count=<cap+1> <Tip> ^<Head>`: a branch that moved is Found with its new Tip and no count, and the
// caller compares the tips. A request no read can answer is ErrInvalidRequest and starts nothing; every other
// failure is an error and the zero value, never a count of zero that would pass for "merged".
func ReadBranchMerge(ctx context.Context, repo string, req BranchMergeRequest) (BranchMerge, error) {
	m, err := doBranchMerge(ctx, repo, req)
	if err != nil {
		return BranchMerge{}, fail("branch merge", err)
	}
	return m, nil
}

func doBranchMerge(ctx context.Context, repo string, req BranchMergeRequest) (BranchMerge, error) {
	if !gitexec.ValidBranchRef("refs/heads/"+req.Branch) || !isHash(req.Tip) || (req.Head != "" && !isHash(req.Head)) {
		return BranchMerge{}, ErrInvalidRequest
	}
	full := "refs/heads/" + req.Branch
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref", Opts: []string{refsFormat},
		Revs: []string{full}, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return BranchMerge{}, err
	}
	records, err := splitRefs(res.Stdout, false)
	if err != nil {
		return BranchMerge{}, err
	}
	var found Ref
	for _, f := range records {
		if r, ok := refOf(RefBranch, f); ok && r.Full == full {
			found = r
		}
	}
	if found.Full == "" {
		return BranchMerge{}, nil
	}
	if found.Commit == "" {
		return BranchMerge{}, ErrUnexpectedOutput
	}
	m := BranchMerge{
		Found: true, Tip: found.Commit, Current: found.Current, Worktree: found.Worktree,
		Upstream: found.Upstream, UpstreamFull: found.UpstreamFull, UpstreamRemote: found.UpstreamRemote,
		Track: found.Track,
	}
	if found.Commit != req.Tip {
		return m, nil
	}
	revs := []string{req.Tip}
	if req.Head != "" {
		revs = append(revs, "^"+req.Head)
	}
	res, err = run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-list",
		Opts: []string{"--count", "--max-count=" + strconv.Itoa(unmergedCap+1)},
		Revs: revs, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return BranchMerge{}, err
	}
	m.NotInHead, m.NotInHeadCapped, err = parseCount(res.Stdout, unmergedCap)
	if err != nil {
		return BranchMerge{}, err
	}
	return m, nil
}
