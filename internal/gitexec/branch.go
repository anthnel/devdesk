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
// A `branch` Spec that gives one of the forms that read or delete (`--list`, `--delete`, `--show-current`, ...: the
// branchForms, which only options that make git leave the creation mode may be in) is judged as before: it is no
// creation. A Spec with no revision is a listing and passes.

// CreatableBranch reports whether name may be the name of a branch the view creates: a name a switch may be given
// (SwitchableBranch) that is also not a name git or a reader would take for something else: no leading dash, no
// `refs/` prefix (a short name only), and no name of the `*_HEAD` family git keeps for itself (`FETCH_HEAD`,
// `ORIG_HEAD`, `MERGE_HEAD`...). It is the rule of the view's BranchNameProblem, or stricter, and never looser than
// `git check-ref-format --branch` (TestTheLocalRuleNeverAcceptsWhatGitRefuses).
func CreatableBranch(name string) bool {
	return SwitchableBranch(name) &&
		!strings.HasPrefix(name, "-") &&
		!strings.HasPrefix(name, "refs/") &&
		!strings.HasSuffix(name, "_HEAD")
}

// branchForms are the options of the `branch` rule with which git lists, deletes or shows and never creates a
// branch, even when it is given names: each one was run against git 2.47.3 with a name and a start point, with
// and without --track (TestAFormOfBranchThatIsExemptNeverCreatesABranch, which keeps the list to that). `--format`
// is NOT one: it only shapes a listing, and `branch --format=x --track --end-of-options new HEAD` creates `new`
// with an upstream. With a name to make it is a creation like any other, and the shape below refuses it.
var branchForms = set("--list", "--delete", "--all", "-a", "--remotes", "-r", "--show-current",
	"--contains", "--merged", "--no-merged", "--set-upstream-to", "--unset-upstream")

// fullHash is an object name in lower-case hexadecimal: 40 digits, or 64 for a SHA-256 repository.
var fullHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// checkBranch refuses a `branch` Spec that names a branch to make and is not the one shape of a creation.
func checkBranch(s Spec) error {
	given := map[string]bool{}
	for _, o := range s.Opts {
		given[optName(o)] = true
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
