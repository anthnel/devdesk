package gitview

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"sync/atomic"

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

// `D` on a local branch of the Branches level (GG-29): delete it when it is merged, and never force anything.
//
// The command is `git branch --delete --end-of-options <short name>`: the one option that refuses a branch git
// does not find merged, the name as the only revision (so a branch called `-x` or `README` is deleted by its own
// name), run once through deleteRun. No option that forces, lists, moves or reaches a remote branch exists in the
// executor's list for it and none is spelled here (TestTheBranchDeletionNeverForces).
//
// What decides whether it may start is read, never guessed:
//
//   - the key is greyed, with its reason, on a remote branch or a tag, the current branch, a branch another work tree
//     has, a name git would not take literally, a detached HEAD, an unfinished operation and a platform that has no
//     writes: ONE availability for the header, the key and the check startWrite makes (Rule 130);
//   - pressing it starts ONE numbered Cmd that reads what the branch holds that HEAD does not and how far it is from
//     its upstream (gitread.ReadBranchMerge); its answer is compared with what the view displays and judged by
//     gitgraph.JudgeDelete: a refusal is said in the footer, an accepted deletion opens a confirmation with the
//     commit the branch was on, Cancel focused;
//   - the pick compares the frozen target with the display, the check before the write holds HEAD and the status, and
//     the Run reads the branch and judges once more before it starts git.
//
// Git stays the last net: it refuses a branch it does not find merged, and what it says is read from whole lines.

// deleteRun starts the deletion. It is the executor in production; a test replaces it to count the starts or to make
// git answer with a text no repository can be made to produce on demand.
var deleteRun = gitexec.Run

// deleteGeneration numbers the confirmations of the whole process, and deleteReadSeq the reads that precede them: both
// are moved only in Update, and are the package's and not the model's, for the reason opGen is (the router builds the
// view again on a context switch).
var deleteGeneration, deleteReadSeq atomic.Int64

// deleteLabel is the button that deletes.
const deleteLabel = "Delete"

// noteDeleteUninterruptible is what esc says while the command runs: a reference update killed half way has nothing
// to gain, and the deletion is over in a moment.
const noteDeleteUninterruptible = "Deleting a branch can't be interrupted once started"

// deletedMovedSentence is what a success says when git deleted the branch at another commit than the one the
// confirmation named (it moved between the last read and the command): no commit is claimed and nothing is kept, so
// the key that would make the branch again is not offered at the wrong place. The name is cut so that it fits 80 cells.
func deletedMovedSentence(name string) string {
	return "Deleted " + cut(gitgraph.Subject(name), 30) + " — its tip changed, check the reflog"
}

// deleteOutcome is what Run leaves for Say, Keep and Warned, in the closure they share (Rule 110: Run is a Cmd).
type deleteOutcome struct {
	// warned says git deleted the branch and said something about it.
	warned bool
	// moved says git's own line does not confirm the commit the confirmation named: another one, or no line at all.
	moved bool
}

// deleteBranchCells is the room the title of the confirmation gives the name, and deleteModalCells the width of its
// text, so that it fits 80 columns with its border and padding.
const (
	deleteBranchCells = 40
	deleteModalCells  = 68
)

// deleteTarget is what a deletion is for, frozen when the key is pressed: a list, a cursor or a refresh that changes
// meanwhile cannot change what is deleted.
type deleteTarget struct {
	gen    int
	branch string
	// tip is the commit the branch was on, head what the view displayed of HEAD and the status.
	tip  string
	head Basis
}

// sameAs says the target is the one the view displays now, apart from the number.
func (t deleteTarget) sameAs(o deleteTarget) bool {
	return t.branch == o.branch && t.tip == o.tip && t.head == o.head
}

// deleteConfirm is the open confirmation.
type deleteConfirm struct {
	target deleteTarget
	modal  *components.ChoiceModal
}

// deleteRead is the read a press of D waits for.
type deleteRead struct {
	seq, gen int
	target   deleteTarget
	cancel   context.CancelFunc
}

// deleteReadMsg is the answer of that read.
type deleteReadMsg struct {
	seq, gen int
	repo     string
	merge    gitread.BranchMerge
	err      error
}

// deletePickedMsg and deleteCancelledMsg are the answers of the confirmation, with the number of its opening.
type deletePickedMsg struct {
	gen   int
	label string
}

type deleteCancelledMsg struct{ gen int }

func (deleteReadMsg) gitviewAnswer()      {}
func (deletePickedMsg) gitviewAnswer()    {}
func (deleteCancelledMsg) gitviewAnswer() {}

// noteCheckingDelete is what the footer says while the read of a deletion runs.
func noteCheckingDelete(branch string) string { return "Checking " + gitgraph.Subject(branch) + "..." }

