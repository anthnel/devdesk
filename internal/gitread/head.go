package gitread

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// HeadInfo is what HEAD is.
type HeadInfo struct {
	// Branch is the short name of the current branch; empty when HEAD is detached.
	Branch string
	// Full is the whole name of the branch ("refs/heads/main"); empty when detached.
	Full string
	// Detached says HEAD names a commit and no branch.
	Detached bool
	// Unborn says HEAD names a branch that has no commit yet.
	Unborn bool
	// Commit is the commit HEAD resolves to; empty when unborn.
	Commit string
}

// ReadHead reads where HEAD points: `symbolic-ref --quiet HEAD` (exit 1 when HEAD is detached)
// and `rev-parse --verify --quiet HEAD^{commit}` (exit 1 when the branch has no commit yet),
// started together: the second does not depend on the first.
//
// Its commands go before the others when they wait for a slot (see MaxInFlight): a failure of it
// ends the opening, and the header waits for it.
func ReadHead(ctx context.Context, repo string) (HeadInfo, error) {
	v, err := doHead(gatingReads(ctx), repo)
	return v, fail("head", err)
}

func doHead(ctx context.Context, repo string) (HeadInfo, error) {
	var (
		h      HeadInfo
		res    gitexec.Result
		err    error
		commit string
		ok     bool
		rerr   error
	)
	together(
		func() {
			res, err = run(ctx, gitexec.Spec{
				Repo: repo, Profile: gitexec.Read, Sub: "symbolic-ref",
				Opts: []string{"--quiet"}, Revs: []string{"HEAD"}, MaxOut: maxConfigOutput,
			})
		},
		func() { commit, ok, rerr = resolveHead(ctx, repo) },
	)
	switch {
	case err == nil:
		h.Full = strings.TrimRight(res.Stdout, "\n")
		h.Branch = strings.TrimPrefix(h.Full, "refs/heads/")
		if h.Full == "" {
			return HeadInfo{}, ErrUnexpectedOutput
		}
	case exitCode(err) == 1:
		h.Detached = true
	default:
		return HeadInfo{}, err
	}
	if rerr != nil {
		return HeadInfo{}, rerr
	}
	switch {
	case ok:
		h.Commit = commit
	case h.Detached:
		// a detached HEAD that names no commit is a broken repository, not an empty one
		return HeadInfo{}, ErrUnexpectedOutput
	default:
		h.Unborn = true
	}
	return h, nil
}

// resolveHead returns the commit HEAD resolves to; ok is false when it resolves to none.
func resolveHead(ctx context.Context, repo string) (commit string, ok bool, err error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
		Opts: []string{"--verify", "--quiet"}, Revs: []string{"HEAD^{commit}"}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	commit = strings.TrimRight(res.Stdout, "\n")
	if !isHash(commit) {
		return "", false, ErrUnexpectedOutput
	}
	return commit, true, nil
}

// exitCode is the exit status of a command that ran and failed, and 0 for any other error
// (and for none).
func exitCode(err error) int {
	var ee *gitexec.ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	return 0
}
