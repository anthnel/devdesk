package app

import (
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// The git view holds one repository at a time. It is opened by `J` in workspaces and left by
// esc, which comes back to the workspaces list on the same row; nothing opens it by name.
//
// Its reads answer with a gitview.Answer, handed back to it wherever the user is (routeAnswer),
// so a read that lands after the user went elsewhere reaches the view that asked and never the
// one on screen. Every message the stories of its levels add implements Answer and needs no case
// here. The one exception is the end of a write, gitview.GitOpResultMsg: it is the end of a run of the
// jobs registry, so it has its own case (routeWork), which settles the run before the view sees the
// message and whether or not the view is still held (GG-11).

// handleGitGraphOpen installs the view on a repository and switches to it. A view already held
// (another repository, or the same one left by a command) is replaced: its reads end with it.
func (a *App) handleGitGraphOpen(msg workspaces.OpenGitGraphMsg) (tea.Model, tea.Cmd) {
	if msg.Repo == "" {
		return a, nil
	}
	a.dropGitView()
	// the store and the forge of this context, so that F offers the forge token as F of `ws` does
	// (DEVDESK-1030); nothing is read here, the token is loaded in the Cmd of a fetch
	a.setView(command.ViewGit, gitview.New(msg.Repo).WithForgeToken(a.sharedState.Secrets.Storage, a.config.Forge.URL))
	a.sendScanToolsTo(command.ViewGit)
	return a, a.switchView(command.ViewGit)
}

// handleGitGraphLeave goes back to the workspaces list and drops the view. The list reads
// itself again when it is entered, which is what refreshes the status of the row, and it
// selects the row of the repository again (workspaces marked it when J was pressed, so
// LeaveMsg.Repo is not what finds the row: it says which repository was left, for the log and
// for a test).
//
// The message is a Cmd's answer, so it can land after the user went elsewhere (esc, then a
// command of the palette): the view is dropped all the same, but the screen is not taken back
// to workspaces, which would undo the user's own move.
func (a *App) handleGitGraphLeave(_ gitview.LeaveMsg) (tea.Model, tea.Cmd) {
	if a.currentView != command.ViewGit {
		log.Printf("INFO [app/git] left the git view while another view was on screen: not going back to workspaces")
		a.dropGitView()
		return a, nil
	}
	cmd := a.switchView(command.ViewWorkspaces)
	a.dropGitView()
	return a, cmd
}

// dropGitView ends the reads and the write of the git view and forgets it. A write that runs is
// marked as asked to stop in the registry too, as esc does, so that `:jobs` and MCP read it stopping
// and then cancelled and never "done" for work that was cut; its result still settles the run
// (GG-11). The mark is found by the target, the run being admitted or not: an esc pressed before the
// router admitted the write marks nothing, which is only cosmetic (the context of the write ended, so
// the result is a cancellation). The result may say the write was made before the cancellation
// reached it: the run then reads cancelled although the repository holds the change. A write that cannot be
// stopped (Write.Uninterruptible) is left alone: its result alone settles the run.
func (a *App) dropGitView() {
	if held, ok := a.views[command.ViewGit].(gitview.Model); ok {
		held.CancelAll()
		// a write that cannot be stopped (a switch, once git started) is not marked either: `:jobs` would read it
		// stopping and then cancelled for a checkout that was made, and its real result settles the run
		if held.Running() && !held.Uninterruptible() {
			if id, found := a.jobs.FindItem(jobs.KindGitWrite, held.Repo()); found {
				a.jobs.Cancel(id)
			}
		}
	}
	delete(a.views, command.ViewGit)
}
