package gitview

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/logredact"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// A write of the view (DEVDESK-909, GG-9) is one Cmd that starts git through the executor and
// answers with one message, GitOpResultMsg, which Update turns into the footer and a read of what
// changed. The view holds one operation at a time (operation), numbered by a generation of its
// own. esc does not end the operation: it asks it to stop (the operation is "stopping", the footer
// says so) and keeps its number, so the result that carries it is the one that ends it, frees the
// place for the next write (no second write while the first is dying: index.lock) and reads again
// what the write touched. A result with another number, or one that arrives when no operation holds
// its number (it ended, or another began), is dropped (Rule 110). A result that comes back from a
// cancellation is never said as a plain success: "Done before the cancellation arrived", or
// "Cancelled". The same model as the cluster operations.
//
// F starts one (fetch.go) and no other action does yet: each story that delivers a write starts it with
// startWrite (write.go), which numbers it, checks the repository again right before it (recheck.go),
// registers it as a run of the jobs registry so that `ws` and a second write see it (GG-11), and
// ends it with the message below; the story gives it the command to run and adds its row to the
// table "what runs, action by action" of docs/architecture/git-graph.md.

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
// It reads the kind of the repository and its work trees too, as ctrl+r does (startRead), not only
// the five reads above.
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

// MaxOutput is the most bytes of what a command printed that a result carries (head and tail
// together). A hook that writes without end cannot make a message of any size: the executor
// already caps the standard output (Spec.MaxOut) and keeps 64 KiB of the standard error, and the
// result is capped again.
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

	// Notices are reasons of the registry the footer says with the sentence of a write that was made:
	// the action may have downloaded LFS files, the submodules were left alone (files.go).
	Notices []gitgraph.Refusal

	// LFS is how the repository uses Git LFS when the check before the write read it (the actions that
	// convert files and a push): the view keeps it to grey Z (lfs.go). Nil when nothing was read.
	LFS *gitread.LFSUse

	// cause is the error behind a failure, for the log.
	cause error

	// left is the state a switch git cut short left (switch_state.go): the view keeps it and says it on a line of
	// the footer of its own, recounted by every reading, while it is true.
	left *switchLeft

	// ran says the command of the write was started and ended on its own: false for a result that comes from the
	// check before it, and for one where git met a lock before it changed anything (lockFailure), which says nothing
	// of the state an earlier write left.
	ran bool

	// switched says the commands of the write ended with a switch that ran (Write.Switched): a creation of a branch
	// that went on to switch leaves the state a switch leaves, which takeSwitchLeft reads (GG-28).
	switched bool

	// outputName is the name of the document Output is when it holds what the hooks of a commit printed (Write.Document),
	// empty for every other write, and outputOpens says it is to be shown by itself: a hook failed.
	outputName  string
	outputOpens bool
	// OffScreen is set by the router when the git view is not the view on screen as the result arrives: what the hooks
	// printed is kept and said, and no document is opened, so the user is not taken from what they are doing.
	OffScreen bool

	// effects are what the command did besides its outcome (Write.Effects): the lines of the footer that stay until the
	// next write or the next press of N.
	effects []string

	// kept is the sentence the write keeps on a line of the footer (Write.Keep) and warned says the command, which did
	// what was asked, said something about it (Write.Warned): the footer gives the success at level Warn.
	kept   string
	warned bool
	// level is the level the write gave its success (Write.Level); the zero value is Info.
	level components.Level

	// ownStop says the write words its own stop (Write.WordsItsStop): postResult leaves its sentence alone after esc.
	ownStop bool
}

func (GitOpResultMsg) gitviewAnswer() {}

// Transition is what the result tells the registry about the run of the write (jobs.Reporter): it
// is the end of that run, whatever the outcome, which is how a write that fails, is refused or is
// cancelled still frees the repository. The router applies it before the view sees the message,
// wherever the user is and whether the view is still there (routeWork), so a view dropped while its
// write ran does not leave the repository held. The detail is a sentence of the registry or one of
// the fixed sentences of a failure, never a word of git's.
func (m GitOpResultMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindGitWrite, Target: m.Repo, State: jobs.ItemDone}
	switch m.Outcome {
	case OutcomeDone:
	case OutcomeRefused:
		t.State, t.Detail = jobs.ItemSkipped, m.registryText("Not done")
	case OutcomeCancelled:
		t.State, t.Detail = jobs.ItemSkipped, jobs.CancelledDetail
	default:
		t.State, t.Detail = jobs.ItemFailed, m.registryText(detailGitFailed)
	}
	return t
}

