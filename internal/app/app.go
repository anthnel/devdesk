package app

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"sync/atomic"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/credentials"
	"github.com/anthnel/devdesk/internal/forward"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/clusters"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/configuration"
	"github.com/anthnel/devdesk/internal/ui/containers"
	"github.com/anthnel/devdesk/internal/ui/filebrowser"
	"github.com/anthnel/devdesk/internal/ui/forge/auth"
	"github.com/anthnel/devdesk/internal/ui/forge/explorer"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/netdiag"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/security"
	"github.com/anthnel/devdesk/internal/ui/templates"
	"github.com/anthnel/devdesk/internal/ui/theme"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// Screen is what the router holds for a top-level view: a Bubble Tea model
// whose content is also available as a plain string. Each view keeps Render()
// and wraps it in View() tea.View; the router alone decides the terminal state
// (alternate screen, colours, focus reporting) in App.View.
type Screen interface {
	tea.Model
	Render() string
}

// setView is the one door into a.views. It panics, naming the view, when the
// model has no Render(): a view that cannot be drawn is a programming error to
// catch at the install site, not a blank screen later.
func (a *App) setView(vt command.ViewType, m tea.Model) {
	screen, ok := m.(Screen)
	if !ok {
		panic(fmt.Sprintf("app: view %q (%T) has no Render() string, it is not a Screen", vt, m))
	}
	a.views[vt] = screen
}

// FormView interface for views that can have active forms
// Views implementing this interface can prevent command mode activation
type FormView interface {
	InEditMode() bool
}

// LeavingView is implemented by a view that holds an edit the user has not
// settled yet, and that would otherwise be lost when the router switches away,
// or that has a timer or a read in flight to stop (the :agent-usage poll chain).
//
// The router had no such point at all: switchView told nobody, so the
// configuration view's focused text field was written only by ↑↓ or tab. A path
// typed and abandoned with ctrl+p went nowhere, and the cached view kept showing
// it (§1.3 D62).
//
// Leave returns the settled view, whatever the settling has to say, and whether
// it may happen. A refusal cancels the switch — the alternative, letting the
// user go and reporting the abandoned value in the footer, cannot report
// anything: the footer belongs to the view, and the view is what leaves.
type LeavingView interface {
	Leave() (tea.Model, tea.Cmd, bool)
}

// App is the main model, with a multi-view router
type App struct {
	config         *config.Config
	currentContext string
	// previousContext is the context left by the last switch, "" before any.
	previousContext string
	// ctxArgs is the snapshot behind the :ctx argument suggestions.
	ctxArgs  *contextArgs
	viewport viewport.Model
	// colorProfile is the terminal's colour profile as last reported by
	// Bubble Tea (tea.ColorProfileMsg). The zero value (Unknown) keeps the
	// terminal background untouched until the first report.
	colorProfile colorprofile.Profile

	// theme is the theme in force and the state of the terminal-background
	// detection behind app.theme: auto (DEVDESK-258).
	theme themeState

	// Navigation
	currentView command.ViewType
	views       map[command.ViewType]Screen
	sharedState *shared.State

	// terminalBlurred is set by tea.BlurMsg. The zero value means focused, so a
	// terminal without focus reporting behaves as before (DEVDESK-210).
	terminalBlurred bool

	// runWhenUnfocused is app.when_unfocused = run: a blur is still tracked but
	// suspends nothing. Fed at startup, on a context switch and on every save.
	runWhenUnfocused bool

	commandMode  bool
	commandInput textinput.Model

	// Command suggestions (DEVDESK-89): the list drawn over the viewport while
	// the command line is open.
	suggester   *command.Suggester
	suggestions command.Suggestions
	// sugCursor is the highlighted row, or -1 when none is.
	sugCursor int
	sugOffset int // first row drawn when the list scrolls
	// sugNotice is the warning on the list's bottom rule. It lasts until the
	// next key, with no timer.
	sugNotice string

	// Context list overlay
	showContextList    bool
	contextList        []string
	contextSelectedIdx int
	// switchingTo names the context a switch is loading, or "" when none is.
	// While it is set the previous context's interface is not drawn: the load
	// includes a network login, and showing the old views for its duration
	// read as the new context appearing first and switching afterwards.
	switchingTo string

	// Help overlay
	showHelp     bool
	helpViewport viewport.Model

	// Selection mode (cross-view browsing)
	selectionReturnView command.ViewType // View to return to after selection
	// selectionLent is the view built in selection mode for that borrower. It is
	// what leaveSelectionMode drops so the view is rebuilt normally, and it is
	// not always the same one: workspaces for a directory, templates for a
	// template.
	selectionLent command.ViewType
	// pickerReturnView is the view a lent path picker answers (picker.go).
	pickerReturnView command.ViewType

	// Long-running work. The registry is the one bookkeeping of what is
	// running (internal/jobs); the router owns it, and owns the single animation
	// chain that animates it (D5). Views read a snapshot carried in
	// JobsChangedMsg and the frame in jobs.FrameMsg — see jobs.go.
	jobs *jobs.Registry

	// Terminal progress (DEVDESK-211): the last summary View() reads, the
	// context it was computed for, and the acknowledgement watermark per context.
	progress            jobs.Progress
	progressContext     string
	failuresReadThrough map[string]uint64
	// The one detection of the scanners — see scan_tools.go.
	toolsState
	// The cluster prerequisites, detected when a view asks — see cluster_prerequisites.go.
	clustersState
	forgeIndexState
	anim animationState
	// motionStatic pins the blink phase on (static motion). It is fed from
	// app.motion: at startup, on a context switch and on every ConfigSavedMsg.
	motionStatic bool

	// The MCP server, which lives in this process (§3.61). program is the
	// handle a request needs to reach Update() — set once by AttachProgram,
	// before the loop starts — and the three fields below are what became of
	// the attempt to serve: a running server, the address it actually bound, or
	// the reason there is none. `mcp.enabled: false` is one of those reasons
	// rather than the absence of one.
	program     *tea.Program
	mcpDispatch mcpDispatcher
	mcpServer   *http.Server
	mcpToken    string
	// mcpEpoch numbers the starts, so a report from one the session has moved
	// past is recognised and its listener closed rather than stored.
	mcpEpoch uint64

	// forwardStore is where the forwards are kept between launches (§3.75). It
	// is nil until New sets it, so a router built by a test never writes to the
	// developer's own ~/.devdesk.
	forwardStore *forward.Store

	// wantedProxyPort is the port named routes should be served on, written
	// from Update and read by the Cmd that moves the proxy. Two moves can be in
	// flight — a config saved twice quickly — and each one applies the value as
	// it is when it runs, so whichever finishes last leaves the proxy on the
	// latest port and not on a stale one.
	wantedProxyPort atomic.Int64
	// pendingInvocations holds the reply channel of every action call waiting
	// for the identifier of the run it asked for. Mutated from Update alone,
	// like everything else here.
	pendingInvocations map[invocationID]chan mcpStartReply
	mcpAddr            string
	mcpErr             error

	// Dimensions
	width            int
	height           int
	lastFooterHeight int // tracks current view's footer height for re-resize detection
	lastHeaderHeight int // header block height (rows + blank line), read by the palette geometry
}

