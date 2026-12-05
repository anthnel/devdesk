package app

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/forge/auth"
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

// openedWithReadsUnderWay opens the git view on a folder that is not there and delivers the
// signal that starts its first read, so the view holds the context of a read under way.
func openedWithReadsUnderWay(t *testing.T, a *App) gitview.Model {
	t.Helper()
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: missingRepo(t)})
	run(t, a, cmd)
	held, ok := a.views[command.ViewGit].(gitview.Model)
	if !ok || held.Cancelled() {
		t.Fatalf("no live git view: %T cancelled=%v", a.views[command.ViewGit], ok && held.Cancelled())
	}
	return held
}

// Every path that builds the views again ends the reads of the git view with the rest: a read
// left alone runs until git's timeout.
func TestEveryRebuildOfTheViewsEndsTheReadsOfTheGitView(t *testing.T) {
	rebuilds := map[string]func(a *App){
		"a logout":           func(a *App) { a.Update(auth.LogoutCompleteMsg{}) },
		"a saved settings":   func(a *App) { a.rebuildViews() },
		"a context switch":   func(a *App) { a.reinitializeViews() },
		"another repository": func(a *App) { a.Update(workspaces.OpenGitGraphMsg{Repo: missingRepo(t)}) },
	}
	for name, rebuild := range rebuilds {
		t.Run(name, func(t *testing.T) {
			a := router(t, &bareView{})
			held := openedWithReadsUnderWay(t, a)
			// the user went elsewhere by the palette, while the read runs
			a.views[command.ViewStatus] = &bareView{}
			a.currentView = command.ViewStatus

			rebuild(a)
			if !held.Cancelled() {
				t.Error("the reads of the git view are still running")
			}
			if view, held := a.views[command.ViewGit].(gitview.Model); held && name != "another repository" && view.Repo() != "" {
				t.Errorf("the git view survived the rebuild on %q", view.Repo())
			}
		})
	}
}

// J then esc, with the real workspaces view: the git view opens on the row, esc comes back to
// workspaces on the same row, and a path with a line feed in it goes through unchanged.
func TestJThenEscRoundTripsThroughTheRealWorkspacesView(t *testing.T) {
	a := router(t, &bareView{})
	ws := workspaces.New(testConfig(), nil, "default")
	a.setView(command.ViewWorkspaces, ws)
	a.currentView = command.ViewWorkspaces
	a.resize(a.width, a.height)

	dir := t.TempDir()
	plain := filepath.Join(dir, "alpha")
	odd := filepath.Join(dir, "beta\nrepo") // a folder name can hold a line feed on Unix
	entries := []workspaces.Entry{
		{Name: "alpha", Path: plain, IsDir: true, IsGitRepo: true, GitBranch: "main"},
		{Name: "beta\nrepo", Path: odd, IsDir: true, IsGitRepo: true, GitBranch: "main"},
	}
	a.Update(workspaces.EntriesLoadedMsg{Entries: entries})
	a.Update(testutil.Key("down")) // the cursor is on the second row

	_, cmd := a.Update(testutil.Key("J"))
	for _, c := range run(t, a, cmd) { // OpenGitGraphMsg is the first message: the router opens the view
		run(t, a, c)
	}
	view, ok := a.views[command.ViewGit].(gitview.Model)
	if a.currentView != command.ViewGit || !ok || view.Repo() != odd {
		t.Fatalf("J opened %q on %q, want the git view on %q", a.currentView, view.Repo(), odd)
	}
	if strings.ContainsAny(view.GetTitle(), "\n\r") {
		t.Errorf("the title holds a line feed: %q", view.GetTitle())
	}

	// esc: the view closes, the list comes back on the same row
	_, cmd = a.Update(testutil.Key("esc"))
	for _, msg := range testutil.Msgs(cmd) {
		a.Update(msg)
	}
	if a.currentView != command.ViewWorkspaces {
		t.Fatalf("esc went to %q, want workspaces", a.currentView)
	}
	if _, held := a.views[command.ViewGit]; held {
		t.Error("the git view is still held")
	}
	// the list is read again on the way back: the row is selected again by its path, whatever
	// order the listing comes in
	a.Update(workspaces.EntriesLoadedMsg{Entries: []workspaces.Entry{entries[1], entries[0]}})
	_, cmd = a.Update(testutil.Key("J"))
	var reopened string
	for _, msg := range testutil.Msgs(cmd) {
		if open, ok := msg.(workspaces.OpenGitGraphMsg); ok {
			reopened = open.Repo
		}
	}
	if reopened != odd {
		t.Errorf("J after the round trip names %q, want the row it left: %q", reopened, odd)
	}
}

// A LeaveMsg that lands after the user went elsewhere drops the view and leaves the screen alone.
func TestALateLeaveDoesNotTakeTheUserBackToWorkspaces(t *testing.T) {
	a := router(t, &bareView{})
	held := openedWithReadsUnderWay(t, a)
	a.views[command.ViewStatus] = &bareView{}
	a.currentView = command.ViewStatus

	_, cmd := a.Update(gitview.LeaveMsg{Repo: held.Repo()})
	if a.currentView != command.ViewStatus {
		t.Errorf("a late esc moved the user to %q", a.currentView)
	}
	if _, kept := a.views[command.ViewGit]; kept || !held.Cancelled() {
		t.Error("the git view was not dropped")
	}
	if cmd != nil {
		t.Error("a late esc started something")
	}
}
