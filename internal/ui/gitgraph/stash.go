package gitgraph

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"syscall"
)

// The stash of the view (GG-35, DEVDESK-924, D246): `N` at the Stash level stashes the staged, unstaged and untracked files
// as an entry the view recognizes by its SHA.

// The fixed reasons of a stash.
var (
	// ReasonNothingToStash is the key greyed on a tree with no staged, unstaged or untracked file (an ignored file is
	// never listed, so it does not count).
	ReasonNothingToStash = fixed(CodeNothingToStash)
	// ReasonStashNotRecorded is a push that made an entry the checks cannot call the view's: it exists and holds the
	// untracked files, and it is read-only for the stories that drop and apply entries.
	ReasonStashNotRecorded = fixed(CodeStashNotRecorded)
	// ReasonStashFailedUnchanged is a push that failed with the work tree read again as it was.
	ReasonStashFailedUnchanged = fixed(CodeStashFailedUnchanged)
	// ReasonStashFailedChanged is a push that failed with the work tree not as it was, or not readable: it never says
	// "unchanged".
	ReasonStashFailedChanged = fixed(CodeStashFailedChanged)
	// The reasons of a drop of an entry (GG-36a): gone from the stack, another entry dropped in the window, a failure of
	// git, and a record of DevDesk's entries that cannot be read.
	ReasonStashGone         = fixed(CodeStashGone)
	ReasonStashDropFailed   = fixed(CodeStashDropFailed)
	ReasonStashMemoryUnread = fixed(CodeStashMemoryUnread)
	// The reasons of a pop (GG-36b) with a sentence that never changes.
	ReasonStashLocalChanges         = fixed(CodeStashLocalChanges)
	ReasonStashApplyFailedUnchanged = fixed(CodeStashApplyFailedUnchanged)
	ReasonStashApplyFailedChanged   = fixed(CodeStashApplyFailedChanged)
	ReasonStashAppliedNotDropped    = fixed(CodeStashAppliedNotDropped)
	ReasonStashAppliedEntryGone     = fixed(CodeStashAppliedEntryGone)
)

// StashedSentence says what a stash that made and recorded its entry did: `Stashed 3 files — 1a2b3c4`, with the seven
// digits of the commit of the entry.
func StashedSentence(files int, short string) string {
	return "Stashed " + filesCount(files) + " — " + short
}

// stashSHA is a full object name as the sentences of a drop carry it: 40 hex digits (SHA-1) or 64 (SHA-256), lowercase.
var stashSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// StashRank is where sha stands in the stack read now (SHAs newest first): found=false when absent, unique=false when it
// appears more than once. A rank is an argument of the moment, never an identity: it is read right before a write.
func StashRank(stack []string, sha string) (rank int, found, unique bool) {
	if sha == "" {
		return 0, false, false
	}
	rank = slices.Index(stack, sha)
	if rank < 0 {
		return 0, false, false
	}
	return rank, true, slices.Index(stack[rank+1:], sha) < 0
}

// OwnStashes says, per entry of the stack, whether it is the view's: recorded AND present once. An entry present twice
// (a `git stash store` of the same commit) cannot be told from the one the view made, so neither is.
func OwnStashes(stack []string, recorded []string) []bool {
	counts := make(map[string]int, len(stack))
	for _, sha := range stack {
		counts[sha]++
	}
	own := make([]bool, len(stack))
	for i, sha := range stack {
		own[i] = sha != "" && counts[sha] == 1 && slices.Contains(recorded, sha)
	}
	return own
}

// StashRevision is the one revision a drop (the one that ends a pop too) names: "refs/stash@{<rank>}". git refuses a SHA there, and
// a bare `stash@{n}` is read as a branch or a tag when one is named `stash`.
func StashRevision(rank int) string { return "refs/stash@{" + strconv.Itoa(rank) + "}" }

// unnamedSHA stands in a sentence for a value that is not a full object name: such a value never reaches a text.
const unnamedSHA = "name unknown"

// namedSHA is what the subject of a sentence that names a stash entry may be.
func namedSHA(s string) bool { return s == unnamedSHA || stashSHA.MatchString(s) }

func shaSubject(sha string) string {
	if stashSHA.MatchString(sha) {
		return sha
	}
	return unnamedSHA
}

// DroppedSentence is the Keep line of a drop: "Dropped stash entry <full sha>", the whole name so that
// `git stash store <sha>` can put the entry back before a gc.
func DroppedSentence(sha string) string {
	if !stashSHA.MatchString(sha) {
		return "Dropped a stash entry"
	}
	return "Dropped stash entry " + sha
}

// CheckStashSentence is the Keep line of a drop that failed with the entry not read back in the stack: it names the
// entry without saying it was dropped.
func CheckStashSentence(sha string) string {
	if !stashSHA.MatchString(sha) {
		return "Check the stash list"
	}
	return "Check the stash list for " + sha
}

