package git

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// FileState is what git knows about one file: whether an edit to it can be
// undone with git, and whether that undoing would also take the user's own
// uncommitted work.
type FileState int

const (
	// FileOutsideRepo: the file is not in a git working copy. Nothing records
	// what it held before.
	FileOutsideRepo FileState = iota
	// FileUntracked: in a working copy, but git has never been told about it (or
	// ignores it). No history holds its previous content either.
	FileUntracked
	// FileModified: tracked, with changes not yet committed. `git checkout` would
	// undo an edit and the user's own changes together.
	FileModified
	// FileClean: tracked and identical to HEAD. Any edit can be seen with
	// `git diff` and undone with `git checkout`.
	FileClean
)

// stateTimeout bounds the whole of StateOf.
var stateTimeout = 5 * time.Second

// StateOf reports what git knows about the file at path.
//
// A directory that is not a working copy is an answer (FileOutsideRepo), not an
// error; anything else git refuses — a repository it will not open, git missing
// — is returned, because it is not the same fact and reading it as "outside a
// repository" would tell the user their file has no safety net when it might.
func StateOf(path string) (FileState, error) {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return FileOutsideRepo, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), stateTimeout)
	defer cancel()

	loc, err := gitexec.Locate(ctx, dir)
	if err != nil {
		if errors.Is(err, gitexec.ErrNotARepository) {
			return FileOutsideRepo, nil
		}
		return FileOutsideRepo, err
	}
	if name == "" {
		// a directory: git has no file to track here
		return FileUntracked, nil
	}
	// The file as the repository's top knows it: the command runs there, not in the directory
	// of the file, and the prefix is how git itself spelled the way from one to the other
	// (links and all). The name is a path, read literally: `*` and `:(top)` are file names.
	paths := []string{loc.Prefix + name}
	if _, err := run(ctx, call{repo: loc.Top, profile: gitexec.Read, sub: "ls-files",
		opts: []string{"--error-unmatch"}, paths: paths}); err != nil {
		if ctx.Err() != nil {
			return FileOutsideRepo, ctx.Err()
		}
		// A path git does not track is a failure of the command, by design.
		return FileUntracked, nil
	}
	out, err := run(ctx, call{repo: loc.Top, profile: gitexec.Read, sub: "status",
		opts: []string{"--porcelain"}, paths: paths})
	if err != nil {
		return FileClean, err
	}
	if strings.TrimSpace(out) != "" {
		return FileModified, nil
	}
	return FileClean, nil
}