// deletedSentence is what a success says, and what the footer keeps (kept.go): the commit the branch was on, which is
// what the modal said, and not the abbreviation git printed (it depends on the repository), and the key that makes a
// branch there again. The name is cut so that the sentence fits 80 cells.
func deletedSentence(name, tip string) string {
	return "Deleted " + cut(gitgraph.Subject(name), 36) + " (was " + shortHash(tip) + ") — " + keymap.New + " creates it back"
}

// deleteBranchRefusal is the reason a deletion of the branch cannot start, from what the view displays and without a
// process: the one computation the header, the key and the check of startWrite read.
func (m Model) deleteBranchRefusal(ref gitread.Ref) (gitgraph.Refusal, bool) {
	switch {
	case ref.Current:
		return gitgraph.ReasonBranchDeleteCurrent, true
	case ref.Worktree != "":
		return gitgraph.BranchElsewhere(ref.Name, ref.Worktree), true
	case !gitexec.SwitchableBranch(ref.Name):
		return gitgraph.ReasonBranchDeleteNameUnsafe, true
	case m.detached():
		return gitgraph.ReasonHeadDetached, true
	case m.haveState && m.facts.State.Operation != gitlock.OpNone:
		return gitgraph.OperationInProgress(m.facts.State.Operation), true
	}
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	return gitgraph.Refusal{}, false
}

