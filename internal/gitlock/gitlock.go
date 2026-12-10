// Package gitlock says whether another git process holds a lock in a repository, and
// recognizes git's own refusal of one.
//
// A write of the git view must not start while an `index.lock`, a `HEAD.lock` or the lock of a
// reference it is about to move exists: another git process (an editor, a terminal, a hook) is
// running, or one crashed and left it behind. The probe looks at the file system and changes
// nothing: it asks `Lstat` for a handful of names under the git directory, never opens, creates,
// removes or follows them, and never starts a program of the repository (the one command it
// starts is the check of the repository the executor makes, gitexec.Inspect). Nothing here
// removes a lock: a stale one is for the user to remove (the view says where it is).
//
// A lock is named by its path relative to the git directory, with slashes (`index.lock`,
// `refs/heads/x.lock`). That text may hold a reference name the repository chose, so it is raw:
// whoever shows it makes it drawable first.
//
// The second half reads the text of a failed command. Git says `Unable to create '<path>.lock':
// File exists.` in the same words for every lock it meets, in three shapes (alone, after `cannot
// lock ref '<ref>': `, after `could not delete reference <ref>: `). The path in that text is
// data from the repository and is trusted for nothing but this: it is kept only when it lies
// under the git directory the executor reported, and then only as the part below it.
package gitlock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// Held is a lock that exists.
type Held struct {
	// Rel is the path of the lock file below the git directory it was found in, with slashes:
	// "index.lock", "refs/heads/x.lock". Raw text.
	Rel string
}

// ErrInvalidRef is returned for a reference name no lock path can be made of. Nothing was probed.
var ErrInvalidRef = errors.New("gitlock: invalid reference name")

// ErrUnreadable is returned when the probe could not tell whether a lock exists (a directory it
// may not search, a file system error other than "not there"). The caller treats it as a refusal:
// a write is never started on a guess.
var ErrUnreadable = errors.New("gitlock: the lock files could not be checked")

// The lock files every write may meet, in the order they are looked for. perWorktree names live in
// the git directory of the work tree (the private one, for a linked work tree); common ones live in
// the directory the work trees share.
var (
	perWorktree = []string{"index.lock", "HEAD.lock"}
	common      = []string{"packed-refs.lock", "shallow.lock", "config.lock", "reftable/tables.list.lock"}
)

// dirs finds the directories the lock files are under.
func dirs(ctx context.Context, repo string) (gitDir, commonDir string, err error) {
	got, err := gitexec.Inspect(ctx, repo)
	if err != nil {
		return "", "", err
	}
	gitDir, commonDir = got.GitDir, got.CommonDir
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(repo, commonDir)
	}
	return filepath.Clean(gitDir), filepath.Clean(commonDir), nil
}

// Probe looks for a lock that a write of this repository could meet: the index, HEAD, the
// packed references, the shallow file and the configuration, and the lock of each reference in
// refs (full names, "refs/heads/x"), and the lock of the table list of a reftable. It returns the first
// it finds, with ok true, or ok false when none exists. It only asks `Lstat`: a lock that is a link or
// a directory is a lock, and no file is opened. The links on the way to a name (a `refs` or a git
// directory that is itself a link) are followed by the system to find it, as git follows them: the
// probe asks whether the name exists, and reads nothing at the end of any link. An error is
// ErrUnreadable (or a cancellation, or what the check of the repository answered), and it
// refuses: nothing says no lock exists.
func Probe(ctx context.Context, repo string, refs []string) (Held, bool, error) {
	for _, ref := range refs {
		if !validRef(ref) {
			return Held{}, false, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
		}
	}
	gitDir, commonDir, err := dirs(ctx, repo)
	if err != nil {
		return Held{}, false, err
	}
	var candidates []candidate
	for _, n := range perWorktree {
		candidates = append(candidates, candidate{gitDir, n})
	}
	for _, ref := range refs {
		candidates = append(candidates, candidate{commonDir, ref + ".lock"})
	}
	for _, n := range common {
		candidates = append(candidates, candidate{commonDir, n})
	}
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return Held{}, false, err
		}
		held, err := exists(filepath.Join(c.dir, filepath.FromSlash(c.rel)))
		if err != nil {
			return Held{}, false, err
		}
		if held {
			return Held{Rel: c.rel}, true, nil
		}
	}
	return Held{}, false, nil
}

type candidate struct {
	dir string
	rel string
}

// exists asks Lstat whether a file is there. Not there, or a parent that is not a directory, is
// no lock; anything else is not knowing.
func exists(p string) (bool, error) {
	_, err := os.Lstat(p)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return false, nil
	}
	return false, fmt.Errorf("%w: lstat: %v", ErrUnreadable, errnoOf(err))
}

