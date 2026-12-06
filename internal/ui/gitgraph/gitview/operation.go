package gitview

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// A write of the view (DEVDESK-909, GG-9) is one Cmd that starts git through the executor and
// answers with one message, GitOpResultMsg, which Update turns into the footer and a read of what
// changed. The view holds one operation at a time (operation), numbered by a generation of its
// own: a result that arrives after the operation was cancelled, or after another began, carries a
// number that is not the current one and is dropped (Rule 110), so a late answer never says "Done"
// for what the user stopped.
//
// No action of the key table starts one yet: each story that delivers a write begins it with
// beginOperation, builds its message with OpDone, OpRefused, OpFailed or ResultOf, and adds its row
// to the table "what runs, action by action" of docs/architecture/git-graph.md.

// Outcome is how a write ended.
type Outcome uint8

const (
	// OutcomeDone: the write was made.
	OutcomeDone Outcome = iota + 1
	// OutcomeRefused: nothing was started, for a reason of the registry (the audit of the
	// configuration, a state the repository is in, an index lock): the repository is as it was.
	OutcomeRefused
	// OutcomeFailed: git ran and failed, or could not be run. The repository may have changed,
	// so what the write touches is read again.
	OutcomeFailed
	// OutcomeCancelled: the operation was ended before it finished, by esc or by leaving the view.
	OutcomeCancelled
)

func (o Outcome) String() string {
	switch o {
	case OutcomeDone:
		return "done"
	case OutcomeRefused:
		return "refused"
	case OutcomeFailed:
		return "failed"
	case OutcomeCancelled:
		return "cancelled"
	}
	return "unknown"
}

// Reads is what a write leaves the view to read again, as a set.
type Reads uint8

const (
	// RereadHead is where HEAD is.
	RereadHead Reads = 1 << iota
	// RereadStatus is the files of the Changes level.
	RereadStatus
	// RereadRefs is the branches, the remote branches and the tags.
	RereadRefs
	// RereadCommits is the first page of the Graph level.
	RereadCommits
	// RereadStashes is the stash list.
	RereadStashes
)

// RereadEverything is every read of the view: what a write that cannot say what it touched asks.
const RereadEverything = RereadHead | RereadStatus | RereadRefs | RereadCommits | RereadStashes

// Snapshot is what the view needs to know of a finished write to keep its tables true: the reads
// to start again. It is deliberately small: the stories of the actions add to it what they need
// (the name of the branch the cursor should land on, the hash of the commit just made), and the
// zero value says nothing changed. A write that ended with a failure may have changed anything,
// so its constructor asks for everything it touches; a refusal and a cancellation before the
// start change nothing.
type Snapshot struct {
	Reread Reads
}

// MaxOutput is the most bytes of what a command printed that a result carries. A hook that
// writes without end cannot make a message of any size: the executor already caps the standard
// output (Spec.MaxOut) and keeps 64 KiB of the standard error, and the result is capped again.
const MaxOutput = 64 << 10

// maxDetailCells bounds the sentence of a result in the footer.
const maxDetailCells = 120

// GitOpResultMsg is the end of a write of the view.
//
// Detail is one fixed sentence, written by the code that built the message, never a fragment of
// what git printed: the footer shows it, and the words of git are kept in LogText for the log
// alone. Output is what the command printed, capped, for a story that shows it (the output of a
// commit's hooks); it is raw text from a repository and goes through components.Printable before
// it is drawn. Refusal is a reason of the registry (gitgraph), set for OutcomeRefused only.
type GitOpResultMsg struct {
	// Gen is the number beginOperation gave the operation: a result whose number is not the
	// current one is dropped.
	Gen  int
	Repo string
	Op   keymap.GitAction

	Outcome Outcome
	Refusal gitgraph.Refusal
	Detail  string
	Output  string

	Snapshot Snapshot

	// cause is the error behind a failure, for the log.
	cause error
}

func (GitOpResultMsg) gitviewAnswer() {}

// LogText is what the log says of the result: the operation, how it ended and, for a failure,
// the cause with git's own words, credentials masked. It is never shown.
func (m GitOpResultMsg) LogText() string {
	text := string(m.Op) + " " + m.Outcome.String()
	if m.cause != nil {
		text += ": " + gitgraph.Drawable(logText(m.cause))
	}
	return text
}

// CapOutput cuts a command's output to MaxOutput bytes at a character boundary and says so on a
// last line, so a reader of the output knows it is not whole.
func CapOutput(s string) string {
	if len(s) <= MaxOutput {
		return s
	}
	cut := MaxOutput
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n[output cut]"
}

