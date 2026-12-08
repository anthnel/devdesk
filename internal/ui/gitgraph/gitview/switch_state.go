package gitview

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The state a switch git cut short left (GG-26c, DEVDESK-928) is said on a line of the footer of its own, beside the
// message that says the cause: `Switch did not complete: HEAD is on feat, 2 files not updated`, or `..., no file was
// changed` when HEAD stayed where it was. The message is an event and expires; the state is a fact, so it is derived
// at every render from what Update kept (switchLeft) and it stays while it is true, with no timer (Rules 110, 128).
//
// What Update keeps is what the result said (the branch the switch was for and its tip, the branch it started from
// and its commit, the paths the switch writes and the files git said it could not write), and it is recounted by
// every reading of HEAD and of the status (readLeftCmd: ctrl+r, the focus of the terminal, the reading the result
// itself asks for) with gitgraph.NotUpdated, the status's own count and never a guess. Only the two states that carry
// a fact are kept: the plain `HEAD is on <branch> — check logs` sentence of an incomplete switch has no count and
// never gets one later.

// switchLeft is what a switch that was cut short left, as the view keeps it.
type switchLeft struct {
	// state is the sentence the line says now: SwitchPartial or SwitchUnchanged.
	state gitgraph.Refusal
	// target and tip are the branch the switch was for and the commit it was on; from and fromCommit the branch it
	// started from and its commit.
	target, tip      string
	from, fromCommit string
	// set is what the switch writes, as read before git started.
	set gitread.ChangedSet
	// named are the files git said it could not write: one that could not be created is no entry of the status.
	named []failedPath
}

// newSwitchLeft keeps the state of a result, or nothing when it says no fact the view could recount.
func newSwitchLeft(state gitgraph.Refusal, t switchTarget, set gitread.ChangedSet, named []failedPath) *switchLeft {
	if state.Code != gitgraph.CodeSwitchPartial && state.Code != gitgraph.CodeSwitchUnchanged {
		return nil
	}
	return &switchLeft{state: state, target: t.branch, tip: t.tip, from: t.head.Branch, fromCommit: t.head.Head, set: set, named: named}
}

// leftRead is what one reading of the repository says about a state that is kept.
type leftRead struct {
	head   gitread.HeadInfo
	herr   error
	status gitread.Status
	serr   error
	// missing are the files git said it could not create that are still not in the work tree.
	missing []failedPath
	// unknown counts the named files the view could not look at (a path it will not give to the file system, or an
	// Lstat that failed for another reason than the file being absent): neither present nor missing.
	unknown int
}

// recount is what the line says after a reading, and whether it says anything.
type recount uint8

const (
	// recountKeep: the reading could not tell (a read failed, or the status is cut): the last line stays, it is the last
	// thing that was measured and nothing was guessed.
	recountKeep recount = iota
	// recountGone: the state is no longer true.
	recountGone
	// recountSays: the state holds, with the sentence returned.
	recountSays
)

// recount works out what the line says now. A partial state is true while HEAD is on the branch the switch was for, at
// the commit it was on, and a file of the switch is still not in the work tree; the count is the status's own
// (NotUpdated) plus the files git could not create that are still missing. A state of `no file was changed` is true
// while HEAD is where it started and no file of the switch has changed. Anything else is gone.
func (l *switchLeft) recount(r leftRead) (gitgraph.Refusal, recount) {
	if r.herr != nil {
		return l.state, recountKeep
	}
	h := r.head
	if h.Detached || h.Branch == "" {
		return gitgraph.Refusal{}, recountGone
	}
	partial := l.state.Code == gitgraph.CodeSwitchPartial
	switch {
	case partial && (h.Branch != l.target || (l.tip != "" && h.Commit != l.tip)):
		return gitgraph.Refusal{}, recountGone
	case !partial && (h.Branch != l.from || l.fromCommit == "" || h.Commit != l.fromCommit):
		return gitgraph.Refusal{}, recountGone
	case r.serr != nil:
		return l.state, recountKeep
	}
	left, known := gitgraph.NotUpdated(r.status, l.set)
	switch {
	case !known:
		return l.state, recountKeep
	case !partial && len(left) > 0:
		return gitgraph.Refusal{}, recountGone
	case !partial:
		return l.state, recountSays
	}
	n := countWith(left, r.missing, l.set)
	if n == 0 && r.unknown > 0 {
		// a file nobody could look at may still be behind: the last thing that was measured stays
		return l.state, recountKeep
	}
	if n == 0 {
		return gitgraph.Refusal{}, recountGone
	}
	return gitgraph.SwitchPartial(h.Branch, n), recountSays
}

