package gitread

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The paths two commits differ on (GG-26a). A switch writes the files that differ between the commit HEAD
// is on and the tip of the branch, and nothing else, so what a work tree holds of its own is in danger
// only where a changed file of the work tree is one of those paths. The read lists them: names only, tree
// to tree, with no file of the work tree read and no content compared.

// maxChangedOutput caps what the list may print: about a hundred thousand paths. It is a variable so that a
// test lowers it instead of filling it.
var maxChangedOutput int64 = 8 << 20

// ChangedSet is the paths that differ between two commits.
type ChangedSet struct {
	// Paths are the paths as git printed them, relative to the top of the work tree, not quoted (the output is
	// NUL-separated), in the order git printed them. A file that was renamed is listed under both names.
	Paths []string
	// Gitlinks are the paths that are a submodule in the first commit and not in the second: a file, a link, a
	// directory of tracked files or nothing. A switch to the second commit removes what the work tree holds at
	// such a path, and a submodule's own files are not in the status of the repository that holds it (the executor
	// reads a status with the submodule's content ignored), so they may be a work nobody committed. A submodule
	// that stays one, at the same or another commit, is not listed: its work tree is left alone. Always empty for
	// a read from an unborn branch (no first commit).
	Gitlinks []string
	// Truncated says git was stopped at the cap on its output: Paths is what was read before it, and a path that
	// differs may not be in it.
	Truncated bool
}

const gitlinkMode = "160000"

// ReadPathsChangedBetween lists the paths that differ between the commit from and the commit to, both full
// hashes. An empty from is the unborn branch: every path of to differs from nothing. The command is
// `diff --raw -z --no-renames <from> <to>`, or `ls-tree -r -z --name-only --full-tree <to>` for no from:
// `--no-renames` is what makes a rename list its old path too, and the raw form, which prints the mode of each
// side, is what says a path was a submodule. The executor adds `--no-ext-diff --no-textconv` and the submodule
// setting as for any diff. A submodule is a path whose commit differs, never looked into.
func ReadPathsChangedBetween(ctx context.Context, repo, from, to string) (ChangedSet, error) {
	v, err := doPathsChanged(ctx, repo, from, to)
	return v, fail("changed paths", err)
}

func doPathsChanged(ctx context.Context, repo, from, to string) (ChangedSet, error) {
	if !isHash(to) || (from != "" && !isHash(from)) {
		return ChangedSet{}, ErrInvalidRequest
	}
	spec := gitexec.Spec{Repo: repo, Profile: gitexec.Read, MaxOut: maxChangedOutput}
	if from == "" {
		spec.Sub, spec.Opts, spec.Revs = "ls-tree", []string{"-r", "-z", "--name-only", "--full-tree"}, []string{to}
	} else {
		spec.Sub, spec.Opts, spec.Revs = "diff", []string{"--raw", "-z", "--no-renames"}, []string{from, to}
	}
	res, err := run(ctx, spec)
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return ChangedSet{}, err
	}
	if from == "" {
		return parseChangedPaths(res.Stdout, cut)
	}
	return parseRawPaths(res.Stdout, cut)
}

// parseChangedPaths reads NUL-terminated paths. On an output that was cut, what follows the last NUL is half
// a path and is dropped; on one that was not, anything that does not end in a NUL is ErrUnexpectedOutput.
func parseChangedPaths(out string, truncated bool) (ChangedSet, error) {
	if out == "" {
		return ChangedSet{Truncated: truncated}, nil
	}
	parts := strings.Split(out, "\x00")
	if parts[len(parts)-1] != "" && !truncated {
		return ChangedSet{}, ErrUnexpectedOutput
	}
	set := ChangedSet{Truncated: truncated}
	for _, p := range parts[:len(parts)-1] {
		if p == "" {
			return ChangedSet{}, ErrUnexpectedOutput
		}
		set.Paths = append(set.Paths, p)
	}
	return set, nil
}

// parseRawPaths reads the output of `diff --raw -z --no-renames`: for each path a record
// `:<mode> <mode> <object> <object> <status>` and the path, both NUL-terminated. A record cut by the cap is
// dropped; on an output that was not cut, a record that is not in the shape is ErrUnexpectedOutput.
func parseRawPaths(out string, truncated bool) (ChangedSet, error) {
	if out == "" {
		return ChangedSet{Truncated: truncated}, nil
	}
	parts := strings.Split(out, "\x00")
	if parts[len(parts)-1] != "" && !truncated {
		return ChangedSet{}, ErrUnexpectedOutput
	}
	parts = parts[:len(parts)-1]
	set := ChangedSet{Truncated: truncated}
	for i := 0; i < len(parts); i += 2 {
		if i+1 >= len(parts) {
			if !truncated {
				return ChangedSet{}, ErrUnexpectedOutput
			}
			break // a header whose path the cap cut
		}
		fields := strings.Fields(strings.TrimPrefix(parts[i], ":"))
		if !strings.HasPrefix(parts[i], ":") || len(fields) != 5 || parts[i+1] == "" {
			return ChangedSet{}, ErrUnexpectedOutput
		}
		set.Paths = append(set.Paths, parts[i+1])
		if fields[0] == gitlinkMode && fields[1] != gitlinkMode {
			set.Gitlinks = append(set.Gitlinks, parts[i+1])
		}
	}
	return set, nil
}

// ReadLFSFilterDeclared says whether a configuration file, of any scope, gives the `lfs` filter driver a
// program: one `config --get-regexp` and nothing over the tracked paths, which `LFSInUse` also reads.
func ReadLFSFilterDeclared(ctx context.Context, repo string) (bool, error) {
	v, err := lfsFilterDefined(ctx, repo)
	return v, fail("lfs filter", err)
}

// ReadBranchTip reads the commit a local branch is on right now: `rev-parse --verify --quiet
// refs/heads/<branch>^{commit}`. found is false when the branch does not exist (a branch deleted since the
// view listed it), which is a fact and not a failure. The name must be one a reference can have.
func ReadBranchTip(ctx context.Context, repo, branch string) (tip string, found bool, err error) {
	tip, found, err = doBranchTip(ctx, repo, branch)
	return tip, found, fail("branch tip", err)
}

func doBranchTip(ctx context.Context, repo, branch string) (string, bool, error) {
	if !gitexec.ValidBranchRef("refs/heads/" + branch) {
		return "", false, ErrInvalidRequest
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
		Opts: []string{"--verify", "--quiet"}, Revs: []string{"refs/heads/" + branch + "^{commit}"}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	tip := strings.TrimRight(res.Stdout, "\n")
	if !isHash(tip) {
		return "", false, ErrUnexpectedOutput
	}
	return tip, true, nil
}
