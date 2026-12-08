package gitgraph

import (
	"strconv"

	"github.com/anthnel/devdesk/internal/gitread"
)

// The three sentences of the question a switch from a detached HEAD asks when commits would be left on no
// branch (GG-27). They are lines of a confirmation, not refusals: nothing is refused, so none is in the
// registry. short is the abbreviated hash of the commit HEAD is on, always made by the caller from a
// validated hash; the subject is the repository's own text and goes through subject().

// LeftBehind says how many commits are on no branch and which commit HEAD is on: "2 commits are on no branch
// and will be left behind: abc12345 fix the thing". A count past the cap says "More than 1000 commits": the
// number is a lower bound, never a claim.
func LeftBehind(count int, capped bool, short, subj string) string {
	var s string
	switch {
	case capped:
		s = "More than " + strconv.Itoa(gitread.MaxUnreachable) + " commits are"
	case count == 1:
		s = "1 commit is"
	default:
		s = strconv.Itoa(count) + " commits are"
	}
	s += " on no branch and will be left behind: " + sentence(short)
	if sub := subject(subj); sub != "" {
		s += " " + sub
	}
	return s
}

// LeftBehindUnknown is the line for a read that could not tell: it names the commit and claims no number.
func LeftBehindUnknown(short string) string {
	return "HEAD is detached at " + sentence(short) + ": DevDesk could not tell whether commits would be left on no branch."
}

// KeepThemHint says how to keep the commits. It promises no key: the key that makes a branch is another
// story's (GG-28 replaces this line when it lands).
func KeepThemHint(short string) string {
	return "To keep them, cancel and create a branch at " + sentence(short) + " first."
}
