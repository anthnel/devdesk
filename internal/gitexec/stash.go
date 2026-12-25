package gitexec

import "regexp"

// What a stash push may be (GG-35, D246). The WriteLocal profile lists `stash push` as one shape, `stash push
// [--include-untracked] [--message=<msg>]`, and nothing that names a file:
//
//   - no revision and no path: `git stash push -- <path>` stashes those paths only, and the view stashes the whole
//     work tree. The option list (rules.go) leaves out `--pathspec-from-file`, `--patch`, `--all`, `--staged` and
//     `--keep-index`, and `--force` is refused by name;
//   - no standard input, so no `--pathspec-file-nul` and no list of paths read from it;
//   - it runs WITHOUT GIT_LITERAL_PATHSPECS (withoutLiteralPathspecs): with the variable git 2.47 makes the entry
//     and leaves the untracked files in the work tree, because the pathspec it builds to remove them is read as a
//     name. That is safe here exactly because the form takes no pathspec, which is what this check holds.

// checkStashPush refuses a `stash push` Spec that is not the one shape: the options are the rule's, this is what a list
// of options cannot say.
func checkStashPush(s Spec) error {
	if len(s.Revs) != 0 {
		return invalid("stash push of the view takes no revision")
	}
	if len(s.Paths) != 0 {
		return invalid("stash push of the view takes no path: it stashes the whole work tree")
	}
	if s.Stdin != nil {
		return invalid("stash push of the view takes no standard input")
	}
	return nil
}

// What a stash drop may be (GG-36a, D247). git refuses a SHA ("is not a stash reference") and reads a bare `stash@{n}` as
// a branch or a tag when one is named `stash` (measured, git 2.47.3), so the one form that names an entry without
// ambiguity is the full reference, with the rank resolved by the caller right before the call.

// stashRevision is `refs/stash@{<n>}`, n being 0 or one to six digits without a leading zero. ASCII only: `\d` is not used.
var stashRevision = regexp.MustCompile(`^refs/stash@\{(0|[1-9][0-9]{0,5})\}$`)

// checkStashRevision accepts exactly refs/stash@{<n>}. GG-36b reuses it for pop and apply.
func checkStashRevision(rev string) error {
	if !stashRevision.MatchString(rev) {
		return invalid("a stash entry is named refs/stash@{<n>}, n being 0 or up to six digits without a leading zero")
	}
	return nil
}

// checkStashDrop refuses a `stash drop` Spec that is not the one shape: no option (the rule's), one revision that
// checkStashRevision accepts, no path and no standard input.
func checkStashDrop(s Spec) error {
	if len(s.Revs) != 1 {
		return invalid("stash drop of the view takes exactly one revision")
	}
	if err := checkStashRevision(s.Revs[0]); err != nil {
		return err
	}
	if len(s.Paths) != 0 {
		return invalid("stash drop of the view takes no path")
	}
	if s.Stdin != nil {
		return invalid("stash drop of the view takes no standard input")
	}
	return nil
}
