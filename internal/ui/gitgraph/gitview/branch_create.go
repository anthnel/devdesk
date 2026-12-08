package gitview

import (
	"context"
	"errors"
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
	done := "Created " + gitgraph.Subject(name) + " at " + shortHash(start)
	switch {
	case doSwitch:
		done = "Created " + gitgraph.Subject(name) + " and switched to it"
	case t.head.Detached:
		done += " — HEAD is still detached"
	}
	var gate keymap.GitAction // none: a creation alone converts no file
	if doSwitch {
		gate = keymap.ActSwitchBranch
	}
	return Write{
		Op:              keymap.ActCreateBranch,
		Gate:            gate,
		Refs:            []string{"refs/heads/" + name},
		Touched:         touched,
		Done:            done,
		Running:         "Creating " + gitgraph.Subject(name) + "...",
		Uninterruptible: true,
		Notes:           func() []gitgraph.Refusal { return notes },
		Switched:        func() bool { return switched },
		Precheck:        func(m Model) (gitgraph.Refusal, bool) { return m.createPrecheck(name, doSwitch) },
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runCreate(ctx, repo, reads, t, doSwitch, tool, &switched, &notes)
		},
	}
}

// createPrecheck is what startWrite asks in Update, before it numbers the operation: the one availability of N and,
// for the button that switches, the one of a switch.
func (m Model) createPrecheck(name string, doSwitch bool) (gitgraph.Refusal, bool) {
	if m.unborn() {
		return gitgraph.ReasonNoCommit, true
	}
	if a, ok := m.writesRefusal(); ok {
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

// runCreate is the Run of the creation. switched is set once the switch is attempted, and notes receives what the
// checks of the switch noticed.
func runCreate(ctx context.Context, repo string, reads reader, t switchTarget, doSwitch bool, tool gitgraph.LFSTool,
	switched *bool, notes *[]gitgraph.Refusal) (gitexec.Result, error) {
	name, start := t.branch, t.tip
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	ok, err := reads.checkBranchName(ctx, repo, name)
	switch {
	case err != nil:
		return gitexec.Result{}, checkRefusal(ctx, err)
	case !ok:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonBranchNameRefused}
	}
	_, found, err := reads.branchTip(ctx, repo, name)
	switch {
	case err != nil:
		return gitexec.Result{}, checkRefusal(ctx, err)
	case found:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.BranchExists(name), reread: RereadRefs}
	}
	exists, err := reads.checkCommit(ctx, repo, start)
	switch {
	case err != nil:
		return gitexec.Result{}, checkRefusal(ctx, err)
	case !exists:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	}
	var checks switchChecks
	if doSwitch {
		if checks, err = prepareSwitch(ctx, reads, repo, t, tool); err != nil {
			return gitexec.Result{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	res, err := gitexec.Run(context.WithoutCancel(ctx), gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{name, start},
	})
	if err != nil {
		return res, commandFailure(ctx, repo, name, res, err)
	}
	if !doSwitch {
		return res, nil
	}
	*notes = checks.notices
	*switched = true
	res, err = execSwitch(ctx, repo, reads, t, checks.set)
	var refused *refusalError
	if errors.As(err, &refused) && !refused.failed {
		// the branch was made and git refused the switch after it, changing nothing: the branch stays, both are said,
		// and there is no switch whose state to keep
		*switched = false
		return res, &refusalError{refusal: gitgraph.CreatedNotSwitched(name, refused.refusal.Text), reread: RereadEverything, failed: true, cause: err}
	}
	return res, err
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
	if _, held := gitlock.InText(ctx, repo, strings.TrimSpace(boundedText(text))); held {
		return err
	}
	return &refusalError{refusal: gitgraph.BranchNotCreated(name), reread: RereadRefs, failed: true, cause: err}
}
