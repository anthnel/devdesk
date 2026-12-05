package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// The git view holds one repository at a time. It is opened by `J` in workspaces and left by
// esc, which comes back to the workspaces list on the same row; nothing opens it by name.
//
// Its reads answer with a gitview.Answer, handed back to it wherever the user is (routeAnswer),
// so a read that lands after the user went elsewhere reaches the view that asked and never the
// one on screen. Every message the stories of its levels add implements Answer and needs no case
// here.

// handleGitGraphOpen installs the view on a repository and switches to it. A view already held
// (another repository, or the same one left by a command) is replaced: its reads end with it.
func (a *App) handleGitGraphOpen(msg workspaces.OpenGitGraphMsg) (tea.Model, tea.Cmd) {
	if msg.Repo == "" {
		return a, nil
	}
	a.dropGitView()
	a.setView(command.ViewGit, gitview.New(msg.Repo))
	a.sendScanToolsTo(command.ViewGit)
	return a, a.switchView(command.ViewGit)
}

// handleGitGraphLeave goes back to the workspaces list and drops the view. The list reads
// itself again when it is entered, which is what refreshes the status of the row, and it
// selects the row of the repository again (workspaces marked it when J was pressed).
func (a *App) handleGitGraphLeave(_ gitview.LeaveMsg) (tea.Model, tea.Cmd) {
	cmd := a.switchView(command.ViewWorkspaces)
	a.dropGitView()
	return a, cmd
}

// dropGitView ends the reads of the git view and forgets it.
func (a *App) dropGitView() {
	if held, ok := a.views[command.ViewGit].(gitview.Model); ok {
		held.Cancel()
	}
	delete(a.views, command.ViewGit)
}
