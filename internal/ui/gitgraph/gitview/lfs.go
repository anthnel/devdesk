package gitview

import (
	"context"
	"errors"
	"log"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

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

// The read of Z. A press of Z in a view that has not learned how the repository uses LFS starts ONE read of
// it, in a Cmd (Rule 110: nothing is read in Update), and the answer either posts the refusal at Error or
// opens the confirmation. It is numbered like the confirmations are: an answer that is not the one this
// press waits for (another generation, another repository, a press that was abandoned) does nothing, a
// second press while it runs does nothing, esc ends it, and what it read is kept like what a check reads.
// The check before the push still reads LFS again in the Cmd and refuses: this read spares the confirmation,
// it never lets a push through.

// pushLFSSeq numbers the reads of the whole process, so that the answer of a read of a view the router
// built again cannot be taken for the new view's.
var pushLFSSeq atomic.Int64

// pushLFSRead is the read a press of Z waits for.
type pushLFSRead struct {
	seq    int
	gen    int
	target pushTarget
	cancel context.CancelFunc
}

// pushLFSReadMsg is the answer of the read of Z.
type pushLFSReadMsg struct {
	seq  int
	gen  int
	repo string
	use  gitread.LFSUse
	err  error
}

func (pushLFSReadMsg) gitviewAnswer() {}

// noteCheckingLFS is what the footer says while the read of Z runs.
const noteCheckingLFS = "Checking whether this repository uses Git LFS..."

// startPushLFSRead starts the read for a press of Z whose confirmation is for target.
func (m Model) startPushLFSRead(target pushTarget) (tea.Model, tea.Cmd) {
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	seq := int(pushLFSSeq.Add(1))
	m.lfsRead = &pushLFSRead{seq: seq, gen: m.gen, target: target, cancel: cancel}
	read, repo, gen := m.reads.lfs, m.repo, m.gen
	return m, func() tea.Msg {
		use, err := read(ctx, repo)
		return pushLFSReadMsg{seq: seq, gen: gen, repo: repo, use: use, err: err}
	}
}

// dropLFSRead ends the read of Z that runs, if any: its answer, when it comes, is not waited for.
func (m *Model) dropLFSRead() {
	if m.lfsRead != nil {
		m.lfsRead.cancel()
		m.lfsRead = nil
	}
}

// handlePushLFSRead takes the answer of the read of Z: the refusal at Error when the repository uses LFS
// (or is too large to tell), else the confirmation, for the push the key was pressed for.
func (m Model) handlePushLFSRead(msg pushLFSReadMsg) (tea.Model, tea.Cmd) {
	r := m.lfsRead
	if r == nil || r.seq != msg.seq || r.gen != msg.gen || msg.gen != m.gen || msg.repo != m.repo {
		return m, nil
	}
	m.dropLFSRead()
	switch {
	case errors.Is(msg.err, context.Canceled):
		return m, nil
	case msg.err != nil:
		// not knowing is not a no, and not a yes: the confirmation opens, and the check right before the push
		// reads it again and refuses a repository that uses LFS
		log.Printf("WARN [ui/gitgraph] push: how the repository uses Git LFS could not be read: %s", gitgraph.Drawable(logText(msg.err)))
	default:
		m.lfs.learn(&msg.use)
	}
	if a := m.publishAvailability(); !a.Enabled() {
		return m, m.publishRefusal(a).Post(&m.footer)
	}
	now, ok := m.pushTargetNow()
	if !ok || !r.target.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	if held, busy := m.heldElsewhere(); busy {
		return m, held.Post(&m.footer)
	}
	return m.openPush(now)
}
