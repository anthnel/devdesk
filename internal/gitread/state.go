package gitread

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
)

// RepoState says what kind of repository this is.
type RepoState struct {
	// Bare says there is no work tree.
	Bare bool
	// Shallow says the history stops at a boundary.
	Shallow bool
	// Linked says the work tree is a linked worktree (its .git is a file).
	Linked bool
	// Partial says the repository is a partial clone: objects are left on a remote.
	Partial bool
}

// ReadState reads the kind of the repository: one `rev-parse` for the bare, shallow and
// linked-worktree facts, and one `config --get-regexp` for the partial clone, started together
// (neither needs the other). The promisor is read as a key of the configuration and is never run.
//
// Its commands go before the others when they wait for a slot (see MaxInFlight): the status and the
// work trees wait for its answer, and a failure of it ends the opening.
func ReadState(ctx context.Context, repo string) (RepoState, error) {
	v, err := doState(gatingReads(ctx), repo)
	return v, fail("state", err)
}

func doState(ctx context.Context, repo string) (RepoState, error) {
	var (
		res     gitexec.Result
		err     error
		partial bool
		perr    error
	)
	together(
		func() {
			res, err = run(ctx, gitexec.Spec{
				Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
				Opts:   []string{"--is-bare-repository", "--is-shallow-repository", "--absolute-git-dir", "--git-common-dir"},
				MaxOut: maxConfigOutput,
			})
		},
		func() { partial, perr = readPartial(ctx, repo) },
	)
	if err != nil {
		return RepoState{}, err
	}
	lines := strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")
	if len(lines) != 4 || !isBool(lines[0]) || !isBool(lines[1]) || lines[2] == "" || lines[3] == "" {
		return RepoState{}, ErrUnexpectedOutput
	}
	s := RepoState{Bare: lines[0] == "true", Shallow: lines[1] == "true"}
	s.Linked = !sameDirectory(lines[2], lines[3], repo)
	if perr != nil {
		return RepoState{}, perr
	}
	s.Partial = partial
	return s, nil
}

func isBool(s string) bool { return s == "true" || s == "false" }

// sameDirectory reports whether the git directory and the common directory are one: in a
// linked worktree the first is inside the second. b may be relative to dir.
func sameDirectory(a, b, dir string) bool {
	if !filepath.IsAbs(b) {
		b = filepath.Join(dir, b)
	}
	if ia, err := os.Stat(a); err == nil {
		if ib, err := os.Stat(b); err == nil {
			return os.SameFile(ia, ib)
		}
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// partialKeys are the keys of a partial clone: the extension, and a remote that is a promisor.
const partialKeys = `^(extensions\.partialclone|remote\..*\.promisor)$`

func readPartial(ctx context.Context, repo string) (bool, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "-z"}, Revs: []string{partialKeys}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // no key matches
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range strings.Split(res.Stdout, "\x00") {
		key, value, hasValue := strings.Cut(entry, "\n")
		switch {
		case key == "":
		case strings.HasPrefix(key, "extensions."):
			return true, nil
		case !hasValue || isTrue(value):
			return true, nil
		}
	}
	return false, nil
}

// isTrue reads a boolean value of git's configuration.
func isTrue(v string) bool {
	switch strings.ToLower(v) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// LazyFetchRisk reports whether a read of this repository on this git may download a missing
// object: a partial clone on a git older than 2.44, which has no GIT_NO_LAZY_FETCH (the
// executor sets it, and an older git ignores it). A version that could not be read is the old
// one. The caller gives the result to ReadDiff, which then refuses with ErrWouldFetch.
func LazyFetchRisk(s RepoState, v gitversion.Version) bool {
	return s.Partial && v.Less(gitversion.Version{Major: 2, Minor: 44})
}
