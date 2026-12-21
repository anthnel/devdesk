package gitgraph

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
)

// StashedSentence says what a stash that made and recorded its entry did: `Stashed 3 files — 1a2b3c4`, with the seven
// digits of the commit of the entry.
func StashedSentence(files int, short string) string {
	return "Stashed " + filesCount(files) + " — " + short
}
