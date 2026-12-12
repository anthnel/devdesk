package gitgraph

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// The words and the decisions of the commit of the git view (GG-32, D242). All of it is pure: the view
// feeds it facts it copied and shows what it returns.

// The limits of a message (Q8): a message longer than MaxCommitMessageChars characters is refused when `enter` is
// pressed, one whose subject is wider than SubjectCells cells only gets a hint.
const (
	MaxCommitMessageChars = 1000
	SubjectCells          = 72
)

// CommitMessageEmpty is the text of the underlined field when nothing is left of the message once cleaned.
const CommitMessageEmpty = "Commit message is empty"

// The confirmation of a commit on a detached HEAD (Q13), asked after `enter` with the message already typed.
const (
	DetachedCommitTitle    = "Commit on a detached HEAD?"
	DetachedCommitQuestion = "You are on a detached HEAD: this commit will belong to no branch"
	DetachedCommitHint     = "To keep it, create a branch from the Graph level with N afterwards."
)

// maxCommitBranchCells bounds a branch name in the title of the field and in the footer, maxIdentityCells the line of
// the identity.
const (
	maxCommitBranchCells = 40
	maxIdentityCells     = 60
)

// breakRune says a character ends a line: a line feed, a carriage return, a next line or a separator of lines or
// paragraphs. A tab is read as one too, since it would move the text under the eye of whoever reads the log.
func breakRune(r rune) bool {
	switch r {
	case '\n', '\r', '\t', '\u0085', '\u2028', '\u2029':
		return true
	}
	return false
}

// invisibleRune says a character is removed whatever it sits next to: the bidirectional controls, which reorder
// what is around them, and the characters of no width that only make two messages look alike. The zero width joiner
// and non-joiner stay: emoji and several scripts need them.
func invisibleRune(r rune) bool {
	switch {
	case r == '\u200e' || r == '\u200f' || r == '\u061c':
		return true
	case r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069':
		return true
	}
	return r == '\u200b' || r == '\u2060' || r == '\ufeff'
}

// CleanCommitMessage makes what was typed or pasted the one line a commit of the view has (Q7, Q12): a line
// break or a tab, with the white space around it, is one space; the other control characters (C0, DEL, C1) and the
// invisible ones are removed, the bytes after an escape staying as the text they are; a byte that is not UTF-8
// becomes U+FFFD; the result is trimmed. The same function applied twice gives the same text. The message goes to
// git in a file, never on a command line, so nothing is escaped here: this is what the user sees and what is stored.
func CleanCommitMessage(raw string) string {
	var out []rune
	gap := false // a line break was met: the white space that follows is dropped, and one space is written before the next character
	for _, r := range strings.ToValidUTF8(raw, "\ufffd") {
		switch {
		case breakRune(r):
			if !gap {
				for len(out) > 0 && unicode.IsSpace(out[len(out)-1]) {
					out = out[:len(out)-1]
				}
			}
			gap = true
		case unicode.IsControl(r) || invisibleRune(r):
			// removed: nothing is written, and nothing joins the words around it
		case gap && unicode.IsSpace(r):
		default:
			if gap && len(out) > 0 {
				out = append(out, ' ')
			}
			gap = false
			out = append(out, r)
		}
	}
	return strings.TrimSpace(string(out))
}

// CommitMessageProblem is what is wrong with a cleaned message, in the words of the underlined field (Rule 140): it
// is empty, or longer than MaxCommitMessageChars characters. It is not a reason of the registry: nothing is greyed
// and nothing is started for it.
func CommitMessageProblem(clean string) (string, bool) {
	if clean == "" {
		return CommitMessageEmpty, true
	}
	if n := utf8.RuneCountInString(clean); n > MaxCommitMessageChars {
		return fmt.Sprintf("Commit message is too long: %d characters, at most %d", n, MaxCommitMessageChars), true
	}
	return "", false
}

// CommitMessageCut is the text of the underlined field when the field was full: it holds at most fieldLimit characters
// and cuts a longer paste, so what was pasted is not known and the sentence gives no count of it, only the limit of the
// field and of the message. A message the field holds whole is counted by CommitMessageProblem.
func CommitMessageCut(fieldLimit int) string {
	return fmt.Sprintf("Commit message is too long: %d characters or more, at most %d", fieldLimit, MaxCommitMessageChars)
}

// SubjectHint is the Info line shown while the cleaned message is wider than SubjectCells cells: git log shows a
// subject in cells, so the number is the width and not a count of characters. It never refuses anything.
func SubjectHint(clean string) (string, bool) {
	w := ansi.StringWidth(clean)
	if w <= SubjectCells {
		return "", false
	}
	return fmt.Sprintf("Subject is %d cells: %d or fewer reads best in git log", w, SubjectCells), true
}

// NotStagedNote says what a commit leaves alone (Q11): the changes of the work tree that are not staged. With a
// status that is not whole the count is a lower bound and the note says so.
func NotStagedNote(unstaged int, more bool) (string, bool) {
	switch {
	case unstaged <= 0 && !more:
		return "", false
	case unstaged <= 0:
		return "Changes not staged stay as they are", true
	case unstaged == 1 && !more:
		return "1 change not staged stays as it is", true
	case more:
		return strconv.Itoa(unstaged) + " changes and more not staged stay as they are", true
	}
	return strconv.Itoa(unstaged) + " changes not staged stay as they are", true
}

// CommitPlace is where a commit would go, from what the view knows: the title of the field, the line of the footer
// and the confirmation read it. Branch is the repository's own text, drawn through Printable and cut here.
type CommitPlace struct {
	Branch, Short    string
	Detached, Unborn bool
	Staged, Unstaged int
	// More says the status was cut: the counts are lower bounds.
	More bool
}