func newCommandInput() textinput.Model {
	// Create the input for command mode
	cmdInput := textinput.New()
	cmdInput.Prompt = paletteInputPrompt
	cmdInput.CharLimit = 50

	return cmdInput
}

func newViewport(width, height int) viewport.Model {
	vp := viewport.New(viewport.WithWidth(width), viewport.WithHeight(height))
	vp.Style = viewportStyle()
	return vp
}

func viewportStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Background(theme.ColorBackground).
		Foreground(theme.ColorText).
		Border(lipgloss.NormalBorder(), false, true, true, true).
		BorderForeground(theme.ColorViewportBorder).
		BorderBackground(theme.ColorBackground)
}

// framelessViewportStyle is the viewport style for a view that draws its own
// frames (FramelessView): same background, no border.
func framelessViewportStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Background(theme.ColorBackground).
		Foreground(theme.ColorText)
}

// New creates a new App, sized to the current terminal.
func New(cfg *config.Config) *App {
	width, height, err := term.GetSize(os.Stdout.Fd())
	if err != nil {
		panic(err)
	}
	app := newWithSize(cfg, width, height)
	app.useSecrets(credentials.Select(app.currentContext, cfg.App.SecretBackend))
	// Resolved here rather than in newWithSize for the same reason as the
	// secret store: it runs exec.LookPath, and a constructor that reaches for
	// the machine is one tests cannot run twice the same way.
	app.resolveContainerEngine()
	app.useForwardStore()
	return app
}

// useSecrets points the router at a resolved secret store and sweeps whatever
// plaintext an earlier version left in this context's configuration file.
//
// It is separate from newWithSize because resolving a backend is I/O — a probe
// of the host store and a read of git's configuration — and a constructor that
// reaches for the machine's keyring is one tests cannot run twice the same way.
func (a *App) useSecrets(sel credentials.Selection) {
	a.sharedState.Secrets = sel
	a.sharedState.SecretNotices = credentials.MigrateLegacySecrets(sel, a.currentContext)
	log.Printf("Secret backend for context %q: %s", a.currentContext, sel.Backend)

	// The auth view holds the storage it was built with, so rebuild it if it
	// already exists. Every other view reaches secrets through the router.
	if _, ok := a.views[command.ViewGitAuth]; ok {
		a.setView(command.ViewGitAuth, a.newAuthView())
	}
}

