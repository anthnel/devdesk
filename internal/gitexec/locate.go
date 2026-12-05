package gitexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec/rootguard"
	"github.com/anthnel/devdesk/internal/gitversion"
)

// ErrNotARepository is returned by Locate for a directory that is in no repository: the
// answer "not under git", as opposed to a repository git refused to open (an owner it does
// not trust) or a git that could not be started.
var ErrNotARepository = errors.New("gitexec: not in a git repository")

// Location is where a directory sits in its repository.
type Location struct {
	// Top is the top of the work tree, or the git directory of a bare repository: what
	// Spec.Repo must be.
	Top string
	// Prefix is the path of the directory below Top, slash-separated with a trailing slash,
	// empty at the top and in a bare repository. Joined to a file name it is a path a
	// command run at Top reads, whatever links lead to the directory.
	Prefix string
	// Bare says Top is the git directory of a bare repository.
	Bare bool
}

// Locate finds the repository a directory belongs to, which Run cannot do: it acts on the
// top of a repository and nothing else. It runs `rev-parse` under the Read switches (it
// starts no program of the repository), bounded by ctx and by the Read profile's timeout.
// A directory that is in no repository is ErrNotARepository; any other refusal of git is an
// *ExitError.
func Locate(ctx context.Context, dir string) (Location, error) {
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		return Location{}, invalid("the directory must be an absolute path with no NUL")
	}
	rootguard.Check(dir)
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout(Read))
	defer cancel()
	if _, err := checkFloor(ctx, gitversion.Version{}); err != nil {
		return Location{}, err
	}
	hooks, err := emptyHooksDir()
	if err != nil {
		return Location{}, err
	}
	env := environment(os.Environ(), Read, mustProfileConfig(Read, hooks, nil), "")
	out, stderr, code, err := execute(ctx, dir, env, nil, 4<<10,
		"rev-parse", "--is-bare-repository", "--absolute-git-dir", "--show-toplevel", "--show-prefix")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	switch {
	case ctx.Err() != nil:
		return Location{}, deadline(ctx, ctx.Err())
	case len(lines) >= 2 && lines[0] == "true":
		// a bare repository answers the first two lines, then fails on the third
		return Location{Top: filepath.FromSlash(lines[1]), Bare: true}, nil
	case err == nil && len(lines) == 4 && lines[0] == "false":
		return Location{Top: filepath.FromSlash(lines[2]), Prefix: lines[3]}, nil
	case err == nil:
		return Location{}, fmt.Errorf("%w: git answered something unreadable", ErrWrongRepository)
	case isNotARepository(stderr):
		return Location{}, ErrNotARepository
	}
	return Location{}, &ExitError{Sub: "rev-parse", Code: code, Detail: lastLine(maskStderr(stderr, nil))}
}

// isNotARepository reads git's own words for "this directory is in no repository": the
// text is English because every command runs with LC_ALL=C. A directory on another file
// system than its parents gets "Stopping at filesystem boundary" instead.
func isNotARepository(stderr string) bool {
	msg := strings.ToLower(stderr)
	return strings.Contains(msg, "not a git repository") || strings.Contains(msg, "stopping at filesystem boundary")
}

// Init makes dir a repository, for a command that works in a repository of its own that
// nobody else touches (a throwaway directory). The directory must exist and be empty, so
// this can never re-initialise a repository, and no template is copied: the hooks and the
// files a configured init.templateDir would add are not wanted in a repository that is
// only a place to fetch into.
func Init(ctx context.Context, dir string) error {
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		return invalid("the directory must be an absolute path with no NUL")
	}
	rootguard.Check(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return invalid("the directory cannot be read")
	}
	if len(entries) > 0 {
		return invalid("the directory is not empty")
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout(Read))
	defer cancel()
	if _, err := checkFloor(ctx, gitversion.Version{}); err != nil {
		return err
	}
	hooks, err := emptyHooksDir()
	if err != nil {
		return err
	}
	env := environment(os.Environ(), WriteLocal, mustProfileConfig(WriteLocal, hooks, nil), "")
	_, stderr, code, err := execute(ctx, dir, env, nil, 4<<10, "init", "--quiet", "--template=")
	if err != nil {
		if ctx.Err() != nil {
			return deadline(ctx, ctx.Err())
		}
		return &ExitError{Sub: "init", Code: code, Detail: lastLine(maskStderr(stderr, nil))}
	}
	return nil
}

// cloneTimeout bounds a clone that gave no Timeout: a large repository over a slow link is
// slow, and a stalled transfer ends by itself after a minute without data
// (http.lowSpeedTime), so this is the ceiling of a transfer that keeps moving.
const cloneTimeout = 30 * time.Minute
