package gitview

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The reasons the view says that the registry of internal/ui/gitgraph does not hold yet. They
// are built as the registry's own values (a code, a level, one sentence), so the footer and the
// reason of a greyed key take them like any other; the registry is where they belong once the
// stories that need them add their rows.
var (
	// reasonNothingSelected is the reason of a key that acts on a row when the level has none.
	reasonNothingSelected = local("nothing-selected", components.LevelWarning, "Nothing is selected")
	// reasonNotYet is the reason of an action of the key table that no story has delivered.
	reasonNotYet = local("not-available-yet", components.LevelWarning, "Not available yet")
	// reasonUntrackedNoDiff is the reason of a diff asked on a file git does not track: there is
	// nothing in the index or in HEAD to compare it with.
	reasonUntrackedNoDiff = local("untracked-no-diff", components.LevelWarning,
		"Untracked file: nothing to compare it with")
	// reasonStateUnread is the reason of a read of a commit or a diff asked before the kind of the
	// repository is known (a partial clone must be refused before anything starts, and that is not
	// known yet). It lasts for the first command of an opening.
	reasonStateUnread = local("state-unread", components.LevelWarning,
		"Reading the repository — try again in a moment")
	// reasonDiffNeedsRemote is the reason of a diff that would download the objects a partial
	// clone left on its remote: a read never fetches.
	reasonDiffNeedsRemote = local("diff-needs-remote", components.LevelWarning,
		"Diff needs objects from the remote: not downloaded from a read-only view")
	// reasonRefused is the failure of a repository git refuses to open because another user
	// owns it. The view never adds the folder to git's safe directories.
	reasonRefused = local("git-refuses", components.LevelError,
		"Git refuses this repository: it belongs to another user (safe.directory)")
)

func local(code string, level components.Level, text string) gitgraph.Refusal {
	return gitgraph.Refusal{Code: gitgraph.Code(code), Level: level, Text: text}
}

// The notes the footer derives from what the repository is. Plain sentences, no timer.
const (
	noteBare       = "Bare repository: no working tree"
	noteNoCommits  = "No commits yet"
	noteBranchNone = "This branch has no commits yet"
	noteShallow    = "History is shallow: older commits are not available"
	notePartial    = "Partial clone: missing objects are never downloaded from here"
)

// maxCauseCells bounds the first line of git's error in a sentence of the footer.
const maxCauseCells = 100

// unreadable is the failure of a read: "Cannot read this repository", then the reason in a few
// words. The cause is git's own first line, made drawable; the whole text is in the log.
func unreadable(err error) gitgraph.Refusal {
	return local(string(codeCannotRead), components.LevelError, "Cannot read this repository — "+causeOf(err))
}

// codeCannotRead is the code of a level that could not be read, which is what makes the rows it
// kept stale.
const codeCannotRead gitgraph.Code = "cannot-read"

// unreadableMore is the failure of a page after the first: the rows already loaded stay as they are.
func unreadableMore(err error) gitgraph.Refusal {
	return local("cannot-read-more", components.LevelError, "Cannot read more commits — "+causeOf(err))
}

// causeOf says why a read failed in one line: a fixed phrase for the failures the packages
// below name, else the first line of git's error, drawable and bounded.
func causeOf(err error) string {
	switch {
	case errors.Is(err, gitexec.ErrWrongRepository):
		return "git does not find a repository there"
	case errors.Is(err, gitexec.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return "git took too long to answer"
	case errors.Is(err, gitread.ErrUnexpectedOutput):
		return "git printed something this view does not know"
	case errors.Is(err, gitread.ErrRecordTooLarge):
		return "a single record is larger than allowed"
	}
	text := err.Error()
	var re *gitread.ReadError
	if errors.As(err, &re) {
		text = re.LogText()
	}
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return cut(gitgraph.Drawable(line), maxCauseCells)
}

// failureOf is the refusal a failed read becomes: git refuses a folder another user owns (the
// owner is read apart, since git's own words are not kept), and any other failure is
// unreadable.
func failureOf(err error, foreign bool) gitgraph.Refusal {
	if foreign && errors.Is(err, gitexec.ErrWrongRepository) {
		return reasonRefused
	}
	return unreadable(err)
}
