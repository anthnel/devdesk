package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-29 (DEVDESK-827), the matrix behind `K`: which actions a state offers, in which order,
// and the reason the footer gives when it offers none. Pure, no engine call, no model.
//
// The matrix is the plan's (4.1) with the decision of 2026-11-28 about Podman: a paused
// container offers `Stop` on Docker only, because `stop` of a paused container fails on
// Podman (code 125, "container state improper"; docs/measurements/2026-11-28-container-lifecycle.md).
// `stopped` (a Podman state) is treated as `exited`. The button labels are fixed by the
// criteria; the reasons are PROPOSED wording, so these tests read them from the named
// constants and compare for equality, never with Contains.

// matrixRow is one state of the matrix, written out by hand: it is not read back from the code
// it checks. Labels and verbs are in button order, Cancel not included.
type matrixRow struct {
	state  string
	engine string // "" means both engines
	labels []string
	verbs  []string
}

func matrix() []matrixRow {
	return []matrixRow{
		{"running", "", []string{"Stop", "Restart", "Pause", "Kill (SIGKILL)"}, []string{"stop", "restart", "pause", "kill"}}, // OC-30: Kill (SIGKILL) last, after Pause
		{"exited", "", []string{"Start", "Restart"}, []string{"start", "restart"}},
		{"stopped", "", []string{"Start", "Restart"}, []string{"start", "restart"}},
		{"created", "", []string{"Start"}, []string{"start"}},
		{"paused", engine.Docker, []string{"Resume", "Stop"}, []string{"unpause", "stop"}},
		{"paused", engine.Podman, []string{"Resume"}, []string{"unpause"}},
	}
}

// engines is the engines a row covers.
func (r matrixRow) engines() []string {
	if r.engine == "" {
		return engine.Names()
	}
	return []string{r.engine}
}

func labelsOf(actions []lifecycleAction) []string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		out = append(out, a.label())
	}
	return out
}

func verbsOf(actions []lifecycleAction) []string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		out = append(out, a.verb())
	}
	return out
}

// Criteria 1 to 3: the actions of a state, in order, on each engine.
func TestLifecycleActionsPerState(t *testing.T) {
	for _, row := range matrix() {
		for _, eng := range row.engines() {
			t.Run(row.state+"/"+eng, func(t *testing.T) {
				actions, reason := lifecycleActions(row.state, eng)

				if got := labelsOf(actions); !slices.Equal(got, row.labels) {
					t.Errorf("lifecycleActions(%q, %q) labels = %q, want exactly %q", row.state, eng, got, row.labels)
				}
				if got := verbsOf(actions); !slices.Equal(got, row.verbs) {
					t.Errorf("lifecycleActions(%q, %q) verbs = %q, want exactly %q", row.state, eng, got, row.verbs)
				}
				if reason != "" {
					t.Errorf("lifecycleActions(%q, %q) gave the reason %q while offering actions", row.state, eng, reason)
				}
			})
		}
	}
}

// Criterion 4: a state with no valid action offers none and gives the reason. The unknown
// states go through Printable: a state is engine text and may carry a terminal sequence.
func TestLifecycleActionsOfAStateWithNoActionGiveTheReason(t *testing.T) {
	fixed := map[string]string{
		"dead":       reasonDead,
		"restarting": reasonRestarting,
		"removing":   reasonRemoving,
	}
	unknown := []string{"initialized", "configured", "unknown", "stopping", "", "Running", "we\x1b[31mird", "multi\nline"}

	for _, eng := range engine.Names() {
		for state, want := range fixed {
			t.Run(state+"/"+eng, func(t *testing.T) {
				actions, reason := lifecycleActions(state, eng)
				if len(actions) != 0 {
					t.Errorf("lifecycleActions(%q, %q) offers %q, want nothing", state, eng, labelsOf(actions))
				}
				if reason != want {
					t.Errorf("reason for %q = %q, want exactly %q", state, reason, want)
				}
			})
		}
		for _, state := range unknown {
			t.Run(fmt.Sprintf("unknown %q/%s", state, eng), func(t *testing.T) {
				actions, reason := lifecycleActions(state, eng)
				if len(actions) != 0 {
					t.Errorf("lifecycleActions(%q, %q) offers %q, want nothing for an unknown state", state, eng, labelsOf(actions))
				}
				want := fmt.Sprintf(reasonUnknownStateFmt, sharedcomponents.Printable(state))
				if reason != want {
					t.Errorf("reason for the unknown state %q = %q, want exactly %q", state, reason, want)
				}
				if strings.ContainsAny(reason, "\x1b\n") {
					t.Errorf("reason %q carries a control character the engine put in the state", reason)
				}
			})
		}
	}
}

