package gitexec

import (
	"regexp"
	"strings"
)

// What a branch creation may be (GG-28). The closed list of options (rules.go) keeps every flag that forces,
// moves, copies, edits or recurses out of `branch`; what the list cannot judge is the shape of the command, which
// the view builds exactly one way and checkBranch holds for every caller:
//
//	branch --no-track --end-of-options <name> <full hash>
//
//   - the SHORT name of the new branch (git would create refs/heads/refs/heads/x for `refs/heads/x`), one that
//     CreatableBranch accepts, and a start point that is a full object name of 40 or 64 lowercase hex digits: never
//     HEAD, a branch or any expression, so what is created is what the view read and showed, and nothing a work
//     tree file or a reference could change the meaning of;
//   - `--no-track` always and `--track` never, so `branch.autoSetupMerge` and `branch.autoSetupRebase` cannot
//     write an upstream into the configuration;
//   - no path: `git branch` never reads a pathspec.
//
// A `branch` Spec that gives `--delete` is judged by checkBranchDelete and one that gives `--set-upstream-to` by
// checkBranchSetUpstream (below). One that gives another form that
// reads (`--list`, `--show-current`, ...: the branchForms, which only options that make git leave the creation mode
// may be in) is judged as before: it is no creation. A Spec with no revision is a listing and passes.

// CreatableBranch reports whether name may be the name of a branch the view creates: a name a switch may be given
// (SwitchableBranch) that is also not a name git or a reader would take for something else: no leading dash, no
// `refs/` prefix (a short name only), and no name of the `*_HEAD` family git keeps for itself (`FETCH_HEAD`,
// `ORIG_HEAD`, `MERGE_HEAD`...), and no name that is a whole object name (WholeHashName). It is the rule of the view's BranchNameProblem, or stricter, and never looser than
// `git check-ref-format --branch` (TestTheLocalRuleNeverAcceptsWhatGitRefuses).
func CreatableBranch(name string) bool {
	return SwitchableBranch(name) &&
		!strings.HasPrefix(name, "-") &&
		!strings.HasPrefix(name, "refs/") &&
		!strings.HasSuffix(name, "_HEAD") &&
		!WholeHashName(name)
}

