package gitexec

// What a switch may be (GG-26a). The closed list of options (rules.go) keeps every flag that forces,
// discards, merges, stashes or detaches out of the command; what the list cannot judge is the revision of
// a switch, which is a branch name a repository chose, and the two options that make the command the one
// the view means. checkSwitch is that judgement. It is a safety net that holds for every caller, whatever
// the view asked: the view builds exactly one shape and a Spec of any other shape is refused before
// anything starts.
//
//   - exactly one revision, the short name of a local branch, and no path: `git switch` never reads a
//     pathspec, so a path would only be refused by git ("only one reference expected"), and the closing
//     `--` the executor puts after the revisions of `log` and `diff` is not put after a switch's;
//   - `--no-guess`, so a name that is only a remote branch creates no tracking branch by guessing, and
//     `--no-overwrite-ignore`, so an ignored file the target tracks is never silently replaced;
//   - a name git would rewrite is refused: `HEAD` (a branch of that name is ambiguous with it), `-` (the
//     previous branch), `@` and `@{...}` (HEAD and the reflog), and any text a reference cannot be named
//     with. A name that starts with a dash is accepted: after the executor's `--end-of-options` it is
//     literal, and it is a legal branch name.
//
// A switch that creates a branch (`--create`, `-c`, `-C`, `--force-create`) is refused: no option for it is in the
// list of the rule, and checkSwitch says so by name, so a story that adds one has to change this check too.

// SwitchableBranch reports whether name is a branch name a switch of the view may be given: the rules
// above, for a caller that wants to grey the action before it builds a Spec.
func SwitchableBranch(name string) bool {
	return name != "HEAD" && name != "-" && validRefName(name)
}

// checkSwitch refuses a switch that is not one local branch, with the two options that make it safe.
func checkSwitch(s Spec) error {
	given := map[string]bool{}
	for _, o := range s.Opts {
		given[optName(o)] = true
	}
	for _, create := range []string{"--create", "-c", "-C", "--force-create"} {
		if given[create] {
			return invalid("a switch of the view creates no branch")
		}
	}
	if len(s.Revs) != 1 || len(s.Paths) != 0 {
		return invalid("a switch names one branch and no path")
	}
	if !given["--no-guess"] || !given["--no-overwrite-ignore"] {
		return invalid("a switch carries --no-guess and --no-overwrite-ignore")
	}
	if !SwitchableBranch(s.Revs[0]) {
		return invalid("Revs[0] of a switch is not the name of a branch that can be switched to")
	}
	return nil
}
