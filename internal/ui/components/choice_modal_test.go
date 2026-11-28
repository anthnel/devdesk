package components

import (
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Enter picks the focused button (Rule 135).
func TestChoiceModalEnterPicksTheFocusedButton(t *testing.T) {
	t.Run("action", func(t *testing.T) {
		m := NewChoiceModal("Stop", "How?", "Stop", "Restart")
		m.focused = 1

		_, cmd := m.Update(testutil.Key("enter"))
		got, ok := testutil.MsgOf[ChoiceModalPickedMsg](cmd)
		if !ok {
			t.Fatalf("enter on an action produced %T, want ChoiceModalPickedMsg", testutil.Msg(cmd))
		}
		if got.Index != 1 || got.Label != "Restart" {
			t.Errorf("enter picked %+v, want Index 1 / Restart", got)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		m := NewChoiceModal("Stop", "How?", "Stop", "Restart")
		m.focused = 2 // Cancel

		_, cmd := m.Update(testutil.Key("enter"))
		if _, ok := testutil.MsgOf[ChoiceModalCancelledMsg](cmd); !ok {
			t.Errorf("enter on Cancel produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
		}
	})
}

// Rule 135: Space only toggles a checkbox; it must not pick an action or cancel.
func TestChoiceModalSpaceDoesNotAnswer(t *testing.T) {
	for focus := 0; focus <= 2; focus++ {
		m := NewChoiceModal("Stop", "How?", "Stop", "Restart")
		m.focused = focus

		m, cmd := m.Update(testutil.Key("space"))
		if cmd != nil {
			t.Errorf("space on button %d emitted %T, want no command", focus, testutil.Msg(cmd))
		}
		if m.focused != focus {
			t.Errorf("space moved focus from %d to %d", focus, m.focused)
		}
	}
}

// OC-29 (DEVDESK-827): the view reads what the modal offers (to test that `K` offers the actions of
// the state, and to freeze them with the target). Choices returns the action labels in button
// order, Cancel not included, as a copy: changing the slice changes nothing in the modal.
func TestChoiceModalChoicesIsACopy(t *testing.T) {
	m := NewChoiceModal("Container", "What?", "Start", "Restart")

	got := m.Choices()
	if len(got) != 2 || got[0] != "Start" || got[1] != "Restart" {
		t.Fatalf("Choices() = %q, want exactly [Start Restart] (Cancel is not a choice)", got)
	}

	got[0] = "Kill"
	if again := m.Choices(); again[0] != "Start" {
		t.Errorf("Choices() after the caller changed its slice = %q: the modal's own list was exposed", again)
	}

	m.Update(testutil.Key("left"))
	m.Update(testutil.Key("left"))
	_, cmd := m.Update(testutil.Key("enter"))
	picked, ok := testutil.MsgOf[ChoiceModalPickedMsg](cmd)
	if !ok || picked.Label != "Start" {
		t.Errorf("after the caller changed the slice, enter on the first button picked %+v, want Start", picked)
	}
}

// With no action at all the modal is only Cancel (K never builds one, but the component must not
// panic on it): Choices is empty and enter cancels.
func TestChoiceModalChoicesOfAModalWithoutActions(t *testing.T) {
	m := NewChoiceModal("Container", "Nothing to do")
	if got := m.Choices(); len(got) != 0 {
		t.Errorf("Choices() = %q, want none", got)
	}
	_, cmd := m.Update(testutil.Key("enter"))
	if _, ok := testutil.MsgOf[ChoiceModalCancelledMsg](cmd); !ok {
		t.Errorf("enter produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
	}
}