// registryText is the sentence a refusal or a failure gives the registry: the registry's own when
// the message carries one, else the fixed detail, made drawable and bounded.
func (m GitOpResultMsg) registryText(fallback string) string {
	if r, ok := m.Refusal.Checked(); ok {
		return r.Text
	}
	return resultText(m.Detail, fallback)
}

// WithReread asks for what the view reads again after the result, whatever the outcome: a refusal
// that is the view being out of date reads everything, which is what "refreshed" says.
func (m GitOpResultMsg) WithReread(r Reads) GitOpResultMsg {
	m.Snapshot.Reread = r
	return m
}

// WriteBusyMsg says the router refused to admit the run of a write: another run holds the
// repository (the registry is the only lock, and this is its answer to a write that was asked for
// from a copy of it that did not show the other yet). The write was never started and no run was
// registered, so it is not a GitOpResultMsg (which would end a run); it frees the place the view
// numbered for it.
type WriteBusyMsg struct {
	Gen  int
	Repo string
	Op   keymap.GitAction
}

func (WriteBusyMsg) gitviewAnswer() {}

// LogText is what the log says of the result: the operation, how it ended and, for a failure,
// the cause with git's own words, credentials masked. It is never shown.
func (m GitOpResultMsg) LogText() string {
	text := string(m.Op) + " " + m.Outcome.String()
	if m.cause != nil {
		text += ": " + logBody(logText(m.cause))
	}
	return text
}

// The log of a result is the one place git's words are kept, and the reason it gave comes at the end of a line that
// can name a path of hundreds of characters, so a bound that keeps the start and drops the end (the 200 bytes of
// gitgraph.Drawable) loses exactly the part that matters. logBody is that treatment for a whole result: drawable,
// the credentials of a URL masked (before the cut, so that a cut never leaves half a secret), and, past
// maxLogBodyRunes, cut in the middle: the start says what was done, the end says why it failed.
const (
	maxLogBodyRunes = 800
	logBodyHead     = 300
)

func logBody(text string) string {
	r := []rune(logredact.URLs(components.Printable(text)))
	if len(r) > maxLogBodyRunes {
		r = append(append(r[:logBodyHead:logBodyHead], '…'), r[len(r)-(maxLogBodyRunes-logBodyHead):]...)
	}
	return strings.TrimSpace(string(r))
}

// outputCutMarker is the line that stands for what the output lost between its head and its tail, whether the executor
// dropped it (Result.StderrDropped) or CapOutput did. The user's decision (Q3 a) is the 64 KiB of MaxOutput, 32 of the head and 32
// of the tail, and this marker between them.
const outputCutMarker = "\n… truncated\n"

// CapOutput keeps the beginning and the end of an output of more than MaxOutput bytes, each cut at
// a character boundary, and says on a line between them that the middle is not there: what a hook
// printed last is as much what the user needs as what it printed first. It is idempotent: a text that already
// holds the marker and fits what CapOutput itself produces is returned as it is, so the cut is said once however many
// times an output goes through it.
func CapOutput(s string) string {
	if len(s) <= MaxOutput {
		return s
	}
	if len(s) <= MaxOutput+len(outputCutMarker) && strings.Contains(s, outputCutMarker) {
		return s
	}
	// a cut made earlier is replaced by this one, never added to it
	s = strings.ReplaceAll(s, outputCutMarker, "\n")
	if len(s) <= MaxOutput {
		return s
	}
	half := MaxOutput / 2
	head := half
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	tail := len(s) - half
	for tail < len(s) && !utf8.RuneStart(s[tail]) {
		tail++
	}
	return s[:head] + outputCutMarker + s[tail:]
}

// SafeOutput is what a result carries and the view shows of what a command printed: every line
// made drawable (escape sequences stripped, the control and bidirectional characters that remain
// replaced, a tab a space), the credentials of the URLs masked, and then capped. The masking comes
// before the cut: a cut in the middle of a URL would leave the start of a password that no mask
// could recognize. It keeps the line breaks that Printable alone would replace.
func SafeOutput(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = logredact.URLs(components.Printable(strings.ReplaceAll(l, "\t", "    ")))
	}
	return CapOutput(strings.Join(lines, "\n"))
}

