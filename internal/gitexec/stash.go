package gitexec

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