// OpDone is the result of a write that was made. detail is the sentence of the footer.
func OpDone(gen int, repo string, op keymap.GitAction, detail, output string, snap Snapshot) GitOpResultMsg {
	return GitOpResultMsg{Gen: gen, Repo: repo, Op: op, Outcome: OutcomeDone, Detail: detail, Output: CapOutput(output), Snapshot: snap}
}

// OpRefused is the result of a write that was refused before it started, for a reason of the
// registry.
func OpRefused(gen int, repo string, op keymap.GitAction, r gitgraph.Refusal) GitOpResultMsg {
	return GitOpResultMsg{Gen: gen, Repo: repo, Op: op, Outcome: OutcomeRefused, Refusal: r}
}

// ResultOf turns what the executor answered into the message: a nil error is done, a cancelled
// context is cancelled, any other error is a failure with the fixed sentence FailureDetail
// gives, the command's output kept for a story that shows it, and everything the write touches
// to be read again, since a command that failed may have changed some of it. done is the
// sentence of a success.
func ResultOf(gen int, repo string, op keymap.GitAction, res gitexec.Result, err error, done string, touched Reads) GitOpResultMsg {
	out := CapOutput(joinOutput(res))
	switch {
	case err == nil:
		return GitOpResultMsg{Gen: gen, Repo: repo, Op: op, Outcome: OutcomeDone, Detail: done, Output: out,
			Snapshot: Snapshot{Reread: touched}}
	case errors.Is(err, context.Canceled) && !errors.Is(err, gitexec.ErrTimeout):
		return GitOpResultMsg{Gen: gen, Repo: repo, Op: op, Outcome: OutcomeCancelled, Detail: DetailCancelled, Output: out,
			Snapshot: Snapshot{Reread: touched}, cause: err}
	}
	return GitOpResultMsg{Gen: gen, Repo: repo, Op: op, Outcome: OutcomeFailed, Detail: FailureDetail(err), Output: out,
		Snapshot: Snapshot{Reread: touched}, cause: err}
}

func joinOutput(res gitexec.Result) string {
	switch {
	case res.Stdout == "":
		return res.Stderr
	case res.Stderr == "":
		return res.Stdout
	}
	return res.Stdout + "\n" + res.Stderr
}

// The fixed sentences of a result that is not a success. None holds a word of git or of the
// repository: what git said is in the log.
const (
	DetailCancelled   = "Cancelled"
	detailTimeout     = "Git did not finish in time — check logs"
	detailTooMuch     = "Git printed more than allowed — check logs"
	detailSignal      = "Git was ended by a signal — check logs"
	detailGitFailed   = "Git failed — check logs"
	detailNotStarted  = "Git could not be started — check logs"
	detailRefusedSpec = "DevDesk refused to run this command — check logs"
)

