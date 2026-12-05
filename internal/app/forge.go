package app

import (
	"context"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/forge"
	"github.com/anthnel/devdesk/internal/forge/session"
	"github.com/anthnel/devdesk/internal/ui/forge/auth"
)

// ForgeAutoLoginMsg reports the result of the auto-login
type ForgeAutoLoginMsg struct {
	Forge forge.Forge
	User  forge.User
	Error error
}

// tryAutoLogin attempts to automatically log in to GitLab with saved credentials
func (a *App) tryAutoLogin() tea.Cmd {
	url := a.config.Forge.URL
	forgeType := a.config.Forge.Type
	storage := a.sharedState.Secrets.Storage

	// No auto-login if no URL is configured
	if url == "" {
		return nil
	}

	return func() tea.Msg {
		auth := session.NewAuth(storage)

		// The token comes from the store and nowhere else: it is no longer
		// written in plaintext in the configuration (§3.9).
		token, err := auth.LoadCredentials(url)
		if err != nil || token == "" {
			return ForgeAutoLoginMsg{}
		}

		result, err := auth.AuthenticateOnly(context.Background(), forgeType, url, token)
		if err != nil {
			log.Printf("Auto-login failed: %v", err)
			return ForgeAutoLoginMsg{Error: err}
		}

		log.Printf("Auto-login successful: %s", result.User.Username)
		return ForgeAutoLoginMsg{Forge: result.Forge, User: result.User}
	}
}

// handleAutoLoginResult applies a successful auto-login. A failure is ignored:
// the user can still authenticate by hand from the auth view.
func (a *App) handleAutoLoginResult(msg ForgeAutoLoginMsg) (tea.Model, tea.Cmd) {
	if msg.Error != nil || msg.Forge == nil {
		return a, nil
	}

	log.Printf("GitLab auto-login successful for user: %s", msg.User.Username)
	return a, a.setAuthenticated(msg.Forge, msg.User)
}

// handleAuthResult intercepts a manual authentication to persist the config and
// populate the shared state before the view sees it.
func (a *App) handleAuthResult(msg auth.AuthResultMsg) (tea.Model, tea.Cmd) {
	if msg.Error != nil {
		// The error is already handled by the view, just forward the message
		return a, a.forwardToActiveView(msg)
	}

	log.Printf("GitLab authentication successful for user: %s", msg.User.Username)
	indexCmd := a.setAuthenticated(msg.Forge, msg.User)

	if msg.ConfigToSave != nil {
		if err := config.Save(msg.ConfigToSave); err != nil {
			log.Printf("ERROR: Failed to save config after authentication: %v", err)
		} else {
			log.Printf("Config saved successfully (URL: %s)", msg.ConfigToSave.Forge.URL)
		}
	}

	// Forward the message to the view to update the UI
	return a, tea.Batch(indexCmd, a.forwardToActiveView(msg))
}

// setAuthenticated records a live GitLab session in the shared state, which is
// what every GitLab-backed view reads to decide whether it can load anything.
//
// It returns the work a new session starts: the forge index, read back from
// disk and walked again (forge_index.go).
func (a *App) setAuthenticated(backend forge.Forge, user forge.User) tea.Cmd {
	a.sharedState.Forge = backend
	a.sharedState.CurrentUser = user
	a.sharedState.IsAuthenticated = true
	return a.startForgeIndex()
}

// clearAuthenticated is setAuthenticated's mirror, and the cached data goes with
// the session: groups, projects and the dashboard counters were all read
// through the client that just stopped being valid.
func (a *App) clearAuthenticated() {
	a.sharedState.Forge = nil
	a.sharedState.CurrentUser = forge.User{}
	a.sharedState.IsAuthenticated = false
	a.sharedState.ForgeStats = nil
	a.stopForgeIndex()
}

// handleLogoutComplete clears the session the way logging in sets it.
//
// It had no router handler at all: LogoutCompleteMsg was consumed by the auth
// view, which reset its own three fields and nothing else. So sharedState kept
// the client, the user and the caches — the explorer went on browsing projects
// and the header went on naming a signed-out user, because both read state
// nobody had cleared. Logging in updated the shared state and logging out did
// not, which is the asymmetry that made it possible.
//
// Every view but the auth view is dropped: clearing sharedState does not empty
// a table the explorer already loaded. The auth view is kept because it is on
// screen and has just written "Logged out successfully".
func (a *App) handleLogoutComplete(msg auth.LogoutCompleteMsg) (tea.Model, tea.Cmd) {
	log.Printf("GitLab logout for context %s", a.currentContext)
	a.clearAuthenticated()

	authView := a.views[command.ViewGitAuth]
	abandoned := a.abandonBatches()
	a.dropGitView() // its reads end with it
	a.views = make(map[command.ViewType]Screen)
	if authView != nil {
		a.setView(command.ViewGitAuth, authView)
	}
	a.createView(a.currentView)

	return a, tea.Batch(a.forwardToActiveView(msg), a.requestResize(), abandoned)
}
