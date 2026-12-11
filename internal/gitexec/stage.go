package gitexec

// What staging and unstaging may be (GG-31, D-a of the plan). The closed lists of options (rules.go) keep every flag
// that forces, widens, reaches the work tree or reads another commit out of these three subcommands; what a list
// cannot say is how many paths a form takes and that it takes no revision, and `--all` (which `check-attr` and
// `branch` accept, so it cannot be a refused option for everyone). checkAdd, checkRestore and checkRm are that judgement, a safety net that
// holds for every caller: the view builds exactly one of three shapes and a Spec of any other shape is refused
// before anything starts.
//
//	add -- <path>...                                         stage a file, a folder, or the list of "stage all"
//	restore --no-recurse-submodules --staged -- <path>...    unstage (HEAD resolves; the recursion option is forced by
//	                                                         the executor, noRecurseSubs); two paths for a staged rename
//	rm --cached -- <path>                                    unstage on a branch with no commit, ONE path
//
// No form takes a revision (so no `--end-of-options` is written) and every path comes after the `--` buildArgv always
// writes. A path is a file name: GIT_LITERAL_PATHSPECS=1 is the executor's, so no glob and no magic pathspec is read.
// `rm --cached` takes one path and no `-r`, so a folder is never removed from the index by recursion; `--quiet` is not
// part of any form, and none of the three takes `--pathspec-from-file` (the paths stay in the argv, where they can be
// judged).
//
// On a branch with no commit `rm --cached` runs the user's own global clean filter, as any staging does: the filters a
// repository declares are refused by the audit before the command, so the program is the user's (class G of the
// table "What runs").

// stagePaths judges what the three forms share: no revision and at least one path.
func stagePaths(sub string, s Spec) error {
	if len(s.Revs) != 0 {
		return invalid("%s of the view takes no revision", sub)
	}
	if len(s.Paths) == 0 {
		return invalid("%s of the view names at least one path", sub)
	}
	return nil
}

// checkAdd refuses an `add` Spec that is not `add -- <path>...`.
func checkAdd(s Spec) error {
	if err := stagePaths("add", s); err != nil {
		return err
	}
	for _, o := range s.Opts {
		// `--all` is named: it is no refused option (check-attr and branch take it), and it would stage the whole tree
		if optName(o) == "--all" {
			return invalid("add of the view stages named paths and never --all")
		}
	}
	if len(s.Opts) != 0 {
		return invalid("add of the view takes no option")
	}
	return nil
}

// checkRestore refuses a `restore` Spec that is not `restore --staged -- <path>...`.
func checkRestore(s Spec) error {
	if err := stagePaths("restore", s); err != nil {
		return err
	}
	if len(s.Opts) != 1 || s.Opts[0] != "--staged" {
		return invalid("restore of the view carries --staged and no other option")
	}
	return nil
}

// checkRm refuses an `rm` Spec that is not `rm --cached -- <path>`.
func checkRm(s Spec) error {
	if err := stagePaths("rm", s); err != nil {
		return err
	}
	if len(s.Opts) != 1 || s.Opts[0] != "--cached" {
		return invalid("rm of the view carries --cached and no other option")
	}
	if len(s.Paths) != 1 {
		return invalid("rm --cached of the view names exactly one path")
	}
	return nil
}