// Totality: whatever the state, there are actions or a reason, never both and never neither,
// so `K` can always answer (criterion 5).
func TestEveryStateGetsActionsOrAReasonNeverBothNorNeither(t *testing.T) {
	states := []string{"running", "exited", "stopped", "created", "paused", "dead", "restarting", "removing",
		"initialized", "configured", "unknown", "", " ", "RUNNING", "running ", "\x1b[2J", "été"}
	for _, eng := range append(engine.Names(), "") {
		for _, state := range states {
			actions, reason := lifecycleActions(state, eng)
			if (len(actions) == 0) == (reason == "") {
				t.Errorf("lifecycleActions(%q, %q) = %q and reason %q: want exactly one of the two", state, eng, labelsOf(actions), reason)
			}
		}
	}
}

// The six actions have the labels the criteria name, the busy words of the row, and the engine verb
// (Resume is `unpause`).
func TestEveryActionHasItsLabelBusyLabelAndVerb(t *testing.T) {
	for _, tc := range []struct {
		action           lifecycleAction
		label, busy, run string
	}{
		{actionStop, "Stop", "Stopping", "stop"},
		{actionRestart, "Restart", "Restarting", "restart"},
		{actionPause, "Pause", "Pausing", "pause"},
		{actionStart, "Start", "Starting", "start"},
		{actionResume, "Resume", "Resuming", "unpause"},
		{actionKill, "Kill (SIGKILL)", "Killing", "kill"}, // OC-30, DEVDESK-828
	} {
		if got := tc.action.label(); got != tc.label {
			t.Errorf("action %d label = %q, want %q", tc.action, got, tc.label)
		}
		if got := tc.action.busyLabel(); got != tc.busy {
			t.Errorf("action %d busyLabel = %q, want %q", tc.action, got, tc.busy)
		}
		if got := tc.action.verb(); got != tc.run {
			t.Errorf("action %d verb = %q, want %q", tc.action, got, tc.run)
		}
	}
}

// OC-31 criterion 2, already true by the matrix and held here so it stays true: Pause is
// offered on a running container and nowhere else (the engines refuse `pause` of an exited one,
// and accept it on a `created` one, which never ran).
func TestNoStateOffersPauseUnlessRunning(t *testing.T) {
	for _, eng := range engine.Names() {
		for _, state := range []string{"exited", "stopped", "created", "paused", "dead", "restarting", "removing", "initialized", ""} {
			actions, _ := lifecycleActions(state, eng)
			if slices.Contains(labelsOf(actions), "Pause") {
				t.Errorf("lifecycleActions(%q, %q) offers Pause", state, eng)
			}
		}
		actions, _ := lifecycleActions("running", eng)
		if !slices.Contains(labelsOf(actions), "Pause") {
			t.Errorf("lifecycleActions(running, %q) does not offer Pause (criterion 1)", eng)
		}
	}
}

// What is offered never has an effect-free variant (criterion 5), stated as invariants over
// the matrix: each action is offered only on the states where the engines act on it (measured
// 2026-11-28: `start` of a running container and `stop` of an exited or created one exit 0 and
// change nothing, `unpause` of a container that is not paused and `pause` of an exited one are
// refused).
func TestNoStateOffersAnActionTheEngineIgnoresOrRefuses(t *testing.T) {
	allowed := map[string][]string{
		"Start":   {"exited", "stopped", "created"},
		"Stop":    {"running", "paused"},
		"Restart": {"running", "exited", "stopped"},
		"Pause":   {"running"},
		"Resume":  {"paused"},
		// OC-30: the kill of a paused container is NOT measured, so it is offered on running only.
		"Kill (SIGKILL)": {"running"},
	}
	states := []string{"running", "exited", "stopped", "created", "paused", "dead", "restarting", "removing", "initialized", ""}
	for _, eng := range engine.Names() {
		for _, row := range matrix() {
			if actions, _ := lifecycleActions(row.state, eng); len(actions) == 0 {
				t.Fatalf("lifecycleActions(%q, %q) offers nothing: the check below would pass on an empty matrix", row.state, eng)
			}
		}
		for _, state := range states {
			actions, _ := lifecycleActions(state, eng)
			for _, label := range labelsOf(actions) {
				if !slices.Contains(allowed[label], state) {
					t.Errorf("lifecycleActions(%q, %q) offers %s, which does nothing or is refused there", state, eng, label)
				}
			}
		}
	}
}

// The engine matters for one cell only: everything but a paused container is the same on both.
func TestTheEngineChangesTheMatrixForAPausedContainerOnly(t *testing.T) {
	for _, state := range []string{"running", "exited", "stopped", "created", "dead", "restarting", "removing", "initialized", ""} {
		d, dr := lifecycleActions(state, engine.Docker)
		p, pr := lifecycleActions(state, engine.Podman)
		if !slices.Equal(verbsOf(d), verbsOf(p)) || dr != pr {
			t.Errorf("state %q differs between engines: docker %q/%q, podman %q/%q", state, labelsOf(d), dr, labelsOf(p), pr)
		}
	}
	d, _ := lifecycleActions("paused", engine.Docker)
	p, _ := lifecycleActions("paused", engine.Podman)
	if slices.Contains(labelsOf(p), "Stop") || !slices.Contains(labelsOf(d), "Stop") {
		t.Errorf("paused: docker %q, podman %q, want Stop on docker only", labelsOf(d), labelsOf(p))
	}
}
