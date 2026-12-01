package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-65b (DEVDESK-883), review finding (minor): a Yes in flight from a modal that was closed (cancelled, or
// closed by the view) could reach a modal opened afterwards on the same cluster, whose field holds the same
// name, and delete without the user having answered THAT confirmation. Each opening takes a number from a
// counter of the package (moved in Update, never 0), the modal carries it, its Yes repeats it, and a Yes whose
// number is not the one of the open confirmation is ignored: nothing starts, and the open confirmation stays
// as it was.

// yesInFlight types the name, moves to the action and presses enter, and returns the Yes the program would
// deliver, WITHOUT delivering it.
func yesInFlight(t *testing.T, m Model, name string) (Model, components.TypedConfirmModalYesMsg) {
	t.Helper()
	m = typeText(t, m, name)
	m, _ = answering(t, m, "enter")
	m, cmd := press(t, m, "enter")
	yes, ok := firstOf[components.TypedConfirmModalYesMsg](quickMsgs(cmd))
	if !ok {
		t.Fatalf("the second enter did not answer Yes (focus %v, typed %q)", m.deleteModal.Focus(), m.deleteModal.Typed())
	}
	return m, yes
}

func TestAYesInFlightFromAClosedModalIsIgnoredByTheNextOne(t *testing.T) {
	useLane(t)
	m, fake := deleteBase(t, deleteRows()...)

	m = openDelete(t, m, "dev")
	m, stale := yesInFlight(t, m, "dev")
	m, _ = answering(t, m, "esc") // the user cancels; the Yes was already on its way

	m = openDelete(t, m, "dev")
	m = typeText(t, m, "dev") // the new field holds the same name: the stale Yes names it too
	next, cmd := step(t, m, stale)

	if _, ok := firstOf[jobs.StartMsg](quickMsgs(cmd)); ok || len(next.deleting) != 0 {
		t.Error("a Yes of a closed confirmation started a deletion through the confirmation opened after it")
	}
	if next.deleteModal == nil || next.deleteTarget == nil {
		t.Error("a stale Yes closed the confirmation that is open")
	}
	if got := next.deleteModal.Typed(); got != "dev" {
		t.Errorf("a stale Yes changed the field to %q", got)
	}
	if next.footer.IsSet() {
		t.Errorf("a stale Yes said %q", next.footer.Text())
	}
	noDeletionReached(t, fake)

	// The open confirmation is still answerable, by its own Yes.
	next, fresh := yesInFlight(t, next, "")
	next, cmd = step(t, next, fresh)
	if _, ok := firstOf[jobs.StartMsg](quickMsgs(cmd)); !ok {
		t.Error("the Yes of the open confirmation started nothing")
	}
}

func TestEachOpeningHasItsOwnNumber(t *testing.T) {
	useLane(t)
	m, _ := deleteBase(t, deleteRows()...)
	seen := map[uint64]bool{}
	for range 4 {
		m = openDelete(t, m, "dev")
		var yes components.TypedConfirmModalYesMsg
		m, yes = yesInFlight(t, m, "dev")
		if yes.Generation == 0 {
			t.Fatal("an opening was given the number 0, which a Yes nobody numbered also carries")
		}
		if seen[yes.Generation] {
			t.Fatalf("the number %d was given to two openings", yes.Generation)
		}
		seen[yes.Generation] = true
		m, _ = answering(t, m, "esc")
	}
}

// A Yes that carries no number (a message built by hand, or by a modal nobody numbered) is not an answer of
// the confirmation that is open.
func TestAYesWithoutTheNumberOfTheOpenConfirmationIsDropped(t *testing.T) {
	useLane(t)
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	m = typeText(t, m, "dev")
	m, own := yesInFlight(t, m, "")
	for _, generation := range []uint64{0, own.Generation + 1, own.Generation - 1} {
		next, cmd := step(t, m, components.TypedConfirmModalYesMsg{Typed: "dev", Generation: generation})
		if _, ok := firstOf[jobs.StartMsg](quickMsgs(cmd)); ok || len(next.deleting) != 0 {
			t.Errorf("a Yes numbered %d (the open one is %d) started a deletion", generation, own.Generation)
		}
		if next.deleteModal == nil {
			t.Errorf("a Yes numbered %d closed the confirmation", generation)
		}
	}
	noDeletionReached(t, fake)
}
