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
// A switch that creates a branch (`--create`, `-c`, `-C`, `--force-create`, and `--track`, `-t`, `--no-track`, which
// create the branch of a remote one or belong to a creation) is refused by name. GG-30 does not add the form: the
// branch that tracks a remote one is made by `branch --no-track` and `branch --set-upstream-to` (checkBranch), then
// switched to (D239: `switch --create --track` leaves the index of the target on the old branch when the tracking
// fails, measured on git 2.47.3).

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
	// `--track` and `-t` CREATE the branch of a remote one (measured on git 2.47.3), and `--no-track` is the other half
	// of a creation: a switch of the view has no use for any of them (GG-30, D239).
	for _, create := range []string{"--create", "-c", "-C", "--force-create", "--track", "-t", "--no-track"} {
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
