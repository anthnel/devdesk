package gitview

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The creation of a branch (GG-28): ONE command, `branch --no-track --end-of-options <name> <full hash>`, made at the
// commit the form froze, which moves nothing but the new reference. "Create and switch" runs the checks of a switch
// first (prepareSwitch), so a switch that would be refused creates nothing, and the switch of GG-26 (execSwitch)
// after it. A creation alone writes no file, so it is not gated (no LFS read, no refusal, no notice about LFS or the
// submodules: they would describe a switch that does not happen); "Create and switch" is gated as a switch is
// (Write.Gate = ActSwitchBranch). The key table declares branch then switch, for the action as a whole.
//
// Order of the Run: the context, the name by git, no branch with that name, the commit still there, the checks of the
// switch, the command, the switch. The command runs under a context nothing cancels: once started, the reference is
// made whatever the user does, so the write is uninterruptible and esc says so.

// noteCreating is what esc says while a creation alone runs.
const noteCreating = "Creating a branch can't be interrupted once started"

// createWrite is the Write of the creation, from copies of what the form froze (Rule 110). t names the new branch and
// the commit it is made at; doSwitch asks for the switch after it.
func (m Model) createWrite(t switchTarget, doSwitch bool) Write {
	reads, tool := m.reads, gitgraph.LFSToolOf(m.tools)
	name, start := t.branch, t.tip
	switched := false
	var notes []gitgraph.Refusal // what the checks of the switch read about the files it writes, said with the result
	// a creation alone moves no commit, no file and no HEAD: it asks for the references (the graph's labels are drawn
	// again from them, the commits, the lanes, the pages and the cursor stay). Creating and switching moves all three.
	touched := RereadRefs
	if doSwitch {
		touched = RereadEverything
	}
	var gate keymap.GitAction // none: a creation alone converts no file
	note := noteCreating      // what esc says once the command started: a creation alone is no switch
	done := gitgraph.BranchCreatedAt(name, shortHash(start), t.head.Detached)
	if doSwitch {
		gate, note = keymap.ActSwitchBranch, ""
		done = gitgraph.BranchCreatedAndSwitched(name)
	}
	return Write{
		Op:                  keymap.ActCreateBranch,
		Gate:                gate,
		Refs:                []string{"refs/heads/" + name},
		Touched:             touched,
		Done:                done,
		Running:             "Creating " + gitgraph.Subject(name) + "...",
		Uninterruptible:     true,
		UninterruptibleNote: note,
		Notes:               func() []gitgraph.Refusal { return notes },
		Switched:            func() bool { return switched },
		Precheck:            func(m Model) (gitgraph.Refusal, bool) { return m.createPrecheck(name, doSwitch) },
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runCreate(ctx, repo, reads, t, doSwitch, tool, &switched, &notes)
		},
	}
}

// createPrecheck is what startWrite asks in Update, before it numbers the operation: the availability of N (the one
// function, createAvailability, without the row: the form froze the commit) and, for the button that switches, the
// one of a switch. Both are said at Warn.
func (m Model) createPrecheck(name string, doSwitch bool) (gitgraph.Refusal, bool) {
	if a := m.createAvailability(false); !a.Enabled() {
		if a.Reason == gitgraph.ReasonNoCommit.Text {
			return gitgraph.ReasonNoCommit, true
		}
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	if doSwitch {
		return m.switchForCreate(name)
	}
	return gitgraph.Refusal{}, false
}

// checkRefusal turns the failure of a read of the Run into the error it returns: a context that ended is a
// cancellation, anything else a check that failed with its cause for the log.
func checkRefusal(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &localStepError{err: ctx.Err()}
	}
	return &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
}

// createChecks is everything the creation checks before it makes the branch, in the order of the Run: the context,
// the name by git, no branch with that name, and the commit still there. It starts nothing that writes. The error is a
// refusalError (the sentence of a check that failed or of a state that changed), or a localStepError for a context that
// ended. A branch that exists is `Local branch <name> already exists` when the creation is the tracking of a remote
// branch (GG-30), else `Branch <name> already exists`.
func createChecks(ctx context.Context, reads reader, repo string, t switchTarget) error {
	name, start := t.branch, t.tip
	if err := ctx.Err(); err != nil {
		return &localStepError{err: err}
	}
	ok, err := reads.checkBranchName(ctx, repo, name)
	switch {
	case err != nil:
		return checkRefusal(ctx, err)
	case !ok:
		return &refusalError{refusal: gitgraph.ReasonBranchNameRefused}
	}
	_, found, err := reads.branchTip(ctx, repo, name)
	switch {
	case err != nil:
		return checkRefusal(ctx, err)
	case found && t.tracking():
		return &refusalError{refusal: gitgraph.LocalBranchExists(name), reread: RereadRefs}
	case found:
		return &refusalError{refusal: gitgraph.BranchExists(name), reread: RereadRefs}
	}
	exists, err := reads.checkCommit(ctx, repo, start)
	switch {
	case err != nil:
		return checkRefusal(ctx, err)
	case !exists:
		return &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	}
	return nil
}

