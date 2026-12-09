package gitread

import (
	"context"
	"errors"
	"strconv"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The local branches HEAD already holds (GG-29b), in ONE command, for `P` of the Branches level. "Merged" is exactly
// what ReadBranchMerge counts as zero commits not in HEAD: git's `--merged=<commit>` lists the references whose tip
// is reachable from the commit, which is `rev-list --count <tip> ^<commit>` being 0.

// mergedCap is the number of branches the read keeps, a variable so that a test lowers it instead of filling it.
var mergedCap = MaxRefs

// MergedBranches is what ReadMergedBranches found.
type MergedBranches struct {
	// Branches are the local branches whose tip HEAD holds, the current one and a branch at HEAD included, as ReadRefs
	// gives them (every field), sorted by Full.
	Branches []Ref
	// Truncated says there are more than the cap: Branches holds the first ones by name.
	Truncated bool
}

// ReadMergedBranches lists the local branches whose tip the commit head holds, with one `for-each-ref` of the
// namespace of the local branches. head is the FULL hash of HEAD as the view displays it: a name would be read by git
// as a reference, so anything else, and an unborn HEAD, is ErrInvalidRequest and starts nothing. Every other failure
// is an error and the zero MergedBranches, never an empty list that would read as "nothing to prune".
func ReadMergedBranches(ctx context.Context, repo, head string) (MergedBranches, error) {
	m, err := doMergedBranches(ctx, repo, head)
	if err != nil {
		return MergedBranches{}, fail("merged branches", err)
	}
	return m, nil
}

func doMergedBranches(ctx context.Context, repo, head string) (MergedBranches, error) {
	if !isHash(head) {
		return MergedBranches{}, ErrInvalidRequest
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref",
		// one more than the cap: reaching it means there are branches the command did not list
		Opts:   []string{refsFormat, "--sort=refname", "--merged=" + head, "--count=" + strconv.Itoa(mergedCap+1)},
		Revs:   []string{RefBranch.namespace()},
		MaxOut: maxRefsOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return MergedBranches{}, err
	}
	records, err := splitRefs(res.Stdout, cut)
	if err != nil {
		return MergedBranches{}, err
	}
	var m MergedBranches
	for _, f := range records {
		r, ok := refOf(RefBranch, f)
		if !ok || r.Commit == "" {
			// git was asked for refs/heads/ alone and a branch holds a commit: anything else is not the shape
			return MergedBranches{}, ErrUnexpectedOutput
		}
		m.Branches = append(m.Branches, r)
	}
	if cut || len(m.Branches) > mergedCap {
		m.Truncated = true
	}
	if len(m.Branches) > mergedCap {
		m.Branches = m.Branches[:mergedCap]
	}
	return m, nil
}