// wholeHash is 40 or 64 hexadecimal digits in either case, which git reads as an object name before it reads a branch.
var wholeHash = regexp.MustCompile(`^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// WholeHashName reports whether name is exactly an object name's worth of hexadecimal digits: `git rev-parse` answers
// the object and not the branch of that name, and warns that the refname is ambiguous (measured on git 2.47.3, with
// capital letters too, and 64 digits in a sha256 repository: in a sha1 repository a 64-digit name is not masked, and
// is refused all the same since the rule does not know the repository). A path (`a/<40 hex>`), 39 or 41 digits and an
// abbreviation are not masked and are accepted.
func WholeHashName(name string) bool { return wholeHash.MatchString(name) }

// branchForms are the options of the `branch` rule with which git lists or shows and never creates a
// branch (`--delete` and `--set-upstream-to` are not: checkBranch judges them first, each by its own shape;
// `--unset-upstream` stays here, no production code uses it, a follow-up removes it), even when it is given names: each one was run against git 2.47.3 with a name and a start point, with
// and without --track (TestAFormOfBranchThatIsExemptNeverCreatesABranch, which keeps the list to that). `--format`
// is NOT one: it only shapes a listing, and `branch --format=x --track --end-of-options new HEAD` creates `new`
// with an upstream. With a name to make it is a creation like any other, and the shape below refuses it.
var branchForms = set("--list", "--all", "-a", "--remotes", "-r", "--show-current",
	"--contains", "--merged", "--no-merged", "--unset-upstream")

// fullHash is an object name in lower-case hexadecimal: 40 digits, or 64 for a SHA-256 repository.
var fullHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// checkBranch refuses a `branch` Spec that names a branch to make and is not the one shape of a creation.
func checkBranch(s Spec) error {
	given := map[string]bool{}
	for _, o := range s.Opts {
		given[optName(o)] = true
	}
	if given["--delete"] {
		return checkBranchDelete(s)
	}
	if given["--set-upstream-to"] {
		return checkBranchSetUpstream(s)
	}
	for form := range branchForms {
		if given[form] {
			return nil
		}
	}
	if len(s.Revs) == 0 {
		return nil
	}
	if !given["--no-track"] || given["--track"] {
		return invalid("a branch creation carries --no-track and never --track")
	}
	if len(s.Revs) != 2 || len(s.Paths) != 0 {
		return invalid("a branch creation names the new branch and its start point, and no path")
	}
	if !CreatableBranch(s.Revs[0]) {
		return invalid("Revs[0] of a branch creation is not a name that can be created")
	}
	if !fullHash.MatchString(s.Revs[1]) {
		return invalid("Revs[1] of a branch creation is not a full object name")
	}
	return nil
}

// checkBranchDelete holds the one shape of a branch deletion (GG-29), whatever else branchForms exempts:
//
//	branch --delete --end-of-options <name>
//
// Opts is exactly `--delete`: no `--quiet` (the view reads the `Deleted branch` line), no `--remotes` or `--all` (a
// remote-tracking branch is never deleted), no `--force` or `-D` (the closed list has neither and never will), no
// listing form. One name, because with several git deletes the ones it can and fails for the others; a name a switch
// may be given (SwitchableBranch), so `@{-1}`, which git expands into the previous branch, and `HEAD` are refused; and
// no path. A name that starts with a dash is literal after `--end-of-options`.
func checkBranchDelete(s Spec) error {
	if len(s.Opts) != 1 || s.Opts[0] != "--delete" {
		return invalid("a branch deletion carries --delete and no other option")
	}
	if len(s.Revs) != 1 || len(s.Paths) != 0 {
		return invalid("a branch deletion names one branch and no path")
	}
	if !SwitchableBranch(s.Revs[0]) {
		return invalid("Revs[0] of a branch deletion is not the name of a local branch")
	}
	return nil
}

// ValidRemoteTrackingRef reports whether ref is a remote-tracking reference the view may set a branch's upstream to
// (GG-30): the prefix `refs/remotes/`, a rest that follows the rules of a reference name (validRefName, which refuses
// a pattern too), and at least one `/` in the rest, a remote and a branch. Never a short name (`origin/x`: git reads
// a local branch of that name first), never `refs/heads/x` (an upstream that is a local branch) and never a tag. It
// is never looser than `git check-ref-format` (TestTheRemoteTrackingRuleNeverAcceptsWhatGitRefuses).
func ValidRemoteTrackingRef(ref string) bool {
	rest, ok := strings.CutPrefix(ref, "refs/remotes/")
	if !ok || !strings.Contains(rest, "/") || strings.Contains(rest, "*") {
		return false
	}
	return validRefName(rest)
}

// checkBranchSetUpstream holds the one shape of an upstream setting (GG-30, D239), whatever else branchForms exempts:
//
//	branch --set-upstream-to=<refs/remotes/remote/branch> --end-of-options <name>
//
// Opts is exactly the one option with its value glued, a ValidRemoteTrackingRef: no `--track`, `--unset-upstream`,
// `--quiet`, `--force`, listing form or second `--set-upstream-to`. One name that CreatableBranch accepts, because
// `git branch --set-upstream-to=<ref>` with no name acts on the CURRENT branch, and a name that starts with a dash is
// literal after `--end-of-options`. No path. It writes the configuration of that branch and nothing else.
func checkBranchSetUpstream(s Spec) error {
	if len(s.Opts) != 1 {
		return invalid("an upstream setting carries --set-upstream-to and no other option")
	}
	value, ok := strings.CutPrefix(s.Opts[0], "--set-upstream-to=")
	if !ok || !ValidRemoteTrackingRef(value) {
		return invalid("--set-upstream-to of a branch takes a remote-tracking reference, glued to the option")
	}
	if len(s.Revs) != 1 || len(s.Paths) != 0 {
		return invalid("an upstream setting names one branch and no path")
	}
	if !CreatableBranch(s.Revs[0]) {
		return invalid("Revs[0] of an upstream setting is not the name of a branch that can be set up")
	}
	return nil
}