// deleteBranchAvailability is D on a local branch of the Branches level.
func (m Model) deleteBranchAvailability(ref gitread.Ref) shortcut.Availability {
	if r, refused := m.deleteBranchRefusal(ref); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// opensDelete says D on the Branches level is the deletion of a branch: a local one.
func (m Model) opensDelete() bool {
	return m.level == keymap.GitBranches && m.selection().target == keymap.GitLocalBranch
}

// handleDeleteBranch is D on a local branch. It reads nothing itself (Rule 110).
func (m Model) handleDeleteBranch(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if m.deletePre != nil {
		// the read this key started is still running: one at a time, and the footer says what it does
		return m, nil
	}
	if !a.Enabled() {
		return m.refuse(a)
	}
	ref := m.selection().ref
	basis, ok := m.basis()
	if !ok || ref.Commit == "" || m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	return m.startDeleteRead(deleteTarget{branch: ref.Name, tip: ref.Commit, head: basis})
}

// startDeleteRead starts the one read the deletion waits for.
func (m Model) startDeleteRead(t deleteTarget) (tea.Model, tea.Cmd) {
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	seq := int(deleteReadSeq.Add(1))
	m.deletePre = &deleteRead{seq: seq, gen: m.gen, target: t, cancel: cancel}
	reads, repo, gen := m.reads, m.repo, m.gen
	return m, func() tea.Msg {
		got, err := readBranchMerge(ctx, reads, repo, t)
		return deleteReadMsg{seq: seq, gen: gen, repo: repo, merge: got, err: err}
	}
}

// readBranchMerge is what the Cmd and the Run read about the branch; a view with no such read is a check that failed,
// never a branch that is merged.
func readBranchMerge(ctx context.Context, reads reader, repo string, t deleteTarget) (gitread.BranchMerge, error) {
	if reads.branchMerge == nil {
		return gitread.BranchMerge{}, errors.New("no read of the branch")
	}
	return reads.branchMerge(ctx, repo, gitread.BranchMergeRequest{Branch: t.branch, Tip: t.tip, Head: t.head.Head})
}

// dropDeleteRead ends the read of a deletion that runs, if any: its answer, when it comes, is not waited for.
func (m *Model) dropDeleteRead() {
	if m.deletePre != nil {
		m.deletePre.cancel()
		m.deletePre = nil
	}
}

// intoOf is what a count of commits HEAD does not hold is said against: the current branch, or HEAD.
func intoOf(b Basis) string {
	if b.Branch != "" && !b.Detached {
		return b.Branch
	}
	return "HEAD"
}

// deleteFacts is what the decision reads, from the answer of the read.
func deleteFacts(g gitread.BranchMerge, name string, head Basis) gitgraph.DeleteFacts {
	return gitgraph.DeleteFacts{
		Branch: name, Current: g.Current, Worktree: g.Worktree, Into: intoOf(head),
		NotInHead: g.NotInHead, NotInHeadCapped: g.NotInHeadCapped,
		Upstream: g.Upstream, UpstreamRemote: g.UpstreamRemote, Ahead: g.Track.Ahead, Gone: g.Track.Gone,
	}
}

// handleDeleteRead takes the answer of the read: a refusal, or the confirmation. An answer of another read, another
// generation or another repository does nothing.
func (m Model) handleDeleteRead(msg deleteReadMsg) (tea.Model, tea.Cmd) {
	r := m.deletePre
	if r == nil || r.seq != msg.seq || r.gen != msg.gen || msg.gen != m.gen || msg.repo != m.repo {
		return m, nil
	}
	m.dropDeleteRead()
	t := r.target
	switch {
	case errors.Is(msg.err, context.Canceled):
		return m, nil
	case msg.err != nil:
		log.Printf("ERROR [ui/gitgraph] delete: what the branch holds could not be read: %s", gitgraph.Drawable(logText(msg.err)))
		return m, gitgraph.ReasonCheckFailed.Post(&m.footer)
	case !msg.merge.Found:
		return m, tea.Batch(gitgraph.ReasonBranchNotFound.Post(&m.footer), m.startReread(RereadRefs))
	case msg.merge.Tip != t.tip:
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	verdict := gitgraph.JudgeDelete(deleteFacts(msg.merge, t.branch, t.head))
	if verdict.Refusal != nil {
		return m, verdict.Refusal.Post(&m.footer)
	}
	t.gen = int(deleteGeneration.Add(1))
	m.deleteConfirm = &deleteConfirm{target: t, modal: newDeleteModal(t, verdict.Notices)}
	return m, nil
}

// newDeleteModal is the confirmation: the commit the branch was on in the title, what git cannot say about the
// branch (it was never pushed, its upstream is gone) in front, then Delete and Cancel, Cancel having the focus.
func newDeleteModal(t deleteTarget, notices []gitgraph.Refusal) *components.ChoiceModal {
	var lines []string
	for _, n := range notices {
		lines = append(lines, n.Text+".", "")
	}
	lines = append(lines, "Only this local branch is deleted, never forced.")
	for i, l := range lines {
		lines[i] = ansi.Wrap(l, deleteModalCells, "")
	}
	title := "Delete " + cut(components.Printable(t.branch), deleteBranchCells) + " (was " + shortHash(t.tip) + ")?"
	return components.NewChoiceModal(title, strings.Join(lines, "\n"), deleteLabel)
}

// updateDeleteModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updateDeleteModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.deleteConfirm.modal, cmd = m.deleteConfirm.modal.Update(msg)
	gen := m.deleteConfirm.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return deletePickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return deleteCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleDeleteCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handleDeleteCancelled(msg deleteCancelledMsg) (tea.Model, tea.Cmd) {
	if m.deleteConfirm == nil || m.deleteConfirm.target.gen != msg.gen {
		return m, nil
	}
	m.deleteConfirm = nil
	return m, nil
}

// handleDeletePicked is the Delete button. The answer is the one of the open confirmation or it does nothing; the
// availability is read again and the frozen target is compared with what the view displays now (deletePrecheck, which
// startWrite asks), and only then does the write start (which checks the repository itself before it runs git).
func (m Model) handleDeletePicked(msg deletePickedMsg) (tea.Model, tea.Cmd) {
	if m.deleteConfirm == nil || m.deleteConfirm.target.gen != msg.gen {
		return m, nil
	}
	t := m.deleteConfirm.target
	m.deleteConfirm = nil
	if msg.label != deleteLabel {
		return m, nil
	}
	return m.startWrite(m.deleteWrite(t))
}

// deletePrecheck is what startWrite asks before it numbers the operation: the availability the key read, asked again
// by the name the confirmation froze, and the target compared with the display.
func (m Model) deletePrecheck(t deleteTarget) (gitgraph.Refusal, bool) {
	ref, ok := m.localBranch(t.branch)
	if !ok {
		return gitgraph.ReasonBranchNotFound, true
	}
	if r, refused := m.deleteBranchRefusal(ref); refused {
		return r, true
	}
	now := deleteTarget{branch: ref.Name, tip: ref.Commit}
	if b, ok := m.basis(); ok {
		now.head = b
	}
	if !t.sameAs(now) {
		return gitgraph.ReasonRepositoryChanged, true
	}
	return gitgraph.Refusal{}, false
}

// deleteWrite is the Write of the deletion, from copies of what was frozen (Rule 110). Only the references change.
func (m Model) deleteWrite(t deleteTarget) Write {
	reads, branch := m.reads, t.branch
	var out deleteOutcome
	say := func() string {
		if out.moved {
			return deletedMovedSentence(branch)
		}
		return deletedSentence(branch, t.tip)
	}
	return Write{
		Op:                  keymap.ActDeleteBranch,
		Refs:                []string{"refs/heads/" + branch},
		Touched:             RereadRefs,
		Running:             "Deleting " + gitgraph.Subject(branch) + "...",
		Uninterruptible:     true,
		UninterruptibleNote: noteDeleteUninterruptible,
		Precheck:            func(m Model) (gitgraph.Refusal, bool) { return m.deletePrecheck(t) },
		Say:                 say,
		Keep: func() string {
			if out.moved {
				return ""
			}
			return say()
		},
		Warned: func() bool { return out.warned || out.moved },
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runDelete(ctx, repo, reads, t, &out)
		},
	}
}

// runDelete is the deletion of D: deleteOne with the judge of D.
func runDelete(ctx context.Context, repo string, reads reader, t deleteTarget, out *deleteOutcome) (gitexec.Result, error) {
	return deleteOne(ctx, repo, reads, t, out, gitgraph.JudgeDelete)
}

// deleteOne reads the branch once more and, when it is what the confirmation named and the judge lets it go, deletes it.
// The judge is what makes D and the prune differ: D goes on with a notice for a branch never pushed, the prune refuses
// it (gitgraph.JudgePrune). Once git has started the user cannot stop it: the context git runs under is never cancelled.
// out.warned is set when git deleted the branch and said something about it (it holds commits its upstream has and HEAD
// does not), and out.moved when the abbreviation git printed is not the start of the commit the confirmation named.
func deleteOne(ctx context.Context, repo string, reads reader, t deleteTarget, out *deleteOutcome,
	judge func(gitgraph.DeleteFacts) gitgraph.DeleteVerdict) (gitexec.Result, error) {
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	got, err := readBranchMerge(ctx, reads, repo, t)
	switch {
	case err != nil:
		return gitexec.Result{}, checkRefusal(ctx, err)
	case !got.Found:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonBranchNotFound, reread: RereadRefs}
	case got.Tip != t.tip:
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	}
	if v := judge(deleteFacts(got, t.branch, t.head)); v.Refusal != nil {
		return gitexec.Result{}, &refusalError{refusal: *v.Refusal, reread: RereadRefs}
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	res, err := deleteRun(context.WithoutCancel(ctx), gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{t.branch},
	})
	if err != nil {
		return res, classifyDelete(ctx, repo, t.branch, res, err)
	}
	name, short, ok := parseDeleted(res.Stdout)
	switch {
	case !ok || name != t.branch:
		log.Printf("WARN [ui/gitgraph] delete: git's answer is not the line that was measured")
		out.moved = true
	case !strings.HasPrefix(t.tip, short):
		log.Printf("WARN [ui/gitgraph] delete: git deleted the branch at %s, the confirmation named %s", short, shortHash(t.tip))
		out.moved = true
	}
	out.warned = hasWarning(res.Stderr)
	return res, nil
}