// newWithSize builds the router at a given size. New() reads that size from the
// terminal; splitting it out keeps the constructor itself free of I/O.
func newWithSize(cfg *config.Config, width, height int) *App {
	currentContext, _ := config.GetCurrentContext()

	// A store is always present: views never have to test for nil.
	// New() replaces this one with the real backend via useSecrets.
	sharedState := &shared.State{
		Secrets: credentials.SessionOnly("no secret store has been resolved yet"),
		// Created here and never replaced: the forwards outlive every view
		// rebuild, and a context switch with them (§3.1).
		Forwards: forward.New(),
	}
	// Telling the registry which port is not I/O — nothing is serving yet, so
	// nothing is bound — and a route opened before the first Cmd needs to know.
	_ = sharedState.Forwards.SetProxyPort(cfg.Network.ProxyPort)

	app := &App{
		config:           cfg,
		currentContext:   currentContext,
		viewport:         newViewport(width, height),
		currentView:      defaultView(cfg),
		views:            make(map[command.ViewType]Screen),
		sharedState:      sharedState,
		jobs:             jobs.New(),
		anim:             animationState{blinkOn: true},
		motionStatic:     cfg.App.StaticMotion(),
		runWhenUnfocused: cfg.App.RunsWhenUnfocused(),
		commandInput:     newCommandInput(),
		suggester:        command.NewSuggester(),
		sugCursor:        -1,
		width:            width,
		height:           height,
	}
	app.theme.startWarns = app.chooseTheme(cfg.App, true)
	app.theme.startInitDeferred = app.theme.pending
	app.ctxArgs = &contextArgs{}
	app.suggester.WithProvider("context", app.ctxArgs)
	app.wantedProxyPort.Store(int64(cfg.Network.ProxyPort))

	// Other views are created on demand (lazy loading).
	app.createView(command.ViewDashboard)
	app.createView(command.ViewStatus)
	app.createView(app.currentView)

	// Computes the available height and propagates it to the views.
	app.resize(width, height)

	return app
}

// defaultView resolves the configured landing view, falling back to the
// dashboard when the setting is missing or unparseable.
func defaultView(cfg *config.Config) command.ViewType {
	if cfg.App.DefaultView == "" {
		return command.ViewDashboard
	}
	parsed, err := command.Parse(cfg.App.DefaultView)
	if err != nil || parsed == "" {
		return command.ViewDashboard
	}
	return parsed
}

// AttachProgram gives the router the handle an MCP request needs to reach
// Update().
//
// It is called by main() between tea.NewProgram and p.Run(), which is the only
// window where writing a field of the model is safe outside Update: the loop
// has not started, so there is nothing to race with. Anything that needs the
// program later reads it; nothing writes it again.
func (a *App) AttachProgram(p *tea.Program) {
	a.program = p
	a.mcpDispatch = mcpDispatcher{program: p}
}

// Init initializes the application
func (a *App) Init() tea.Cmd {
	// Note: resize() is already called in newWithSize() to initialize the dimensions
	cmds := []tea.Cmd{a.tryAutoLogin(), a.startMCPCmd(), a.restoreForwardsCmd(), a.detectScanTools(), a.themeInitCmd()}

	// While the terminal is still being asked, the start view's Init waits for
	// settleTheme: a view built now would be dropped by the theme change.
	if view, ok := a.views[a.currentView]; ok && !a.theme.pending {
		cmds = append(cmds, view.Init())
	}

	return tea.Batch(cmds...)
}

// requestResize asks for a fresh layout at the current size. Every handler that
// changes what the window holds returns one, because the viewport height is
// budgeted against the header and the active view's footer.
func (a *App) requestResize() tea.Cmd {
	// Read the size here, in Update's goroutine: a Cmd must not touch the model (Rule 110).
	width, height := a.width, a.height
	return func() tea.Msg {
		return tea.WindowSizeMsg{Width: width, Height: height}
	}
}

// resize lays out the window. It **iterates**, and that is necessary: the
// footer height is asked of the view (Rule 124), but a view whose footer
// depends on its own size — the dashboard hides its tab line once only one
// remains — answers based on the size it had *before*. A single pass would
// therefore leave it off by one line until the next resize.
// Two passes are enough: the second queries a view that now knows its size.
func (a *App) resize(width, height int) {
	a.width = width
	a.height = height
	a.sizePaletteInput()
	defer a.keepHighlightVisible()

	const passes = 2
	for range passes {
		if !a.layoutOnce(width, height) {
			return
		}
	}
}

// layoutOnce sizes the viewport against the active view's footer and hands the
// view its content height. It returns true when the footer height changed
// along the way, i.e. when a second pass says something different.
func (a *App) layoutOnce(width, height int) (changed bool) {
	// Rule 124: footer height is deducted from the viewport (tabs + optional info line)
	footerHeight := a.getFooterHeight()
	a.lastFooterHeight = footerHeight

	headerHeight := lipgloss.Height(a.renderHeader())
	a.lastHeaderHeight = headerHeight
	availableHeight := height - headerHeight - footerHeight
	a.viewport.SetWidth(width)
	titleHeight := a.titleLineHeight() // the custom title border line, none for a TitlelessView
	a.viewport.SetHeight(availableHeight - titleHeight)

	// Propagate to the active view. The viewport has 1 border (bottom only),
	// the view must know the inner height. A frameless view has none and
	// reclaims the line.
	viewportBorderHeight := 1
	a.viewport.Style = viewportStyle()
	if a.frameless() {
		viewportBorderHeight = 0
		a.viewport.Style = framelessViewportStyle()
	}
	contentHeight := max((availableHeight-titleHeight)-viewportBorderHeight, 1)
	if view, ok := a.views[a.currentView]; ok {
		updatedView, _ := view.Update(tea.WindowSizeMsg{Width: width, Height: contentHeight})
		a.setView(a.currentView, updatedView)
	}

	return a.getFooterHeight() != footerHeight
}

