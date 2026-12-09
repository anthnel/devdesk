package components

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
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

// Safe (OC-49): the actions destroy nothing, so the first one has the focus, the buttons are
// not the red of a danger and the frame is not the red of a warning; Cancel stays the last
// button, and a modal that does not call it keeps its defaults.
func TestChoiceModalSafeFocusesTheFirstActionAndKeepsCancelLast(t *testing.T) {
	m := NewChoiceModal("Image", "What?", "Run container", "Add tag").Safe()

	if m.focused != 0 {
		t.Errorf("focused = %d, want the first action (0)", m.focused)
	}
	_, cmd := m.Update(testutil.Key("enter"))
	if got, ok := testutil.MsgOf[ChoiceModalPickedMsg](cmd); !ok || got.Index != 0 || got.Label != "Run container" {
		t.Errorf("enter picked %+v (%v), want Run container", got, ok)
	}

	// Cancel is still the end of the run: right moves past the last action once, and no further.
	m.Update(testutil.Key("right"))
	m.Update(testutil.Key("right"))
	m.Update(testutil.Key("right"))
	if m.focused != len(m.choices) {
		t.Errorf("focused = %d after three rights, want Cancel (%d)", m.focused, len(m.choices))
	}
	_, cmd = m.Update(testutil.Key("enter"))
	if _, ok := testutil.MsgOf[ChoiceModalCancelledMsg](cmd); !ok {
		t.Errorf("enter on Cancel produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
	}
}

func TestChoiceModalSafeDrawsPrimaryButtonsInACalmFrame(t *testing.T) {
	safe := NewChoiceModal("Image", "What?", "Run container", "Add tag").Safe()
	plain := NewChoiceModal("Image", "What?", "Run container", "Add tag")

	if !strings.Contains(safe.View(), theme.RenderButton("Add tag", false, "primary")) {
		t.Error("a safe action is not drawn as a primary button")
	}
	if strings.Contains(safe.View(), theme.RenderButton("Add tag", false, "danger")) {
		t.Error("a safe action is drawn as a danger button")
	}
	if !strings.Contains(plain.View(), theme.RenderButton("Add tag", false, "danger")) {
		t.Error("a modal that is not safe no longer draws its actions as danger buttons")
	}
	if safe.View() == plain.View() {
		t.Error("Safe changed nothing about the frame")
	}
	top := func(view string) string { return strings.SplitN(view, "\n", 2)[0] }
	if want := foregroundSGR(theme.ColorSecondary); !strings.Contains(top(safe.View()), want) {
		t.Errorf("the frame of a safe modal does not use ColorSecondary (%q): %q", want, top(safe.View()))
	}
	if want := foregroundSGR(theme.ColorError); !strings.Contains(top(plain.View()), want) {
		t.Errorf("the frame of a modal that is not safe does not use ColorError (%q): %q", want, top(plain.View()))
	}
}

// A modal that does not call Safe keeps Cancel as its default: the destructive ones depend on it.
func TestChoiceModalWithoutSafeKeepsCancelAsItsDefault(t *testing.T) {
	m := NewChoiceModal("Stop", "How?", "Stop", "Restart")
	if m.focused != len(m.choices) {
		t.Errorf("focused = %d, want Cancel (%d)", m.focused, len(m.choices))
	}
}

// foregroundSGR is the true-colour foreground sequence Lip Gloss writes for c.
func foregroundSGR(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("38;2;%d;%d;%d", r>>8, g>>8, b>>8)
}

// Focus tells a view where the focus is, so that its header can say what enter does there.
func TestChoiceModalFocusFollowsTheButtons(t *testing.T) {
	m := NewChoiceModal("Image", "What?", "Run container", "Add tag").Safe()
	for i, want := range []int{0, 1, 2, 2} {
		if got := m.Focus(); got != want {
			t.Errorf("after %d presses of right Focus() = %d, want %d", i, got, want)
		}
		m.Update(testutil.Key("right"))
	}
	if got := NewChoiceModal("Image", "What?", "Run container").Focus(); got != 1 {
		t.Errorf("a modal that is not safe starts on Cancel: Focus() = %d, want 1", got)
	}
}

// SetFocus moves the focus to a button without a key, and never past Cancel or before the first button.
func TestChoiceModalSetFocusStaysOnAButton(t *testing.T) {
	m := NewChoiceModal("Image", "What?", "Run container", "Add tag").Safe()
	for in, want := range map[int]int{0: 0, 1: 1, 2: 2, 3: 2, 99: 2, -1: 0} {
		m.SetFocus(in)
		if got := m.Focus(); got != want {
			t.Errorf("SetFocus(%d) left the focus on %d, want %d", in, got, want)
		}
	}
	m.SetFocus(1)
	_, cmd := m.Update(testutil.Key("enter"))
	if got, ok := testutil.MsgOf[ChoiceModalPickedMsg](cmd); !ok || got.Index != 1 {
		t.Errorf("enter after SetFocus(1) picked %+v (%v), want the second action", got, ok)
	}
}

// A compact modal is the same content in a frame without its blank lines: four lines shorter, and the title, the message and
// the buttons are there.
func TestACompactChoiceModalDropsTheBlankLinesOfItsFrame(t *testing.T) {
	plain := NewChoiceModal("Title", "line one\nline two", "Do it")
	compact := NewChoiceModal("Title", "line one\nline two", "Do it").Compact()
	if got, want := lipgloss.Height(compact.View()), lipgloss.Height(plain.View())-4; got != want {
		t.Errorf("a compact modal is %d lines, want %d", got, want)
	}
	view := ansi.Strip(compact.View())
	for _, want := range []string{"Title", "line one", "line two", "Do it", "Cancel"} {
		if !strings.Contains(view, want) {
			t.Errorf("%q is missing:\n%s", want, view)
		}
	}
}
