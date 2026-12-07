package gitlock

import (
	"context"
	"path/filepath"
)

// Operation is a multi-step operation git started in a work tree and left unfinished: a merge that
// stopped for a conflict or for the message, a rebase, a cherry-pick, a revert, a `git am`. The user
// finishes or aborts it in a terminal; a switch of the branch started in the middle of one is refused
// by DevDesk before git is asked.
type Operation string

// The operations, spelled as the sentence of the registry says them. OpNone is the zero value.
const (
	OpNone       Operation = ""
	OpMerge      Operation = "merge"
	OpRebase     Operation = "rebase"
	OpCherryPick Operation = "cherry-pick"
	OpRevert     Operation = "revert"
	OpAm         Operation = "am"
	// OpSequence is a cherry-pick or a revert of several commits that stopped between two: the `sequencer`
	// directory says an operation of the sequencer is under way and not which of the two (its todo list does,
	// which is not read).
	OpSequence Operation = "cherry-pick or revert"
)

// Operations lists the operations Detect can answer, in the order it looks for them: the closed list a
// sentence of the registry may name.
func Operations() []Operation {
	return []Operation{OpRebase, OpAm, OpMerge, OpCherryPick, OpRevert, OpSequence}
}

// Detect looks for the files git leaves while an operation is under way, in the git directory of the
// work tree (the private one of a linked work tree), and answers the first it finds. It asks `Lstat` for
// a handful of names and starts nothing: it opens, reads and follows nothing, so a file that is a link or
// a directory is the sign all the same. A rebase is the `rebase-merge` directory, or `rebase-apply`
// without the `applying` file that marks `git am`; a `sequencer` directory alone is a cherry-pick or a
// revert of several commits that stopped between two. An error is ErrUnreadable: the caller treats the
// answer as not known and does not go on.
func Detect(gitDir string) (Operation, error) {
	has := func(name string) (bool, error) {
		return exists(filepath.Join(gitDir, name))
	}
	steps := []struct {
		file string
		op   func() (Operation, error)
	}{
		{"rebase-merge", func() (Operation, error) { return OpRebase, nil }},
		{"rebase-apply", func() (Operation, error) {
			applying, err := has("rebase-apply/applying")
			if err != nil || applying {
				return OpAm, err
			}
			return OpRebase, nil
		}},
		{"MERGE_HEAD", func() (Operation, error) { return OpMerge, nil }},
		{"CHERRY_PICK_HEAD", func() (Operation, error) { return OpCherryPick, nil }},
		{"REVERT_HEAD", func() (Operation, error) { return OpRevert, nil }},
		{"sequencer", func() (Operation, error) { return OpSequence, nil }},
	}
	for _, s := range steps {
		found, err := has(s.file)
		if err != nil {
			return OpNone, err
		}
		if found {
			return s.op()
		}
	}
	return OpNone, nil
}

// InProgress is Detect for a repository: the check of the repository the executor makes (the one
// process `gitexec.Inspect` starts) gives the git directory of the work tree, and the files are looked
// for in it. A repository the check refuses, a cancellation and a directory that cannot be searched are
// errors, which refuse: nothing says no operation is under way.
func InProgress(ctx context.Context, repo string) (Operation, error) {
	got, err := inspectGitDir(ctx, repo)
	if err != nil {
		return OpNone, err
	}
	return Detect(got)
}

func inspectGitDir(ctx context.Context, repo string) (string, error) {
	gitDir, _, err := dirs(ctx, repo)
	return gitDir, err
}
