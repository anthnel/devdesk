package keymap

import (
	"strings"
	"testing"
)

// GG-30 (DEVDESK-932): `enter` on a remote branch of the Branches level is delivered. The row of the key table stops
// saying it is greyed until its story, and says what refuses it: `origin/HEAD` (it only points at another remote
// branch), a local branch of that name, a remote the view cannot be sure of, and the rules of switching. The cell is
// the one the document table (docs/architecture/git-graph.md) quotes, which TestTheDocumentShowsTheDeclaredTable
// holds equal: the document changes in the same commit.
func TestTheTrackRowSaysWhatRefusesItAndNotThatItIsGreyed(t *testing.T) {
	var found int
	for _, b := range GitBindings() {
		if b.Action != ActTrackBranch {
			continue
		}
		found++
		if b.Key != "enter" || b.On != GitRemoteBranch || b.Story != "GG-30" || b.Effect != GitWriteLocal || b.Confirm != GitConfirmWhenRisky {
			t.Errorf("the row moved: %+v", b)
		}
		when := b.When
		if strings.Contains(strings.ToLower(when), "story is delivered") || strings.Contains(strings.ToLower(when), "greyed until") {
			t.Errorf("the row still says it is not delivered: %q", when)
		}
		for _, word := range []string{"origin/HEAD", "exist"} {
			if !strings.Contains(when, word) {
				t.Errorf("the row does not mention %q: %q", word, when)
			}
		}
		if !strings.Contains(strings.ToLower(b.Meaning), "track") {
			t.Errorf("the meaning of the row does not say it tracks: %q", b.Meaning)
		}
	}
	if found != 1 {
		t.Errorf("%d rows for the action, want 1", found)
	}
}
