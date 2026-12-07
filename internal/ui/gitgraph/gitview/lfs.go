package gitview

import (
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// What the view knows of how the repository uses Git LFS (GG-24b). The reads that say it
// (gitread.LFSInUse: the tracked paths and their attributes, up to 250 000 of them) are made by the check
// before a write, in a Cmd, for the actions that need them, and never when the view opens or in a render.
// What a check read is carried back in the result (GitOpResultMsg.LFS) and kept here, so that Z, which a
// repository that routes files to LFS refuses (DevDesk does not run the pre-push hook that uploads the
// objects), is greyed with its reason from then on instead of letting the user open a confirmation the
// push would then refuse.
//
// Until a check has read it the state is not known and Z stays lit: not knowing is not knowing it is a no
// (Rule 130). The check before the push reads it again and refuses, so what is shown here only spares a
// confirmation; it never lets a push through. The knowledge goes with the next full read of the
// repository (ctrl+r, the return of the terminal's focus): a `.gitattributes` changed in another program
// is read from then on.

// lfsKnowledge is what the last check that read it found, if any.
type lfsKnowledge struct {
	known bool
	use   gitread.LFSUse
}

// learn keeps what a result carries. A result of a check that read nothing keeps what was known.
func (k *lfsKnowledge) learn(u *gitread.LFSUse) {
	if u != nil {
		*k = lfsKnowledge{known: true, use: *u}
	}
}

// pushLFSRefusal is the refusal of a push the repository's use of LFS earns, from what is known of it: the
// same decision the check before the push makes (gitgraph.GateFiles), so the key and the Cmd cannot
// disagree on what an LFS repository is.
func (m Model) pushLFSRefusal() (gitgraph.Refusal, bool) {
	if !m.lfs.known {
		return gitgraph.Refusal{}, false
	}
	g := gitgraph.GateFiles(keymap.ActPublish, gitgraph.FilesFacts{LFS: m.lfs.use, LFSRead: true})
	return g.Refusal, g.Refused
}
