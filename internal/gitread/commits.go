package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// CommitsRequest asks for one page of the history.
type CommitsRequest struct {
	// Cursor is where the page starts; the zero value is the first page.
	Cursor Cursor
	// PageSize lowers PageSize; zero is PageSize.
	PageSize int
	// MaxCommits lowers MaxCommits; zero is MaxCommits.
	MaxCommits int
}

// ReadCommits reads one page of the history of every local branch, remote branch and tag,
// and of HEAD: `log --topo-order -z --branches --remotes --tags --ignore-missing HEAD`, never `--all`, which
// would add the references of other tools (refs/pull/, refs/notes/, refs/stash). The order is
// topological, children before parents, which is what gitgraph.Layout needs, and it is the
// same on every call for the same references.
//
// A page is `PageSize` commits. The command reads one more to know whether the history goes
// on. A page after the first starts one commit early and checks that this commit is the one the
// cursor names: when it is not, a reference moved since the cursor was made and the page would
// repeat or skip commits, so the read is ErrStaleCursor and the view reads the first page again
// (there is no cursor that stays true while the history changes; one that says so is the safe
// one). No more than MaxCommits are ever read: the page that reaches it says Capped.
func ReadCommits(ctx context.Context, repo string, req CommitsRequest) (CommitPage, error) {
	v, err := doCommits(ctx, repo, req)
	return v, fail("commits", err)
}

func doCommits(ctx context.Context, repo string, req CommitsRequest) (CommitPage, error) {
	c := req.Cursor
	if c.Skip < 0 || (c.Skip > 0) != (c.Last != "") || (c.Last != "" && !isHash(c.Last)) {
		return CommitPage{}, ErrInvalidCursor
	}
	size, limit := capOr(req.PageSize, PageSize), capOr(req.MaxCommits, MaxCommits)
	room := limit - c.Skip
	if room <= 0 {
		return CommitPage{Capped: true}, nil
	}
	n := min(size, room)

	skip, take, verify := c.Skip, n+1, c.Skip > 0 // one more than the page: is there a next one?
	if verify {
		skip, take = skip-1, take+1 // and the commit before it: is it the one the cursor names?
	}
	// HEAD that does not resolve (an unborn branch) is no revision: git refuses it, unless it is told
	// to leave out what does not resolve, which it does in the same command (no `rev-parse` asks
	// first). Only HEAD is a revision here, and it is written by the code.
	opts := []string{"--topo-order", "-z", logFormat, "--branches", "--remotes", "--tags", "--ignore-missing", "--max-count=" + strconv.Itoa(take)}
	if skip > 0 {
		opts = append(opts, "--skip="+strconv.Itoa(skip))
	}
	res, err := run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.Read, Sub: "log", Opts: opts, Revs: []string{"HEAD"}, MaxOut: maxLogOutput})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return CommitPage{}, err
	}
	commits, err := parseLog(res.Stdout, cut)
	if err != nil {
		return CommitPage{}, err
	}
	if verify {
		if len(commits) == 0 || commits[0].Hash != c.Last {
			if cut && len(commits) == 0 {
				return CommitPage{}, ErrRecordTooLarge
			}
			return CommitPage{}, ErrStaleCursor
		}
		commits = commits[1:]
	}
	if cut && len(commits) == 0 {
		return CommitPage{}, ErrRecordTooLarge
	}
	page := CommitPage{Truncated: cut, More: cut}
	if len(commits) > n {
		commits, page.More = commits[:n], true
	}
	page.Commits = commits
	if len(commits) > 0 {
		page.Next = Cursor{Skip: c.Skip + len(commits), Last: commits[len(commits)-1].Hash}
	}
	if page.More && c.Skip+len(commits) >= limit {
		page.More, page.Capped = false, true
	}
	return page, nil
}

// logFormat is the record of a commit: five NUL-separated fields, and the -z of the command
// ends the record with a NUL too. A field cannot hold a NUL (git prints C strings), so the
// count of fields is the structure of the output. git pads and cuts the two free texts to
// a width (`%<(256,trunc)`): a subject of a megabyte costs a kilobyte, and the padding is
// taken off here.
const logFormat = "--format=%H%x00%P%x00%<(128,trunc)%an%x00%at%x00%<(512,trunc)%s"

const logFields = 5

// parseLog reads the output of `log -z` with logFormat. truncated says the output was cut by
// a cap, so that a last record that is not whole is dropped; on an output that was not cut, a
// record that is not whole, or one that is not what the format says, is ErrUnexpectedOutput
// and no commit is returned.
func parseLog(out string, truncated bool) ([]Commit, error) {
	tokens := strings.Split(out, "\x00")
	// the text after the last NUL is the start of a record that was not ended
	if tokens[len(tokens)-1] != "" && !truncated {
		return nil, ErrUnexpectedOutput
	}
	tokens = tokens[:len(tokens)-1]
	whole := len(tokens) / logFields
	if len(tokens)%logFields != 0 && !truncated {
		return nil, ErrUnexpectedOutput
	}
	commits := make([]Commit, 0, whole)
	for i := 0; i < whole; i++ {
		f := tokens[i*logFields : (i+1)*logFields]
		c, ok := commitOf(f)
		if !ok {
			return nil, ErrUnexpectedOutput
		}
		commits = append(commits, c)
	}
	return commits, nil
}

func commitOf(f []string) (Commit, bool) {
	c := Commit{Hash: f[0], Author: strings.TrimRight(f[2], " "), Subject: strings.TrimRight(f[4], " ")}
	if !isHash(c.Hash) {
		return c, false
	}
	if f[1] != "" {
		c.Parents = strings.Split(f[1], " ")
		for _, p := range c.Parents {
			if !isHash(p) {
				return c, false
			}
		}
	}
	at, err := strconv.ParseInt(f[3], 10, 64)
	if err != nil {
		return c, false
	}
	if at >= 0 && at < 1<<40 {
		c.Time = time.Unix(at, 0).UTC()
	}
	return c, true
}

// isHash reports whether s is a full object name in lower-case hexadecimal: 40 digits, or 64
// for a repository that uses SHA-256.
func isHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
