package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65b (DEVDESK-883), review finding (minor): ctrl+v in the field of the confirmation made the text input
// read the clipboard of the machine itself and insert it untrimmed, around the trim the bracketed paste gets.
// ctrl+v does nothing while the confirmation is open: the Cmd that comes back is nil (running it would read
// the real clipboard, so it is never run here), the field is as it was and nothing else answers. The terminal's
// bracketed paste stays the way to paste (TestTheModalHasTheKeyboard).

func TestCtrlVInTheConfirmationReadsNoClipboard(t *testing.T) {
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	m = typeText(t, m, "de")

	next, cmd := step(t, m, testutil.Key("ctrl+v"))
	if cmd != nil {
		t.Error("ctrl+v returned a Cmd: the text input would read the clipboard of the machine")
	}
	if got := next.deleteModal.Typed(); got != "de" {
		t.Errorf("Typed() = %q after ctrl+v, want de", got)
	}
	if next.deleteModal == nil || next.footer.IsSet() {
		t.Errorf("ctrl+v closed the confirmation or spoke (footer %q)", next.footer.Text())
	}
	noDeletionReached(t, fake)

	// The paste that does reach the field still does, trimmed, and completes the name.
	next = feed(t, next, testutil.Paste("v\n"))
	if got := next.deleteModal.Typed(); got != "dev" || !next.deleteModal.Matches() {
		t.Errorf("Typed() = %q after a bracketed paste, want dev", got)
	}
}
