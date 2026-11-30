package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/netcheck"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/netdiag"
	"github.com/anthnel/devdesk/internal/ui/security"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// commanding returns a router with the command line open, which is the state
// every test here starts from.
func commanding(t *testing.T, view Screen) *App {
	t.Helper()
	a := router(t, view)
	a.enterCommandMode()
	return a
}

// typeCommand types s into the open command line, one keypress at a time, so
// the completion engine sees each prefix the way it would from a real user.
func typeCommand(t *testing.T, a *App, s string) {
	t.Helper()
	for _, msg := range testutil.Type(s) {
		a.handleKeyMsg(msg.(tea.KeyPressMsg))
	}
}

// ── Executing ────────────────────────────────────────────────────────────────

func TestQuitCommandQuits(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "quit")

	cmd := feedKey(t, a, testutil.Key("enter"))

	if _, ok := testutil.MsgOf[tea.QuitMsg](cmd); !ok {
		t.Errorf(":quit produced %T, want a quit", testutil.Msg(cmd))
	}
}

// A view command switches, closes the command line and builds the view on
// first use.
func TestAViewCommandSwitchesAndBuildsTheViewLazily(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "status")

	feedKey(t, a, testutil.Key("enter"))

	if a.currentView != command.ViewStatus {
		t.Errorf("current view = %s, want the status view", a.currentView)
	}
	if a.commandMode {
		t.Error("the command line stayed open after the command ran")
	}
	if _, built := a.views[command.ViewStatus]; !built {
		t.Error("the status view was never built")
	}
}

// Every view the parser can name has to be buildable, or the command silently
// leaves the user on the previous view.
func TestEveryNamedViewCanBeReached(t *testing.T) {
	views := []struct {
		input string
		want  command.ViewType
	}{
		{"dashboard", command.ViewDashboard},
		{"status", command.ViewStatus},
		{"git-auth", command.ViewGitAuth},
		{"git-explorer", command.ViewGitExplorer},
		{"workspaces", command.ViewWorkspaces},
		{"security", command.ViewSecurity},
		{"containers", command.ViewContainers},
		{"oci-resources", command.ViewOCIResources},
		{"netdiag", command.ViewNetdiag},
		{"agent-usage", command.ViewAgentUsage},
		{"au", command.ViewAgentUsage},
		{"clusters", command.ViewClusters},
		{"k8s", command.ViewClusters},
	}

	for _, tt := range views {
		t.Run(tt.input, func(t *testing.T) {
			a := commanding(t, &fakeView{})
			typeCommand(t, a, tt.input)

			feedKey(t, a, testutil.Key("enter"))

			if a.currentView != tt.want {
				t.Fatalf("current view = %s, want %s", a.currentView, tt.want)
			}
			if _, built := a.views[tt.want]; !built {
				t.Errorf("%s was named but never built", tt.want)
			}
		})
	}
}

// Switching to workspaces drops the existing model so it cannot reopen stuck in
// selection mode; the OCI view is kept — it holds scan results — and reset.
func TestSwitchingResetsTheBrowsersThatCanBeStuckInSelectionMode(t *testing.T) {
	t.Run("workspaces is rebuilt", func(t *testing.T) {
		a := commanding(t, &fakeView{})
		stale := &fakeView{}
		a.views[command.ViewWorkspaces] = stale
		typeCommand(t, a, "workspaces")

		feedKey(t, a, testutil.Key("enter"))

		if a.views[command.ViewWorkspaces] == tea.Model(stale) {
			t.Error("the workspaces view was reused and may still be in selection mode")
		}
	})

	t.Run("oci-resources is left alone", func(t *testing.T) {
		a := commanding(t, &fakeView{})
		oci := &fakeView{}
		a.views[command.ViewOCIResources] = oci
		typeCommand(t, a, "oci-resources")

		feedKey(t, a, testutil.Key("enter"))

		// Only the workspaces view is ever lent now, so the images view has no
		// selection mode to be taken out of -- and it holds scan results, so it
		// must not be rebuilt either.
		if a.views[command.ViewOCIResources] != tea.Model(oci) {
			t.Error("the OCI view was rebuilt, losing its scan results")
		}
	})
}

