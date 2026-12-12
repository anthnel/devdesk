package gitview

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The commit of the view (GG-32, D242): `N` at the Changes level commits what is staged with a one-line message. The
// press reads the identity and the signing once (commit_form.go), the field takes the message, a detached HEAD asks
// first, and the write is ONE `commit` of the Commit profile whose message goes to git by a file the executor makes
// (gitexec.Spec.Message): never in an option, on the standard input or in the environment. What the command may be is
// the executor's closed shape; this file builds it from literals and names nothing else of git's options.
//
// A commit runs every hook of the repository (the profile does not turn them off), so until GG-33a says which ones run
// and what they did, a repository that has one is refused (gitgraph.CommitHooksRefusal), and so is one that signs
// (GG-34): the refusal is the one availability of the key, read by the header, the key and the check before the write.

// commitLabel is the button that commits after the question of a detached HEAD; Cancel has the focus and no letter
// answers.
const commitLabel = "Commit"

// commitTimeout bounds the command: a commit with no hook and no signature ends in milliseconds, so a minute is never
// reached in practice, and when it is the group of processes is stopped.
const commitTimeout = time.Minute

// noteCommitUninterruptible is what esc says while the command runs: a commit killed half way can leave a lock behind.
const noteCommitUninterruptible = "A commit can't be interrupted once started"

// commitRun is the one start of git by a commit: a test counts it, keeps its Spec or makes git answer a text no
// repository produces on demand.
var commitRun = gitexec.Run

// commitGeneration numbers the questions of a detached HEAD of the whole process. It is moved only in Update, and it is
// the package's and not the model's, for the reason pushGeneration is: the router builds the view again on a context
// switch.
var commitGeneration atomic.Int64

// commitPickedMsg and commitCancelledMsg are the answers of the question of a detached HEAD, with the number of its
// opening: one that does not carry the number of the open question does nothing.
type commitPickedMsg struct {
	gen   int
	label string
}

type commitCancelledMsg struct{ gen int }

func (commitPickedMsg) gitviewAnswer()    {}
func (commitCancelledMsg) gitviewAnswer() {}

// commitTarget is what the question of a detached HEAD names, frozen when it opens: the cleaned message and where the
// commit goes.
type commitTarget struct {
	gen     int
	message string
	place   gitgraph.CommitPlace
	// head is the commit HEAD was on when the question opened: a pick compares it with the display.
	head string
}

// sameAs says the target is the one the view displays now: HEAD still detached on the same commit.
func (t commitTarget) sameAs(o commitTarget) bool {
	return t.head == o.head && t.place.Detached == o.place.Detached && t.place.Unborn == o.place.Unborn && t.place.Branch == o.place.Branch
}

// commitConfirm is the open question.
type commitConfirm struct {
	target commitTarget
	modal  *components.ChoiceModal
}