// hasWarning says git warned on its standard error: a line that starts with `warning:`.
func hasWarning(stderr string) bool {
	for _, line := range textLines(stderr) {
		if strings.HasPrefix(line, "warning:") {
			return true
		}
	}
	return false
}

// deletedLine is the one line git prints for a success, as measured: the branch and the abbreviation of the commit.
var deletedLine = regexp.MustCompile(`(?m)^Deleted branch (.+) \(was ([0-9a-f]+)\)\.$`)

// parseDeleted reads that line, whole, among the others git printed.
func parseDeleted(stdout string) (branch, short string, ok bool) {
	m := deletedLine.FindStringSubmatch(stdout)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// classifyDelete turns what git said into what the view says, each from lines it reads whole (the texts are English:
// the executor runs git with LC_ALL=C, and the dated table is measured_delete_test.go) and each confirming the branch
// the deletion ASKED for. A lock is left to the machinery (lockFailure). Anything else, a signal, the time limit, a
// line that names another branch or one nobody measured, is a deletion that did not complete: git's words are in the
// log and nowhere else.
func classifyDelete(ctx context.Context, repo, branch string, res gitexec.Result, err error) error {
	fail := func(r gitgraph.Refusal) error {
		return &refusalError{refusal: r, reread: RereadRefs, failed: true, cause: err}
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var exit *gitexec.ExitError
	if !errors.As(err, &exit) || exit.Signal != "" {
		return fail(gitgraph.BranchNotDeleted(branch))
	}
	text := boundedText(res.Stderr + "\n" + exit.Detail)
	if _, held := gitlock.InText(ctx, repo, strings.TrimSpace(text)); held {
		return err
	}
	elsewhere := "error: cannot delete branch '" + branch + "' used by worktree at '"
	for _, line := range textLines(text) {
		switch {
		case line == "error: the branch '"+branch+"' is not fully merged":
			return fail(gitgraph.BranchDeleteUnmerged(branch))
		case line == "error: branch '"+branch+"' not found":
			return fail(gitgraph.ReasonBranchNotFound)
		case strings.HasPrefix(line, elsewhere) && strings.HasSuffix(line, "'"):
			return fail(gitgraph.BranchElsewhere(branch, strings.TrimSuffix(strings.TrimPrefix(line, elsewhere), "'")))
		}
	}
	return fail(gitgraph.BranchNotDeleted(branch))
}

// renderDelete is the confirmation, centered in the viewport.
func (m Model) renderDelete() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.deleteConfirm.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