// Bare ":context" opens the picker instead of switching blindly.
func TestBareContextCommandListsThem(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "context")

	cmd := feedKey(t, a, testutil.Key("enter"))

	list, ok := testutil.MsgOf[ContextListMsg](cmd)
	if !ok {
		t.Fatalf(":context produced %T, want the context list", testutil.Msg(cmd))
	}
	if list.Current == "" {
		t.Error("the list does not say which context is current")
	}
}

// `:theme` is gone: the theme is a setting, and the configuration view owns it.
// The command opened a picker that wrote app.theme behind the settings form's
// back, which is one setting with two writers again.
func TestThemeIsNoLongerACommand(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "theme")

	feedKey(t, a, testutil.Key("enter"))

	if !a.commandMode {
		t.Error("an unknown command closed the command line instead of leaving it open to correct")
	}
}

// An unrecognised command leaves the line open with the text intact, so it can
// be corrected rather than retyped.
func TestAnUnknownCommandKeepsTheLineOpen(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "zzz")

	feedKey(t, a, testutil.Key("enter"))

	if !a.commandMode {
		t.Error("an unknown command closed the command line")
	}
	if got := a.commandInput.Value(); got != "zzz" {
		t.Errorf("the line holds %q, want the rejected text back", got)
	}
}

// ── Completion ───────────────────────────────────────────────────────────────

func TestTypingNarrowsTheSuggestions(t *testing.T) {
	a := commanding(t, &fakeView{})

	typeCommand(t, a, "sec")

	rows := listRows(t, a)
	if len(rows) != 1 || !strings.Contains(rows[0], "security") {
		t.Errorf("typing sec lists %q, want the single security row", rows)
	}
}

// ── Leaving ──────────────────────────────────────────────────────────────────

func TestEscapeClosesThePaletteWithoutAResize(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "sec")

	cmd := feedKey(t, a, testutil.Key("esc"))

	if a.commandMode {
		t.Error("esc did not close the command line")
	}
	if requestsResize(cmd) {
		t.Error("closing the palette asked for a re-layout: it changes no height")
	}
}

// While the command line is open it owns the keyboard: a key that would
// otherwise act on the table must not reach it.
func TestTheCommandLineOwnsTheKeyboardWhileOpen(t *testing.T) {
	view := &fakeView{}
	a := commanding(t, view)

	typeCommand(t, a, "d")
	feedKey(t, a, testutil.Key(keymap.Delete))

	if view.sawKey("d") || view.sawKey("ctrl+d") {
		t.Errorf("the view received %v from behind the command line", view.keysSeen())
	}
}

// ── The security view, entered by name ───────────────────────────────────────

// enterSecurityByCommand types :sec and runs it.
func enterSecurityByCommand(t *testing.T, a *App) {
	t.Helper()
	a.enterCommandMode()
	typeCommand(t, a, "sec")
	feedKey(t, a, testutil.Key("enter"))
}

// openScanDetailsFromWorkspaces is what enter on a scanned repository does: the
// security view is built on that scan's result, with the list to return to.
func openScanDetailsFromWorkspaces(t *testing.T, a *App) {
	t.Helper()
	a.Update(WorkspaceScanResultLoadedMsg{RepoPath: "/repos/devdesk", Result: &scan.Result{Target: "/repos/devdesk"}})
	if a.currentView != command.ViewSecurity {
		t.Fatalf("setup: current view = %s, want the security view", a.currentView)
	}
}

// A scan opened from a list is that list's detail. Naming the security view is
// asking for the security view: its inventory. Until this was fixed :sec showed
// the same scan again and the only ways out were esc — back to the list — or
// ctrl+r, so the inventory could not be reached by name at all.
func TestNamingTheSecurityViewLandsOnItsInventoryNotOnAListsScan(t *testing.T) {
	a := router(t, &fakeView{})
	openScanDetailsFromWorkspaces(t, a)

	// Leave for the list, then name the security view.
	a.views[command.ViewWorkspaces] = &fakeView{}
	a.currentView = command.ViewWorkspaces
	enterSecurityByCommand(t, a)

	view, ok := a.views[command.ViewSecurity].(security.Model)
	if !ok {
		t.Fatalf("the installed view is %T", a.views[command.ViewSecurity])
	}
	if a.currentView != command.ViewSecurity {
		t.Fatalf("current view = %s, want the security view", a.currentView)
	}
	if view.OriginView != "" {
		t.Errorf("OriginView = %q: the view is still the list's detail, and esc would send the user back to it", view.OriginView)
	}
	if title := view.GetTitle(); !strings.Contains(title, "Inventory") {
		t.Errorf("title = %q, want the inventory", title)
	}
}

