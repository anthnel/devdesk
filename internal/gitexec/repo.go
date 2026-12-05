package gitexec

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// verifyRepo refuses a directory that is not the top of a work tree, or the git
// directory of a bare repository: a command given a subdirectory, a neighbour or a path
// that a gitfile or core.worktree redirects would act on another repository than the one
// named. The answer of git is compared by file identity, so links, case and the
// spelling of the path do not matter.
func verifyRepo(ctx context.Context, repo string, env []string) error {
	out, _, _, err := execute(ctx, repo, env, nil, 4<<10, "rev-parse", "--is-bare-repository", "--absolute-git-dir", "--show-toplevel")
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	// a bare repository answers the first two lines, then fails on the third
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	var top string
	switch {
	case len(lines) == 3 && lines[0] == "false" && err == nil:
		top = lines[2]
	case len(lines) == 2 && lines[0] == "true":
		top = lines[1]
	default:
		return fmt.Errorf("%w: git does not find a repository there", ErrWrongRepository)
	}
	if !sameDir(repo, top) {
		return fmt.Errorf("%w: the top of the repository is not the directory asked for", ErrWrongRepository)
	}
	return nil
}

func sameDir(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}