// FailureDetail is the sentence of the footer for a write that failed: one per class of failure
// the executor reports, none a fragment of git's output.
func FailureDetail(err error) string {
	var exit *gitexec.ExitError
	switch {
	case errors.Is(err, gitexec.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return detailTimeout
	case errors.Is(err, gitexec.ErrOutputTooLarge):
		return detailTooMuch
	case errors.As(err, &exit) && exit.Signal != "":
		return detailSignal
	case errors.As(err, &exit):
		return detailGitFailed
	case errors.Is(err, gitexec.ErrInvalidSpec), errors.Is(err, gitexec.ErrWrongRepository):
		return detailRefusedSpec
	}
	return detailNotStarted
}

// opGen numbers the operations of the whole process. It is moved only in Update (beginOperation)
// and it is the package's rather than the model's, for the reason readGen is: the router builds
// the view again on a context switch, and a counter restarted at 0 could take a late result of
// the old view for one of the new.
var opGen atomic.Int64

// operation is the write that runs, if one does. gen is 0 when none does.
type operation struct {
	gen    int
	op     keymap.GitAction
	cancel context.CancelFunc
}

func (o operation) running() bool { return o.gen != 0 }

// Running reports whether a write of the view is under way.
func (m Model) Running() bool { return m.op.running() }

// Output is what the last write printed, drawable, for a story that shows it.
func (m Model) Output() string { return m.opOutput }

// beginOperation starts the bookkeeping of a write: it refuses (ok false) while another runs, else
// numbers the operation and returns the number and the context its command runs with, which ends
// when the operation is cancelled or the view is left. It is called from Update only (Rule 110);
// the Cmd that runs git gets the number and the context as values.
func (m *Model) beginOperation(op keymap.GitAction) (gen int, ctx context.Context, ok bool) {
	if m.op.running() {
		return 0, nil, false
	}
	// the context of the operation is its own, not the reads': a read of the view started while
	// it runs (the entry of the view, a ctrl+r the availability lets through) must not end it
	ctx, cancel := context.WithCancel(context.Background())
	gen = int(opGen.Add(1))
	m.op = operation{gen: gen, op: op, cancel: cancel}
	m.opOutput = ""
	return gen, ctx, true
}

// cancelOperation ends the write that runs: the processes of its command end with its context and
// the number moves on, so the result it answers with is dropped. It says so in the footer. What
// the write may have touched is not read again here, since the result that is dropped was the only
// thing that knew: the tables are as they were until the user reads again (ctrl+r).
func (m *Model) cancelOperation() tea.Cmd {
	if !m.op.running() {
		return nil
	}
	op := m.op
	op.cancel()
	m.op = operation{}
	log.Printf("INFO [ui/gitgraph] %s cancelled", op.op)
	return m.footer.Info(DetailCancelled)
}

// handleOpResult takes the end of a write. A result of another operation, of another repository or
// of one that was cancelled is dropped. Otherwise the footer says how it ended, through the one
// footer component, and what the write touched is read again.
func (m Model) handleOpResult(msg GitOpResultMsg) (tea.Model, tea.Cmd) {
	if msg.Gen == 0 || msg.Gen != m.op.gen || msg.Repo != m.repo {
		return m, nil
	}
	m.op.cancel()
	m.op = operation{}
	m.opOutput = components.Printable(CapOutput(msg.Output))
	if msg.cause != nil || msg.Outcome == OutcomeFailed {
		log.Printf("ERROR [ui/gitgraph] %s", msg.LogText())
	}
	footer := m.postResult(msg)
	var read tea.Cmd
	if msg.Outcome != OutcomeRefused {
		read = m.startReread(msg.Snapshot.Reread)
	}
	return m, tea.Batch(footer, read)
}

// postResult says how a write ended: Info for a success and a cancellation, the registry's own
// level for a refusal, Error for a failure. The sentence is the message's own Detail, made
// drawable and bounded, or the registry's sentence for a refusal; a refusal that is not one of the
// registry's is a failure to explain itself and says so.
func (m *Model) postResult(msg GitOpResultMsg) tea.Cmd {
	switch msg.Outcome {
	case OutcomeDone:
		return m.footer.Info(resultText(msg.Detail, "Done"))
	case OutcomeCancelled:
		return m.footer.Info(resultText(msg.Detail, DetailCancelled))
	case OutcomeRefused:
		if r, ok := msg.Refusal.Checked(); ok {
			return r.Post(&m.footer)
		}
		log.Printf("ERROR [ui/gitgraph] %s refused for a reason the registry does not hold", msg.Op)
		return m.footer.Warn("Not done — check logs")
	}
	return m.footer.Error(resultText(msg.Detail, detailGitFailed))
}

func resultText(detail, fallback string) string {
	text := cut(gitgraph.Drawable(strings.TrimSpace(detail)), maxDetailCells)
	if text == "" {
		return fallback
	}
	return text
}

// startReread begins a generation of reads for what a write touched, and only that: the other
// tables keep what they hold, and the number moves, so the answers of a read that was under way
// (which began before the write) are dropped. Nothing is read for the zero set, for a view that
// has not finished opening, or for a bare repository's status.
func (m *Model) startReread(reads Reads) tea.Cmd {
	if reads == 0 || !m.haveState || m.repo == "" {
		return nil
	}
	m.cancelReads()
	m.gen = nextGen()
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.pending = 0
	m.endSlowStatus()
	var cmds []tea.Cmd
	if reads&RereadHead != 0 {
		m.pending |= partHead
		cmds = append(cmds, readHeadCmd(m.ctx, m.gen, m.repo, m.reads))
	}
	if reads&RereadCommits != 0 {
		m.pending |= partCommits
		m.paging.reset()
		cmds = append(cmds, readCommitsCmd(m.ctx, m.gen, m.repo, m.reads))
	}
	if reads&RereadRefs != 0 {
		m.pending |= partRefs
		cmds = append(cmds, readRefsCmd(m.ctx, m.gen, m.repo, m.reads))
	}
	if reads&RereadStashes != 0 {
		m.pending |= partStashes
		cmds = append(cmds, readStashesCmd(m.ctx, m.gen, m.repo, m.reads))
	}
	if reads&RereadStatus != 0 && !m.facts.State.Bare {
		cmds = append(cmds, m.startStatus())
	}
	return tea.Batch(cmds...)
}
