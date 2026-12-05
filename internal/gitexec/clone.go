package gitexec

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec/rootguard"
	"github.com/anthnel/devdesk/internal/gitversion"
)

// CloneSpec describes one `git clone`. A clone has no repository to run in, so it is not a
// Spec: there is no top to check and no configuration of a repository to read.
type CloneSpec struct {
	// URL is what to clone: a URL or a path. It goes after --end-of-options, so it is never
	// an option, whatever it starts with.
	URL string
	// Dir is the absolute path to clone into. Git refuses one that holds anything.
	Dir string
	// Token is offered over HTTPS to the origin of URL, scoped to it, after the rewrites of the
	// user's own configuration. A clone reads no repository configuration (there is none yet),
	// so nothing can rewrite the URL but the user's own files; a URL that is not http(s) gets
	// none.
	Token string
	// Timeout bounds the whole clone; zero is thirty minutes.
	Timeout time.Duration
	// Git is the version of git the caller detected, as Spec.Git: zero asks git, and a git
	// older than gitversion.Minimum is refused.
	Git gitversion.Version
}

// Clone runs `git clone` under the Network switches: the repository does not exist yet, so
// nothing of it can name a program, but the user's own configuration is read as it is for a
// fetch (their credential helpers, their ssh command, their hooks template) and what the
// clone brings in must not run anything: no hook (core.hooksPath is an empty directory,
// which also covers a template that copied some), no file system monitor, no signing, no
// submodule recursion, no prompt.
//
// It runs in a directory of its own that is not in a repository, with the directories above
// it out of reach (GIT_CEILING_DIRECTORIES), so the configuration of whatever repository
// Dir lies in is not read. In a test binary the guard of the harness applies to Dir
// like it does to every repository (DEVDESK-GG).
func Clone(ctx context.Context, c CloneSpec) (Result, error) {
	started := time.Now()
	res, err := cloneIn(ctx, c)
	res.Elapsed = time.Since(started)
	return res, err
}

func cloneIn(ctx context.Context, c CloneSpec) (Result, error) {
	switch {
	case c.URL == "" || strings.ContainsRune(c.URL, 0):
		return Result{}, invalid("the URL to clone is empty or holds a NUL")
	case !filepath.IsAbs(c.Dir) || strings.ContainsRune(c.Dir, 0):
		return Result{}, invalid("the directory to clone into must be an absolute path with no NUL")
	case c.Timeout < 0:
		return Result{}, invalid("Timeout cannot be negative")
	}
	rootguard.Check(c.Dir)
	timeout := c.Timeout
	if timeout == 0 {
		timeout = cloneTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, err := checkFloor(ctx, c.Git); err != nil {
		return Result{}, err
	}

	hooks, err := emptyHooksDir()
	if err != nil {
		return Result{}, err
	}
	base := os.Environ()
	bootstrap := environment(base, Read, mustProfileConfig(Read, hooks, nil), "")
	// the empty hooks directory is a place no repository is in, and outside any work tree
	// unless the temporary directory itself is one: the ceiling makes sure of it
	cwd := hooks
	entries, err := readConfig(ctx, cwd, bootstrap)
	if err != nil {
		return Result{}, deadline(ctx, err)
	}
	cfg, ssh := profileConfig(Network, hooks, entries)
	ceiling := "GIT_CEILING_DIRECTORIES=" + filepath.Dir(cwd)
	withheld := false
	if c.Token != "" {
		// the token is for the URL being cloned: scoped to its origin, after every rewrite of
		// the user's own configuration (a clone has no repository configuration yet)
		probe := append(environment(base, Network, cfg, ssh), ceiling)
		set, w, err := tokenFor(ctx, cwd, probe, nil, []string{c.URL}, c.Token, "")
		if err != nil {
			return Result{}, deadline(ctx, err)
		}
		withheld = w
		if set != nil {
			cfg = append(cfg, *set)
		}
	}
	env := append(environment(base, Network, cfg, ssh), ceiling)

	stdout, stderr, code, err := execute(ctx, cwd, env, nil, 1<<20, "clone", "--end-of-options", c.URL, c.Dir)
	res := Result{Stdout: stdout, Stderr: maskStderr(stderr, []string{c.URL}), ExitCode: code, TokenWithheld: withheld}
	return finish(ctx, "clone", res, err)
}
