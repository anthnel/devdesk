package gitview

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `enter` on a local branch of the Branches level (GG-26a): switch to it, and never lose work doing it.
//
// The command is `git switch --no-recurse-submodules --no-guess --no-overwrite-ignore --end-of-options
// <short name>`. `switch` reads no pathspec, so a branch named like a modified file (`README`, `src`)
// never restores the file; the name is literal; a name that is only a remote branch creates nothing
// (`--no-guess`); and an ignored file the other branch tracks is never replaced (`--no-overwrite-ignore`).
// No option that forces, discards, merges, stashes or detaches exists in the executor's list for it, and
// none is spelled here (TestTheSwitchNeverForces).
//
// What decides whether it may start is read, never guessed:
//
//   - the key is greyed, with its reason, on the current branch, a branch checked out in another work
//     tree, a name the executor cannot take literally, an unfinished merge, rebase, cherry-pick, revert or am,
//     unmerged entries, a partial clone and a platform that has no writes: ONE availability for the header,
//     the key and the check startWrite makes (Rule 130);
//   - on a clean tree and an attached HEAD the switch starts at once, with no read and no confirmation;
//   - on a tree with changes ONE Cmd reads the paths the two branches differ on (the read of the paths, tree
//     to tree), and the answer either refuses (a changed file is one of them: git would overwrite it, so
//     DevDesk does not ask) or opens a confirmation that names the changes that go along;
//   - a detached HEAD asks only when commits are on no branch (GG-27, switch_orphans.go): nothing left behind and a
//     clean tree starts at once, commits left behind or a read that could not tell open the confirmation.
//
// The pick re-reads the availability and compares the branch, its tip and what the view displayed (HEAD and
// the status) with what was frozen when the question opened; the check right before the command
// (recheck.go) and the Run (tip, unfinished operation) read them once more. Git stays the last net: it has no
// force option here, and what it refuses is read from its words and said as the registry says it.

// switchTimeout is how long the switch of a large work tree or an LFS smudge may take. The user cannot cut a
// switch short once git started (a checkout killed half way leaves files of the other branch behind), but this
// limit does: past it the executor ends git's process group, which is what `Switch did not complete: HEAD is on
// <branch>` then says. It is a ceiling and not a wish: lowering it is a decision about large work trees.
const switchTimeout = 5 * time.Minute

// switchRun starts the switch. It is the executor in production; a test replaces it to make git fail in a way
// a repository cannot.
var switchRun = gitexec.Run

// switchTarget is what a switch is for, frozen when the key is pressed: a list, a cursor or a refresh that
// changes meanwhile cannot change what is switched to.
type switchTarget struct {
	gen    int
	branch string
	// tip is the commit the branch was on, head what the view displayed of HEAD and the status.
	tip  string
	head Basis
	// carried are the changed files that go with the user, in the order the status gave them, and total how many.
	carried []string
	total   int
	// notes are what the read said about the files the switch would write, to say before it (Git LFS may download).
	notes []string
	// behind is what the read said of the commits a detached HEAD would leave on no branch.
	behind leftBehind
	// create says the branch does not exist yet: the target is the commit it will be made at, and the switch is the
	// second half of "Create and switch" (branch_create.go).
	create bool
	// track is set, with create, when the branch is made to track a remote branch (GG-30, track_branch.go): the
	// confirmation and its pick are the switch's, with the title and the button of a tracking.
	track gitgraph.Track
}

// tracking says the target is the tracking of a remote branch: the branch is made at the commit the line showed, its
// upstream is set to the line, then it is switched to.
func (t switchTarget) tracking() bool { return t.track.Local != "" }

// sameAs says the target is the one the view displays now, apart from the number and the list of files: the
// same branch at the same commit, with HEAD and the status as they were.
func (t switchTarget) sameAs(o switchTarget) bool {
	return t.branch == o.branch && t.tip == o.tip && t.head == o.head
}

// switchConfirm is the open confirmation.
type switchConfirm struct {
	target switchTarget
	modal  *components.ChoiceModal
}

// switchGeneration numbers the confirmations of the whole process, and switchReadSeq the reads of what the
// branches differ on: both are moved only in Update, and are the package's and not the model's, for the
// reason opGen is (the router builds the view again on a context switch).
var (
	switchGeneration atomic.Int64
	switchReadSeq    atomic.Int64
)

// switchPickedMsg and switchCancelledMsg are the answers of the confirmation, with the number of its opening.
type switchPickedMsg struct {
	gen   int
	label string
}

type switchCancelledMsg struct{ gen int }

func (switchPickedMsg) gitviewAnswer()    {}
func (switchCancelledMsg) gitviewAnswer() {}

const switchLabel = "Switch"

// switchPreRead is the read a press of enter on a tree with changes waits for.
type switchPreRead struct {
	seq    int
	gen    int
	target switchTarget
	cancel context.CancelFunc
}

