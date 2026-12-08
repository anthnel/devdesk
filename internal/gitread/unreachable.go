package gitread

import (
	"context"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The commits a switch from a detached HEAD would leave on no branch (GG-27): the commits reachable from
// the commit HEAD is on that no local branch, tag, remote branch or stash carries, so that only the reflog
// could find them again.

// MaxUnreachable is the count past which the read stops. The sentence of the question says "More than 1000
// commits", so the number is part of what the user reads.
const MaxUnreachable = 1000

// unreachableCap is the cap in force, a variable so that a test lowers it instead of filling it.
var unreachableCap = MaxUnreachable

// Unreachable is the commits no reference carries.
type Unreachable struct {
	// Count is the number of commits on no reference. When Capped it is the cap, a lower bound.
	Count int
	// Capped says there are more than the cap.
	Capped bool
	// Subject is the subject of the commit asked about, as git printed it (raw: the view makes it
	// drawable). It is empty when Count is 0.
	Subject string
}

// ReadUnreachable counts the commits reachable from commit, a full hash, that no branch, tag, remote branch
// or stash carries. The command is `rev-list --count --max-count=<cap+1> --not --branches --tags --remotes
// --not <commit> ^<stash>...`: the namespaces sit between the two toggles, so what they reach is excluded,
// and the commit and the negated stash commits come after the second one. `--all` is never asked for: it
// names HEAD, and the HEAD of every work tree, so nothing would ever be left behind. A stash entry keeps the
// commits it was made on, so the stash list is read here, fresh, and never taken from the list a view shows.
// A subject is read (`log`) only when something is left behind.
//
// Every failure is an error with no number: a count git could not give is never a zero, which would pass
// for "nothing is left behind". A list of stashes that was cut proves nothing either way, so it is refused.
func ReadUnreachable(ctx context.Context, repo, commit string) (Unreachable, error) {
	v, err := doUnreachable(ctx, repo, commit)
	return v, fail("unreachable", err)
}

func doUnreachable(ctx context.Context, repo, commit string) (Unreachable, error) {
	if !isHash(commit) {
		return Unreachable{}, ErrInvalidRequest
	}
	stashes, err := doStashes(ctx, repo)
	if err != nil {
		return Unreachable{}, err
	}
	if stashes.Truncated {
		return Unreachable{}, ErrUnexpectedOutput
	}
	revs := []string{commit}
	for _, e := range stashes.Entries {
		revs = append(revs, "^"+e.Commit)
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-list",
		Opts: []string{"--count", "--max-count=" + strconv.Itoa(unreachableCap+1),
			"--not", "--branches", "--tags", "--remotes", "--not"},
		Revs: revs, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return Unreachable{}, err
	}
	count, capped, err := parseCount(res.Stdout, unreachableCap)
	if err != nil {
		return Unreachable{}, err
	}
	if count == 0 {
		return Unreachable{}, nil
	}
	res, err = run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "log",
		Opts: []string{"--max-count=1", "--format=%s", "-z"}, Revs: []string{commit}, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return Unreachable{}, err
	}
	subject, ok := strings.CutSuffix(res.Stdout, "\x00")
	if !ok {
		return Unreachable{}, ErrUnexpectedOutput
	}
	return Unreachable{Count: count, Capped: capped, Subject: subject}, nil
}

// parseCount reads the output of `rev-list --count`: one decimal number and its line feed, no sign, no leading
// zero, nothing else. The command was told to stop at limit+1, so a larger number is not what git was asked for
// and is refused; limit+1 is the cap, reported as limit with capped set.
func parseCount(out string, limit int) (count int, capped bool, err error) {
	digits, ok := strings.CutSuffix(out, "\n")
	if !ok || digits == "" || (len(digits) > 1 && digits[0] == '0') {
		return 0, false, ErrUnexpectedOutput
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false, ErrUnexpectedOutput
		}
	}
	n, convErr := strconv.Atoi(digits)
	if convErr != nil || n > limit+1 {
		return 0, false, ErrUnexpectedOutput
	}
	if n > limit {
		return limit, true, nil
	}
	return n, false, nil
}
