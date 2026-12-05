package app

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-13: the git view is a view of the router that J opens on a repository and esc leaves. These
// tests give it a folder that is not there, so that no git is started (the router's tests start
// none; the reads of the view are the view's own tests).

// missingRepo is a repository folder that no longer exists.
func missingRepo(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") }

// run feeds the messages a Cmd returns to the router, one level deep, and returns the Cmds that
// answers produced.
func run(t *testing.T, a *App, cmd tea.Cmd) []tea.Cmd {
	t.Helper()
	var next []tea.Cmd
	for _, msg := range testutil.Msgs(cmd) {
		if _, c := a.Update(msg); c != nil {
			next = append(next, c)
		}
	}
	return next
}

func TestTheGitViewIsOpenedOnARepositoryAndNamedInTheWindowTitle(t *testing.T) {
	a := router(t, &bareView{})
	repo := missingRepo(t)

	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: repo})
	if a.currentView != command.ViewGit {
		t.Fatalf("current view = %q, want the git view", a.currentView)
	}
	view, ok := a.views[command.ViewGit].(gitview.Model)
	if !ok || view.Repo() != repo {
		t.Fatalf("the view holds %T on %q", a.views[command.ViewGit], repo)
	}
	if cmd == nil {
		t.Error("opening started nothing: the view would never read")
	}
	if title := windowTitle(a.currentView, a.currentContext); !strings.Contains(title, "git-graph") {
		t.Errorf("the window title %q does not name the view", title)
	}
}

// Nothing a user types resolves to the view: it needs a repository, and ws is where one is chosen.
func TestTheGitViewIsNotReachedByName(t *testing.T) {
	for _, name := range []string{"git-graph", "git", "gitgraph", "git graph"} {
		if cmd := command.ParseCommand(name); cmd.Type == command.CommandView && cmd.View == command.ViewGit {
			t.Errorf(":%s opens the git view", name)
		}
	}
	for _, name := range command.ViewNames() {
		if name == string(command.ViewGit) {
			t.Error("the git view is offered as a landing view or in the palette")
		}
	}
	if !contains(command.AllViewNames(), string(command.ViewGit)) {
		t.Error("the contract tests of the router would not reach the git view")
	}
}

// The answers of the reads reach the view that asked, whatever view is on screen: a read that
// lands after the user went elsewhere must not be handed to that other view.
func TestAnAnswerOfTheGitViewIsRoutedToItWhereverTheUserIs(t *testing.T) {
	other := &bareView{}
	a := router(t, other)
	repo := missingRepo(t)

	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: repo})
	pending := run(t, a, cmd) // enteredMsg: the view starts its first read
	if len(pending) == 0 {
		t.Fatal("the view started no read")
	}

	// the user goes elsewhere before the read answers
	a.views[command.ViewStatus] = other
	a.currentView = command.ViewStatus
	other.received = nil
	for _, c := range pending {
		run(t, a, c)
	}
	for _, msg := range other.received {
		if _, isAnswer := msg.(gitview.Answer); isAnswer {
			t.Errorf("the view on screen received %T", msg)
		}
	}
	held, ok := a.views[command.ViewGit].(gitview.Model)
	if !ok {
		t.Fatal("the git view was dropped when the user went elsewhere")
	}
	if text := ansi.Strip(held.RenderFooter(120)); !strings.Contains(text, "Folder no longer exists") {
		t.Errorf("the answer did not reach the view that asked: %q", text)
	}
}

// esc: the router goes back to the workspaces list and the view is gone.
func TestLeavingTheGitViewGoesBackToWorkspaces(t *testing.T) {
	a := router(t, &bareView{})
	a.Update(workspaces.OpenGitGraphMsg{Repo: missingRepo(t)})

	_, cmd := a.Update(gitview.LeaveMsg{Repo: "/x"})
	if a.currentView != command.ViewWorkspaces {
		t.Errorf("current view = %q, want workspaces", a.currentView)
	}
	if _, held := a.views[command.ViewGit]; held {
		t.Error("the git view is still held after esc")
	}
	if cmd == nil {
		t.Error("workspaces was not entered: its list would not be read again")
	}
}

// Opening on another repository replaces the view and ends the reads of the first.
func TestOpeningAnotherRepositoryReplacesTheView(t *testing.T) {
	a := router(t, &bareView{})
	a.Update(workspaces.OpenGitGraphMsg{Repo: missingRepo(t)})
	second := missingRepo(t)
	a.Update(workspaces.OpenGitGraphMsg{Repo: second})
	if got := a.views[command.ViewGit].(gitview.Model).Repo(); got != second {
		t.Errorf("the view holds %q, want the second repository", got)
	}
	// an empty request opens nothing
	a.Update(workspaces.OpenGitGraphMsg{})
	if got := a.views[command.ViewGit].(gitview.Model).Repo(); got != second {
		t.Errorf("a request with no repository replaced the view: %q", got)
	}
}

// A context switch rebuilds every view; the git view has no repository then and goes back to
// workspaces by itself.
func TestAGitViewBuiltWithNoRepositoryGoesBack(t *testing.T) {
	a := router(t, &bareView{})
	a.Update(workspaces.OpenGitGraphMsg{Repo: missingRepo(t)})
	cmd := a.reinitializeViews()
	if _, ok := a.views[command.ViewGit].(gitview.Model); !ok {
		t.Fatal("the rebuilt view is not the git view")
	}
	var left bool
	for _, c := range run(t, a, cmd) {
		for _, msg := range testutil.Msgs(c) {
			if _, ok := msg.(gitview.LeaveMsg); ok {
				left = true
			}
		}
	}
	if !left {
		t.Error("a git view with no repository stays on screen")
	}
}