// makeBranch is the one command that makes the branch: `branch --no-track --end-of-options <name> <full hash>`. It
// runs under a context nothing cancels, so the reference is made whatever the user does. What git answers is not
// classified here (commandFailure does it).
func makeBranch(ctx context.Context, repo, name, start string) (gitexec.Result, error) {
	return gitexec.Run(context.WithoutCancel(ctx), gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{name, start},
	})
}

// runCreate is the Run of the creation. switched is set once the switch is attempted, and notes receives what the
// checks of the switch noticed.
func runCreate(ctx context.Context, repo string, reads reader, t switchTarget, doSwitch bool, tool gitgraph.LFSTool,
	switched *bool, notes *[]gitgraph.Refusal) (gitexec.Result, error) {
	name, start := t.branch, t.tip
	if err := createChecks(ctx, reads, repo, t); err != nil {
		return gitexec.Result{}, err
	}
	var checks switchChecks
	var err error
	if doSwitch {
		if checks, err = prepareSwitch(ctx, reads, repo, t, tool); err != nil {
			return gitexec.Result{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	res, err := makeBranch(ctx, repo, name, start)
	if err != nil {
		return res, commandFailure(ctx, repo, name, res, err)
	}
	if !doSwitch {
		return res, nil
	}
	*notes = checks.notices
	*switched = true
	res, err = execSwitch(ctx, repo, reads, t, checks.set)
	if err != nil {
		err = afterTheBranchWasMade(ctx, repo, name, res, err, switched)
	}
	return res, err
}

// afterTheBranchWasMade is what the error of the switch that follows the creation becomes: the branch EXISTS whatever
// the switch did, and the footer is cut from its end, so every error but a cancellation says first that it was made
// (`Created feat — not switched: <the switch's own sentence>`, gitgraph.CreatedNotSwitched). What the switch's error
// holds stays: the state a switch cut short left (Model.left), what to read again, and git's words in the log (the
// original sentence and cause are the cause of the new one). A refusal changed nothing, so no state of a switch is
// kept (*switched is cleared); a lock git met before it changed anything, or an error nobody classified, is the same.
func afterTheBranchWasMade(ctx context.Context, repo, name string, res gitexec.Result, err error, switched *bool) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var refused *refusalError
	if errors.As(err, &refused) {
		wrapped := *refused
		wrapped.refusal = gitgraph.CreatedNotSwitched(name, refused.refusal.Text)
		wrapped.failed = true
		wrapped.reread = RereadEverything // the branch exists: the references too, whatever the refusal read again
		wrapped.cause = fmt.Errorf("%s: %w", refused.refusal.Text, refusalCause(refused))
		if !refused.failed {
			*switched = false
		}
		return &wrapped
	}
	// the switch changed nothing git could name: a lock it met, or an error nobody classified
	*switched = false
	reason := FailureDetail(err)
	var exit *gitexec.ExitError
	text := res.Stderr
	if errors.As(err, &exit) {
		text += "\n" + exit.Detail
	}
	if held, ok := gitlock.InText(ctx, repo, strings.TrimSpace(boundedText(text))); ok {
		reason = gitgraph.LockHeld(held.Rel).Text
	}
	cause := fmt.Errorf("switch: %w: git said: %s", err, strings.Join(saidLines(boundedText(text)), "; "))
	return &refusalError{refusal: gitgraph.CreatedNotSwitched(name, reason), reread: RereadEverything, failed: true, cause: cause}
}

// refusalCause is what a refusal says in the log besides its sentence: its cause, or a mark that it had none.
func refusalCause(e *refusalError) error {
	if e.cause != nil {
		return e.cause
	}
	return errors.New("no cause")
}

// commandFailure is the error of a `branch` command that failed: a lock git met is left to the machinery (lockFailure
// says it as the registry does), a cancellation or a time limit stays what it is, and anything else is the sentence
// of a branch that was not created, with git's words in the log only.
func commandFailure(ctx context.Context, repo, name string, res gitexec.Result, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, gitexec.ErrTimeout) {
		return err
	}
	text := res.Stderr
	var exit *gitexec.ExitError
	if errors.As(err, &exit) {
		text += "\n" + exit.Detail
	}
	if branchAlreadyExists(boundedText(text), name) {
		// another terminal made it after the Run's own read: nothing was moved or replaced
		return &refusalError{refusal: gitgraph.BranchExists(name), reread: RereadRefs, cause: err}
	}
	if _, held := gitlock.InText(ctx, repo, strings.TrimSpace(boundedText(text))); held {
		return err
	}
	return &refusalError{refusal: gitgraph.BranchNotCreated(name), reread: RereadRefs, failed: true, cause: err}
}

// branchAlreadyExists reads the one line git says when the name is taken, whole and from its start (the executor runs
// git with LC_ALL=C, measured on git 2.47.3), and only for the name that was asked: `fatal: a branch named '<name>'
// already exists`. Any other text, a line a hook printed, another name or an extra word is not it.
func branchAlreadyExists(text, name string) bool {
	want := "fatal: a branch named '" + name + "' already exists"
	for _, line := range textLines(text) {
		if line == want {
			return true
		}
	}
	return false
}
