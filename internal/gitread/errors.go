package gitread

import (
	"context"
	"errors"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// ErrUnreadableRepository is the class of a read that git started and could not finish: an object a
// reference names is missing, a reference has a name git does not accept, a pack is damaged. It is
// also the class of every other failure of git that has no class of its own, so it says nothing
// finer than "the repository could not be read": the view adds the first line of LogText. It is
// the answer of a read that fails closed: one such element makes git refuse to list the rest, and nothing
// here lists the rest without it (see the limits in docs/architecture/git-graph.md, "Reading").
var ErrUnreadableRepository = errors.New("gitread: the repository could not be read")

// ReadError is the error of a read. Its text is fixed: the name of the read and a sentence that
// says what class of failure it was. It holds nothing of git's own words, since the last line of
// git's standard error names a branch, a tag or a path of the repository; those words are in
// LogText, which the view writes to its log after making them drawable.
//
// errors.Is finds the class: ErrUnreadableRepository, context.Canceled, context.DeadlineExceeded
// (gitexec.ErrTimeout is one), gitexec.ErrWrongRepository. Unwrap gives that class and never the
// *gitexec.ExitError that carries git's line.
type ReadError struct {
	// Op is the read: "commits", "status", "references", "head", "state", "stashes", "worktrees", "diff".
	Op    string
	class error
	cause error
}

func (e *ReadError) Error() string { return "gitread: " + e.Op + ": " + e.sentence() }

func (e *ReadError) sentence() string {
	switch {
	case errors.Is(e.class, context.Canceled):
		return "cancelled"
	case errors.Is(e.class, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(e.class, gitexec.ErrWrongRepository):
		return "not the top of a repository"
	}
	return "the repository could not be read"
}

// Unwrap is the class of the failure, never its cause.
func (e *ReadError) Unwrap() error { return e.class }

// LogText is the text of the cause, as git and gitexec worded it: it may name a branch, a tag or a
// path of the repository, and bytes that are not fit for a terminal. A caller that shows it makes
// it drawable first (components.Printable, a mask for credentials, a cut). It belongs in the log,
// and the view puts its first line in the footer, in that form, after a fixed phrase.
func (e *ReadError) LogText() string {
	if e.cause == nil {
		return e.Error()
	}
	return e.cause.Error()
}

// fail turns the error of the read named op into the error the package returns: the errors of
// this package, which are fixed sentences already, pass as they are, and any other becomes a
// *ReadError of its class.
func fail(op string, err error) error {
	switch {
	case err == nil:
		return nil
	case isOwn(err):
		return err
	}
	class := ErrUnreadableRepository
	for _, known := range []error{context.Canceled, context.DeadlineExceeded, gitexec.ErrWrongRepository} {
		if errors.Is(err, known) {
			class = known
			break
		}
	}
	return &ReadError{Op: op, class: class, cause: err}
}

func isOwn(err error) bool {
	for _, own := range []error{ErrStaleCursor, ErrInvalidCursor, ErrUnexpectedOutput, ErrRecordTooLarge, ErrWouldFetch, ErrInvalidRequest} {
		if err == own {
			return true
		}
	}
	var re *ReadError
	return errors.As(err, &re)
}