// OpDone is the result of a write that was made. detail is the sentence of the footer.
func OpDone(gen int, repo string, op keymap.GitAction, detail, output string, snap Snapshot) GitOpResultMsg {
	return GitOpResultMsg{Gen: gen, Repo: repo, Op: op, Outcome: OutcomeDone, Detail: detail, Output: SafeOutput(output), Snapshot: snap}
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
	out := resultOutput(res)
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

// resultOutput is the output a result carries for a command: what it printed on both outputs, made safe, with the cut
// said where the executor made one. The executor keeps the head and the tail of standard error and counts what it
// dropped between them (Result.StderrDropped): the marker goes where that cut was, between the two halves it kept, even
// when what is left fits under MaxOutput.
func resultOutput(res gitexec.Result) string {
	if res.StderrDropped <= 0 {
		return SafeOutput(joinOutput(res))
	}
	at := min(len(res.Stderr), MaxOutput/2)
	for at < len(res.Stderr) && !utf8.RuneStart(res.Stderr[at]) {
		at++
	}
	res.Stderr = res.Stderr[:at] + outputCutMarker + res.Stderr[at:]
	return SafeOutput(joinOutput(res))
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
	// label is what the derived line of the footer says while it runs (Write.Running).
	label string
	// uninterruptible says esc cannot stop it (Write.Uninterruptible): it asks nothing of the context.
	// note is what esc says then (Write.UninterruptibleNote), the switch's sentence when empty.
	uninterruptible bool
	note            string
	// noteWarns says the note is said at Warn (Write.UninterruptibleWarns).
	noteWarns bool
	// stopping says the user asked it to stop: the context is ended and the footer says so, and the
	// operation stays until its result comes, which is what frees the place
	stopping bool
	// started is when beginOperation ran and stopAt when esc was first pressed (zero until then), both read from opNow;
	// progress is Write.Progress, called by status() with the time elapsed since them.
	started, stopAt time.Time
	progress        func(OpProgress) components.Status
}

// OpProgress is what a write's derived line is built from: the facts of the operation at the instant of a render.
type OpProgress struct {
	// Elapsed is the time since the operation began.
	Elapsed time.Duration
	// Stopping says esc was pressed.
	Stopping bool
	// SinceStop is the time since the first esc, when Stopping (a second esc does not restart it).
	SinceStop time.Duration
}

// opNow is the one clock of the elapsed time of a write: beginOperation, cancelOperation and status() read it and
// nothing else in the package reads the time (Rules 110, 128). It is a seam for the tests.
var opNow = time.Now

// progressNow gives the facts of the operation that runs, read from the clock at this instant.
func (o operation) progressNow() OpProgress {
	now := opNow()
	p := OpProgress{Elapsed: max(now.Sub(o.started), 0), Stopping: o.stopping}
	if o.stopping {
		p.SinceStop = max(now.Sub(o.stopAt), 0)
	}
	return p
}

func (o operation) running() bool { return o.gen != 0 }

// Running reports whether a write of the view is under way, one that is stopping included.
func (m Model) Running() bool { return m.op.running() }

// Uninterruptible reports whether the write that runs cannot be stopped by the user once its command started
// (Write.Uninterruptible): the router, which drops the view, does not mark its run as asked to stop either.
func (m Model) Uninterruptible() bool { return m.op.running() && m.op.uninterruptible }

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
	m.op = operation{gen: gen, op: op, cancel: cancel, started: opNow()}
	m.opOutput = ""
	m.hookEffects = nil
	m.hookSaying = false
	return gen, ctx, true
}

// cancelOperation asks the write that runs to stop: the processes of its command end with its
// context, the footer says `Cancelling...` (a write that has a derived line, Write.Progress, says it there instead) and
// the operation goes on holding its number and its place until its result arrives (handleOpResult), so no second write
// starts while the first still holds the index lock. Asking again says the same.
func (m *Model) cancelOperation() tea.Cmd {
	if !m.op.running() {
		return nil
	}
	if m.op.uninterruptible {
		if m.op.note != "" && m.op.noteWarns {
			return m.footer.Warn(m.op.note)
		}
		if m.op.note != "" {
			return m.footer.Info(m.op.note)
		}
		return m.footer.Info(noteUninterruptible)
	}
	var mark tea.Cmd
	if !m.op.stopping {
		m.op.stopping = true
		m.op.stopAt = opNow()
		m.op.cancel()
		log.Printf("INFO [ui/gitgraph] %s: cancellation asked", m.op.op)
		// the registry says the run is stopping too (`:jobs` reads stopping, then cancelled); it ends
		// no work, the context above did, and the result still settles the run
		mark = jobs.CancelTarget(jobs.KindGitWrite, m.repo)
	}
	if m.op.progress != nil {
		// the derived line of the write already says it is stopping and for how long (Write.Progress): a message of three
		// seconds in front of it would hide it
		return mark
	}
	return tea.Batch(m.footer.Info(noteCancelling), mark)
}

