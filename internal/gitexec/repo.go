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
)

// verifyRepo refuses a directory that is not the top of a work tree, or the git
// directory of a bare repository: a command given a subdirectory, a neighbour or a path
// that a gitfile or core.worktree redirects would act on another repository than the one
// named. The answer of git is compared by file identity, so links, case and the
// spelling of the path do not matter.
func verifyRepo(ctx context.Context, repo string, env []string) error {
	_, err := identify(ctx, repo, env, false)
	return err
}

// Inspection is what Inspect learned about a repository from the one command that also checked
// it. The paths are as git printed them, raw: GitDir is absolute, CommonDir may be relative to
// the repository (".git") and is the git directory itself outside a linked work tree.
type Inspection struct {
	// Bare says the repository has no work tree.
	Bare bool
	// Shallow says its history stops at a boundary.
	Shallow bool
	// GitDir is the absolute path of the git directory.
	GitDir string
	// CommonDir is the git directory the work trees of the repository share.
	CommonDir string
	// Elapsed is the time Inspect took, the checks of the repository included.
	Elapsed time.Duration
	// Processes is the number of git processes Inspect started: one. The probe of the
	// version of git is not counted (see Result.Processes).
	Processes int
}

// Inspect checks that repo is the top of a repository, with every refusal of verifyRepo (a
// subdirectory, a neighbour, a gitfile or core.worktree that redirects, a repository git does
// not trust), and answers what the same command says about it. It is the check Run makes before
// any command plus the facts a caller would otherwise ask a second `rev-parse` for, in ONE
// process under the Read profile's switches: it starts no program of the repository, since
// `rev-parse` runs none.
//
// The command is `rev-parse --is-bare-repository --is-shallow-repository --absolute-git-dir
// --git-common-dir --show-toplevel`: four options the Read rules of `rev-parse` already list,
// in the one order that keeps verifyRepo's reading (a bare repository answers the first four
// lines, then `--show-toplevel` fails). It is built here, like verifyRepo's, and not through a
// Spec, because it is the check itself, which a Spec cannot make of itself.
//
// An error is ErrWrongRepository, one of the refusals of the version of git, a timeout
// (ErrTimeout) or the cancellation of ctx.
func Inspect(ctx context.Context, repo string) (Inspection, error) {
	started := time.Now()
	var launched launches
	got, err := inspect(ctx, repo, &launched)
	got.Elapsed = time.Since(started)
	got.Processes = int(launched.n.Load())
	return got, err
}

func inspect(ctx context.Context, repo string, launched *launches) (Inspection, error) {
	if !filepath.IsAbs(repo) || strings.ContainsRune(repo, 0) {
		return Inspection{}, invalid("the repository path must be an absolute path with no NUL")
	}
	// In a test binary, a repository the harness did not make panics here, before any process
	// starts (GX-2); outside one this is a no-op.
	rootguard.Check(repo)
	if err := ctx.Err(); err != nil {
		return Inspection{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout(Read))
	defer cancel()
	if _, err := checkFloor(ctx); err != nil {
		return Inspection{}, err
	}
	ctx = context.WithValue(ctx, launchesKey{}, launched)
	hooks, err := emptyHooksDir()
	if err != nil {
		return Inspection{}, err
	}
	env := environment(os.Environ(), Read, mustProfileConfig(Read, hooks, nil), "")
	facts, err := identify(ctx, repo, env, true)
	if err != nil {
		return Inspection{}, deadline(ctx, err)
	}
	return facts, nil
}

// identify runs the one `rev-parse` of the check and compares the top it names with repo. With
// wide it also asks for the shallow flag and the common directory, which sit before the top so
// that a bare repository, which fails on the top, has still answered them.
func identify(ctx context.Context, repo string, env []string, wide bool) (Inspection, error) {
	args := []string{"rev-parse", "--is-bare-repository"}
	if wide {
		args = append(args, "--is-shallow-repository")
	}
	args = append(args, "--absolute-git-dir")
	if wide {
		args = append(args, "--git-common-dir")
	}
	args = append(args, "--show-toplevel")
	out, _, _, err := execute(ctx, repo, env, nil, 16<<10, args...)
	if err != nil && ctx.Err() != nil {
		return Inspection{}, ctx.Err()
	}
	if errors.Is(err, ErrOutputTooLarge) {
		return Inspection{}, fmt.Errorf("%w: git does not find a repository there", ErrWrongRepository)
	}
	// the answers of the options, one a line; a bare repository answers all but the last
	answers := len(args) - 1
	gitDirAt := answers - 2
	if wide {
		gitDirAt = answers - 3
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	var top string
	switch {
	case len(lines) == answers && lines[0] == "false" && err == nil:
		top = lines[answers-1]
	case len(lines) == answers-1 && lines[0] == "true":
		top = lines[gitDirAt]
	default:
		return Inspection{}, fmt.Errorf("%w: git does not find a repository there", ErrWrongRepository)
	}
	if !sameDir(repo, top) {
		return Inspection{}, fmt.Errorf("%w: the top of the repository is not the directory asked for", ErrWrongRepository)
	}
	got := Inspection{Bare: lines[0] == "true", GitDir: lines[gitDirAt]}
	if wide {
		got.Shallow = lines[1] == "true"
		got.CommonDir = lines[gitDirAt+1]
		if (lines[1] != "true" && lines[1] != "false") || got.GitDir == "" || got.CommonDir == "" {
			return Inspection{}, fmt.Errorf("%w: git answered something unreadable", ErrWrongRepository)
		}
	}
	return got, nil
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