// switchReadMsg is the answer of that read.
type switchReadMsg struct {
	seq    int
	gen    int
	repo   string
	checks switchChecks
	// behind is read in the same Cmd, for a detached HEAD only.
	behind leftBehind
	err    error
}

func (switchReadMsg) gitviewAnswer() {}

// localBranch finds a local branch of the list the view displays.
func (m Model) localBranch(name string) (gitread.Ref, bool) {
	for _, r := range m.refs.Branches {
		if r.Name == name {
			return r, true
		}
	}
	return gitread.Ref{}, false
}

// switchRefusal is the reason a switch to the branch cannot start, from what the view displays and
// without a process: the one computation the header, the key and the check of startWrite read.
func (m Model) switchRefusal(ref gitread.Ref) (gitgraph.Refusal, bool) {
	switch {
	case ref.Current:
		return gitgraph.AlreadyOn(ref.Name), true
	case ref.Worktree != "":
		return gitgraph.BranchElsewhere(ref.Name, ref.Worktree), true
	case !gitexec.SwitchableBranch(ref.Name):
		return gitgraph.ReasonBranchNameUnsafe, true
	}
	return m.switchStateRefusal(ref.Name)
}

// switchStateRefusal is what greys a switch whatever the branch is, from what the view displays: an unfinished
// operation, conflicts, a partial clone, a status that is not whole and the platform. The creation of a branch that
// switches to it reads the same one (GG-28), name being the branch it names in the sentences.
func (m Model) switchStateRefusal(name string) (gitgraph.Refusal, bool) {
	if m.haveState && m.facts.State.Operation != gitlock.OpNone {
		return gitgraph.OperationInProgress(m.facts.State.Operation), true
	}
	if paths, total := m.conflictedPaths(); total > 0 {
		return gitgraph.ConflictsUnresolved(paths, total), true
	}
	if m.haveState && m.facts.State.Partial {
		return gitgraph.ReasonSwitchPartialClone, true
	}
	if m.statusInfo.Read && m.dirty() && m.statusUnchecked() {
		// known from what is displayed: the changed files are not all listed, so none can be compared with the branch;
		// a cap says too many files, a folder git could not open says it (DEVDESK-1067)
		if m.statusCut() {
			return gitgraph.SwitchUnchecked(name), true
		}
		return gitgraph.SwitchUnreadable(name), true
	}
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	return gitgraph.Refusal{}, false
}