// noteUninterruptible is what esc says while a write that cannot be stopped runs.
const noteUninterruptible = "Switching can't be interrupted once started"

// noteCancelling is what the footer says while a write that was asked to stop has not answered.
const noteCancelling = "Cancelling..."

// DetailDoneBeforeCancel is the sentence of a write that was made although the user asked it to
// stop: it ended before the cancellation reached it, and is never said as a plain success.
const DetailDoneBeforeCancel = "Done before the cancellation arrived"

// handleOpResult takes the end of a write. A result of another operation, of another repository, of
// one that has ended or when none runs is dropped. The result of the operation that runs, one that
// was asked to stop included, ends it and frees the place; the footer says how it ended through the
// one footer component, and what the write touched is read again.
func (m Model) handleOpResult(msg GitOpResultMsg) (tea.Model, tea.Cmd) {
	if msg.Gen == 0 || msg.Gen != m.op.gen || msg.Repo != m.repo {
		return m, nil
	}
	stopping := m.op.stopping
	m.op.cancel()
	m.op = operation{}
	m.opOutput = SafeOutput(msg.Output)
	if msg.cause != nil || msg.Outcome == OutcomeFailed {
		log.Printf("ERROR [ui/gitgraph] %s", msg.LogText())
	}
	if msg.Outcome != OutcomeDone {
		// the cursor stays where it is when nothing was staged or unstaged
		m.stageCursor = nil
	}
	footer := m.postResult(msg, stopping)
	// a refusal that is the view being out of date (GG-10) asks for the reads too; the other
	// constructors leave the zero set on it, which reads nothing
	m.takeSwitchLeft(msg)
	m.settleBranchDraft(msg)
	m.settleCommitDraft(msg)
	reread := m.startReread(msg.Snapshot.Reread)
	// after the reads: a whole new generation forgets what was known, and what this check read is the
	// newest of it
	m.takeKept(msg)
	m.hookEffects = msg.effects
	opening := m.takeHookOutput(msg)
	if teachesLFS(msg) {
		m.lfs.learn(msg.LFS)
	}
	return m, tea.Batch(footer, reread, opening)
}

// handleWriteBusy takes the router's refusal to admit a write: nothing was started, so the place
// the view numbered for it is freed and the reason is said as the registry's own. An answer that
// is not for the operation that holds the place is dropped, as a result is.
func (m Model) handleWriteBusy(msg WriteBusyMsg) (tea.Model, tea.Cmd) {
	if msg.Gen == 0 || msg.Gen != m.op.gen || msg.Repo != m.repo {
		return m, nil
	}
	m.op.cancel()
	m.op = operation{}
	return m, gitgraph.ReasonOperationRunning.Post(&m.footer)
}

// postResult says how a write ended: Info for a success and a cancellation, the registry's own
// level for a refusal, Error for a failure. The sentence is the message's own Detail, made
// drawable and bounded, or the registry's sentence for a refusal; a refusal that is not one of the
// registry's is a failure to explain itself and says so. After a cancellation was asked, a success
// is said as one that ended before it arrived and a failure as the cancellation it most likely is:
// the processes were ended, and what git printed is in the log.
func (m *Model) postResult(msg GitOpResultMsg, stopping bool) tea.Cmd {
	switch msg.Outcome {
	case OutcomeDone:
		if stopping && !msg.ownStop {
			return m.footer.Info(DetailDoneBeforeCancel)
		}
		text := withNotices(resultText(msg.Detail, "Done"), msg.Notices)
		level := msg.level
		if msg.warned && level < components.LevelWarning {
			level = components.LevelWarning
		}
		switch level {
		case components.LevelError:
			return m.footer.Error(text)
		case components.LevelWarning:
			return m.footer.Warn(text)
		}
		return m.footer.Info(text)
	case OutcomeCancelled:
		return m.footer.Info(resultText(msg.Detail, DetailCancelled))
	case OutcomeRefused:
		if r, ok := msg.Refusal.Checked(); ok {
			return r.Post(&m.footer)
		}
		log.Printf("ERROR [ui/gitgraph] %s refused for a reason the registry does not hold", msg.Op)
		return m.footer.Warn("Not done — check logs")
	}
	if stopping && !msg.ownStop {
		return m.footer.Info(DetailCancelled)
	}
	// a failure the registry has a sentence for (a lock git met while it ran) is said as the
	// registry says it, at its level
	if r, ok := msg.Refusal.Checked(); ok {
		return r.Post(&m.footer)
	}
	return m.footer.Error(resultText(msg.Detail, detailGitFailed))
}

