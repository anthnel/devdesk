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
	// Added are the paths the second commit has and the first has not (a switch creates them, or writes them where the
	// work tree may hold an ignored file the branch is about to replace), Removed the ones the first has and the second
	// has not. Every path of an unborn first commit is added. A path that is in neither is in both and differs.
	Added, Removed []string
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
	// was is, for each path of Removed, its mode and object in the first commit: "<mode> <object>".
	was map[string]string
}

const (
	gitlinkMode = "160000"
	absentMode  = "000000"
)

// ReadPathsChangedBetween lists the paths that differ between the commit from and the commit to, both full
// hashes. An empty from is the unborn branch: every path of to differs from nothing. The command is
// `diff-tree -r -z --raw --no-renames <from> <to>`, or `ls-tree -r -z --name-only --full-tree <to>` for no from:
// `diff-tree` compares two trees and can read nothing else (it needs no listing of the configuration, as `diff`
// does, which also compares a work tree), `--no-renames` is what makes a rename list its old path too, and the raw
// form, which prints the mode of each side, is what says a path was a submodule or is new. A submodule is a path
// whose commit differs, never looked into.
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
		spec.Sub, spec.Opts, spec.Revs = "diff-tree", []string{"-r", "-z", "--raw", "--no-renames"}, []string{from, to}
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
	paths, err := wholePaths(out, truncated)
	if err != nil {
		return ChangedSet{}, err
	}
	// from nothing, every path is new
	return ChangedSet{Paths: paths, Added: paths, Truncated: truncated}, nil
}

// parseRawPaths reads the output of `diff-tree -r -z --raw --no-renames`: for each path a record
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
		if fields[0] == absentMode && fields[1] != absentMode {
			set.Added = append(set.Added, parts[i+1])
		}
		if fields[1] == absentMode && fields[0] != absentMode {
			set.Removed = append(set.Removed, parts[i+1])
			if set.was == nil {
				set.was = map[string]string{}
			}
			set.was[parts[i+1]] = fields[0] + " " + fields[2]
		}
	}
	return set, nil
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
	return doRefTip(ctx, repo, "refs/heads/"+branch)
}

// ReadRemoteTip is ReadBranchTip for a remote-tracking reference (GG-30): `rev-parse --verify --quiet
// <full>^{commit}`, the reference being a full `refs/remotes/<remote>/<branch>` (gitexec.ValidRemoteTrackingRef;
// anything else is ErrInvalidRequest and starts nothing). found is false when the reference is not there or is not a
// commit, which is a fact and not a failure.
func ReadRemoteTip(ctx context.Context, repo, full string) (tip string, found bool, err error) {
	if !gitexec.ValidRemoteTrackingRef(full) {
		return "", false, fail("remote tip", ErrInvalidRequest)
	}
	tip, found, err = doRefTip(ctx, repo, full)
	return tip, found, fail("remote tip", err)
}

// doRefTip reads the commit the full reference names, already validated by the caller.
func doRefTip(ctx context.Context, repo, full string) (string, bool, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
		Opts: []string{"--verify", "--quiet"}, Revs: []string{full + "^{commit}"}, MaxOut: maxConfigOutput,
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