// branchCells makes a branch name drawable and short enough for a sentence of the footer.
func branchCells(b string) string {
	return ansi.Truncate(components.Printable(b), maxCommitBranchCells, "…")
}

// CommitTitle is the title line of the field (Q5, Q13): `Commit to main · 3 staged files`, `First commit on main`,
// `Commit on a detached HEAD at 1a2b3c4`. The count is left out when it is a lower bound.
func CommitTitle(p CommitPlace) string {
	switch {
	case p.Detached:
		return "Commit on a detached HEAD at " + components.Printable(p.Short)
	case p.Unborn:
		return "First commit on " + branchCells(p.Branch)
	}
	title := "Commit to " + branchCells(p.Branch)
	switch {
	case p.More || p.Staged <= 0:
	case p.Staged == 1:
		title += " · 1 staged file"
	default:
		title += " · " + strconv.Itoa(p.Staged) + " staged files"
	}
	return title
}

// IdentityLine is `Ada <ada@example.invalid>` as the field shows who the commit is by: drawable, at most
// maxIdentityCells cells, the e-mail kept whole while any of the name can go (it says which Ada).
func IdentityLine(name, email string) string {
	name, email = components.Printable(name), components.Printable(email)
	switch {
	case email == "":
		return ansi.Truncate(name, maxIdentityCells, "…")
	case name == "":
		return ansi.Truncate("<"+email+">", maxIdentityCells, "…")
	}
	room := maxIdentityCells - ansi.StringWidth(email) - len(" <>")
	if room < 1 {
		return ansi.Truncate("<"+email+">", maxIdentityCells, "…")
	}
	return ansi.Truncate(name, room, "…") + " <" + email + ">"
}

// Committed is the line of the footer after a commit was made (Q5, Q9): the short hash and where it went.
func Committed(short string, p CommitPlace) string {
	short = components.Printable(short)
	switch {
	case p.Detached:
		return "Committed " + short + " on a detached HEAD"
	case p.Unborn:
		return "Committed " + short + " — first commit on " + branchCells(p.Branch)
	}
	return "Committed " + short + " on " + branchCells(p.Branch)
}

// CommitHooksRefusal is the refusal of a commit in a repository that has a hook a commit would start (Q1: the
// executor does not turn any of them off, and until GG-33a says which ones run and what they did, the commit is made
// from a terminal). It names the first hook in the order git starts them and, when there are more, how many.
func CommitHooksRefusal(first string, more int) Refusal {
	const budget = 34 // the cells of the subject that keep the sentence within the 80 of the footer
	tail := ""
	if more > 0 {
		tail = " and " + strconv.Itoa(more) + " more"
	}
	name := ansi.Truncate(components.Printable(first), budget-ansi.StringWidth(tail), "…")
	return build(CodeCommitHooks, subject(name+tail))
}

// CommitFacts are what the decision to grey the key reads, copied by the view: the platform is the view's own,
// asked first. A detached HEAD and a branch with no commit grey nothing (the first is asked after `enter`, the
// second is a first commit), so no field says either.
type CommitFacts struct {
	Bare          bool
	Operation     gitlock.Operation
	Unmerged      []string
	UnmergedTotal int
	// StatusWhole says the status was read in full; Staged counts the staged rows seen.
	StatusWhole bool
	Staged      int
	// Config is what the identity and the signing read said, nil while they are not read (the key is lit: the
	// press reads them, Q4).
	Config *gitread.CommitConfig
	Hooks  gitread.CommitHooks
}

// CommitRefusal says why a commit cannot be started, in this order: a bare repository, an operation in progress
// (Q10), unmerged entries, nothing staged (a complete status with no staged row; an incomplete one with none seen
// leaves the key lit and git decides), an identity known to be absent (Q3), signing (Q2), a hook a commit would
// start or that cannot be ruled out (Q1). It is the one reading of the header, the key and the check before the write (Rule 130).
func CommitRefusal(f CommitFacts) (Refusal, bool) {
	switch {
	case f.Bare:
		return ReasonBareRepository, true
	case f.Operation != gitlock.OpNone:
		return OperationInProgress(f.Operation), true
	case len(f.Unmerged) > 0 || f.UnmergedTotal > 0:
		return ReasonCommitUnmerged, true
	case f.StatusWhole && f.Staged == 0:
		return ReasonNothingStaged, true
	}
	if f.Config != nil {
		switch {
		case !f.Config.IdentitySet():
			return ReasonIdentityUnset, true
		case f.Config.Signs:
			return ReasonCommitSigning, true
		}
	}
	if f.Hooks.Any() {
		return CommitHooksRefusal(f.Hooks.First(), f.Hooks.Count()-1), true
	}
	if f.Hooks.Unknown {
		return ReasonCommitHooksUnknown, true
	}
	return Refusal{}, false
}

// The fixed reasons of a commit.
var (
	ReasonCommitUnmerged = fixed(CodeCommitUnmerged)
	ReasonNothingStaged  = fixed(CodeNothingStaged)
	ReasonIdentityUnset  = fixed(CodeIdentityUnset)
	ReasonCommitSigning  = fixed(CodeCommitSigning)
	// ReasonCommitHooksUnknown is a repository whose hooks the probe could not see: absence is only said when proven.
	ReasonCommitHooksUnknown = fixed(CodeCommitHooksUnknown)
	ReasonCommitNotMade      = fixed(CodeCommitNotMade)
)