// The same when the user is already on that scan: typing the name is the way to
// the inventory.
func TestNamingTheSecurityViewFromAListsScanLeavesForTheInventory(t *testing.T) {
	a := router(t, &fakeView{})
	openScanDetailsFromWorkspaces(t, a)

	enterSecurityByCommand(t, a)

	view := a.views[command.ViewSecurity].(security.Model)
	if view.OriginView != "" || !strings.Contains(view.GetTitle(), "Inventory") {
		t.Errorf("OriginView %q, title %q: still on the list's scan", view.OriginView, view.GetTitle())
	}
}

// esc from a list's scan still returns to that list: only naming the view
// changed.
func TestEscStillReturnsFromAListsScanToTheList(t *testing.T) {
	a := router(t, &fakeView{})
	openScanDetailsFromWorkspaces(t, a)

	if origin := a.views[command.ViewSecurity].(security.Model).OriginView; origin != command.ViewWorkspaces {
		t.Errorf("OriginView = %q, want the workspaces list", origin)
	}
}

// A security view the user reached inside itself — an inventory row opened — has
// no list to belong to, and keeps what it shows when they step away and back.
func TestASecurityViewOpenedFromItsOwnInventoryKeepsItsState(t *testing.T) {
	a := router(t, &fakeView{})
	// Results with no origin: what opening an inventory row builds.
	a.views[command.ViewSecurity] = security.NewWithPreloadedResult(a.config, nil, &scan.Result{Target: "/repos/devdesk"})
	a.views[command.ViewWorkspaces] = &fakeView{}
	a.currentView = command.ViewWorkspaces

	enterSecurityByCommand(t, a)

	view := a.views[command.ViewSecurity].(security.Model)
	if !strings.Contains(view.GetTitle(), "/repos/devdesk") {
		t.Errorf("title = %q: the view was rebuilt and lost the scan it was showing", view.GetTitle())
	}
}

// ── Network diagnostics, entered by name ─────────────────────────────────────

// enterNetdiagByCommand types :net and runs it, from the dashboard.
func enterNetdiagByCommand(t *testing.T, a *App) {
	t.Helper()
	a.views[command.ViewDashboard] = &fakeView{}
	a.currentView = command.ViewDashboard
	a.enterCommandMode()
	typeCommand(t, a, "net")
	feedKey(t, a, testutil.Key("enter"))
}

// openNetdiagFromStatus is what H on a monitor does: netdiag is built prefilled
// with the monitor's target, and remembers status as the place to return to.
func openNetdiagFromStatus(t *testing.T, a *App, autoRun bool) *netdiag.Model {
	t.Helper()
	a.views[command.ViewStatus] = &fakeView{}
	a.currentView = command.ViewStatus
	a.Update(netdiag.OpenRequestMsg{Target: netcheck.Target{Host: "example.com", Port: 443}, AutoRun: autoRun})
	held, ok := a.views[command.ViewNetdiag].(*netdiag.Model)
	if !ok || held.OriginView != command.ViewStatus {
		t.Fatalf("setup: netdiag %T with origin %v", a.views[command.ViewNetdiag], ok)
	}
	return held
}

// Same shape as the security view: a diagnostic another view sent here is that
// view's detail. Naming netdiag asks for netdiag — a blank form — and re-entering
// it used to land on the same frozen prefill, whose origin then made esc leave
// for a monitor the new target had nothing to do with.
func TestNamingNetdiagAfterAnotherViewSentADiagnosticStartsAFreshForm(t *testing.T) {
	a := router(t, &fakeView{})
	held := openNetdiagFromStatus(t, a, false)

	enterNetdiagByCommand(t, a)

	fresh, ok := a.views[command.ViewNetdiag].(*netdiag.Model)
	if !ok {
		t.Fatalf("the installed view is %T", a.views[command.ViewNetdiag])
	}
	if fresh == held {
		t.Error("the prefilled view was kept")
	}
	if fresh.OriginView != "" {
		t.Errorf("OriginView = %q, want none: this is not a diagnostic status sent", fresh.OriginView)
	}
	if a.currentView != command.ViewNetdiag {
		t.Errorf("current view = %s, want netdiag", a.currentView)
	}
}

