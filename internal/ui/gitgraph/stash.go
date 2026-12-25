package gitgraph

import (
	"regexp"
	"slices"
	"strconv"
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

// StashRevision is the one revision a drop (and GG-36b's pop) names: "refs/stash@{<rank>}". git refuses a SHA there, and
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