// switchAvailability is enter on a branch of the Branches level.
func (m Model) switchAvailability(s selection) shortcut.Availability {
	switch {
	case s.target == keymap.GitRemoteBranch:
		return m.trackAvailability(s)
	case m.bare():
		return gitgraph.ReasonBareRepository.Availability()
	}
	if r, refused := m.switchRefusal(s.ref); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// switchPrecheck is what startWrite asks before it numbers the operation: the availability the key read,
// asked again by the name the confirmation froze.
func (m Model) switchPrecheck(name string) (gitgraph.Refusal, bool) {
	ref, ok := m.localBranch(name)
	if !ok {
		return gitgraph.ReasonBranchNotFound, true
	}
	if m.bare() {
		return gitgraph.ReasonBareRepository, true
	}
	return m.switchRefusal(ref)
}

// conflictedPaths are the files of the status that are in conflict, in the order the table shows them.
func (m Model) conflictedPaths() (paths []string, total int) {
	for _, row := range m.changes.Items() {
		if !row.all && row.File.Kind == gitread.FileUnmerged {
			paths = append(paths, row.File.Path)
		}
	}
	return paths, len(paths)
}

// statusUnchecked says the status the view holds is not the whole of it: a cut, files past the cap, records
// of a kind unknown or a folder git could not open (DEVDESK-1067), so which files are changed is not known and no overlap can be told.
func (m Model) statusUnchecked() bool { return m.statusCut() || m.statusUnreadable() }

// statusCut says the status was cut at a cap or left records out: too many files, or files of a kind unknown.
func (m Model) statusCut() bool {
	return m.statusInfo.Hidden > 0 || m.statusInfo.Truncated || m.statusInfo.Digest.Skipped > 0
}

// statusUnreadable says git could not open folders while it read the status, or its warnings were cut short
// (DEVDESK-1067): what is under them is not listed.
func (m Model) statusUnreadable() bool {
	return m.statusInfo.Digest.Unreadable > 0 || m.statusInfo.Digest.StderrCut
}

// opensSwitch says enter on the Branches level is the switch: a local branch.
func (m Model) opensSwitch() bool {
	return m.level == keymap.GitBranches && m.selection().target == keymap.GitLocalBranch
}

// switchTargetNow is what a switch would be, from what the view displays, and whether the view displays all of
// it: a switch is asked for on a picture the view has.
func (m Model) switchTargetNow(ref gitread.Ref) (switchTarget, bool) {
	basis, ok := m.basis()
	if !ok || ref.Commit == "" {
		return switchTarget{}, false
	}
	return switchTarget{branch: ref.Name, tip: ref.Commit, head: basis}, true
}

// handleSwitch is enter on a local branch. It reads nothing itself (Rule 110).
func (m Model) handleSwitch() (tea.Model, tea.Cmd) {
	if m.numberedReadRunning() {
		// a read a key started is still running: one at a time, and the footer says what it does
		return m, nil
	}
	s := m.selection()
	ref := s.ref
	t, ok := m.switchTargetNow(ref)
	if !ok || m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	if m.dirty() || t.head.Detached {
		// a tree with changes compares them with the branch, and a detached HEAD asks too: both read what the branch
		// writes first, so that the question is never asked for a switch that would be refused, and says what it knows
		// (Git LFS may download)
		return m.startSwitchRead(t)
	}
	return m.startWrite(m.switchWrite(t))
}

// startSwitchRead starts the one read the switch of a tree with changes waits for.
func (m Model) startSwitchRead(t switchTarget) (tea.Model, tea.Cmd) {
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	seq := int(switchReadSeq.Add(1))
	m.switchPre = &switchPreRead{seq: seq, gen: m.gen, target: t, cancel: cancel}
	reads, repo, gen, branch, from, to := m.reads, m.repo, m.gen, t.branch, t.head.Head, t.tip
	tool, detached := gitgraph.LFSToolOf(m.tools), t.head.Detached
	return m, func() tea.Msg {
		checks, err := inspectSwitch(ctx, reads, repo, branch, from, to, tool)
		var behind leftBehind
		if err == nil && checks.refusal == nil && detached {
			var readErr error
			behind, readErr = readLeftBehind(ctx, reads, repo, from)
			logLeftBehindFailure(ctx, readErr)
		}
		return switchReadMsg{seq: seq, gen: gen, repo: repo, checks: checks, behind: behind, err: err}
	}
}

// dropSwitchRead ends the read of a switch that runs, if any: its answer, when it comes, is not waited for.
func (m *Model) dropSwitchRead() {
	if m.switchPre != nil {
		m.switchPre.cancel()
		m.switchPre = nil
	}
}

// noteCheckingSwitch is what the footer says while the read of a switch runs.
func noteCheckingSwitch(branch string) string {
	return "Checking what differs from " + gitgraph.Subject(branch) + "..."
}

// handleSwitchRead takes the answer of the read: a refusal when a changed file is one the branches differ on, or
// when the lists could not be compared in full, else the confirmation.
func (m Model) handleSwitchRead(msg switchReadMsg) (tea.Model, tea.Cmd) {
	r := m.switchPre
	if r == nil || r.seq != msg.seq || r.gen != msg.gen || msg.gen != m.gen || msg.repo != m.repo {
		return m, nil
	}
	m.dropSwitchRead()
	t := r.target
	switch {
	case errors.Is(msg.err, context.Canceled):
		return m, nil
	case msg.err != nil:
		log.Printf("ERROR [ui/gitgraph] switch: what differs from the branch could not be read: %s", gitgraph.Drawable(logText(msg.err)))
		return m, gitgraph.ReasonCheckFailed.Post(&m.footer)
	}
	if t.create {
		return m.handleCreateRead(t, msg)
	}
	ref, ok := m.localBranch(t.branch)
	if !ok {
		return m, tea.Batch(gitgraph.ReasonBranchNotFound.Post(&m.footer), m.startReread(RereadRefs))
	}
	if refusal, refused := m.switchRefusal(ref); refused {
		return m, refusal.Post(&m.footer)
	}
	now, ok := m.switchTargetNow(ref)
	if !ok || !t.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	if refusal, refused := m.switchReadRefusal(ref.Name, msg); refused {
		return m, refusal.Post(&m.footer)
	}
	t = t.withRead(msg)
	if !m.dirty() && !t.behind.asks() {
		// nothing of the work tree goes along and every commit is carried: there is nothing to ask
		return m.startWrite(m.switchWrite(t))
	}
	return m.openSwitch(t)
}

// switchReadRefusal is what the answer of the read refuses a switch for, in this order: a refusal of the checks, a
// changed file the two commits differ on, a list cut at its cap, and a run that holds the repository now. branch is
// the name the sentences give.
func (m Model) switchReadRefusal(branch string, msg switchReadMsg) (gitgraph.Refusal, bool) {
	if msg.checks.refusal != nil {
		return *msg.checks.refusal, true
	}
	var changed []gitread.StatusFile
	for _, row := range m.changes.Items() {
		if !row.all {
			changed = append(changed, row.File)
		}
	}
	if hit := gitgraph.SwitchOverlap(changed, msg.checks.set.Paths); len(hit) > 0 {
		return gitgraph.SwitchOverwrite(branch, hit, len(hit)), true
	}
	if msg.checks.set.Truncated {
		return gitgraph.SwitchUnchecked(branch), true
	}
	return m.heldElsewhere()
}

// withRead is the target with what the read said: the notices to say before the switch, and the commits a detached
// HEAD would leave behind.
func (t switchTarget) withRead(msg switchReadMsg) switchTarget {
	for _, n := range msg.checks.notices {
		t.notes = append(t.notes, n.Text)
	}
	t.behind = msg.behind
	return t
}

// openSwitch opens the confirmation for a target the view displays: the changes that go along are the status as
// the view holds it, which the target's basis is the digest of.
func (m Model) openSwitch(t switchTarget) (tea.Model, tea.Cmd) {
	t.gen = int(switchGeneration.Add(1))
	if m.dirty() {
		t.carried, t.total = m.changedPaths()
	}
	m.switchConfirm = &switchConfirm{target: t, modal: newSwitchModal(t)}
	return m, nil
}

// The cells the confirmation gives a name: the modal is not wrapped by its component, so each line is kept short
// enough to fit 80 columns with its border and padding (74 cells of text).
const (
	switchBranchCells = 40
	switchModalCells  = 68
)

// newSwitchModal is the confirmation: what goes along and what is left behind, then Switch and Cancel, Cancel
// having the focus. The lines are in the order of what matters most; each is wrapped at the width of the modal.
func newSwitchModal(t switchTarget) *components.ChoiceModal {
	title, label := "Switch to "+cut(components.Printable(t.branch), switchBranchCells)+"?", switchLabel
	if t.tracking() {
		// the title holds the remote branch alone (64 cells at most), the local name is in the wrapped message
		title = "Track " + cut(components.Printable(strings.TrimPrefix(t.track.Upstream, "refs/remotes/")), switchBranchCells) + " and switch to it?"
		label = trackLabel
	} else if t.create {
		title, label = "Create "+cut(components.Printable(t.branch), switchBranchCells)+" and switch to it?", createSwitchLabel
	}
	var lines []string
	if t.tracking() {
		lines = append(lines, "It makes the local branch "+cut(components.Printable(t.branch), switchBranchCells)+" and sets its upstream to that remote branch.")
	}
	if t.total > 0 {
		lines = append(lines,
			"Your local changes go with you: "+gitgraph.FileList(t.carried, t.total),
			"None of them differs between the two branches.")
	}
	lines = append(lines, t.behind.lines(shortHash(t.head.Head))...)
	for _, n := range t.notes {
		lines = append(lines, n+".")
	}
	for i, l := range lines {
		lines[i] = ansi.Wrap(l, switchModalCells, "")
	}
	return components.NewChoiceModal(title, strings.Join(lines, "\n"), label)
}

// closeSwitch drops the confirmation, whichever way it ended.
func (m *Model) closeSwitch() { m.switchConfirm = nil }

// updateSwitchModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updateSwitchModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.switchConfirm.modal, cmd = m.switchConfirm.modal.Update(msg)
	gen := m.switchConfirm.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return switchPickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return switchCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleSwitchCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handleSwitchCancelled(msg switchCancelledMsg) (tea.Model, tea.Cmd) {
	if m.switchConfirm == nil || m.switchConfirm.target.gen != msg.gen {
		return m, nil
	}
	m.closeSwitch()
	return m, nil
}

// handleSwitchPicked is the Switch button. The answer is the one of the open confirmation or it does nothing; the
// availability is read again, the frozen target is compared with what the view displays now, and only then does the
// write start (which checks the repository itself before it runs git).
func (m Model) handleSwitchPicked(msg switchPickedMsg) (tea.Model, tea.Cmd) {
	if m.switchConfirm == nil || m.switchConfirm.target.gen != msg.gen {
		return m, nil
	}
	t := m.switchConfirm.target
	m.closeSwitch()
	if msg.label != switchLabel && msg.label != createSwitchLabel && msg.label != trackLabel {
		return m, nil
	}
	if t.tracking() {
		return m.handleTrackPicked(t)
	}
	if t.create {
		return m.handleCreatePicked(t)
	}
	ref, ok := m.localBranch(t.branch)
	if !ok {
		return m, tea.Batch(gitgraph.ReasonBranchNotFound.Post(&m.footer), m.startReread(RereadRefs))
	}
	if refusal, refused := m.switchRefusal(ref); refused {
		return m, refusal.Post(&m.footer)
	}
	now, ok := m.switchTargetNow(ref)
	if !ok || !t.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	return m.startWrite(m.switchWrite(t))
}

// switchWrite is the Write of the switch, from copies of what was frozen (Rule 110). Everything is read again
// when it ends: the branch, the graph, the status and the stashes all change with HEAD.
func (m Model) switchWrite(t switchTarget) Write {
	reads, branch, tool := m.reads, t.branch, gitgraph.LFSToolOf(m.tools)
	var notes []gitgraph.Refusal // what Run read about the files the switch writes, said with the result
	return Write{
		Op:       keymap.ActSwitchBranch,
		Refs:     []string{"refs/heads/" + branch},
		Touched:  RereadEverything,
		Done:     "Switched to " + gitgraph.Subject(branch),
		Running:  "Switching to " + gitgraph.Subject(branch) + "...",
		Precheck: func(m Model) (gitgraph.Refusal, bool) { return m.switchPrecheck(branch) },
		// the user cannot stop git once it has started (only the time limit does): esc says so instead of asking for a
		// cancellation that cannot come
		Uninterruptible: true,
		Notes:           func() []gitgraph.Refusal { return notes },
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runSwitch(ctx, repo, reads, t, tool, &notes)
		},
	}
}