// errnoOf keeps the system's own word for a failure and nothing of the path.
func errnoOf(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// ValidRef is validRef for a caller that builds the list of references it hands to Probe from a
// repository's own text and keeps the ones a lock path can be made of.
func ValidRef(ref string) bool { return validRef(ref) }

// validRef accepts the full name of a reference a lock path can be made of: under refs/, clean,
// no empty, "." or ".." element, no NUL, no backslash, not already a lock.
func validRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || len(ref) == len("refs/") || strings.ContainsAny(ref, "\x00\\") {
		return false
	}
	if strings.HasSuffix(ref, ".lock") || strings.HasSuffix(ref, "/") || path.Clean(ref) != ref {
		return false
	}
	for _, el := range strings.Split(ref, "/") {
		if el == "" || el == "." || el == ".." {
			return false
		}
	}
	return true
}

// lockLine is git's refusal of a lock it could not take, in the three shapes measured on git 2.47
// (the messages are English: the executor runs git with LC_ALL=C), each a whole line:
//
//	fatal: Unable to create '<path>.lock': File exists.
//	fatal: cannot lock ref '<ref>': Unable to create '<path>.lock': File exists.     (also `error:`, and after
//	                                                         `update_ref failed for ref '<ref>': `)
//	error: could not delete reference <ref>: Unable to create '<path>.lock': File exists.
//	error: could not delete reference <ref>: cannot lock ref '<ref>': Unable to create '<path>.lock': File exists.
//	                                                         (`git branch --delete` of a branch whose reference is locked, GG-29)
//
// A fourth shape, for the lock of a configuration file, is configLockLine below.
//
// A line is read whole and from its start: what a file name or a reference holds cannot add a
// sentence of its own to it, since a name holds no line break (a path that does is on one line of
// git's text and ends the match at the line's end), and a sentence in the middle of a line, a
// commit subject or the output of a hook that does not begin as git's lines do is not read. The
// reference names stand between quotes or spaces (git refuses a space in a reference); the path
// between the quotes may hold a quote of its own (a folder can be called anything) and runs to the
// last `.lock': File exists.` of the line, and is checked below. The message of a lock of the
// reftable backend (git 2.45 and later) is not recognized: such a failure stays the generic one.
var lockLine = regexp.MustCompile(`^(?:fatal|error): (?:update_ref failed for ref '[^ ]*': )?` +
	`(?:could not delete reference [^ ]+: )?(?:cannot lock ref '[^ ]*': )?` +
	`Unable to create '(.+\.lock)': File exists\.$`)

// configLockLine is git's refusal of the lock of a configuration file, the fourth shape (GG-30, measured on git 2.47.3
// for `git branch --set-upstream-to`, exit 1, nothing written), a whole line that names the file and not its lock:
//
//	error: could not lock config file <path>: File exists
//
// The lock is the file's name and `.lock`. The path is data and is checked like the others.
var configLockLine = regexp.MustCompile(`^error: could not lock config file (.+): File exists$`)

// maxScanned bounds the text read: the first lines of a failure are where git says it.
const maxScanned = 4 << 10

// InText recognizes git's refusal of a lock in the text of a failed command (its standard error)
// and returns the lock below the git directory of repo, with ok true. The text is read as given,
// on its first lines only; when the sentence is there but its path does not lie under the git
// directory (or the git directory cannot be found), the lock is still recognized and Rel is empty
// ("a lock file"): nothing of a path git printed is kept unless it was checked.
func InText(ctx context.Context, repo, text string) (Held, bool) {
	if len(text) > maxScanned {
		text = text[:maxScanned]
	}
	var printed string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if m := lockLine.FindStringSubmatch(line); m != nil {
			printed = m[1]
			break
		}
		if m := configLockLine.FindStringSubmatch(line); m != nil {
			printed = m[1] + ".lock"
			break
		}
	}
	if printed == "" {
		return Held{}, false
	}
	gitDir, commonDir, err := dirs(ctx, repo)
	if err != nil {
		return Held{}, true
	}
	if !filepath.IsAbs(filepath.FromSlash(printed)) {
		// git runs in the top of the work tree, so a path it prints relative is relative to it
		printed = filepath.Join(repo, filepath.FromSlash(printed))
	}
	return Held{Rel: below(printed, gitDir, commonDir)}, true
}

// below returns printed relative to the first of the directories it lies under, with slashes, or ""
// when it lies under none, or the remainder is not a clean relative path ending in ".lock".
func below(printed string, dirs ...string) string {
	printed = filepath.Clean(filepath.FromSlash(printed))
	for _, d := range dirs {
		for _, base := range []string{d, evaluated(d)} {
			if base == "" {
				continue
			}
			rel, err := filepath.Rel(base, printed)
			if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(rel, ".lock") && path.Clean(rel) == rel {
				return rel
			}
		}
	}
	return ""
}

func evaluated(d string) string {
	if e, err := filepath.EvalSymlinks(d); err == nil && e != d {
		return filepath.Clean(e)
	}
	return ""
}