// getFooterHeight returns the current footer height for the active view.
func (a *App) getFooterHeight() int {
	if view, ok := a.views[a.currentView]; ok {
		if fv, ok := view.(FooterView); ok {
			return fv.GetFooterHeight()
		}
	}
	return 0
}

// reinitializeViews drops every view so they are rebuilt against the current
// config, and returns the init cmd for the one on screen.
func (a *App) reinitializeViews() tea.Cmd {
	log.Printf("Reinitializing views with new config")
	abandoned := a.abandonBatches()
	a.dropGitView() // its reads end with it
	a.views = make(map[command.ViewType]Screen)
	a.createView(a.currentView)

	var initCmd tea.Cmd
	if view, ok := a.views[a.currentView]; ok {
		a.theme.startInitDeferred = false
		initCmd = view.Init()
	}
	// The rebuilt view starts unaware of a blur that is still in effect.
	focusCmd := a.sendFocusTo(a.currentView, false)
	log.Printf("Views reinitialized successfully")
	return tea.Batch(initCmd, focusCmd, abandoned)
}

// BlinkingView is implemented by a view with a row that blinks for a reason the
// registry does not know (an instant action, an agent running, children loading).
// The router asks the view on screen after every Update: a level, not an edge.
type BlinkingView interface {
	WantsBlink() bool
}

// Update is the router's only entry: the dispatch, then the level check of the
// animation chain. The view's own Cmd goes through untouched; ensureTick adds a
// Cmd only when a chain has to start or be replaced, and is idempotent, so a
// handler that already called it (jobsChanged) does not double the interval.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.FocusMsg); ok && !a.terminalBlurred {
		return a, nil // focus with no prior blur: nothing to do (DEVDESK-210)
	}
	model, cmd := a.update(msg)
	a.syncTerminalProgress()
	return model, tea.Batch(cmd, a.ensureTick())
}

// wantsBlink reports whether the view on screen has a row that blinks.
func (a *App) wantsBlink() bool {
	view, ok := a.views[a.currentView].(BlinkingView)
	return ok && view.WantsBlink()
}

// applyMotion points the animation at the motion a config asks for. It is
// called wherever the router takes a new config (context switch, every save);
// the constructor sets the field directly because it has no Cmd to return.
func (a *App) applyMotion(cfg *config.Config) tea.Cmd {
	return a.setMotionStatic(cfg.App.StaticMotion())
}

// applyWhenUnfocused takes the unfocused policy a config asks for. When the
// terminal is blurred right now, the view on screen is told the new state at
// once: resumed on pause -> run, suspended on run -> pause.
func (a *App) applyWhenUnfocused(cfg *config.Config) tea.Cmd {
	run := cfg.App.RunsWhenUnfocused()
	if run == a.runWhenUnfocused {
		return nil
	}
	a.runWhenUnfocused = run
	if !a.terminalBlurred {
		return nil
	}
	return a.sendFocusTo(a.currentView, run)
}

// setMotionStatic pins the blink phase on and stops blink-only chains. The view
// on screen is handed the pinned frame at once, otherwise it would keep an off
// phase until the next tick that may never come.
func (a *App) setMotionStatic(on bool) tea.Cmd {
	a.motionStatic = on
	if !on {
		return nil
	}
	a.anim.blinkOn = true
	return a.sendFrameTo(a.currentView)
}