// switchOpts are the two options that make the command the one the view means; the executor holds the rest.
var switchOpts = []string{"--no-guess", "--no-overwrite-ignore"}

// runSwitch reads the branch and the work tree once more (prepareSwitch) and, when they are what the confirmation
// named, switches (execSwitch): once git has started the user cannot stop it and `esc` says so.
func runSwitch(ctx context.Context, repo string, reads reader, t switchTarget, tool gitgraph.LFSTool, notes *[]gitgraph.Refusal) (gitexec.Result, error) {
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	tip, found, err := reads.branchTip(ctx, repo, t.branch)
	switch {
	case err != nil:
		return gitexec.Result{}, &localStepError{err: err}
	case !found:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonBranchNotFound, reread: RereadRefs}
	case tip != t.tip:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	}
	checks, err := prepareSwitch(ctx, reads, repo, t, tool)
	if err != nil {
		return gitexec.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	*notes = checks.notices
	return execSwitch(ctx, repo, reads, t, checks.set)
}

// prepareSwitch is everything a switch checks before git is asked, in the order of the Run: the unfinished
// operation, what the branches differ on (inspectSwitch), a list cut at its cap and, from a detached HEAD, the commits
// left behind. It starts no switch and changes nothing; the error is a refusalError, or a localStepError for a context
// that ended, never a bare cause. The branch the target names need not exist: for the second half of "Create and
// switch" the target is the commit it will be made at, and no check reads the branch itself.
func prepareSwitch(ctx context.Context, reads reader, repo string, t switchTarget, tool gitgraph.LFSTool) (switchChecks, error) {
	op, err := reads.operation(ctx, repo)
	switch {
	case err != nil && ctx.Err() != nil:
		return switchChecks{}, &localStepError{err: ctx.Err()}
	case err != nil:
		return switchChecks{}, &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
	case op != gitlock.OpNone:
		return switchChecks{}, &refusalError{refusal: gitgraph.OperationInProgress(op), reread: RereadEverything}
	}
	checks, err := inspectSwitch(ctx, reads, repo, t.branch, t.head.Head, t.tip, tool)
	switch {
	case err != nil && ctx.Err() != nil:
		return checks, &localStepError{err: ctx.Err()}
	case err != nil:
		return checks, &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
	case checks.refusal != nil:
		return checks, &refusalError{refusal: *checks.refusal, reread: RereadStatus, cause: checks.cause}
	case checks.set.Truncated:
		return checks, &refusalError{refusal: gitgraph.SwitchUnchecked(t.branch), reread: RereadStatus}
	}
	if t.head.Detached && (!t.create || t.tip != t.head.Head) {
		// what the user was told of the commits on no branch is read again: a reference deleted since, or a commit
		// made since, changes the answer, and a switch the question did not describe does not start. A branch made at
		// the commit HEAD is on carries every commit HEAD has, so nothing is left behind and nothing was asked.
		now, readErr := readLeftBehind(ctx, reads, repo, t.head.Head)
		if err := ctx.Err(); err != nil {
			return checks, &localStepError{err: err}
		}
		switch {
		case now.stillTrue(t.behind):
		case now.state == behindUnknown:
			// the repository did not necessarily change: the read could not be made, which is the check's failure,
			// and the refusal carries no cause the result could log, so the line is left here, in the Cmd
			logLeftBehindFailure(ctx, readErr)
			return checks, &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: readErr}
		default:
			return checks, &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
		}
	}
	return checks, nil
}