// RecordNotUpdated is the success of a drop whose record could not be updated: the entry is gone and DevDesk's record
// still names it, which is harmless (an absent SHA is never recognized).
func RecordNotUpdated(sha string) Refusal { return build(CodeStashRecordNotUpdated, shaSubject(sha)) }

// DroppedOther is the Error of a drop whose line git printed names another entry than the one asked for: it names the
// entry that was dropped.
func DroppedOther(sha string) Refusal { return build(CodeStashDroppedOther, shaSubject(sha)) }

// AppliedRecordNotUpdated is a pop whose record could not be updated: the apply is said with the drop.
func AppliedRecordNotUpdated(sha string) string {
	return "Stash applied. " + RecordNotUpdated(sha).Text
}

// StashIgnoredInWay is the refusal of a pop whose entry would write where an ignored file is; total is how many paths are.
func StashIgnoredInWay(paths []string, total int) Refusal {
	return build(CodeStashIgnoredInWay, subject(fileList(paths, total)))
}

// StashApplyConflict is an apply that stopped on conflicts: the entry is kept.
func StashApplyConflict(paths []string, total int) Refusal {
	return build(CodeStashApplyConflict, subject(fileList(paths, total)))
}

// StashAppliedDroppedOther is a pop whose drop removed another entry than the one applied: it names the dropped one.
func StashAppliedDroppedOther(sha string) Refusal {
	return build(CodeStashAppliedDroppedOther, shaSubject(sha))
}

// AppliedSentence says what a pop that applied and dropped its entry did.
func AppliedSentence(sha string) string {
	if !stashSHA.MatchString(sha) {
		return "Applied and dropped a stash entry"
	}
	return "Applied and dropped stash entry " + sha[:7]
}

// InTheWay returns the paths (slash-separated, relative to the top of the work tree) where something stands already:
// the path exists, or one of its parents exists and is not a directory. What removed names is not in the way, since git
// deletes it first: a parent that is one of these files, and a directory at the path whose every file is one. files calls
// file for each thing under dir that is not a directory, until it answers false. lstat and files must not follow a link.
// A path that leaves the work tree and any failure of lstat other than "does not exist" are errors: a write is never
// started on a guess.
func InTheWay(paths, removed []string, lstat func(rel string) (fs.FileMode, error),
	files func(dir string, file func(rel string) bool) error,
) ([]string, error) {
	gone := make(map[string]bool, len(removed))
	for _, p := range removed {
		gone[p] = true
	}
	var inWay []string
	for _, p := range paths {
		if !filepath.IsLocal(p) {
			return nil, fmt.Errorf("gitgraph: %q is not a path of the work tree", p)
		}
		taken, err := occupied(p, gone, lstat, files)
		if err != nil {
			return nil, err
		}
		if taken {
			inWay = append(inWay, p)
		}
	}
	return inWay, nil
}

// The names git writes a side of a conflict to, next to the path, when the two sides are of different types (a file and a
// symbolic link): the labels `stash apply` gives its sides, which no configuration or language changes, and `_0` when
// the first name is one of the merge already.
var conflictCopySuffixes = []string{"~Updated upstream", "~Stashed changes", "~Updated upstream_0", "~Stashed changes_0"}

// CopiesInTheWay returns the names a conflict on one of paths would be copied to where something stands already. paths
// are those the entry changes, and lstat must not follow a link. A path that leaves the work tree and any failure of
// lstat other than "does not exist" (or "a parent is a file") are errors.
func CopiesInTheWay(paths []string, lstat func(rel string) (fs.FileMode, error)) ([]string, error) {
	var inWay []string
	for _, p := range paths {
		if !filepath.IsLocal(p) {
			return nil, fmt.Errorf("gitgraph: %q is not a path of the work tree", p)
		}
		for _, suffix := range conflictCopySuffixes {
			_, err := lstat(p + suffix)
			switch {
			case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			case err != nil:
				return nil, err
			default:
				inWay = append(inWay, p+suffix)
			}
		}
	}
	return inWay, nil
}

// occupied walks a path from its first folder down.
func occupied(path string, gone map[string]bool, lstat func(rel string) (fs.FileMode, error),
	files func(dir string, file func(rel string) bool) error,
) (bool, error) {
	for i := 0; i <= len(path); i++ {
		if i < len(path) && path[i] != '/' {
			continue
		}
		mode, err := lstat(path[:i])
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, nil
		case err != nil:
			return false, err
		case i < len(path) && !mode.IsDir():
			// nothing can stand under a file
			return !gone[path[:i]], nil
		case i == len(path) && !mode.IsDir():
			return true, nil
		case i == len(path):
			return keeps(path, gone, files)
		}
	}
	return false, nil
}

// keeps says the directory holds something git will not delete. One with no file at all is kept too.
func keeps(dir string, gone map[string]bool, files func(dir string, file func(rel string) bool) error) (bool, error) {
	seen, other := false, false
	err := files(dir, func(rel string) bool {
		seen, other = true, other || !gone[rel]
		return !other
	})
	return other || !seen, err
}
