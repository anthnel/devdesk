package gitread

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// StashPaths is the paths an apply of a stash entry would create (GG-36b), relative to the top of the work tree and not
// quoted.
type StashPaths struct {
	// Added are the tracked paths the entry has, HEAD has not, and the entry changed since the commit it was made on: a
	// path the entry left as it was is not one git writes.
	Added []string
	// Removed are the tracked paths the entry removes and HEAD still holds as they were when the entry was made: git
	// deletes them with no conflict. A submodule is not listed, git leaves its folder.
	Removed []string
	// Changed are the tracked paths the entry itself changed, a rename being both its names: the paths where git may
	// copy a side of a conflict to another name.
	Changed []string
	// Untracked are the paths of the untracked part of the entry, its third parent.
	Untracked []string
	// Truncated says git was stopped at the cap on its output: a path may be missing from a list.
	Truncated bool
}

// The names of the tree with no entry. `stash push --include-untracked` makes a third parent with it when nothing is
// untracked, so it is not listed.
const (
	emptyTreeSHA1   = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	emptyTreeSHA256 = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
)

// ReadStashPaths reads the paths the entry sha, a full object name, would create and remove: `diff-tree HEAD <sha>` and
// `diff-tree <sha>^1 <sha>` (what the entry itself changed), then `rev-parse <sha>^3^{tree}` and, when the entry has an untracked part, `ls-tree` of that tree.
func ReadStashPaths(ctx context.Context, repo, sha string) (StashPaths, error) {
	v, err := doStashPaths(ctx, repo, sha)
	return v, fail("stash paths", err)
}

func doStashPaths(ctx context.Context, repo, sha string) (StashPaths, error) {
	if !isHash(sha) {
		return StashPaths{}, ErrInvalidRequest
	}
	head, err := doPathsDiff(ctx, repo, "HEAD", sha)
	if err != nil {
		return StashPaths{}, err
	}
	entry, err := doPathsDiff(ctx, repo, sha+"^1", sha)
	if err != nil {
		return StashPaths{}, err
	}
	paths := StashPaths{Changed: entry.Paths, Truncated: head.Truncated || entry.Truncated}
	changed := make(map[string]bool, len(entry.Paths))
	for _, p := range entry.Paths {
		changed[p] = true
	}
	for _, p := range head.Added {
		if changed[p] {
			paths.Added = append(paths.Added, p)
		}
	}
	for _, p := range entry.Removed {
		// the same mode and object on both sides: HEAD has not touched it
		if was, ok := head.was[p]; ok && was == entry.was[p] && !strings.HasPrefix(was, gitlinkMode) {
			paths.Removed = append(paths.Removed, p)
		}
	}

	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
		Opts: []string{"--verify", "--quiet"}, Revs: []string{sha + "^3^{tree}"}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 {
		return paths, nil
	}
	if err != nil {
		return StashPaths{}, err
	}
	tree := strings.TrimRight(res.Stdout, "\n")
	if !isHash(tree) {
		return StashPaths{}, ErrUnexpectedOutput
	}
	if tree == emptyTreeSHA1 || tree == emptyTreeSHA256 {
		return paths, nil
	}

	res, err = run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "ls-tree",
		Opts: []string{"-r", "-z", "--name-only", "--full-tree"}, Revs: []string{tree}, MaxOut: maxChangedOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return StashPaths{}, err
	}
	if paths.Untracked, err = wholePaths(res.Stdout, cut); err != nil {
		return StashPaths{}, err
	}
	paths.Truncated = paths.Truncated || cut
	return paths, nil
}

// doPathsDiff is doPathsChanged for two revisions this file built: HEAD, the entry and its first parent.
func doPathsDiff(ctx context.Context, repo, from, to string) (ChangedSet, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "diff-tree",
		Opts: []string{"-r", "-z", "--raw", "--no-renames"}, Revs: []string{from, to}, MaxOut: maxChangedOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return ChangedSet{}, err
	}
	return parseRawPaths(res.Stdout, cut)
}
