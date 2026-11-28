package containers

import (
	"fmt"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// lifecycleAction is one button `K` can offer.
type lifecycleAction int

const (
	actionStop lifecycleAction = iota
	actionRestart
	actionPause
	actionStart
	actionResume
	// actionKill is `Kill (SIGKILL)`: offered on a running container only, and it asks a
	// second time (OC-30, DEVDESK-828).
	actionKill
)

// lifecycleWords is what each action is called: the button, the row's activity text while it
// runs, the engine verb (which is also the ContainerActionMsg.Action) and the past tense the
// footer ends the action with (OC-34). Resume is `unpause`.
var lifecycleWords = map[lifecycleAction]struct{ label, busy, verb, past string }{
	actionStop:    {"Stop", "Stopping", "stop", "Stopped"},
	actionRestart: {"Restart", "Restarting", "restart", "Restarted"},
	actionPause:   {"Pause", "Pausing", "pause", "Paused"},
	actionStart:   {"Start", "Starting", "start", "Started"},
	actionResume:  {"Resume", "Resuming", "unpause", "Resumed"},
	actionKill:    {"Kill (SIGKILL)", "Killing", "kill", "Killed"},
}

// removeVerb and removePast are the engine verb of `D` on one container and the word its
// success ends with: `Deleted 'web'` (OC-34).
const (
	removeVerb = "remove"
	removePast = "Deleted"
)

// pastTense is the word the footer ends an action with, by ContainerActionMsg.Action; ""
// for a verb that has none.
func pastTense(verb string) string {
	if verb == removeVerb {
		return removePast
	}
	for _, w := range lifecycleWords {
		if w.verb == verb {
			return w.past
		}
	}
	return ""
}

// label is the button text.
func (a lifecycleAction) label() string { return lifecycleWords[a].label }

// busyLabel is the row's activity text while the action runs.
func (a lifecycleAction) busyLabel() string { return lifecycleWords[a].busy }

// verb is the engine verb and the ContainerActionMsg.Action.
func (a lifecycleAction) verb() string { return lifecycleWords[a].verb }

// frozenLifecycle is what `K` froze when it opened its modal: the container the modal named
// and the actions it offered.
type frozenLifecycle struct {
	container docker.Container
	offered   []lifecycleAction
}

// The reasons the footer gives at level Warn when `K` offers nothing, and the two refusals of
// the re-check at the pick (Rule 129: English US). Written once so the header, the footer and
// the tests cannot drift apart.
const (
	reasonDead            = "A dead container cannot be started — D deletes it"
	reasonRestarting      = "The engine is restarting this container — wait until it runs or stops"
	reasonRemoving        = "This container is being removed"
	reasonUnknownStateFmt = "No action applies to a container in state '%s'"
	reasonNoContainer     = "No container selected"

	msgNoLongerListed = "'%s' is no longer listed — nothing was done"
	msgStateChanged   = "'%s' is now %s — nothing was done"
)

// The title and the message of the second confirmation of `Kill (SIGKILL)` (OC-30,
// DEVDESK-828). PROPOSED wording: the criterion only asks to say that the process has no time
// to stop cleanly.
const (
	killConfirmTitle      = "Kill Container"
	killConfirmMessageFmt = "'%s' gets no time to stop cleanly: SIGKILL ends its process at once and any data it has not written yet can be lost. Kill it?"
)

// pendingKill is the routing key (Model.pendingAction) of the second confirmation of
// `Kill (SIGKILL)`.
const pendingKill = "confirm-kill"

// reasonTerminalNotDetected is the Warn footer line when T finds no terminal emulator to open
// the shell in while app.terminal_new_window is on. It names the key that was pressed and the
// setting that turns the window off.
const reasonTerminalNotDetected = "Terminal not detected for T — turn off app.terminal_new_window for an in-place shell"

// lifecycleByState is the matrix state -> actions, in button order. Every action offered here
// does something on the state (measured 2026-11-28, docs/measurements/2026-11-28-container-lifecycle.md):
// `start` of a running container and `stop` of an exited or created one exit 0 and change
// nothing, `unpause` of a container that is not paused and `pause` of an exited one are
// refused, so none of them is offered. `stopped` is Podman's word for `exited`.
var lifecycleByState = map[string][]lifecycleAction{
	"running": {actionStop, actionRestart, actionPause, actionKill},
	"exited":  {actionStart, actionRestart},
	"stopped": {actionStart, actionRestart},
	"created": {actionStart},
	"paused":  {actionResume, actionStop},
}

// lifecycleReasons is why a state with no action has none; any state in neither map gets
// reasonUnknownStateFmt.
var lifecycleReasons = map[string]string{
	"dead":       reasonDead,
	"restarting": reasonRestarting,
	"removing":   reasonRemoving,
}

// lifecycleActions is the matrix state x engine -> the actions `K` offers, in button order, or
// none and the reason the footer gives. The engine is the engine's name (engine.Docker or
// engine.Podman): a paused container offers `Stop` on Docker only, because Podman refuses
// `stop` of a paused container (code 125, "container state improper"; measured 2026-11-28).
// Total: a state is either in the matrix or has a reason, and an unknown state goes through
// Printable since it is engine text.
func lifecycleActions(state, engineName string) ([]lifecycleAction, string) {
	if actions, ok := lifecycleByState[state]; ok {
		out := make([]lifecycleAction, 0, len(actions))
		for _, a := range actions {
			if a == actionStop && state == "paused" && engineName == engine.Podman {
				continue
			}
			out = append(out, a)
		}
		return out, ""
	}
	if reason, ok := lifecycleReasons[state]; ok {
		return nil, reason
	}
	return nil, fmt.Sprintf(reasonUnknownStateFmt, sharedcomponents.Printable(state))
}

// lifecycle is `K`'s availability for the selected row, read by GetShortcuts and by the `K`
// handler (one computation, Rule 130). An action already running on the row is NOT a cause:
// `K` stays enabled and pressing it says busyMessage.
func (m Model) lifecycle() shortcut.Availability {
	c := m.getSelectedContainer()
	if c == nil {
		return shortcut.Unavailable(reasonNoContainer)
	}
	if actions, reason := lifecycleActions(c.State, engine.Current().Name); len(actions) == 0 {
		return shortcut.Unavailable(reason)
	}
	return shortcut.Availability{}
}

// The reasons of `T`, `Space` and the keys that act on a row (OC-31, DEVDESK-829), written once
// so the header, the footer and the tests cannot drift apart (Rule 130, Rule 129: English US).
// reasonShellNeedsRunning is the sentence the criterion fixes; reasonPauseNeedsRunning is
// PROPOSED wording (the criterion only says that the pause needs a running container), to be
// confirmed by the product owner.
const (
	reasonShellNeedsRunning = "Shell needs a running container"
	reasonPauseNeedsRunning = "Pause needs a running container"
)

// shell is `T`'s availability for the selected row, read by GetShortcuts and by the `T` handler
// (one computation, Rule 130). A shell opens in a running container only. A detection already
// running is NOT a cause: `T` stays enabled and pressing it says "Already opening a shell".
func (m Model) shell() shortcut.Availability {
	c := m.getSelectedContainer()
	if c == nil {
		return shortcut.Unavailable(reasonNoContainer)
	}
	if c.State != "running" {
		return shortcut.Unavailable(reasonShellNeedsRunning)
	}
	return shortcut.Availability{}
}

// pause is `Space`'s availability for the selected row, read by GetShortcuts and by the `Space`
// handler. It pauses a running container and resumes a paused one: the two states where `K`
// offers Pause or Resume. A row with an action already running is NOT a cause (busyMessage).
func (m Model) pause() shortcut.Availability {
	c := m.getSelectedContainer()
	if c == nil {
		return shortcut.Unavailable(reasonNoContainer)
	}
	if c.State != "running" && c.State != "paused" {
		return shortcut.Unavailable(reasonPauseNeedsRunning)
	}
	return shortcut.Availability{}
}

// needsRow is the availability of `D`, `L`, `J` and `enter`: they act on the selected row, in
// whatever state it is (the logs and the inspect of a stopped container stay readable), and
// say so when there is none.
func (m Model) needsRow() shortcut.Availability {
	if m.getSelectedContainer() == nil {
		return shortcut.Unavailable(reasonNoContainer)
	}
	return shortcut.Availability{}
}

// refuse is what a greyed key does when it is pressed: it logs the refusal and says the reason
// in the footer at level Warn, with the footer's timer (Rule 128, Rule 130). It reports whether
// the key was refused.
func (m *Model) refuse(key string, a shortcut.Availability) (tea.Cmd, bool) {
	if a.Enabled() {
		return nil, false
	}
	log.Printf("INFO [containers] %s: refused: %s", key, sharedcomponents.Printable(a.Reason))
	return m.footer.Warn(a.Reason), true
}