func (a *App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.resize(msg.Width, msg.Height)
		return a, nil

	case tea.ColorProfileMsg:
		// Router state only (View sets the terminal background); not forwarded.
		a.colorProfile = msg.Profile
		return a, nil

	case tea.BackgroundColorMsg:
		return a.handleBackgroundColor(msg)

	case themeQueryDueMsg:
		return a.handleThemeQueryDue(msg)

	case themeDetectTimeoutMsg:
		return a.handleThemeDetectTimeout(msg)

	case tea.BlurMsg:
		return a.handleTerminalBlur()

	case tea.FocusMsg:
		return a.handleTerminalFocus()

	case tea.KeyPressMsg:
		_, focusCmd := a.handleTerminalFocus() // input proves the terminal has the focus
		model, keyCmd := a.handleKeyMsg(msg)
		return model, tea.Batch(focusCmd, keyCmd)

	case tea.PasteMsg:
		_, focusCmd := a.handleTerminalFocus() // input proves the terminal has the focus
		model, pasteCmd := a.handlePasteMsg(msg)
		return model, tea.Batch(focusCmd, pasteCmd)

	// ── Contexts and themes ──────────────────────────────────────────────
	case configuration.ConfigSavedMsg:
		return a.handleConfigSaved(msg)

	case contextNamesLoadedMsg:
		return a.handleContextNamesLoaded(msg)

	case MCPServerStartedMsg:
		return a.handleMCPServerStarted(msg)

	case mcpJobsRequestMsg:
		return a.handleMCPJobsRequest(msg)

	case mcpForwardsRequestMsg:
		return a.handleMCPForwardsRequest(msg)

	case mcpStartRequestMsg:
		return a.handleMCPStartRequest(msg)

	case mcpCancelRequestMsg:
		return a.handleMCPCancelRequest(msg)

	case jobs.RefusedMsg:
		return a.handleMCPRefused(msg)

	case ContextSwitchCompleteMsg:
		return a.handleContextSwitchComplete(msg)

	case ContextSwitchErrorMsg:
		return a.handleContextSwitchError(msg)

	case ContextListMsg:
		return a.handleContextList(msg)

	// ── GitLab authentication ────────────────────────────────────────────
	case auth.AuthResultMsg:
		return a.handleAuthResult(msg)

	case auth.LogoutCompleteMsg:
		return a.handleLogoutComplete(msg)

	case ForgeAutoLoginMsg:
		return a.handleAutoLoginResult(msg)

	// ── Long-running work ────────────────────────────────────────────────
	// The animation: one chain for the whole application, held by the router
	// (D5) — see animation.go.
	case animationTickMsg:
		return a.handleAnimationTick(msg)

	// ── The scanners' detection (§3.86) — see scan_tools.go ─────────────
	case scanToolsDetectedMsg:
		return a.handleScanToolsDetected(msg)

	case shared.ScanToolsDetectRequestMsg:
		return a, a.detectScanTools()

	// ── The cluster prerequisites (OC-61a) — see cluster_prerequisites.go ─
	case clusterPrerequisitesDetectedMsg:
		return a.handleClusterPrerequisitesDetected(msg)

	case shared.ClusterPrerequisitesRequestMsg:
		return a.handleClusterPrerequisitesRequest(msg)

	// ── The forge index — see forge_index.go ────────────────────────────
	case forgeIndexLoadedMsg:
		return a.handleForgeIndexLoaded(msg)

	case forgeIndexStartedMsg:
		return a.handleForgeIndexStarted(msg)

	case forgeIndexBuiltMsg:
		return a.handleForgeIndexBuilt(msg)

	case shared.ForgeIndexEditMsg:
		return a.handleForgeIndexEdit(msg)

	case shared.ForgeIndexRefreshMsg:
		return a.handleForgeIndexRefresh()

	// Every message below reports on work already under way, and each is routed
	// to the view that started it rather than to the one on screen. None of
	// them changes the current view: a scan can run for minutes, and dragging
	// the user back to watch it was the whole of D67.
	// ── Port forwards (§3.1) ─────────────────────────────────────────────
	// The registry is the router's; a view asks and is told. Opening does
	// I/O, so it is answered with a Cmd rather than handled here.
	case forward.OpenMsg:
		return a.handleForwardOpen(msg)

	case forward.OpenedMsg:
		return a.handleForwardOpened(msg)

	case forward.CloseMsg:
		return a.handleForwardClose(msg)

	case forward.ToggleMsg:
		return a.handleForwardToggle(msg)

	case forward.ProxyPortSetMsg:
		return a.handleProxyPortSet(msg)

	case forward.ToggledMsg:
		return a.handleForwardToggled(msg)

	case forward.RestoredMsg:
		return a.handleForwardRestored(msg)

	case forward.SavedMsg:
		return a.handleForwardSaved(msg)

	case forward.RefreshMsg:
		return a.handleForwardRefresh()

	case jobs.StartMsg:
		return a.handleStartJobs(msg)

	case jobs.CancelOpenMsg:
		return a.handleCancelOpen(msg)

	case jobs.CancelMsg:
		return a.handleCancel(msg)

	case jobs.CancelTargetMsg:
		return a.handleCancelTarget(msg)

	case jobs.CancelItemMsg:
		return a.handleCancelItem(msg)

	case jobs.ForgetTargetMsg:
		return a.handleForgetTarget(msg)

	// The clone reports through the registry like everything else now (D3).
	// Its run is *open*: the walk that discovers repositories is the slow part,
	// so targets arrive as they are found and CloneRunFinishedMsg seals the run
	// rather than merely closing a screen.
	case explorer.CloneEventMsg:
		return a.routeWork(command.ViewGitExplorer, msg)

	case explorer.CloneRunFinishedMsg:
		return a.routeWork(command.ViewGitExplorer, msg)

	// Creating and deleting on a forge are network calls, and the tree used to
	// blank itself for the whole of one. They report like the clone now, so the
	// row spins where the user asked for it and `:jobs` can see the work.
	case explorer.GroupCreatedMsg:
		return a.routeWork(command.ViewGitExplorer, msg)

	case explorer.ProjectCreatedMsg:
		return a.routeWork(command.ViewGitExplorer, msg)

	case explorer.DeleteCompleteMsg:
		return a.routeWork(command.ViewGitExplorer, msg)

	case workspaces.WorkspaceScanStartingMsg:
		return a.routeWork(command.ViewWorkspaces, msg)

	case workspaces.WorkspaceScanCompleteMsg:
		return a.routeWork(command.ViewWorkspaces, msg)

	case workspaces.WorkspaceSyncStartingMsg:
		return a.routeWork(command.ViewWorkspaces, msg)

	case workspaces.WorkspaceSyncCompleteMsg:
		return a.routeWork(command.ViewWorkspaces, msg)

	case workspaces.EntryDeletedMsg:
		// A delete is confirmed in a modal and then runs on its own; the marker
		// it sets is cleared here or not at all.
		return a.routeWork(command.ViewWorkspaces, msg)

	case filebrowser.EntryDeletedMsg:
		return a.routeWork(command.ViewFiles, msg)

	// A template's scan is a directory scan like the workspaces one, reported
	// the same way; it reaches the templates view even after the user has gone
	// elsewhere, and the registry hears about it either way.
	case templates.ScanStartingMsg:
		return a.routeWork(command.ViewTemplates, msg)

	case templates.ScanCompleteMsg:
		return a.routeWork(command.ViewTemplates, msg)

	// A template's sync reports the same way. A message that implements
	// jobs.Reporter but has no case here is delivered to the view and never
	// reaches the registry, which leaves the run in progress for the life of
	// the session.
	case templates.SyncStartingMsg:
		return a.routeWork(command.ViewTemplates, msg)

	case templates.SyncCompleteMsg:
		return a.routeWork(command.ViewTemplates, msg)

	// One target of an action on several containers (OC-52): a jobs.Reporter, routed so the
	// registry hears it before the view, and the view whatever screen the user is on. Without
	// this case the step would go to the screen on display and the batch would stop there.
	case containers.ContainerBatchStepMsg, containers.ContainerBatchStartedMsg:
		return a.routeWork(command.ViewContainers, msg)

	// A cluster creation (OC-63a1): the start is a jobs.Reporter and a jobs.Continuer, and the router
	// runs its next step whether the view exists or not, because that step holds the cluster lane.
	// The outcome is routed the same way so the registry hears it on any screen.
	case clusters.ClusterCreateStartedMsg, clusters.ClusterCreatedMsg:
		return a.routeWork(command.ViewClusters, msg)

	// A cluster deletion (OC-65a) is routed the same way, for the same reason: its start holds the one
	// cluster lane, and its outcome must reach the registry and the failure memory on any screen.
	case clusters.ClusterDeleteStartedMsg, clusters.ClusterDeletedMsg:
		return a.routeWork(command.ViewClusters, msg)

	case clusters.ClusterPowerStartedMsg, clusters.ClusterPowerDoneMsg:
		return a.routeWork(command.ViewClusters, msg)

	// The checks of the creation form (OC-63a2) answer to the form that asked, on screen or not: an
	// answer lost while the user was on another view would leave its button saying "Checking the
	// profile..." for good.
	case clusters.ProfileChecksMsg:
		return a.routeAnswer(command.ViewClusters, msg)

	// The write of `Y` to the clipboard (OC-66) happens in a Cmd, so its answer can land after the user
	// left: the view says it whether it is on screen or not, as a success line is set off screen.
	case clusters.KubeconfigExportCopiedMsg:
		return a.routeAnswer(command.ViewClusters, msg)

	case ociresources.ImageScanStartingMsg:
		return a.routeWork(command.ViewOCIResources, msg)

	// The end of a scan also reaches the Containers view, if it exists: its C, H and Scanned
	// columns read the entry (OC-46).
	case ociresources.ImageScanFinishedMsg:
		return a.routeImageScanFinished(msg)

	// The Containers view's S asks the OCI view for the scan of a container's image (OC-46).
	case ociresources.ContainerImageScanRequestedMsg:
		return a.handleContainerImageScanRequested(msg)

	// A pull is work like the rest (§3.60). It reached the OCI view through
	// the default forward before, which delivered it only while that view was
	// the active one — so walking away mid-pull dropped the completion and left
	// the row spinning, on top of the registry never hearing about the run.
	case ociresources.RegistryPullStartingMsg:
		return a.routeWork(command.ViewOCIResources, msg)

	case ociresources.RegistryPullCompleteMsg:
		return a.routePullComplete(msg)

	case security.InventoryScanStartingMsg:
		return a.routeWork(command.ViewSecurity, msg)

	case security.InventoryScanFinishedMsg:
		return a.routeWork(command.ViewSecurity, msg)

	// ── Scan results ─────────────────────────────────────────────────────
	case workspaces.ScanDetailsRequestMsg:
		return a.handleWorkspaceScanDetails(msg)

	case WorkspaceScanResultLoadedMsg:
		return a.handleWorkspaceScanResultLoaded(msg)

	case ociresources.ScanDetailsRequestMsg:
		return a.handleScanDetailsRequest(msg)

	case ImageScanResultLoadedMsg:
		return a.handleImageScanResultLoaded(msg)

	// ── Selection mode ───────────────────────────────────────────────────
	// Only the explorer borrows a view now, and only the workspaces one: the
	// security form was the other borrower, and picking a scan target went with
	// it (phase 3).
	case security.BackToOriginMsg:
		return a, a.switchView(msg.Origin)

	case explorer.CloneSelectionRequestMsg:
		return a.handleExplorerCloneRequest()

	case workspaces.DirectorySelectedMsg:
		return a.handleDirectorySelected(msg)

	case workspaces.SelectionCancelledMsg:
		return a.handleSelectionCancelled()

	case explorer.TemplateSelectionRequestMsg:
		return a.handleExplorerTemplateRequest()

	case templates.TemplateSelectedMsg:
		return a.handleTemplateSelected(msg)

	case templates.SelectionCancelledMsg:
		return a.handleTemplateSelectionCancelled()

	// ── The path picker (§3.95) ──────────────────────────────────────────
	case filebrowser.PickRequestMsg:
		return a.handlePickRequest(msg)

	case filebrowser.PathPickedMsg:
		return a.handlePickAnswer(msg)

	case filebrowser.PickCancelledMsg:
		return a.handlePickAnswer(msg)

	// ── The git view, opened on a repository from workspaces ─────────────
	// J is the producer. Everything the view starts answers with a gitview.Answer, which comes
	// back to it wherever the user is: a story that adds an answer touches nothing here.
	case workspaces.OpenGitGraphMsg:
		return a.handleGitGraphOpen(msg)

	// The end of a write is the end of a run of the jobs registry: it is applied there first and
	// handed to the view second, whether or not the view is still held (GG-11), so a write whose
	// view was dropped still frees the repository. Before the case below, which would hand it to
	// the view alone.
	//
	// A commit whose hook failed opens what the hook printed by itself, but only on the user who is looking at the git
	// view: a result that lands while another view is on screen (or the viewer) says so to the view, which keeps the output
	// and the key that shows it, and asks for no document (GG-33a).
	case gitview.GitOpResultMsg:
		msg.OffScreen = a.currentView != command.ViewGit
		return a.routeWork(command.ViewGit, msg)

	case gitview.Answer:
		return a.routeAnswer(command.ViewGit, msg)

	case gitview.LeaveMsg:
		return a.handleGitGraphLeave(msg)

	// ── The document viewer ──────────────────────────────────────────────
	// One message, three producers: a file in workspaces, an inspect and a log
	// in containers. The viewer is a destination like the security view, and is
	// wired the same way.
	case uiviewer.OpenRequestMsg:
		return a.handleViewerOpenRequest(msg)

	case uiviewer.BackToOriginMsg:
		return a, a.switchView(msg.Origin)

	// ── Network diagnostics, opened prefilled from elsewhere ─────────────
	// status's H (§3.66) is the first producer; wired the same way as the
	// viewer and the security view above.
	case netdiag.OpenRequestMsg:
		return a.handleNetdiagOpenRequest(msg)

	case netdiag.BackToOriginMsg:
		return a, a.switchView(msg.Origin)

	// ── The OCI view, opened on an image from elsewhere ──────────────────
	// containers' J is the producer.
	case ociresources.FocusImageRequestMsg:
		return a.handleOCIFocusImage(msg)

	// ── The Containers view, opened on an image's containers ─────────────
	// The OCI view's J is the producer (OC-39, OC-43).
	case ociresources.ContainersOfImageRequestMsg:
		return a.handleContainersOfImage(msg)

	// The same for a volume's containers (OC-43).
	case ociresources.ContainersOfVolumeRequestMsg:
		return a.handleContainersOfVolume(msg)

	// ── Work netdiag started (a stop on the Ports tab, DEVDESK-711) ──────
	// Its results and ticks arrive wherever the user is.
	case netdiag.BackgroundMsg:
		return a.routeNetdiagWork(msg)

	// ── The shell detection `T` started in containers (OC-04) ────────────
	// Its answer arrives wherever the user is, and the view must hear it to end
	// its wait.
	case containers.ShellDetectedMsg:
		return a.routeShellDetected(msg)

	// ── The removals P started in the OCI and containers views (OC-22) ────
	// Their answers arrive wherever the user is, and the view must hear them to
	// end its pending state (`m.pruning`). A preview answer heard off screen opens
	// no confirmation.
	case ociresources.ImagePruneUsersMsg:
		msg.Abandoned = a.currentView != command.ViewOCIResources
		return a.routeAnswer(command.ViewOCIResources, msg)

	case ociresources.VolumePruneUsersMsg:
		msg.Abandoned = a.currentView != command.ViewOCIResources
		return a.routeAnswer(command.ViewOCIResources, msg)

	case ociresources.PruneCompleteMsg, ociresources.VolumePruneCompleteMsg, ociresources.NetworkPruneCompleteMsg:
		return a.routeAnswer(command.ViewOCIResources, msg)

	// The sizes `system df -v` gave (OC-45): the read can last up to its 5 s deadline, and an
	// answer dropped because the user left would leave the view at "one read in flight" for
	// good, so that no later ctrl+r could read the sizes again.
	case ociresources.VolumeSizesMsg:
		return a.routeAnswer(command.ViewOCIResources, msg)

	// The history of an image the Layers level asked for (OC-41): the read can last up to its
	// 60 s deadline, and an answer dropped because the user left would leave the level on
	// "Loading layers..." for good.
	case ociresources.ImageLayersMsg:
		return a.routeAnswer(command.ViewOCIResources, msg)

	// The answer of the `tag` an Add tag started on an image (OC-49): a failure is said and a
	// success reads the list again, wherever the user is (DEVDESK-953).
	case ociresources.ImageTagCompleteMsg:
		return a.routeAnswer(command.ViewOCIResources, msg)

	// The answer of the check of the name and the host ports a launch starts (OC-26): the
	// form must hear it to end its wait, wherever the user is.
	case ociresources.LaunchPreflightMsg:
		return a.routeAnswer(command.ViewOCIResources, msg)

	// The answer of `Stop and delete` (OC-25) and of an action `K` started (OC-29): a stop
	// can take the engine's whole grace delay, so it ends the row's busy state and posts its
	// bilan off screen too.
	case containers.ContainerPruneMsg, containers.ContainerStopRemoveMsg, containers.ContainerActionMsg:
		return a.routeAnswer(command.ViewContainers, msg)

	// The request of an action on a Compose project, the answer of the read of its members'
	// full IDs (OC-53), and the failure of that read: the view must hear them wherever the user is.
	case containers.ProjectResolvedMsg, containers.ProjectActionFailedMsg:
		return a.routeAnswer(command.ViewContainers, msg)

	// What the Containers view read to fill its C and H columns (OC-46): the image IDs are
	// asked once per change of the list, so an answer dropped because the user left would not
	// be asked again.
	case containers.ContainerImageIDsMsg, containers.ImageScansLoadedMsg:
		return a.routeAnswer(command.ViewContainers, msg)

	// The expiry of a footer message (Rule 128). Views are kept alive when the user leaves
	// them, and Containers, OCI and Clusters set messages off screen (a success line, the
	// bilan of a P or of a cluster creation), so their expiry has to reach them wherever
	// the user is.
	case components.ClearFooterMsg:
		return a.routeFooterClear(msg)

	default:
		return a, a.forwardToActiveView(msg)
	}
}