// The run is the reason for the precaution: dropping the view would discard a
// diagnostic that is still walking its stages, with nothing said.
func TestNamingNetdiagDoesNotDropARunInFlight(t *testing.T) {
	a := router(t, &fakeView{})
	held := openNetdiagFromStatus(t, a, true)
	if !held.Running() {
		t.Fatal("setup: the diagnostic is not running")
	}

	enterNetdiagByCommand(t, a)

	if a.views[command.ViewNetdiag].(*netdiag.Model) != held {
		t.Error("a diagnostic in flight was thrown away")
	}
}

// Opened from the command line, netdiag has no origin and keeps its state across
// a switch, like any other view.
func TestNetdiagOpenedByNameKeepsItsState(t *testing.T) {
	a := router(t, &fakeView{})
	enterNetdiagByCommand(t, a)
	first := a.views[command.ViewNetdiag].(*netdiag.Model)

	enterNetdiagByCommand(t, a)

	if a.views[command.ViewNetdiag].(*netdiag.Model) != first {
		t.Error("a view with no origin was rebuilt")
	}
}

// ── Palette keys and the Alt modifier (DEVDESK-200) ──────────────────────────

// The palette matched on the key type, which ignores Alt: alt+up is up. A
// characterization, so a change of how keys are read keeps it.
func TestPaletteKeysKeepTheirMeaningWithAlt(t *testing.T) {
	for _, key := range []string{"up", "down"} {
		t.Run(key+" moves the highlight alike with alt", func(t *testing.T) {
			plain := commanding(t, &fakeView{})
			typeCommand(t, plain, "co")
			alt := commanding(t, &fakeView{})
			typeCommand(t, alt, "co")

			feedKey(t, plain, testutil.Key(key))
			feedKey(t, alt, testutil.Key("alt+"+key))

			if plain.sugCursor < 0 {
				t.Fatalf("%s did not move the highlight (sugCursor %d)", key, plain.sugCursor)
			}
			if alt.sugCursor != plain.sugCursor {
				t.Errorf("alt+%s: sugCursor %d, %s: %d, want the same", key, alt.sugCursor, key, plain.sugCursor)
			}
		})
	}

	for _, key := range []string{"esc", "alt+esc"} {
		t.Run(key+" closes the palette", func(t *testing.T) {
			a := commanding(t, &fakeView{})
			typeCommand(t, a, "co")
			feedKey(t, a, testutil.Key(key))
			if a.commandMode {
				t.Errorf("%s left the command line open", key)
			}
		})
	}

	for _, key := range []string{"enter", "alt+enter"} {
		t.Run(key+" runs the typed command", func(t *testing.T) {
			a := commanding(t, &fakeView{})
			typeCommand(t, a, "quit")
			cmd := feedKey(t, a, testutil.Key(key))
			if _, ok := testutil.MsgOf[tea.QuitMsg](cmd); !ok {
				t.Errorf("%s produced %T, want a quit", key, testutil.Msg(cmd))
			}
		})
	}

	t.Run("shift+tab changes nothing", func(t *testing.T) {
		a := commanding(t, &fakeView{})
		typeCommand(t, a, "co")
		feedKey(t, a, testutil.Key("shift+tab"))
		if got := a.commandInput.Value(); got != "co" {
			t.Errorf("shift+tab changed the line to %q, want co", got)
		}
	})

	for _, key := range []string{"tab", "alt+tab"} {
		t.Run(key+" completes the highlighted row", func(t *testing.T) {
			a := commanding(t, &fakeView{})
			typeCommand(t, a, "co")
			feedKey(t, a, testutil.Key(key))
			if got := a.commandInput.Value(); got != "configuration" {
				t.Errorf("%s left the line at %q, want configuration", key, got)
			}
		})
	}
}

func TestTypedTextReachesThePalette(t *testing.T) {
	a := commanding(t, &fakeView{})
	typeCommand(t, a, "ctx é")
	if got := a.commandInput.Value(); got != "ctx é" {
		t.Errorf("the line holds %q, want %q", got, "ctx é")
	}
}
