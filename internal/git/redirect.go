package git

import (
	"errors"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// RedirectedCause is what a view says when a command that was sent the forge token failed because the forge
// answered with a redirect: the token never follows one (DEVDESK-1031), so the remote's URL must be its final
// one. Fixed words: no URL (git's line names it, a query included), no token. It is lower case to follow
// "Failed to <kind> <target> — ".
const RedirectedCause = "the forge redirected this remote: set its final URL"

// ErrForgeRedirected is what ForgeRedirected looks for: the error of a clone, of a sync's fetch or of a remote
// archive that the forge redirected matches it with errors.Is.
var ErrForgeRedirected = errors.New(RedirectedCause)

// ForgeRedirected says whether err comes from a command that was sent the forge token and that the forge
// answered with a redirect it did not follow. Only such a command: a redirect without a token is followed by
// git and never reaches this.
func ForgeRedirected(err error) bool {
	return errors.Is(err, ErrForgeRedirected) || gitexec.TokenRedirected(err)
}

// redirectedError is the executor's error of a redirected command, with RedirectedCause as its text: git's
// own line names the URL, and what the user can do is the same whatever it says.
type redirectedError struct{ err error }

func (e *redirectedError) Error() string        { return RedirectedCause }
func (e *redirectedError) Is(target error) bool { return target == ErrForgeRedirected }
func (e *redirectedError) Unwrap() error        { return e.err }

// redirected wraps err when the executor says the forge redirected the command, and returns it as it is
// otherwise.
func redirected(err error) error {
	if gitexec.TokenRedirected(err) {
		return &redirectedError{err: err}
	}
	return err
}