// routeFooterClear hands the expiry of a footer message to the active view, as every
// message was, and to Containers, OCI and Clusters when they are not on screen: each
// FooterMessage.Handle drops an ID that is not its own, so the others lose nothing. Without
// it a line set off screen by routeAnswer would never leave its own timer's hands, and
// would be there again on the way back (OC-34).
func (a *App) routeFooterClear(msg components.ClearFooterMsg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{a.forwardToActiveView(msg)}
	for _, target := range []command.ViewType{command.ViewContainers, command.ViewOCIResources, command.ViewClusters} {
		if target == a.currentView {
			continue
		}
		_, cmd := a.routeToView(target, msg)
		cmds = append(cmds, cmd)
	}
	return a, tea.Batch(cmds...)
}

// routeShellDetected hands the answer of a shell detection back to the
// containers view. On screen it goes through the active view and the shell
// starts. Off screen the view still hears it, so its pending state ends, but the
// message is marked abandoned and nothing is launched: a shell that took over
// the terminal while the user was in another view would be a surprise, and
// without this the answer reached the wrong view and the footer stayed on
// "Opening shell…" for good.
func (a *App) routeShellDetected(msg containers.ShellDetectedMsg) (tea.Model, tea.Cmd) {
	if a.currentView == command.ViewContainers {
		return a, a.forwardToActiveView(msg)
	}
	msg.Abandoned = true
	return a.routeToView(command.ViewContainers, msg)
}

