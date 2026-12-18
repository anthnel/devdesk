package gitread

import (
	"context"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// HeadCommit is the commit HEAD is on and its parents, in the order git lists them (the first is the one a commit
// is made on).
type HeadCommit struct {
	// Hash is the full name of the commit; empty when HEAD names no commit yet.
	Hash string
	// Parents are the full names of its parents; none for a root commit.
	Parents []string
	// Born says HEAD names a commit: false for a branch that has none yet.
	Born bool
}

// ReadHeadCommit reads the commit HEAD is on and its parents: ONE `log --max-count=1 -z --format=%H%x00%P
// --ignore-missing HEAD`, 2 processes. HEAD is the first commit `log` shows whatever the dates are and however many
// commits other branches hold, so nothing searches a page of the history for it (GG-33a: a commit is proved made by
// HEAD having advanced AND its first parent being the HEAD from before). A HEAD that names no commit yet is
// (HeadCommit{}, nil), as ReadCommits leaves it out; a detached HEAD is read the same way. An output that is not the
// shape the format says is ErrUnexpectedOutput and nothing is returned.
func ReadHeadCommit(ctx context.Context, repo string) (HeadCommit, error) {
	v, err := doHeadCommit(ctx, repo)
	return v, fail("head commit", err)
}

func doHeadCommit(ctx context.Context, repo string) (HeadCommit, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "log",
		Opts: []string{"--max-count=1", "-z", "--format=%H%x00%P", "--ignore-missing"}, Revs: []string{"HEAD"},
		MaxOut: maxConfigOutput,
	})
	if err != nil {
		return HeadCommit{}, err
	}
	return parseHeadCommit(res.Stdout)
}

// parseHeadCommit reads the output of ReadHeadCommit: nothing for a HEAD with no commit, else `<hash> NUL <parents
// separated by spaces> NUL` (the -z ends the record). A field cannot hold a NUL, so the count of fields is the shape.
func parseHeadCommit(out string) (HeadCommit, error) {
	if out == "" {
		return HeadCommit{}, nil
	}
	f := strings.Split(out, "\x00")
	if len(f) != 3 || f[2] != "" || !isHash(f[0]) {
		return HeadCommit{}, ErrUnexpectedOutput
	}
	c := HeadCommit{Hash: f[0], Born: true}
	if f[1] != "" {
		c.Parents = strings.Split(f[1], " ")
		for _, p := range c.Parents {
			if !isHash(p) {
				return HeadCommit{}, ErrUnexpectedOutput
			}
		}
	}
	return c, nil
}
