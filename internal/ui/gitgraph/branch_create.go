package gitgraph

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The words of the creation of a branch (GG-28): the rule applied while the user types, the conflict with a branch
// that is already there, and the sentences of the five reasons of its own. Everything here is pure: no I/O, no style.

// GitRefusesThisName is what the form says when the local rule let a name through and git did not accept it: the
// check by git is the last word, and what git said is in the log only.
const GitRefusesThisName = "Git does not accept this name"

// ReasonBranchNameRefused is GitRefusesThisName as a registry reason.
var ReasonBranchNameRefused = fixed(CodeBranchNameRefused)

// maxBranchNameBytes is the length the executor lets a name have (the limit of a file name on most file systems).
const maxBranchNameBytes = 255

// The characters a name cannot hold, each said by itself. A closed list: a sentence never echoes the name.
var forbiddenInName = []string{"..", "~", "^", ":", "?", "*", "[", "\\", "@{"}

// BranchNameProblem applies the local rule to a name as it is typed: the sentence of the first class the name falls
// in, and whether there is one. The classes are read in the order a person reads them (empty, a leading dash, the
// length, the characters, the shape of the parts, the names git keeps), and a sentence never echoes the name: it
// names a class, or a character of a closed list.
//
// The rule is stricter than git's and never looser: a name it accepts is one gitexec.CreatableBranch accepts, which
// the last line guarantees whatever the classes above say, and git has the last word (gitread.CheckBranchName).
func BranchNameProblem(name string) (sentence string, problem bool) {
	if s := firstProblem(name); s != "" {
		return s, true
	}
	if !gitexec.CreatableBranch(name) {
		return GitRefusesThisName, true
	}
	return "", false
}

func firstProblem(name string) string {
	switch {
	case name == "":
		return "Enter a branch name"
	case strings.HasPrefix(name, "-"):
		return "Branch names cannot start with -"
	case len(name) > maxBranchNameBytes:
		return "Branch names are at most 255 bytes"
	case !utf8.ValidString(name):
		return "Branch names must be valid UTF-8"
	}
	for _, r := range name {
		switch {
		case unicode.IsControl(r) || (!unicode.IsGraphic(r) && !unicode.IsSpace(r)):
			return "Branch names cannot contain invisible characters"
		case unicode.IsSpace(r):
			return "Branch names cannot contain spaces"
		}
	}
	for _, s := range forbiddenInName {
		if strings.Contains(name, s) {
			return "Branch names cannot contain " + s
		}
	}
	for _, part := range strings.Split(name, "/") {
		switch {
		case part == "":
			return "Branch names cannot start or end with / or contain //"
		case strings.HasPrefix(part, "."):
			return "A part of a branch name cannot start with ."
		case strings.HasSuffix(part, ".lock"):
			return "A part of a branch name cannot end in .lock"
		}
	}
	switch {
	case strings.HasSuffix(name, "."):
		return "Branch names cannot end with ."
	case name == "@":
		return "Branch names cannot be just @"
	case strings.HasPrefix(name, "refs/"):
		return "Use the short name of the branch, without refs/"
	case name == "HEAD" || strings.HasSuffix(name, "_HEAD"):
		return "HEAD is a name git keeps for itself"
	case gitexec.WholeHashName(name):
		return "A branch name cannot be a full commit hash: git would read it as the commit"
	}
	return ""
}

// BranchConflict says whether name cannot be created next to the branches that exist: one name would be a directory
// of the other (`a/b` against `a`, and `a` against `a/b`: git stores a branch as a file), or the two differ by case
// alone (on a case-insensitive file system the reference store holds one of them). Case is folded for both tests.
// The sentence names the first such branch of the list, in the order given, so it does not change between two reads
// of the same list. A branch with exactly the name is BranchExists's, not a conflict.
func BranchConflict(name string, branches []string) (sentence string, conflict bool) {
	folded := strings.ToLower(name)
	for _, b := range branches {
		other := strings.ToLower(b)
		switch {
		case b == name:
			continue
		case other == folded, strings.HasPrefix(folded, other+"/"), strings.HasPrefix(other, folded+"/"):
			return BranchNameConflict(name, b).Text, true
		}
	}
	return "", false
}

