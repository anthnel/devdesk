package gitgraph

import (
	"slices"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// The decision and the words of the prune of the merged local branches (GG-29b): `P` of the Branches level deletes,
// in one go, the branches HEAD already holds that are safe to lose. Everything here is pure; the facts come from
// gitread.ReadMergedBranches and the references of the remotes.

// MaxPrune is the most branches one prune deletes; the rest is left for another one.
const MaxPrune = 100

// RemoteHead is the HEAD of a remote as the repository knows it: the remote and the FULL reference its HEAD points
// at (`refs/remotes/origin/main`).
type RemoteHead struct {
	Remote, Target string
}

// alwaysDefault are the names that are a default branch whatever the remotes say.
var alwaysDefault = []string{"main", "master"}

// conventionalDefaults are the names that stand for a default or a long-lived branch by convention: kept as well when a
// remote does not say where its HEAD points (PruneFacts.ProtectConventional), `release/` being a prefix.
var conventionalDefaults = []string{"develop", "dev", "trunk"}

// ConventionalDefault says a local branch is named like a default or long-lived branch by convention: `develop`, `dev`,
// `trunk` or anything under `release/`, matched on the whole name.
func ConventionalDefault(name string) bool {
	if rest, ok := strings.CutPrefix(name, "release/"); ok && rest != "" {
		return true
	}
	return slices.Contains(conventionalDefaults, name)
}

// DefaultBranches returns the names of the default branches, sorted in bytes: main and master always, and the
// branch each remote's HEAD points at. The answer is closed to the failure: when the list of the remote branches was
// cut (complete is false) the default of a remote may be among the ones not read, and a HEAD that points outside its
// own remote's namespace is not a default DevDesk can name; either way ok is false and nothing is to be pruned.
func DefaultBranches(heads []RemoteHead, complete bool) (names []string, ok bool) {
	if !complete {
		return nil, false
	}
	names = slices.Clone(alwaysDefault)
	for _, h := range heads {
		if h.Remote == "" {
			return nil, false
		}
		branch, found := strings.CutPrefix(h.Target, "refs/remotes/"+h.Remote+"/")
		if !found || branch == "" {
			return nil, false
		}
		names = append(names, branch)
	}
	slices.Sort(names)
	return slices.Compact(names), true
}

// JudgePrune is JudgeDelete with the one change that makes a prune safe to run unattended: a branch that was never
// pushed (no upstream, or an upstream that is a local branch) is refused instead of going on with a notice. A branch
// whose upstream is gone still goes, with the notice D gives.
func JudgePrune(f DeleteFacts) DeleteVerdict {
	v := JudgeDelete(f)
	if v.Refusal != nil {
		return v
	}
	for _, n := range v.Notices {
		if n.Code == CodeBranchUnpushed {
			r := n
			return DeleteVerdict{Refusal: &r}
		}
	}
	return v
}

// PruneBranch is a local branch HEAD holds, as the read gave it.
type PruneBranch struct {
	Name, Tip                                        string
	Upstream, UpstreamFull, UpstreamRemote, Worktree string
	Current, Gone                                    bool
	// Ahead is the number of commits ahead of the upstream.
	Ahead int
}

// PruneFacts is what the selection reads.
type PruneFacts struct {
	// Merged is what gitread.ReadMergedBranches gave, in any order.
	Merged []PruneBranch
	// Into is the current branch, or HEAD, as DeleteFacts.Into.
	Into string
	// Defaults are the names of the default branches (DefaultBranches).
	Defaults []string
	// DefaultUpstreams are the full references the HEADs of the remotes point at.
	DefaultUpstreams []string
	// ProtectConventional is set when at least one remote does not say where its HEAD points: what the default branch of
	// that remote is cannot be read, so the conventional names (ConventionalDefault) are kept as well.
	ProtectConventional bool
}

// PruneSelection is what a prune would do, and what it keeps.
type PruneSelection struct {
	// Prunable is sorted by name in bytes, at most MaxPrune, and a copy.
	Prunable []PruneBranch
	// NotPushed counts the merged branches that are not protected and that were never pushed or are ahead of their
	// upstream: they are kept and said.
	NotPushed int
	// Protected counts the current branch, one another work tree has, a default branch, a branch that tracks one
	// and a name that is not literal.
	Protected int
	// Over counts the prunable branches past MaxPrune.
	Over int
}

// SelectPrunable decides, for every merged branch, whether a prune deletes it: it is protected (counted in
// Protected), kept because it was never pushed (NotPushed), or prunable. What is prunable is exactly what JudgePrune
// accepts, so a branch D would refuse is never in it. The input is not changed.
func SelectPrunable(f PruneFacts) PruneSelection {
	var s PruneSelection
	for _, b := range f.Merged {
		switch {
		case protected(b, f):
			s.Protected++
		case JudgePrune(deleteFactsOf(b, f.Into)).Refusal != nil:
			s.NotPushed++
		default:
			s.Prunable = append(s.Prunable, b)
		}
	}
	slices.SortStableFunc(s.Prunable, func(a, b PruneBranch) int { return strings.Compare(a.Name, b.Name) })
	if len(s.Prunable) > MaxPrune {
		s.Over = len(s.Prunable) - MaxPrune
		s.Prunable = s.Prunable[:MaxPrune]
	}
	return s
}

// protected says a branch is never pruned: the current one, one another work tree has, a default branch, one that
// tracks a default branch of a remote, and a name the executor would not take literally.
func protected(b PruneBranch, f PruneFacts) bool {
	return b.Current || b.Worktree != "" || !gitexec.SwitchableBranch(b.Name) ||
		slices.Contains(alwaysDefault, b.Name) || slices.Contains(f.Defaults, b.Name) ||
		(f.ProtectConventional && ConventionalDefault(b.Name)) ||
		(b.UpstreamFull != "" && slices.Contains(f.DefaultUpstreams, b.UpstreamFull))
}

// deleteFactsOf is the facts D would judge the branch on: it is merged, so nothing is left of it that HEAD lacks.
func deleteFactsOf(b PruneBranch, into string) DeleteFacts {
	return DeleteFacts{
		Branch: b.Name, Current: b.Current, Worktree: b.Worktree, Into: into,
		Upstream: b.Upstream, UpstreamRemote: b.UpstreamRemote, Ahead: b.Ahead, Gone: b.Gone,
	}
}

// PruneStatus is what happened to one branch of a prune.
type PruneStatus int

// The statuses of a branch of a prune.
const (
	// PruneDeleted: the branch was deleted.
	PruneDeleted PruneStatus = iota
	// PruneGone: the branch was no longer there.
	PruneGone
	// PruneMoved: the branch was skipped because its tip is no longer the one the user was shown.
	PruneMoved
	// PruneRefused: the branch was not deleted, for a Reason.
	PruneRefused
	// PruneNotProcessed: the prune stopped before it reached the branch.
	PruneNotProcessed
)

// PruneReason is why a branch was refused, in the order a bilan says them.
type PruneReason int

// The reasons a branch is refused.
const (
	PruneElsewhere PruneReason = iota
	PruneNotMerged
	PruneNotPushed
	PruneLocked
	// PruneOther is a refusal DevDesk has no word for: the log has it.
	PruneOther
)

var pruneReasonWords = [...]string{"checked out elsewhere", "not merged", "not pushed", "locked", "see logs"}

// PruneResult is the outcome for one branch. Branch and Tip are for the log: no sentence holds them.
type PruneResult struct {
	Branch, Tip string
	Status      PruneStatus
	Reason      PruneReason
	// MovedAfter says the branch moved between the check and the deletion: it was deleted at another tip than the
	// one shown.
	MovedAfter bool
	// Warned says git deleted the branch and warned about it: it holds commits its upstream has and HEAD does not, so
	// HEAD moved since the question.
	Warned bool
}

// PruneReport is the outcome of a prune, one result per branch it was asked to delete.
type PruneReport []PruneResult

// pruneCounts are what a bilan says.
type pruneCounts struct {
	deleted, moved, gone, refused, notProcessed int
	movedAfter                                  bool
	warned                                      bool
	reasons                                     [len(pruneReasonWords)]bool
}

func (r PruneReport) counts() (c pruneCounts) {
	for _, x := range r {
		switch x.Status {
		case PruneDeleted:
			c.deleted++
			c.movedAfter = c.movedAfter || x.MovedAfter
			c.warned = c.warned || x.Warned
		case PruneGone:
			c.gone++
		case PruneMoved:
			c.moved++
		case PruneRefused:
			c.refused++
			reason := x.Reason
			if reason < 0 || int(reason) >= len(pruneReasonWords) {
				reason = PruneOther
			}
			c.reasons[reason] = true
		case PruneNotProcessed:
			c.notProcessed++
		}
	}
	return c
}

// BranchNoun is `branch` for one and `branches` for the rest.
func BranchNoun(n int) string {
	if n == 1 {
		return "branch"
	}
	return "branches"
}

// PruneSummary is the bilan of a prune, in the grammar of the bilan of P on the engines' lists
// (components.RemovalSummary) with a branch's words: `Deleted 3 branches`, `Deleted 2 of 5 branches — 1 could not be
// deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone`, `3 branches could not be deleted (not
// merged)`. The parts come in a fixed order, the reasons too, and no name or hash is in it.
func PruneSummary(r PruneReport) string {
	c := r.counts()
	total := c.deleted + c.moved + c.gone + c.refused + c.notProcessed
	if total == 0 {
		return "Nothing deleted"
	}
	if c.deleted == total {
		return "Deleted " + strconv.Itoa(c.deleted) + " " + BranchNoun(c.deleted)
	}
	// each part is a count and what it says, so that with nothing deleted the noun can follow the first number
	type part struct {
		n    int
		text string
	}
	var tail []part
	if c.refused > 0 {
		var why []string
		for i, word := range pruneReasonWords {
			if c.reasons[i] {
				why = append(why, word)
			}
		}
		tail = append(tail, part{c.refused, "could not be deleted (" + strings.Join(why, ", ") + ")"})
	}
	if c.moved > 0 {
		tail = append(tail, part{c.moved, "skipped (tip moved)"})
	}
	if c.gone > 0 {
		tail = append(tail, part{c.gone, "already gone"})
	}
	if c.notProcessed > 0 {
		tail = append(tail, part{c.notProcessed, "not processed"})
	}
	words := make([]string, len(tail))
	for i, p := range tail {
		words[i] = strconv.Itoa(p.n) + " " + p.text
	}
	if c.deleted > 0 {
		return "Deleted " + strconv.Itoa(c.deleted) + " of " + strconv.Itoa(total) + " branches — " + strings.Join(words, ", ")
	}
	words[0] = strconv.Itoa(tail[0].n) + " " + BranchNoun(tail[0].n) + " " + tail[0].text
	return strings.Join(words, ", ")
}

// PruneLevel is the level the bilan is said at: Error for a refusal DevDesk cannot explain or a prune that stopped
// before the end, Warning for what the user can act on (a refusal it explains, a skipped branch, one deleted at
// another tip), Info when everything was deleted or already gone.
func PruneLevel(r PruneReport) components.Level {
	c := r.counts()
	switch {
	case c.reasons[PruneOther] || c.notProcessed > 0:
		return components.LevelError
	case c.refused > 0 || c.moved > 0 || c.movedAfter || c.warned:
		return components.LevelWarning
	}
	return components.LevelInfo
}

// ReasonBranchPruneNothing is a prune that finds nothing to delete.
var ReasonBranchPruneNothing = fixed(CodeBranchPruneNothing)

// ReasonBranchPruneDefaultUnknown is a prune refused because the default branch cannot be found.
var ReasonBranchPruneDefaultUnknown = fixed(CodeBranchPruneDefaultUnknown)

// BranchPruneNothingKept is a prune that finds nothing to delete while some merged branches were kept because they
// were never pushed: `Nothing to prune — 2 not pushed branches kept`. A count of zero is the plain sentence.
func BranchPruneNothingKept(notPushed int) Refusal {
	if notPushed <= 0 {
		return ReasonBranchPruneNothing
	}
	e, _ := Lookup(CodeBranchPruneNothingKept)
	return e.refusal(pruneCount(notPushed))
}

// pruneCount is the closed phrase a sentence says a number of kept branches in.
func pruneCount(n int) string {
	return strconv.Itoa(n) + " not pushed " + BranchNoun(n)
}

// isPruneCount reports whether s is a phrase pruneCount writes for a number of at least one.
func isPruneCount(s string) bool {
	digits, ok := strings.CutSuffix(s, " not pushed branch")
	if ok {
		return digits == "1"
	}
	digits, ok = strings.CutSuffix(s, " not pushed branches")
	n, err := strconv.Atoi(digits)
	return ok && err == nil && n >= 2 && strconv.Itoa(n) == digits
}

// PruneKept says how many not pushed branches a prune kept: `1 not pushed branch kept`, `3 not pushed branches
// kept`; empty when there are none.
func PruneKept(notPushed int) string {
	if notPushed <= 0 {
		return ""
	}
	return pruneCount(notPushed) + " kept"
}