// routeAnswer hands the answer of work a view started back to that view, on screen
// or not: on screen through the active view, off screen through the view the router
// holds, which is not created for it. Unlike routeWork it has no job registry to
// update: the work is a removal the view tracks itself.
func (a *App) routeAnswer(target command.ViewType, msg tea.Msg) (tea.Model, tea.Cmd) {
	if a.currentView == target {
		return a, a.forwardToActiveView(msg)
	}
	return a.routeToView(target, msg)
}

// routeNetdiagWork hands work netdiag started back to it, on screen or not. On
// screen it goes through the active view like every message did; off screen it
// goes to the view the router holds, which is not created for it.
func (a *App) routeNetdiagWork(msg tea.Msg) (tea.Model, tea.Cmd) {
	if a.currentView == command.ViewNetdiag {
		return a, a.forwardToActiveView(msg)
	}
	return a.routeToView(command.ViewNetdiag, msg)
}

// routeToView hands a message to a named view whether or not it is on screen,
// without changing which view is. Work started in a view has to finish there:
// its progress markers, its spinner and its cache write all live in its model,
// so a message dropped because the user walked away leaves a row marked busy
// for the life of the view.
//
// It does not re-measure the layout the way forwardToActiveView does — a view
// the user is not looking at cannot change the footer's shape on screen, and
// it is measured on its way back in (switchView asks for a resize).
func (a *App) routeToView(target command.ViewType, msg tea.Msg) (tea.Model, tea.Cmd) {
	view, ok := a.views[target]
	if !ok {
		return a, nil
	}
	updatedView, cmd := view.Update(msg)
	a.setView(target, updatedView)
	return a, cmd
}
