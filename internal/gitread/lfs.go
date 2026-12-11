package gitread

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// MaxLFSPaths is the number of tracked paths LFSInUse examines. Past it the answer says it is not
// complete (LFSUse.Complete), and the count is a lower bound.
const MaxLFSPaths = 250_000

// The caps on what git may print to the two reads of LFSInUse. They are variables only so that a
// test lowers one instead of filling it.
var (
	maxLFSListOutput int64 = 32 << 20
	maxLFSAttrOutput int64 = 64 << 20
	maxLFSPaths            = MaxLFSPaths
)

// lfsFilterKeys are the settings that make git run a Git LFS program on a file: the three programs
// of the `lfs` filter driver. A filter that is declared in no file does nothing, whatever a
// `.gitattributes` says (git stores and checks out the file as it is).
const lfsFilterKeys = `^filter\.lfs\.(clean|smudge|process)$`

// LFSUse says how a repository uses Git LFS, from what git itself would use to decide: the
// attributes of the tracked paths and the configuration of the `lfs` filter. It reads no content
// and runs no program, `git-lfs` included.
type LFSUse struct {
	// Files is the number of tracked paths whose `filter` attribute is `lfs`: a lower bound when
	// Complete is false.
	Files int
	// Complete says every tracked path was examined. It is false when the repository holds more
	// than MaxLFSPaths paths or when git was stopped at the cap on what it prints.
	Complete bool
	// Filter says the configuration, in any file, gives the `lfs` filter driver a program (a
	// `filter.lfs.clean`, `smudge` or `process` that is not empty). It is read only when Files is not
	// zero or the examination is not complete, and is false otherwise.
	Filter bool
}

// InUse reports whether at least one tracked path is routed to the `lfs` filter by its attributes.
// It is the criterion of the actions that stay out of a repository that uses LFS (a push, a stash):
// it does not say the filter is configured, which Active does.
func (u LFSUse) InUse() bool { return u.Files > 0 }

// Active reports whether Git LFS will do something to a file git writes or stages here: a path is
// routed to the filter and the filter has a program (or the paths were not all examined, which is read
// as the worst case). Without a program git treats the path as any other.
func (u LFSUse) Active() bool { return u.Filter && (u.Files > 0 || !u.Complete) }

// LFSInUse reads how the repository at repo uses Git LFS: the tracked paths (`ls-files`, each
// path once even when an unmerged one holds three index entries) go to `check-attr -a -z --stdin`, and each path whose `filter` is `lfs` is counted. A path is a tracked
// path of the index whatever the work tree holds; the attributes are the ones git would use for a
// stage (the work tree's, then the index's). Two commands of the Read profile run, a third when the
// first two found a use, and the first two are bounded (MaxLFSPaths, the caps on their output): a
// larger repository is reported as not complete, never read in full.
//
// `check-attr` reads attributes only: no filter, textconv or other program is started by it, and
// neither by `ls-files`, which reads the index. The attributes are the repository's own text and the
// answer is a count, so no path of it leaves this function.
func LFSInUse(ctx context.Context, repo string) (LFSUse, error) {
	u, err := doLFSInUse(ctx, repo)
	return u, fail("lfs use", err)
}

func doLFSInUse(ctx context.Context, repo string) (LFSUse, error) {
	listed, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "ls-files",
		Opts: []string{"-z", "--cached", "--full-name", "--deduplicate"}, MaxOut: maxLFSListOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return LFSUse{}, err
	}
	paths, overCap := wholeRecords(listed.Stdout, maxLFSPaths)
	u := LFSUse{Complete: !cut && !overCap}
	if len(paths) > 0 {
		attrs, err := run(ctx, gitexec.Spec{
			Repo: repo, Profile: gitexec.Read, Sub: "check-attr",
			Opts: []string{"-a", "-z", "--stdin"}, Stdin: strings.NewReader(paths),
			MaxOut: maxLFSAttrOutput,
		})
		attrCut := errors.Is(err, gitexec.ErrOutputTooLarge)
		if err != nil && !attrCut {
			return LFSUse{}, err
		}
		u.Files = countLFS(attrs.Stdout)
		u.Complete = u.Complete && !attrCut
	}
	if u.Files == 0 && u.Complete {
		return u, nil
	}
	filter, err := lfsFilterDefined(ctx, repo)
	if err != nil {
		return LFSUse{}, err
	}
	u.Filter = filter
	return u, nil
}

// wholeRecords keeps the NUL-terminated records of a listing that are whole, at most limit of them,
// and returns them as the input of the next command (each still NUL-terminated). A record cut by
// a cap on the output has no terminator and is dropped; overCap says more than limit records were there.
func wholeRecords(out string, limit int) (kept string, overCap bool) {
	end := strings.LastIndexByte(out, 0)
	if end < 0 {
		return "", false
	}
	out = out[:end+1]
	n := 0
	for i := 0; i < len(out); i++ {
		if out[i] != 0 {
			continue
		}
		n++
		if n == limit {
			return out[:i+1], i+1 < len(out)
		}
	}
	return out, false
}

// countLFS counts the paths whose `filter` attribute is `lfs` in the output of
// `check-attr -a -z`: three NUL-terminated fields (path, attribute, value) for each attribute that is
// set. A record cut by a cap on the output (an incomplete triple) is not counted; an attribute named
// `filter` with another value is no use of LFS.
func countLFS(out string) int {
	fields := strings.Split(out, "\x00")
	fields = fields[:len(fields)-1] // what follows the final NUL: empty for a whole output, half a record for a cut one
	n := 0
	for i := 0; i+2 < len(fields); i += 3 {
		if fields[i+1] == "filter" && fields[i+2] == "lfs" && fields[i] != "" {
			n++
		}
	}
	return n
}

// LFSFilterDefined reports whether any configuration file gives the `lfs` filter driver a program: ONE `config` of the
// Read profile (2 processes), no path examined. A staging that asks it first can skip LFSInUse when the answer is no,
// since LFSUse.Active needs the filter whatever the attributes say.
func LFSFilterDefined(ctx context.Context, repo string) (bool, error) {
	v, err := lfsFilterDefined(ctx, repo)
	return v, fail("lfs filter", err)
}

// lfsFilterDefined reports whether any configuration file gives the `lfs` filter driver a program.
func lfsFilterDefined(ctx context.Context, repo string) (bool, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "-z"}, Revs: []string{lfsFilterKeys}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // no key matches
		return false, nil
	}
	if err != nil && !errors.Is(err, gitexec.ErrOutputTooLarge) {
		return false, err
	}
	return driverDeclared(res.Stdout), nil
}

// driverDeclared reads the output of `config --get-regexp -z` for the three keys: an entry is the key,
// a line feed and the value, NUL-terminated. A key with no value and an empty value give git nothing to
// run.
func driverDeclared(out string) bool {
	for _, entry := range strings.Split(out, "\x00") {
		if _, value, hasValue := strings.Cut(entry, "\n"); hasValue && value != "" {
			return true
		}
	}
	return false
}