// execSwitch starts the one command of a switch and reads how it ended. Once git has started the user cannot stop it:
// the context git runs under is never cancelled (WithoutCancel), since a checkout killed half way leaves the files of
// the other branch in the work tree. Only the time limit (switchTimeout) ends it, and what that leaves is said by
// classifySwitch as an incomplete switch.
func execSwitch(ctx context.Context, repo string, reads reader, t switchTarget, set gitread.ChangedSet) (gitexec.Result, error) {
	res, err := switchRun(context.WithoutCancel(ctx), gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{t.branch}, Timeout: switchTimeout,
	})
	return res, classifySwitch(ctx, repo, reads, t, set, res, err)
}

// maxSwitchText bounds the text of a failure that is read: the lines git says its reason on are the first ones.
const maxSwitchText = 4 << 10

// classifySwitch turns what git said into what the view says, each from lines it reads whole and from their start
// (the texts are English: the executor runs git with LC_ALL=C), and each confirming the value the switch ASKED for.
// A switch git said it finished is a success unless it said it could not do something (classifyExitZero). When git
// refused or failed, a lock is left to the machinery (lockFailure), and a file git said it could not write, when it
// is one of the set the switch was to change, is named by the sentence of its class (failedPaths); what is not one of
// them is the failure of a switch git began: it says where HEAD is now, and git's words are in the log.
func classifySwitch(ctx context.Context, repo string, reads reader, t switchTarget, set gitread.ChangedSet, res gitexec.Result, err error) error {
	if err == nil {
		return classifyExitZero(ctx, repo, reads, t, set, res)
	}
	text := res.Stderr
	var exit *gitexec.ExitError
	if errors.As(err, &exit) {
		text += "\n" + exit.Detail
	}
	text = boundedText(text)
	if _, held := gitlock.InText(ctx, repo, strings.TrimSpace(text)); held {
		return err
	}
	if exit != nil && exit.Signal == "" {
		if paths, ok := overwrittenPaths(text); ok {
			return &refusalError{refusal: gitgraph.SwitchOverwrite(t.branch, paths, max(len(paths), 1)), reread: RereadStatus, cause: err}
		}
		for _, line := range textLines(text) {
			switch {
			case line == "fatal: invalid reference: "+t.branch:
				return &refusalError{refusal: gitgraph.ReasonBranchNotFound, reread: RereadRefs, cause: err}
			case isElsewhere(line, t.branch):
				return &refusalError{refusal: gitgraph.BranchElsewhere(t.branch, gitgraph.ElsewhereUnknown), reread: RereadRefs, cause: err}
			}
		}
	}
	var a afterSwitch
	a.head, a.herr = readHeadAfter(ctx, repo, reads)
	cause := fmt.Errorf("switch: %w", err)
	if named := failedPaths(text, set); len(named) > 0 {
		a.status, a.serr = readStatusAfter(ctx, repo, reads)
		return namedFailure(repo, a, t, set, named, fmt.Errorf("%w: git said: %s", cause, strings.Join(saidLines(text), "; ")))
	}
	return &refusalError{refusal: gitgraph.SwitchIncomplete(a.whereIs()), reread: RereadEverything, failed: true, cause: cause}
}