// withNotices puts the notice of a write that was made in front of its sentence: the footer is cut
// at the width of the terminal from its end, and the fact comes first so that what is cut is the
// result. Only one is said, the first (the notices come in priority order: what touches the network
// before what was left alone), each checked against the registry (a notice that is not the registry's
// own is left out). They are Info reasons, so the footer level stays Info.
func withNotices(text string, notices []gitgraph.Refusal) string {
	for _, n := range notices {
		if r, ok := n.Checked(); ok && r.Level == components.LevelInfo {
			return r.Text + " — " + text
		}
	}
	return text
}

func resultText(detail, fallback string) string {
	text := cut(gitgraph.Drawable(strings.TrimSpace(detail)), maxDetailCells)
	if text == "" {
		return fallback
	}
	return text
}

// pendingReads is the set of reads of the generation on screen that have not answered, as the
// reads a write may ask for: a write that ends while the view is still opening must not lose them.
func (m Model) pendingReads() Reads {
	var r Reads
	for p, bit := range map[part]Reads{partHead: RereadHead, partStatus: RereadStatus, partRefs: RereadRefs,
		partCommits: RereadCommits, partStashes: RereadStashes} {
		if m.pending&p != 0 {
			r |= bit
		}
	}
	return r
}

// startReread begins a generation of reads for what a write touched, and for what the generation
// it replaces had not finished (the union: the number moves, so the answers still to come of the
// older reads are dropped, and a table whose read was lost would stay empty). The tables of the
// other reads keep what they hold. Everything, or a view that has not learned the kind of its
// repository yet, is a whole new generation, as ctrl+r makes. Nothing is read for the zero set, for
// a view with no repository, or for a view that was never opened.
func (m *Model) startReread(reads Reads) tea.Cmd {
	if reads == 0 || m.repo == "" || m.ctx == nil {
		return nil
	}
	reads |= m.pendingReads()
	if reads&RereadEverything == RereadEverything || !m.haveState || m.pending&(partFacts|partState|partWorktrees) != 0 {
		return m.startRead()
	}
	var cmds []tea.Cmd
	m.cancelReads()
	m.dropLFSRead()
	m.dropCommitRead()
	m.dropSwitchRead()
	m.dropTrackRead()
	m.dropDeleteRead()
	m.dropPruneRead()
	m.gen = nextGen()
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.pending = 0
	m.endSlowStatus()
	if reads&(RereadHead|RereadStatus) != 0 {
		cmds = append(cmds, m.leftReadCmd())
	}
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
		cmds = append(cmds, readStashesCmd(m.ctx, m.gen, m.repo, m.reads),
			readStashOwnedCmd(m.gen, m.facts.State.CommonDir, m.reads))
	}
	if reads&RereadStatus != 0 && !m.facts.State.Bare {
		cmds = append(cmds, m.startStatus())
	}
	return tea.Batch(cmds...)
}

// teachesLFS says what a result read of the use of Git LFS may be kept. A check reads it BEFORE its write, so
// after a write that converted files (a fast-forward that brings or removes a path routed to LFS, a creation that went
// on to switch) it may be out of date: it is kept only when nothing was written, a refusal, and for a push or a
// creation alone, which convert no file.
func teachesLFS(msg GitOpResultMsg) bool {
	return msg.Outcome == OutcomeRefused || msg.Op == keymap.ActPublish || (!gitgraph.TouchesFiles(msg.Op) && !msg.switched)
}