// SwitchLeftReadMsg is the answer of the reading that recounts the state of a switch that was cut short: where HEAD
// is, the status with every untracked file listed (a folder is one entry otherwise, and the files under it would be
// counted as not updated whether or not the switch wrote them), and which of the files git could not create are
// still missing. gen numbers the generation of reads it belongs to.
type SwitchLeftReadMsg struct {
	gen  int
	Read leftRead
}

func (SwitchLeftReadMsg) gitviewAnswer() {}

// readLeftCmd reads what recount needs. It copies what it needs (Rule 110) and returns one message.
func readLeftCmd(ctx context.Context, gen int, repo string, r reader, named []failedPath) tea.Cmd {
	return func() tea.Msg {
		var read leftRead
		read.head, read.herr = r.head(ctx, repo)
		read.status, read.serr = r.status(ctx, repo, gitread.StatusRequest{Untracked: gitread.UntrackedAll})
		read.missing, read.unknown = missingAmong(repo, named)
		return SwitchLeftReadMsg{gen: gen, Read: read}
	}
}

// missingAmong looks at the files git could not create: the ones that are still absent, and how many could not be
// looked at. A file git was to delete is never looked at (it is not expected to be there), and a path the view
// would not hand to the file system (inWorkTree) is unknown, never missing.
func missingAmong(repo string, named []failedPath) (missing []failedPath, unknown int) {
	for _, f := range named {
		if !f.wantsPresent {
			continue
		}
		if !inWorkTree(f.path) {
			unknown++
			continue
		}
		_, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(f.path)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, f)
		case err != nil:
			unknown++
		}
	}
	return missing, unknown
}

// leftReadCmd is the reading of the state that is kept, nil when none is.
func (m Model) leftReadCmd() tea.Cmd {
	if m.left == nil || m.repo == "" || m.ctx == nil {
		return nil
	}
	return readLeftCmd(m.ctx, m.gen, m.repo, m.reads, m.left.named)
}

// handleSwitchLeftRead recounts the state with what was read. An answer of another generation, a cancelled one and
// one that arrives when no state is kept are dropped.
func (m Model) handleSwitchLeftRead(msg SwitchLeftReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) || m.left == nil || errors.Is(msg.Read.herr, context.Canceled) || errors.Is(msg.Read.serr, context.Canceled) {
		return m, nil
	}
	state, verdict := m.left.recount(msg.Read)
	switch verdict {
	case recountGone:
		m.left = nil
	case recountSays:
		next := *m.left
		next.state = state
		m.left = &next
	}
	return m, nil
}

// takeSwitchLeft keeps what a result of a switch says about the state it left. A switch that ran and ended without a
// state of its own (a success, or a failure with no count to say) replaces what an older one left: HEAD moved or the
// failure says otherwise. A refusal, a cancellation, a switch git never got to run (it met a lock before it changed
// anything) and the results of other actions leave it as it was; the creation of a branch that went on to switch is
// a switch (msg.switched).
func (m *Model) takeSwitchLeft(msg GitOpResultMsg) {
	if (msg.Op != keymap.ActSwitchBranch && !msg.switched) || !msg.ran || (msg.Outcome != OutcomeDone && msg.Outcome != OutcomeFailed) {
		return
	}
	m.left = msg.left
}

// switchStateLine is the derived line of the footer that says the state of a switch that was cut short, and whether
// there is one to say. It is not said twice: while the footer message is that very sentence (a failure git said an
// error nobody measured on, so no file is named) the message is the line, and it takes this place when it expires.
func (m Model) switchStateLine(width int) (string, bool) {
	if !m.showsSwitchState() {
		return "", false
	}
	var line components.FooterMessage
	return line.View(width, m.left.state.Status()), true
}

// showsSwitchState says whether the footer has a line of its own for the state of a switch.
func (m Model) showsSwitchState() bool {
	return m.left != nil && m.footer.Text() != m.left.state.Text
}

// switchStateHeight is the line the state takes in the footer, for the router's budget (Rule 124).
func (m Model) switchStateHeight() int {
	if m.showsSwitchState() {
		return 1
	}
	return 0
}