func textLines(text string) []string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, "\r")
	}
	return lines
}

// The two lines git says a switch would overwrite files with, each followed by the files, one a line, behind a
// tab. The second is also what it says for an ignored file the other branch tracks.
const (
	overwriteModified  = "error: Your local changes to the following files would be overwritten by checkout:"
	overwriteUntracked = "error: The following untracked working tree files would be overwritten by checkout:"
	// the two lines git says when the other branch turns a path into a directory, or removes one, and an
	// untracked file would go with it: nothing was changed either
	loseUntracked    = "error: Updating the following directories would lose untracked files in them:"
	removedUntracked = "error: The following untracked working tree files would be removed by checkout:"
)

// overwrittenPaths reads the files git listed after one of the two lines, and whether the line was there.
func overwrittenPaths(text string) ([]string, bool) {
	var paths []string
	found, listing := false, false
	for _, line := range textLines(text) {
		switch {
		case line == overwriteModified || line == overwriteUntracked || line == loseUntracked || line == removedUntracked:
			found, listing = true, true
		case listing && strings.HasPrefix(line, "\t") && len(line) > 1:
			if len(paths) < gitread.MaxFiles {
				paths = append(paths, line[1:])
			}
		default:
			listing = false
		}
	}
	return paths, found
}

// isElsewhere reads git's refusal of a branch another work tree has checked out ("is already checked out at"
// before git 2.42, "is already used by worktree at" from it), for the branch the switch asked for.
func isElsewhere(line, branch string) bool {
	rest, ok := strings.CutPrefix(line, "fatal: '"+branch+"' is already ")
	if !ok {
		return false
	}
	return strings.HasPrefix(rest, "checked out at '") || strings.HasPrefix(rest, "used by worktree at '")
}

// Render of the confirmation: centered over the body, like every modal of the application.
func (m Model) renderSwitch() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.switchConfirm.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}

// switchChecks is what the Cmd of a switch reads about the two branches: the paths they differ on and, from them,
// the refusal that applies, if any, or the notices the switch carries.
type switchChecks struct {
	set     gitread.ChangedSet
	refusal *gitgraph.Refusal
	// cause is why a refusal was made when the log has something to say about it.
	cause error
	// notices are said with the result, and before it when a confirmation opens.
	notices []gitgraph.Refusal
}

