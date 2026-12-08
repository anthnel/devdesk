package gitview

import (
	"context"
	"errors"
	"log"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The question of a switch from a detached HEAD (GG-27, DEVDESK-929): the confirmation is asked when commits
// would be left on no branch, and only then. What is true of them is read once, in the Cmd that precedes the
// decision, for the commit HEAD is on (never in Update, Rule 110), and once more in the Run right before git:
// what the user was told must still be true when the switch starts.

// behindState says what a read of the commits on no reference found.
type behindState int

const (
	// behindNone: every commit is carried by a reference, so there is nothing to say.
	behindNone behindState = iota
	// behindSome: commits are on no reference.
	behindSome
	// behindUnknown: the read failed. It is never taken for behindNone, which would pass for a clean answer.
	behindUnknown
)

// leftBehind is what the question knows of the commits a switch would leave on no branch.
type leftBehind struct {
	state   behindState
	count   int
	capped  bool
	subject string
}

// asks says the confirmation must be opened for the commits, whatever the work tree holds.
func (l leftBehind) asks() bool { return l.state != behindNone }

// errNoUnreachableRead is what a reader with no read of the commits left behind says: a test's reader, never the
// product's (TestTheProductionReaderHoldsTheUnreachableRead).
var errNoUnreachableRead = errors.New("no read of the commits left on no branch")

// readLeftBehind reads the commits of commit that no reference carries. A read that fails (or has no reader)
// is behindUnknown, with the error that says why: the question is then the generic one, never a guessed zero, and
// the caller decides what to do with the cause.
func readLeftBehind(ctx context.Context, reads reader, repo, commit string) (leftBehind, error) {
	if reads.unreachable == nil {
		return leftBehind{state: behindUnknown}, errNoUnreachableRead
	}
	u, err := reads.unreachable(ctx, repo, commit)
	switch {
	case err != nil:
		return leftBehind{state: behindUnknown}, err
	case u.Count == 0:
		return leftBehind{}, nil
	}
	return leftBehind{state: behindSome, count: u.Count, capped: u.Capped, subject: u.Subject}, nil
}

// logLeftBehindFailure leaves the line of a read that failed in the journal (a cancellation is no failure). It is
// called from the Cmd that made the read, never from Update, and names no path or name of the repository: git's
// own words are made drawable first.
func logLeftBehindFailure(ctx context.Context, err error) {
	if err == nil || ctx.Err() != nil {
		return
	}
	log.Printf("ERROR [ui/gitgraph] read commits left on no branch: %s", gitgraph.Drawable(logText(err)))
}

// stillTrue says what the Run reads now does not contradict what the user was told: nothing left behind is
// always harmless (the question over-warned, nothing is lost), and anything else must be exactly what the
// question said, an unreadable answer included.
func (now leftBehind) stillTrue(told leftBehind) bool {
	return now.state == behindNone || now == told
}

// lines are the sentences of the confirmation, none for a carried commit.
func (l leftBehind) lines(short string) []string {
	switch l.state {
	case behindSome:
		return []string{gitgraph.LeftBehind(l.count, l.capped, short, l.subject), gitgraph.KeepThemHint(short)}
	case behindUnknown:
		return []string{gitgraph.LeftBehindUnknown(short)}
	}
	return nil
}