// shownName is a name of a branch in a sentence of the footer: drawable and masked (subject), then cut with an ellipsis
// to the cells the line leaves it, since the footer is cut from its end and the fact and the end of a sentence must
// survive a long name. rest is the sentence without the name.
func shownName(name, rest string) string {
	return ansi.Truncate(subject(name), max(8, min(maxSubjectCells, maxFooterCells-ansi.StringWidth(rest))), "…")
}

// BranchExists is the refusal of a name a branch already has: nothing is moved or replaced.
func BranchExists(name string) Refusal {
	e, _ := Lookup(CodeBranchExists)
	return e.refusal(shownName(name, strings.Replace(e.Format, "%s", "", 1)))
}

// BranchNameConflict is the refusal of a name that would be a directory of another branch, or the other way round,
// or that differs from one by case alone. Both names are the repository's own text, and share the cells the line
// leaves: a short one is kept whole.
func BranchNameConflict(name, other string) Refusal {
	e, _ := Lookup(CodeBranchNameConflict)
	a, b := shareCells(subject(name), subject(other), ansi.StringWidth(strings.Replace(e.Format, "%s", "", 2)))
	return e.refusal(a, b)
}

// shareCells cuts two names, already drawable, to the cells a footer line leaves them once the words around them
// (restCells) are counted: they share the place, and a short one is kept whole.
func shareCells(a, b string, restCells int) (string, string) {
	budget := max(16, maxFooterCells-restCells)
	half := budget / 2
	switch wa, wb := ansi.StringWidth(a), ansi.StringWidth(b); {
	case wa <= half:
		b = ansi.Truncate(b, budget-wa, "…")
	case wb <= half:
		a = ansi.Truncate(a, budget-wb, "…")
	default:
		a, b = ansi.Truncate(a, budget-half, "…"), ansi.Truncate(b, half, "…")
	}
	return a, b
}

// BranchNotCreated is the failure of a creation that git did not complete for a cause the registry has no sentence
// for: git's words are in the log only.
func BranchNotCreated(name string) Refusal {
	e, _ := Lookup(CodeBranchNotCreated)
	return e.refusal(shownName(name, strings.Replace(e.Format, "%s", "", 1)))
}

// BranchCreatedAt is the success sentence of a creation that did not switch: `Created feat at 1a2b3c4d`, and with a
// detached HEAD `... — HEAD is still detached`. The name gives way to the rest, which is what the footer keeps.
func BranchCreatedAt(name, short string, headDetached bool) string {
	tail := " at " + short
	if headDetached {
		tail += " — HEAD is still detached"
	}
	return "Created " + shownName(name, "Created "+tail) + tail
}

// BranchCreatedAndSwitched is the success sentence of "Create and switch": `Created feat and switched to it`.
func BranchCreatedAndSwitched(name string) string {
	const tail = " and switched to it"
	return "Created " + shownName(name, "Created "+tail) + tail
}

// maxNotSwitchedNameCells is how much of the footer the name of the branch may take in CreatedNotSwitched: the
// reason is what gives way, never the fact that the branch exists.
const maxNotSwitchedNameCells = 30

// CreatedNotSwitched is the state a "create and switch" leaves when the branch was made and the switch did not
// happen: `Created feat — not switched: Already on feat`. The reason is a sentence of the switch, cut with an
// ellipsis so the whole line fits the footer.
func CreatedNotSwitched(name, reason string) Refusal {
	e, _ := Lookup(CodeCreatedNotSwitched)
	shown := ansi.Truncate(subject(name), maxNotSwitchedNameCells, "…")
	budget := maxFooterCells - ansi.StringWidth(strings.Replace(e.Format, "%s", "", 2)) - ansi.StringWidth(shown)
	return e.refusal(shown, ansi.Truncate(sentence(reason), budget, "…"))
}