// inspectSwitch reads what differs between the commit HEAD is on and the tip of the branch, and decides what
// the status of the repository cannot say. It runs in a Cmd (the folders it looks at are read here, never in
// Update), both before the confirmation of a tree with changes and right before git for every switch, a clean
// tree included. The first refusal of these ends it, in this order:
//
//   - A submodule the branch replaces (a file, a link, a directory of files, nothing) whose work tree holds files
//     is refused: its files are no part of the status of the repository (the executor reads a status with the
//     content of submodules ignored), so a submodule with a file nobody committed looks as clean as one that has
//     none, and a switch deletes the folder. A submodule that stays one, and an empty folder of one that was
//     never initialized, are let through. The check is conservative: a submodule that is clean and populated is
//     refused too, which costs a switch in a terminal and never a file (proving it clean would take a second
//     repository's status with its own nested submodules, its ignored files and the history of an embedded git
//     directory, and the files of a submodule are never opened from here).
//   - An ignored file of the work tree at a path the branch tracks and the current commit does not is refused
//     (ignoredRefusal): git would replace it without a word if it were not told to refuse, and it is told to.
//   - The filter drivers the branch's attributes put in play (filterGate): Git LFS needs `git-lfs` and may download,
//     another driver of the machine is refused.
//
// A list cut at its cap says nothing of the paths past it: the caller refuses it (after it has looked for a hit in
// what was read, which is a truer thing to say).
func inspectSwitch(ctx context.Context, reads reader, repo, branch, from, to string, tool gitgraph.LFSTool) (switchChecks, error) {
	set, err := reads.changedPaths(ctx, repo, from, to)
	if err != nil {
		return switchChecks{}, err
	}
	c := switchChecks{set: set}
	if r, err := submoduleRefusal(reads, repo, branch, set); err != nil || r != nil {
		c.refusal = r
		return c, err
	}
	if r, err := ignoredRefusal(ctx, reads, repo, branch, set); err != nil || r != nil {
		c.refusal = r
		return c, err
	}
	gate, err := filterGate(ctx, reads, repo, branch, to, set, tool)
	if err != nil {
		return c, err
	}
	if gate.Refused {
		c.refusal = &gate.Refusal
		if gate.Refusal.Code == gitgraph.CodeCheckFailed {
			c.cause = errToolsUnanswered
		}
		return c, nil
	}
	c.notices = gate.Notices
	return c, nil
}

// submoduleRefusal is the refusal of a branch that replaces a submodule whose folder holds files.
func submoduleRefusal(reads reader, repo, branch string, set gitread.ChangedSet) (*gitgraph.Refusal, error) {
	var populated []string
	for _, p := range set.Gitlinks {
		holds, err := reads.holdsFiles(repo, p)
		if err != nil {
			return nil, err
		}
		if holds {
			populated = append(populated, p)
		}
	}
	if len(populated) == 0 {
		return nil, nil
	}
	r := gitgraph.SwitchSubmodule(branch, populated, len(populated))
	return &r, nil
}

// ignoredRefusal is the refusal of a branch that tracks a file where the work tree holds an ignored one. The paths the
// branch adds are compared with the ignored files git lists, directories collapsed to one entry; a collapsed
// directory the branch adds a path under is listed again file by file (a build folder the branch also commits some
// of). A listing cut at its cap, or more such directories than one read may take, is `switch-unchecked`: a cap is
// never an acceptance, after a hit already seen is said. Nothing is read when the branch adds nothing.
func ignoredRefusal(ctx context.Context, reads reader, repo, branch string, set gitread.ChangedSet) (*gitgraph.Refusal, error) {
	if len(set.Added) == 0 {
		return nil, nil
	}
	listed, err := reads.ignoredFiles(ctx, repo, nil)
	if err != nil {
		return nil, err
	}
	hit, descend := gitgraph.IgnoredOverwrite(listed.Paths, set.Added)
	cut := listed.Truncated
	if len(descend) > 0 {
		under, ok := narrowedTo(descend, set.Added)
		if !ok {
			cut = true
		} else {
			inner, err := reads.ignoredFiles(ctx, repo, under)
			if err != nil {
				return nil, err
			}
			more, _ := gitgraph.IgnoredOverwrite(inner.Paths, set.Added)
			hit = append(hit, more...)
			cut = cut || inner.Truncated
		}
	}
	switch {
	case len(hit) > 0:
		r := gitgraph.SwitchIgnored(branch, hit, len(hit))
		return &r, nil
	case cut:
		r := gitgraph.SwitchUnchecked(branch)
		return &r, nil
	}
	return nil, nil
}

