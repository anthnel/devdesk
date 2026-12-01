package components

import (
	"testing"
)

// OC-65b (DEVDESK-883), review finding (minor): the answer of a modal travels as a message, so a Yes can be
// in flight while its modal is closed and another one opened for the same word. The caller needs to tell the
// answers of one opening from the answers of another: the modal carries a number its caller gives it, and
// the Yes repeats it.
//
//	func (*TypedConfirmModal) SetGeneration(uint64)
//	type TypedConfirmModalYesMsg struct{ Typed string; Generation uint64 }
//
// The component does not count: it knows nothing of openings. A modal nobody numbered answers with 0.

func TestTheYesCarriesTheGenerationOfItsModal(t *testing.T) {
	for _, generation := range []uint64{1, 7, 1 << 40} {
		r := openTyped(t)
		r.m.SetGeneration(generation)
		r.typ("dev").key("enter", "enter")
		yes, ok := r.answer().(TypedConfirmModalYesMsg)
		if !ok {
			t.Fatal("the second enter did not answer Yes")
		}
		if yes.Typed != "dev" || yes.Generation != generation {
			t.Errorf("the Yes is %+v, want dev and generation %d", yes, generation)
		}
	}
}

func TestAModalNobodyNumberedAnswersWithTheZeroGeneration(t *testing.T) {
	r := openTyped(t).typ("dev").key("enter", "enter")
	yes, ok := r.answer().(TypedConfirmModalYesMsg)
	if !ok || yes.Generation != 0 {
		t.Errorf("the Yes is %+v, want generation 0", yes)
	}
}

// The number is read when the answer is built, from the modal that answers: a modal numbered later says its
// own number, and the one that was in flight keeps the one it was built with.
func TestAYesInFlightKeepsTheGenerationItWasBuiltWith(t *testing.T) {
	first := openTyped(t)
	first.m.SetGeneration(3)
	first.typ("dev").key("enter", "enter")
	inFlight, ok := first.answer().(TypedConfirmModalYesMsg)
	if !ok {
		t.Fatal("no Yes")
	}

	second := openTyped(t)
	second.m.SetGeneration(4)
	second.typ("dev").key("enter", "enter")
	later, ok := second.answer().(TypedConfirmModalYesMsg)
	if !ok {
		t.Fatal("no Yes")
	}
	if inFlight.Generation != 3 || later.Generation != 4 {
		t.Errorf("generations %d and %d, want 3 and 4", inFlight.Generation, later.Generation)
	}
}