// abbrev7 is the abbreviation of a commit the footer says: seven digits, which is what the user decided (Q9). A hash
// gitread returns is hexadecimal, so a cut by bytes is a cut by characters.
func abbrev7(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// commitPlace is where a commit would go, from what the view displays: HEAD, and how many files are staged and how many
// changes would stay as they are.
func (m Model) commitPlace() gitgraph.CommitPlace {
	staged, unstaged := 0, 0
	for _, r := range m.changes.Items() {
		switch {
		case r.all:
		case r.Area == areaStaged:
			staged++
		case r.Area == areaUnstaged || r.Area == areaUntracked:
			unstaged++
		}
	}
	h := m.facts.Head
	return gitgraph.CommitPlace{
		Branch: h.Branch, Short: abbrev7(h.Commit), Detached: h.Detached, Unborn: h.Unborn,
		Staged: staged, Unstaged: unstaged, More: m.statusUnchecked(),
	}
}

// commitFacts copies what the decision to grey the key reads from what the view holds.
func (m Model) commitFacts() gitgraph.CommitFacts {
	f := gitgraph.CommitFacts{
		Bare:        m.bare(),
		StatusWhole: m.statusInfo.Read && !m.statusUnchecked(),
		Config:      m.commitKnown,
	}
	if m.haveState {
		f.Operation, f.Hooks = m.facts.State.Operation, m.facts.State.CommitHooks
	}
	f.Unmerged, f.UnmergedTotal = m.conflictedPaths()
	f.Staged = m.commitPlace().Staged
	return f
}

// commitRefusal is why N does nothing at the Changes level, and false when it acts: the platform first (a write is
// greyed outside Linux and WSL2, D211), then what gitgraph.CommitRefusal says of the repository. It is the ONE reading of
// the header, the key and the check startWrite makes (Rule 130).
func (m Model) commitRefusal() (gitgraph.Refusal, bool) {
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	return gitgraph.CommitRefusal(m.commitFacts())
}

// commitAvailability is N at the Changes level.
func (m Model) commitAvailability() shortcut.Availability {
	if r, refused := m.commitRefusal(); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// commitPrecheck is what startWrite asks before it numbers the operation: the reading the header and the key make, read
// again, so a write asked for by another path than the key meets the same refusals.
func commitPrecheck(m Model) (gitgraph.Refusal, bool) { return m.commitRefusal() }

// newCommitModal is the question of a detached HEAD, Cancel having the focus.
func newCommitModal() *components.ChoiceModal {
	return components.NewChoiceModal(gitgraph.DetachedCommitTitle,
		gitgraph.DetachedCommitQuestion+"\n\n"+gitgraph.DetachedCommitHint, commitLabel)
}

// closeCommitAsk drops the question, whichever way it ended.
func (m *Model) closeCommitAsk() { m.commitAsk = nil }

// updateCommitModal hands a key to the question and tags its answer with the number of its opening.
func (m Model) updateCommitModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.commitAsk.modal, cmd = m.commitAsk.modal.Update(msg)
	gen := m.commitAsk.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return commitPickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return commitCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleCommitCancelled closes the question of that opening and does nothing else: the message stays the draft.
func (m Model) handleCommitCancelled(msg commitCancelledMsg) (tea.Model, tea.Cmd) {
	if m.commitAsk == nil || m.commitAsk.target.gen != msg.gen {
		return m, nil
	}
	m.closeCommitAsk()
	return m, nil
}

// handleCommitPicked is the Commit button of the question. The answer is the one of the open question or it does
// nothing; what the view displays is compared with what the user was shown before the write starts.
func (m Model) handleCommitPicked(msg commitPickedMsg) (tea.Model, tea.Cmd) {
	if m.commitAsk == nil || m.commitAsk.target.gen != msg.gen {
		return m, nil
	}
	target := m.commitAsk.target
	m.closeCommitAsk()
	if msg.label != commitLabel {
		return m, nil
	}
	if now := m.commitTargetNow(target.message); !target.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	return m.startCommit(target)
}

// commitTargetNow is what a commit would be from what the view displays.
func (m Model) commitTargetNow(message string) commitTarget {
	return commitTarget{message: message, place: m.commitPlace(), head: m.facts.Head.Commit}
}

// openCommitQuestion asks about a detached HEAD after enter, with the message already typed (Q13). The form gives way
// to the question and its text is the draft, so a Cancel comes back to a view that still has it.
func (m Model) openCommitQuestion(t commitTarget, raw string) (tea.Model, tea.Cmd) {
	m.commitDraft = raw
	m.closeCommitForm()
	t.gen = int(commitGeneration.Add(1))
	m.commitAsk = &commitConfirm{target: t, modal: newCommitModal()}
	return m, nil
}

// startCommit starts the write. The form closes once the write has started and keeps the typed text as the draft until
// a commit is made; a write that was not started (a refusal says why) leaves the form open when it still is.
func (m Model) startCommit(t commitTarget) (tea.Model, tea.Cmd) {
	m.stageCursor = &stageCursor{kind: cursorTop}
	next, cmd := m.startStageWrite(m.commitWrite(t))
	nm := next.(Model)
	if nm.op.running() {
		if nm.commitForm != nil {
			nm.commitDraft = nm.commitForm.input.Value()
		}
		nm.closeCommitForm()
	}
	return nm, cmd
}

// settleCommitDraft forgets the draft once the commit it was for was made.
func (m *Model) settleCommitDraft(msg GitOpResultMsg) {
	if msg.Op == keymap.ActCommit && msg.Outcome == OutcomeDone {
		m.commitDraft = ""
	}
}

// commitOutcome is what a commit that ran says, read by Say after Run, in the closure of one Write.
type commitOutcome struct{ sentence string }

// commitWrite is the Write of a commit, from copies of what the target names (Rule 110).
func (m Model) commitWrite(t commitTarget) Write {
	reads, place := m.reads, t.place
	out := &commitOutcome{sentence: gitgraph.Committed("", place)}
	var refs []string
	if !place.Detached && m.facts.Head.Full != "" {
		refs = []string{m.facts.Head.Full}
	}
	return Write{
		Op:                  keymap.ActCommit,
		Refs:                refs,
		Touched:             RereadEverything,
		Running:             "Committing...",
		Precheck:            commitPrecheck,
		Uninterruptible:     true,
		UninterruptibleNote: noteCommitUninterruptible,
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runCommit(ctx, repo, reads, t.message, place, out)
		},
		Say: func() string { return out.sentence },
	}
}

// runCommit is the Run of a commit: the identity, the signing and the hooks are read again right before git (what the
// press read may be out of date), and then ONE command. Once git has started the commit is not stopped (a signal in the
// middle of its writes can leave a lock), so it runs under a context that ends with its own time limit alone. It
// touches nothing of the model (it runs in a Cmd, Rule 110).
func runCommit(ctx context.Context, repo string, r reader, message string, place gitgraph.CommitPlace, out *commitOutcome) (gitexec.Result, error) {
	cfg, err := r.readCommitConfig(ctx, repo)
	if err != nil {
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
	}
	hooks, err := r.readCommitHooks(ctx, repo)
	if err != nil {
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
	}
	if r.operation != nil {
		op, err := r.operation(ctx, repo)
		switch {
		case err != nil:
			return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
		case op != gitlock.OpNone:
			return gitexec.Result{}, &refusalError{refusal: gitgraph.OperationInProgress(op), reread: RereadEverything}
		}
	}
	if refusal, refused := gitgraph.CommitRefusal(gitgraph.CommitFacts{Config: &cfg, Hooks: hooks}); refused {
		return gitexec.Result{}, &refusalError{refusal: refusal, reread: RereadEverything}
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, err
	}
	res, err := commitRun(context.WithoutCancel(ctx), gitexec.Spec{
		Repo: repo, Profile: gitexec.Commit, Sub: "commit", Opts: []string{"--quiet"}, Message: message, Timeout: commitTimeout,
	})
	if err != nil {
		return res, classifyCommit(res, err)
	}
	out.sentence = commitSentence(ctx, repo, r, place)
	return res, nil
}

// commitSentence is the line of the footer for a commit that was made: the short hash of the new commit, read from HEAD,
// and where it went. A HEAD that cannot be read leaves the hash out and says so in the log.
func commitSentence(ctx context.Context, repo string, r reader, place gitgraph.CommitPlace) string {
	head, err := r.head(ctx, repo)
	if err != nil || head.Commit == "" {
		log.Printf("WARN [ui/gitgraph] commit: the new commit could not be read: %s", gitgraph.Drawable(logText(err)))
		return strings.Join(strings.Fields(gitgraph.Committed("", place)), " ")
	}
	return gitgraph.Committed(abbrev7(head.Commit), place)
}

// What git says when a commit does not happen, as whole lines (the dated table is measured_commit_test.go, git 2.47.3,
// LC_ALL=C: the executor runs git so). A line that only contains one of these is not one.
var (
	commitLockLine     = regexp.MustCompile(`^(?:fatal|error): (?:cannot lock ref '[^']*': )?Unable to create '.+\.lock': File exists\.$`)
	commitIdentityLine = regexp.MustCompile(`^(?:Author|Committer) identity unknown$|^fatal: no (?:name|email) was given and auto-detection is disabled$|^fatal: empty ident name \(for <.*>\) not allowed$`)
	commitNothingLine  = regexp.MustCompile(`^nothing added to commit but untracked files present \(use "git add" to track\)$|^no changes added to commit \(use "git add" and/or "git commit -a"\)$|^nothing to commit, working tree clean$`)
	commitUnmergedLine = regexp.MustCompile(`^error: Committing is not possible because you have unmerged files\.$`)
)

// commitFailure is the cause a failed commit keeps for the log: the executor's error and what git printed.
type commitFailure struct {
	err  error
	said string
}

func (e *commitFailure) Error() string {
	if e.said == "" {
		return e.err.Error()
	}
	return e.err.Error() + ": " + e.said
}

func (e *commitFailure) Unwrap() error { return e.err }

// classifyCommit turns what git said into what the view says, each from lines it reads whole, on both outputs (the text
// of a refusal to commit is on the standard OUTPUT). A lock, a cancellation, the time limit and a signal are returned as
// they came: the machinery reads the lock (lockFailure) and the executor's own sentences say the rest. A refusal git made
// with nothing changed is a refusal of the registry; anything else is the generic sentence of the commit, git's words
// being kept for the log alone.
func classifyCommit(res gitexec.Result, err error) error {
	var exit *gitexec.ExitError
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, gitexec.ErrTimeout) || !errors.As(err, &exit) || exit.Signal != "" {
		return err
	}
	said := boundedText(res.Stdout + "\n" + res.Stderr + "\n" + exit.Detail)
	lines := textLines(said)
	for _, line := range lines {
		if commitLockLine.MatchString(strings.TrimSpace(line)) {
			return err
		}
	}
	refused := func(r gitgraph.Refusal, reread Reads) error {
		return &refusalError{refusal: r, reread: reread, cause: err}
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		switch {
		case commitNothingLine.MatchString(line):
			return refused(gitgraph.ReasonNothingStaged, RereadStatus)
		case commitIdentityLine.MatchString(line):
			return refused(gitgraph.ReasonIdentityUnset, 0)
		case commitUnmergedLine.MatchString(line):
			return refused(gitgraph.ReasonCommitUnmerged, RereadStatus)
		}
	}
	return &refusalError{refusal: gitgraph.ReasonCommitNotMade, reread: RereadEverything, failed: true,
		cause: &commitFailure{err: err, said: oneLine(boundedText(res.Stderr))}}
}

// oneLine is a text on one line for the log, the line breaks being " | ".
func oneLine(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(strings.TrimSpace(text), "\n", " | ")), " ")
}

// renderCommitAsk is the question of a detached HEAD, centered in the viewport.
func (m Model) renderCommitAsk() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.commitAsk.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
