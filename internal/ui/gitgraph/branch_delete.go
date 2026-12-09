package gitgraph

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The words and the decision of the deletion of a local branch (GG-29). There is no forced delete: a branch that
// holds a commit HEAD does not, or that is ahead of its upstream, is refused with the number, and the rest is a
// notice. Everything here is pure; the reads that give the facts are gitread.ReadBranchMerge's.

// ReasonBranchDeleteCurrent is a deletion of the branch that is checked out here.
var ReasonBranchDeleteCurrent = fixed(CodeBranchDeleteCurrent)

// ReasonBranchDeleteNameUnsafe is a deletion of a name the executor cannot take literally (`HEAD`, `@{-1}`, a name
// git would expand or a reference cannot have): it is done in a terminal.
var ReasonBranchDeleteNameUnsafe = fixed(CodeBranchDeleteNameUnsafe)

// commitCount is the closed phrase a sentence says a number of commits in: `1 commit`, `3 commits`, and
// `more than 1000 commits` for a count that stopped at its cap (n is then the cap, a lower bound of one).
func commitCount(n int, capped bool) string {
	n = max(n, 1)
	switch {
	case capped:
		return "more than " + strconv.Itoa(n) + " commits"
	case n == 1:
		return "1 commit"
	}
	return strconv.Itoa(n) + " commits"
}

// isCommitCount reports whether s is a phrase commitCount writes.
func isCommitCount(s string) bool {
	if more, ok := strings.CutPrefix(s, "more than "); ok {
		digits, ok := strings.CutSuffix(more, " commits")
		n, err := strconv.Atoi(digits)
		return ok && err == nil && n >= 1 && strconv.Itoa(n) == digits
	}
	if s == "1 commit" {
		return true
	}
	digits, ok := strings.CutSuffix(s, " commits")
	n, err := strconv.Atoi(digits)
	return ok && err == nil && n >= 2 && strconv.Itoa(n) == digits
}

// countedSentence is a sentence of the shape `<name> has <count> <what> <name>`, written with the two names sharing
// the cells of the footer.
func countedSentence(code Code, first string, count string, second string) Refusal {
	e, _ := Lookup(code)
	rest := strings.Replace(strings.Replace(e.Format, "%s", "", 1), "%s", count, 1)
	a, b := shareCells(subject(first), subject(second), ansi.StringWidth(strings.Replace(rest, "%s", "", 1)))
	return e.refusal(a, count, b)
}

// BranchNotMerged is the refusal of a deletion of a branch that holds commits HEAD does not: `feat has 3 commits
// not merged into main`. into is the current branch, or `HEAD` for a detached one (empty is HEAD too). The count is
// the cap, with `more than`, when capped.
func BranchNotMerged(branch string, n int, capped bool, into string) Refusal {
	if into == "" {
		into = "HEAD"
	}
	return countedSentence(CodeBranchNotMerged, branch, commitCount(n, capped), into)
}

// BranchNotInUpstream is the refusal of a deletion of a branch that is ahead of its upstream: `feat has 2 commits
// not pushed to origin/feat`.
func BranchNotInUpstream(branch string, n int, upstream string) Refusal {
	return countedSentence(CodeBranchNotInUpstream, branch, commitCount(n, false), upstream)
}

// parseCounted finds the two names and the count of a sentence `<a> has <count> <what> <b>` the way the sentence is
// written, reading the count as a closed phrase: a branch may be called like the words around it, and the lazy
// reading of a format would take its first `has` for the end of the name. Of the readings that leave two names of
// at most maxSubjectCells each, the one that starts the count last is taken.
func parseCounted(text, what string) ([]string, bool) {
	const has = " has "
	for i := strings.LastIndex(text, has); i > 0; i = strings.LastIndex(text[:i], has) {
		rest := text[i+len(has):]
		for j := strings.LastIndex(rest, what); j > 0; j = strings.LastIndex(rest[:j], what) {
			count, second := rest[:j], rest[j+len(what):]
			first := text[:i]
			if second != "" && isCommitCount(count) && ansi.StringWidth(first) <= maxSubjectCells && ansi.StringWidth(second) <= maxSubjectCells {
				return []string{first, count, second}, true
			}
		}
	}
	return nil, false
}

