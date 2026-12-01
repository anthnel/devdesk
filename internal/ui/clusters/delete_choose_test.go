package clusters

import (
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// OC-65b (DEVDESK-883), review finding on Rule 130: the header lit `←→ Choose` at a stop where the key does
// nothing (the focus on Cancel with a name that does not match: the action is not a stop, so there is nowhere
// to go). The key and the header must read ONE table of transitions, so the header can never light a key that
// does nothing, nor grey one that acts. The test is behavioural: it reaches every state a short sequence of
// keys can reach and checks the header against what ← and → really do there.

// chooseDisabled reads the `←→` entry of the header.
func chooseDisabled(t *testing.T, m Model) bool {
	t.Helper()
	for _, s := range m.GetShortcuts() {
		if s.Key == "←→" {
			return s.Disabled
		}
	}
	t.Fatalf("the header has no ←→")
	return false
}

// reached builds the state a typed name and a sequence of keys lead to, on a fresh confirmation of dev. It
// reports false when the sequence closed the confirmation (an answer was given). base already has dev
// selected: pressing D on it is openDelete without the walk to the row, which redraws the table at
// every step and was nine tenths of the cost of the search below (2,400 openings).
func reached(t *testing.T, base Model, typed string, keys []string) (Model, bool) {
	t.Helper()
	m, _ := press(t, base, keymap.Delete)
	if m.deleteModal == nil || m.deleteTarget == nil || m.deleteTarget.ref.String() != "dev" {
		t.Fatalf("D on dev opened no confirmation of dev (footer %q)", m.footer.Text())
	}
	m = typeText(t, m, typed)
	for _, k := range keys {
		next, cmd := press(t, m, k)
		m = next
		if k == "enter" { // the only key whose Cmd is an answer, and it is built at once
			for _, msg := range quickMsgs(cmd) {
				switch msg.(type) {
				case components.TypedConfirmModalYesMsg, components.TypedConfirmModalNoMsg:
					m, _ = step(t, m, msg)
				}
			}
		}
		if m.deleteModal == nil {
			return m, false
		}
	}
	return m, true
}

func TestTheKeyAndTheHeaderReadTheSameTransitions(t *testing.T) {
	useLane(t)
	base, _ := deleteBase(t, deleteRows()...)
	base = selectName(t, base, "dev")
	keys := []string{"down", "up", "left", "right", "enter", "x", "backspace"}

	var sequences [][]string
	var grow func(prefix []string)
	grow = func(prefix []string) {
		sequences = append(sequences, append([]string(nil), prefix...))
		if len(prefix) == 3 {
			return
		}
		for _, k := range keys {
			grow(append(prefix, k))
		}
	}
	grow(nil)

	checked := map[string]bool{}
	for _, typed := range []string{"de", "dev"} {
		for _, seq := range sequences {
			m, open := reached(t, base, typed, seq)
			if !open {
				continue
			}
			header := chooseDisabled(t, m)
			moves := false
			for _, side := range []string{"left", "right"} {
				// A state is rebuilt for each key: the modal is held by a pointer, and ← or → must be
				// tried from the very state the header described.
				at, _ := reached(t, base, typed, seq)
				before := at.deleteModal.Focus()
				at, _ = press(t, at, side)
				if at.deleteModal.Focus() != before {
					moves = true
				}
			}
			if header == moves {
				t.Fatalf("after typing %q and pressing %v (focus %v, matches %v) the header says ←→ is disabled=%v but ← or → moves the focus=%v",
					typed, seq, m.deleteModal.Focus(), m.deleteModal.Matches(), header, moves)
			}
			checked[fmt.Sprintf("%d/%v/%v", m.deleteModal.Focus(), m.deleteModal.Matches(), moves)] = true
		}
	}
	// The five states of the table are all reached: field (with and without a match), the action, Cancel
	// (with and without a match). A search that never gets to one of them proves nothing about it.
	for _, want := range []string{
		fmt.Sprintf("%d/false/false", components.TypedFocusField), fmt.Sprintf("%d/true/false", components.TypedFocusField),
		fmt.Sprintf("%d/true/true", components.TypedFocusAction),
		fmt.Sprintf("%d/true/true", components.TypedFocusCancel), fmt.Sprintf("%d/false/false", components.TypedFocusCancel),
	} {
		if !checked[want] {
			t.Errorf("no sequence reached the state %q; reached %v", want, checked)
		}
	}
}
