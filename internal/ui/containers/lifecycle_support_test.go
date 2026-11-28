package containers

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Helpers of the OC-29 (DEVDESK-827) tests: `K` offers the actions valid for the state of the
// row, acts on the row the modal showed, and answers when it offers nothing. The engine is the
// test binary answering as docker or podman (fakecli, strict: an argv no exchange declares fails
// the test), on both engines (forEachEngine). No test here calls t.Parallel (the seams are global).

// kRow is one container of the `K` fixtures: a name, an ID that is valid, and a state.
type kRow struct{ name, id, state string }

// kRows holds one container per state the matrix names, and the states it does not (Podman's
// `initialized`, and one whose name carries a terminal sequence). IDs are 16 hex digits, the
// way `ps` lists them without --no-trunc.
var kRows = []kRow{
	{"run1", "a100000000000000", "running"},
	{"pau1", "a300000000000000", "paused"},
	{"cre1", "a400000000000000", "created"},
	{"ex000", "a500000000000000", "exited"},
	{"stp1", "a800000000000000", "stopped"},
	{"dea1", "a700000000000000", "dead"},
	{"rst1", "a200000000000000", "restarting"},
	{"rem1", "a900000000000000", "removing"},
	{"ini1", "b100000000000000", "initialized"},
	{"odd1", "b200000000000000", "we\x1b[31mird"},
}

// kFixtures is kRows as the list the view holds.
func kFixtures() []docker.Container {
	out := make([]docker.Container, 0, len(kRows))
	for _, r := range kRows {
		out = append(out, dockerContainer(r))
	}
	return out
}

// dockerContainer is a kRow as a listed container.
func dockerContainer(r kRow) docker.Container {
	return docker.Container{ID: r.id, Name: r.name, Image: "busybox", State: r.state}
}

// kModel is the view loaded with kFixtures, every state filter on, the cursor on row.
func kModel(t *testing.T, row kRow) Model {
	t.Helper()
	m := activityModel(t, 160, kFixtures()...)
	return selectNamed(t, m, row.name)
}

// kRowNamed finds a fixture row by name.
func kRowNamed(t *testing.T, name string) kRow {
	t.Helper()
	for _, r := range kRows {
		if r.name == name {
			return r
		}
	}
	t.Fatalf("no K fixture named %q", name)
	return kRow{}
}

// verbOK is the exchange of a successful `<verb> <id>`.
func verbOK(verb, id string) fakecli.Exchange {
	return fakecli.Exchange{Args: []string{verb, id}}
}

// engineJournal is everything the engine was asked but the listings the view issues on its own:
// the calls a `K` caused.
func engineJournal(fake *fakecli.Fake) [][]string {
	var out [][]string
	for _, inv := range fake.Invocations() {
		if len(inv.Args) > 0 && inv.Args[0] == "ps" {
			continue
		}
		out = append(out, inv.Args)
	}
	return out
}

// wantJournal fails unless the engine was asked exactly these argv, in this order. Equality, not
// containment: an extra word, an option or another container fails it.
func wantJournal(t *testing.T, fake *fakecli.Fake, want ...[]string) {
	t.Helper()
	got := engineJournal(fake)
	if len(got) != len(want) {
		t.Errorf("engine calls = %q, want exactly %q", got, want)
		return
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("engine call %d = %q, want exactly %q", i, got[i], want[i])
		}
	}
}

// pressKey presses K and returns the model and the command (the footer's timer when K refused).
func pressKey(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	return step(t, m, testutil.Key(keymap.Kill))
}

// pickInModal walks the open K modal to the button called label and presses enter on it, the way
// a user does (focus starts on Cancel; left moves toward the actions), then hands the answer to
// Update. It returns the command the pick produced. It fails the test when the modal does not
// offer the label: that is the thing under test where this helper is used.
func pickInModal(t *testing.T, m Model, label string) (Model, tea.Cmd) {
	t.Helper()
	if m.choiceModal == nil {
		t.Fatalf("no K modal is open to pick %q from; footer = %q", label, m.footer.Text())
	}
	choices := m.choiceModal.Choices()
	idx := slices.Index(choices, label)
	if idx < 0 {
		t.Fatalf("the modal offers %q, not %q", choices, label)
	}
	for i := len(choices); i > idx; i-- {
		m = feed(t, m, testutil.Key("left"))
	}
	m, cmd := step(t, m, testutil.Key("enter"))
	picked, ok := testutil.MsgOf[sharedcomponents.ChoiceModalPickedMsg](cmd)
	if !ok {
		t.Fatalf("enter on %q produced %T, want ChoiceModalPickedMsg", label, testutil.Msg(cmd))
	}
	if picked.Label != label || picked.Index != idx {
		t.Fatalf("enter picked %+v, want Index %d / %q", picked, idx, label)
	}
	return step(t, m, picked)
}

// actionMessages are the ContainerActionMsg a command produced, in order.
func actionMessages(cmd tea.Cmd) []ContainerActionMsg {
	var out []ContainerActionMsg
	for _, msg := range testutil.Msgs(cmd) {
		if a, ok := msg.(ContainerActionMsg); ok {
			out = append(out, a)
		}
	}
	return out
}

// modalOffers returns the labels of the open K modal, or nil when none is open.
func modalOffers(m Model) []string {
	if m.choiceModal == nil {
		return nil
	}
	return m.choiceModal.Choices()
}
