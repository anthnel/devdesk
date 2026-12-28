package git

import (
	"context"
	"errors"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// Everything this package asks git goes through internal/gitexec (GX-5, DEVDESK-906): the
// one place that starts it, with a profile that says what is switched off around each
// command. Nothing here builds an argument list by hand or reads the environment: a
// reference or a path from a repository is a Rev or a Path of a Spec, never an option, and
// no hook, filter driver or program the repository's configuration names runs.

// ErrOutputTooLarge is returned when a command wrote more than it was allowed.
var ErrOutputTooLarge = gitexec.ErrOutputTooLarge

// call is one command: a repository, what it may do, and its parts.
type call struct {
	repo    string
	profile gitexec.Profile
	sub     string
	opts    []string
	revs    []string
	paths   []string
	token   string
	maxOut  int64
}

// run starts the command and returns its standard output. A command that ran and failed
// is reported by the reason git gave (see reason); a refusal of the executor, a timeout and
// the end of the context are returned as they are.
func run(ctx context.Context, c call) (string, error) {
	res, err := gitexec.Run(ctx, gitexec.Spec{
		Repo: c.repo, Profile: c.profile, Sub: c.sub, Opts: c.opts, Revs: c.revs, Paths: c.paths,
		Token: c.token, MaxOut: c.maxOut,
	})
	if err != nil {
		return "", reason(res, err)
	}
	return res.Stdout, nil
}

// read is a command that only looks at the repository.
func read(ctx context.Context, repo, sub string, opts []string, revs ...string) (string, error) {
	return run(ctx, call{repo: repo, profile: gitexec.Read, sub: sub, opts: opts, revs: revs})
}

// reason is the error a caller shows: for a command that ran and failed, the line of git's
// standard error that says why (see lastLine), which is what the row's Detail column and a
// footer message have always shown. Anything else is the executor's own error.
func reason(res gitexec.Result, err error) error {
	var exit *gitexec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	if exit.TokenRedirected {
		// git's line names the URL; the fixed cause says what to do (redirect.go)
		return redirected(err)
	}
	if line := lastLine(res.Stderr); line != "" {
		return errors.New(line)
	}
	return err
}
