package components

import (
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65b (DEVDESK-883), review finding (minor): the paste of the modal is trimmed at its edges (a copied name
// brings its spaces and its line break along), but ctrl+v made the text input read the clipboard itself and
// insert it as it was, whatever was in it, around the trim. The field has one way to take a paste: the
// bracketed paste the terminal delivers (a tea.PasteMsg, tested in TestAPasteIsTrimmedAtItsEdges). ctrl+v does
// nothing in the modal: no Cmd comes back (a Cmd that reads the clipboard would be run by the program), and
// the field is as it was.
//
// The test never runs a Cmd: that is the point, a Cmd of this kind reads the clipboard of the machine.

func TestCtrlVDoesNothingInTheField(t *testing.T) {
	for _, typed := range []string{"", "de", "dev"} {
		r := openTyped(t).typ(typed)
		before := r.m.Typed()
		next, cmd := r.m.Update(testutil.Key("ctrl+v"))
		if cmd != nil {
			t.Errorf("ctrl+v with %q typed returned a Cmd: it would read the clipboard of the machine", typed)
		}
		if got := next.Typed(); got != before {
			t.Errorf("ctrl+v changed the field from %q to %q", before, got)
		}
		if next.Focus() != TypedFocusField {
			t.Errorf("ctrl+v moved the focus to %v", next.Focus())
		}
	}
}

// On a button there is no field to take a paste, and ctrl+v is as inert there as any letter.
func TestCtrlVDoesNothingOnTheButtons(t *testing.T) {
	r := openTyped(t).typ("dev").key("down")
	if r.m.Focus() != TypedFocusAction {
		t.Fatalf("setup: the focus is %v, want the action", r.m.Focus())
	}
	for _, move := range [][]string{nil, {"down"}} {
		r.key(move...)
		_, cmd := r.m.Update(testutil.Key("ctrl+v"))
		if cmd != nil {
			t.Errorf("ctrl+v on the stop %v returned a Cmd", r.m.Focus())
		}
	}
	if got := r.m.Typed(); got != "dev" {
		t.Errorf("Typed() = %q after ctrl+v on the buttons, want dev", got)
	}
}

// The way a paste reaches the field stays the terminal's: the bracketed paste, still trimmed.
func TestTheBracketedPasteStillReachesTheField(t *testing.T) {
	r := openTyped(t).paste("  dev\n")
	if got := r.m.Typed(); got != "dev" || !r.m.Matches() {
		t.Errorf("Typed() = %q (Matches %v) after a bracketed paste, want dev", got, r.m.Matches())
	}
}