// filterGate reads which filter drivers the machine gives a program and, only where there is one (the common case
// is none, which costs one process and ends it), which of them route the files the switch writes, from three places
// that are all read: the attributes of the work tree (git's own reading, which holds the rules the branch does not
// change and an attribute file nobody tracks, on every git from the minimum), of the index alone (a staged attribute
// file the work tree does not hold) and of the target commit (git 2.40, which holds the rules the branch changes). A
// driver that any of them routes a file to counts. A git older than 2.40, or an answer cut at its cap, is passed on
// as not judged: the changes to the attribute files of the branch are then the conservative rule of
// gitgraph.GateTarget. Where the branch changes attribute files and the work tree holds one no commit and no index
// tracks (untrackedAttributes), the reads do not say what git will do (a macro defined in one and used by the other),
// and that is refused by itself.
func filterGate(ctx context.Context, reads reader, repo, branch, to string, set gitread.ChangedSet, tool gitgraph.LFSTool) (gitgraph.FilesGate, error) {
	declared, err := reads.filterDrivers(ctx, repo)
	if err != nil || len(declared) == 0 {
		return gitgraph.FilesGate{}, err
	}
	// the attribute files and the server settings the branch changes, removals included: a file the branch removes
	// stops overriding the rules above it
	f := gitgraph.TargetFacts{Declared: declared, Judged: true,
		AttributesChanged: hasBase(set.Paths, ".gitattributes"), LFSConfigChanged: hasBase(set.Paths, ".lfsconfig")}
	written := writtenPaths(set)
	if len(written) == 0 {
		return gitgraph.GateTarget(branch, f, tool), nil
	}
	if f.AttributesChanged {
		untracked, known, err := untrackedAttributes(ctx, reads, repo, written)
		if err != nil {
			return gitgraph.FilesGate{}, err
		}
		f.UntrackedAttributes = untracked
		f.Judged = known
	}
	for _, read := range []func(context.Context, string, []string) (gitread.TargetFilters, error){reads.worktreeFilters, reads.indexFilters} {
		got, err := read(ctx, repo, written)
		if err != nil {
			return gitgraph.FilesGate{}, err
		}
		f.Routed, f.Judged = mergeNames(f.Routed, got.Drivers), f.Judged && !got.Truncated
	}
	there, err := reads.targetFilters(ctx, repo, to, written)
	if err == nil {
		f.Routed = mergeNames(f.Routed, there.Drivers)
		f.Judged = f.Judged && !there.Truncated
	} else if _, _, older := gitread.NeedsNewerGit(err); older {
		f.Judged = false
	} else {
		return gitgraph.FilesGate{}, err
	}
	return gitgraph.GateTarget(branch, f, tool), nil
}

// untrackedAttributes says an attribute file that the index does not track is in the work tree at the top or in a
// folder of a path the switch writes. known is false when there are more folders than one read takes: nothing was
// asked, and the caller treats the answer as not judged.
func untrackedAttributes(ctx context.Context, reads reader, repo string, written []string) (untracked, known bool, err error) {
	dirs := map[string]bool{".gitattributes": true}
	for _, p := range written {
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				dirs[p[:i+1]+".gitattributes"] = true
			}
		}
	}
	if len(dirs) > gitread.MaxUntrackedAmong {
		return false, false, nil
	}
	paths := make([]string, 0, len(dirs))
	for d := range dirs {
		paths = append(paths, d)
	}
	found, err := reads.untrackedAmong(ctx, repo, paths)
	return len(found) > 0, true, err
}

// mergeNames is the sorted union of two sorted lists of names.
func mergeNames(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

// narrowedTo says what the second listing of the ignored files asks about: the paths the branch adds under the
// collapsed directories, as pathspecs, so that a huge ignored folder (`node_modules`) the branch adds one file in is
// not listed whole; the directories themselves when the paths are too many for a command line and the directories
// are not. ok is false when neither fits. A path that is an ignored file at an ancestor of an added path inside such a
// directory is not asked for: git's own refusal is the net there.
func narrowedTo(dirs, added []string) (under []string, ok bool) {
	for _, a := range added {
		for _, d := range dirs {
			if strings.HasPrefix(a, d) { // d ends in a slash
				under = append(under, a)
				break
			}
		}
	}
	if len(under) <= gitread.MaxIgnoredUnder {
		return under, true
	}
	under = under[:0]
	for _, d := range dirs {
		under = append(under, strings.TrimSuffix(d, "/"))
	}
	return under, len(under) <= gitread.MaxIgnoredUnder
}

// writtenPaths are the paths of the differences the switch writes: every one the target has.
func writtenPaths(set gitread.ChangedSet) []string {
	if len(set.Removed) == 0 {
		return set.Paths
	}
	gone := make(map[string]bool, len(set.Removed))
	for _, p := range set.Removed {
		gone[p] = true
	}
	written := make([]string, 0, len(set.Paths))
	for _, p := range set.Paths {
		if !gone[p] {
			written = append(written, p)
		}
	}
	return written
}

// hasBase says a path of the list is a file named so, at any level.
func hasBase(paths []string, name string) bool {
	for _, p := range paths {
		if p[strings.LastIndexByte(p, '/')+1:] == name {
			return true
		}
	}
	return false
}

// folderHoldsFiles says the folder at a path of the work tree has something in it. A path that is not a folder (or
// is not there) holds nothing a switch could delete beyond what the status already says. Links are not followed.
func folderHoldsFiles(repo, rel string) (bool, error) {
	dir := filepath.Join(repo, filepath.FromSlash(rel))
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case !info.IsDir():
		return false, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	return len(entries) > 0, nil
}