func parseNotMerged(text string) ([]string, bool) { return parseCounted(text, " not merged into ") }
func parseNotPushed(text string) ([]string, bool) { return parseCounted(text, " not pushed to ") }

// oneName is a sentence of one name, which gives way to the rest of the line: the fact is what the footer keeps.
func oneName(code Code, name string) Refusal {
	e, _ := Lookup(code)
	return e.refusal(shownName(name, strings.Replace(e.Format, "%s", "", 1)))
}

// BranchUnpushed is the notice of a deletion of a branch that was never pushed: `feat has not been pushed`.
func BranchUnpushed(branch string) Refusal { return oneName(CodeBranchUnpushed, branch) }

// BranchUpstreamGone is the notice of a deletion of a branch whose upstream no longer exists.
func BranchUpstreamGone(branch string) Refusal { return oneName(CodeBranchUpstreamGone, branch) }

// BranchDeleteUnmerged is the refusal git gave although the view had judged the branch merged: the branch moved, or
// HEAD did. Nothing was deleted.
func BranchDeleteUnmerged(branch string) Refusal { return oneName(CodeBranchDeleteUnmerged, branch) }

// BranchNotDeleted is a deletion git did not complete for a cause the registry has no sentence for: git's words are
// in the log only.
func BranchNotDeleted(branch string) Refusal { return oneName(CodeBranchNotDeleted, branch) }

// DeleteFacts is what the decision reads: the branch and what the two reads of ReadBranchMerge and the view's own
// state say of it.
type DeleteFacts struct {
	// Branch is the local branch, as git names it.
	Branch string
	// Current says it is checked out in this work tree.
	Current bool
	// Worktree is the path of another work tree that has it checked out, empty if none.
	Worktree string
	// Into is what NotInHead is counted against, as shown: the current branch, or HEAD (also when empty).
	Into string
	// NotInHead is the number of commits of the branch HEAD does not hold; zero or less means none.
	NotInHead int
	// NotInHeadCapped says there are more than the cap.
	NotInHeadCapped bool
	// Upstream is the upstream as shown, empty when there is none.
	Upstream string
	// UpstreamRemote is `.` when the upstream is a local branch.
	UpstreamRemote string
	// Ahead is the number of commits ahead of the upstream.
	Ahead int
	// Gone says the upstream no longer exists.
	Gone bool
}

// DeleteVerdict is the decision: a refusal, or at most one notice about a deletion that goes on.
type DeleteVerdict struct {
	// Refusal, when set, says the deletion does not go on, and why.
	Refusal *Refusal
	// Notices is what to say about a deletion that goes on; empty when Refusal is set.
	Notices []Refusal
}

// JudgeDelete decides a deletion, in this order: the current branch, another work tree, a name the executor would not
// take literally, commits HEAD does not hold (a capped count is never a merged branch), commits ahead of an upstream
// that exists. What is left goes on, with the notice that the branch was never pushed (no upstream, or an upstream
// that is a local branch) or that its upstream is gone.
func JudgeDelete(f DeleteFacts) DeleteVerdict {
	refuse := func(r Refusal) DeleteVerdict { return DeleteVerdict{Refusal: &r} }
	switch {
	case f.Current:
		return refuse(ReasonBranchDeleteCurrent)
	case f.Worktree != "":
		return refuse(BranchElsewhere(f.Branch, f.Worktree))
	case !gitexec.SwitchableBranch(f.Branch):
		return refuse(ReasonBranchDeleteNameUnsafe)
	case f.NotInHead > 0 || f.NotInHeadCapped:
		return refuse(BranchNotMerged(f.Branch, f.NotInHead, f.NotInHeadCapped, f.Into))
	case f.Upstream != "" && !f.Gone && f.Ahead > 0:
		return refuse(BranchNotInUpstream(f.Branch, f.Ahead, f.Upstream))
	}
	switch {
	case f.Upstream == "" || f.UpstreamRemote == ".":
		return DeleteVerdict{Notices: []Refusal{BranchUnpushed(f.Branch)}}
	case f.Gone:
		return DeleteVerdict{Notices: []Refusal{BranchUpstreamGone(f.Branch)}}
	}
	return DeleteVerdict{}
}
