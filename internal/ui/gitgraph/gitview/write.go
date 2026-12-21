package gitview

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The machinery a write of the view goes through (GG-9, GG-10, GG-11). A story that delivers an
// action gives startWrite a Write and returns what it returns; the rest is here, in one order:
//
//  1. in Update, with no I/O: the platform, the state of the view, the operation the view already
//     runs, and the registry (is any run, of any kind, `F` of `ws` included, holding this
//     repository?), then the number of the operation and the basis the display gives;
//  2. a start message the router admits as a run of the jobs registry (kind git-write, target the
//     path of the repository) and refuses when the registry shows another run on it, after which it
//     starts the Cmd;
//  3. in that Cmd: the check of the repository (recheck.go), the commands of the story through the
//     executor, and one GitOpResultMsg for whatever happened, which the router hands to the
//     registry first and to the view second.
//
// The registry is the only lock: `ws` asks it (`busy()`, `ActiveOn`) for the same target, and this
// view asks it for every other kind. Nothing of the view's own is kept but the number of the
// operation it runs, which says what the result of a Cmd is for.

// Write is what a story gives the machinery for one action.
type Write struct {
	// Op is the action of the key table. It must be one that writes (gitgraph.ActionRuns holds
	// its commands and their profiles): the table of what runs, action by action, is held equal to
	// that declaration.
	Op keymap.GitAction
	// Gate, when set, is the action the check before the write reads for Git LFS and the recursion into submodules
	// in place of Op: creating a branch and switching to it is gated as a switch is, a creation alone is not (GG-28).
	// The result keeps Op.
	Gate keymap.GitAction
	// Converts are the paths an action stages through the filters of the repository (a stage): the check reads which of
	// them the repository's own filter would run on only when the audit refuses a repository that declares one, to say it
	// in the sentence of the action (GG-31). Empty for every other action.
	Converts []string
	// Refs are the full names of the references the commands move ("refs/heads/x"): the check
	// looks for their locks, besides the ones every write meets.
	Refs []string
	// Touched is what the view reads again when the write ends, whatever the outcome. The zero set
	// is read as "it cannot say": everything.
	Touched Reads
	// Done is the sentence of the footer for a success.
	Done string
	// Say, when set, is the sentence of the footer for a success in place of Done, for a write that
	// only knows it once it has run (how many commits a fast-forward brought). It is called in the same
	// Cmd, after Run returned no error, and reads what Run left in the closure it shares with it.
	Say func() string
	// Running is what the footer's derived line says while the write runs ("Fetching origin..."),
	// made drawable by the story; empty says nothing.
	Running string
	// Precheck, when set, is asked in Update, after the platform, the registry and the display have
	// been read and before the operation is numbered: a write that would be refused whatever the
	// repository holds now (a work tree with changes, a branch that has diverged) says so without a
	// process, from what the view displays. It sees the model as startWrite does and starts nothing.
	// The check made right before the command (recheck.go) still holds the basis it was asked on.
	Precheck func(m Model) (gitgraph.Refusal, bool)
	// OnCancel, when set, is called after Run when the operation ended by a cancellation and returns the
	// sentence of the footer for it in place of the plain "Cancelled": a push that was started says the remote
	// may have taken the branch, one that was not says nothing of the kind (empty keeps the plain sentence).
	OnCancel func() string
	// Notes, when set, are the notices Run's own reading adds to the ones the check made, read after Run returned no
	// error from what Run left in the closure it shares with it (as Say does): a switch that found the branch it goes
	// to may make Git LFS download files says so with its result.
	Notes func() []gitgraph.Refusal
	// Switched, when set, is called after Run and says the commands ended with a switch that ran, so that the state a
	// switch cut short leaves is kept whichever action started it (takeSwitchLeft).
	Switched func() bool
	// Keep, when set, is called after Run returned no error, as Say is, and gives a sentence that stays on a line of
	// the footer of its own after the message has expired, until another write that ran replaces it or the
	// repository is read again (kept.go). Empty keeps nothing.
	Keep func() string
	// Warned, when set, is called after Run returned no error and says the command did what was asked and said
	// something about it: the footer then gives the sentence at level Warn.
	Warned func() bool
	// Level, when set, is called after Run returned no error, as Say is, and gives the level the success is said at:
	// the bilan of a lot says Info when everything went and Warn or Error when some of its parts did not. The
	// outcome stays Done. The higher of Level and Warn (when Warned says so) wins; a write that sets neither is at
	// Info.
	Level func() components.Level
	// Effects, when set, is called after Run whatever its error and gives what the command did besides its outcome, at
	// level Warn (the hooks of a commit changed the staged files, modified files of the work tree): the view says it on
	// a line of the footer of its own with no timer, until the next write or the next press of N (hook_effects.go).
	Effects func() []gitgraph.Refusal
	// Document, when set, is called after Run whatever its error: it says the output of the command is what hooks printed,
	// the name the viewer shows it under and whether it opens by itself (a hook failed). A write that ran no hook leaves it
	// nil, so what a hook printed earlier is not replaced by the words of another command (hook_output.go).
	Document func() (name string, opens bool)
	// Progress, when set, is the derived line of the footer while the write runs, in place of Running: it is called at
	// every render of the status with the time elapsed (and, once esc was pressed, the time since) and returns the line,
	// its level and its dot. It is pure and does no I/O: the clock is read by the view (opNow), so the text moves with the
	// router's frames and needs no timer and no message (Rules 110, 128).
	Progress func(OpProgress) components.Status
	// WordsItsStop says the write words its own stop: a result that arrives after esc says the write's own sentence
	// (its Say or Done at the level it gave, a failure its registry sentence, OnCancel for a cancellation) in place of
	// the D220 sentences `Done before the cancellation arrived` and `Cancelled`. Every other write keeps those.
	WordsItsStop bool
	// Uninterruptible is set by a write that must not be stopped once its command has started (a checkout killed
	// half way leaves files of the other branch in the work tree): esc then says so and cancels nothing.
	Uninterruptible bool
	// UninterruptibleNote is what esc says for an uninterruptible write, in place of the switch's sentence: a
	// creation that does not switch says `Creating a branch can't be interrupted once started`.
	UninterruptibleNote string
	// UninterruptibleWarns says esc is refused at Warn and not told at Info: the stop it asked for cannot be honored (a
	// stash that git started ends with its entry and its clean work tree or not at all).
	UninterruptibleWarns bool
	// Network is set by an action that talks to a remote (a fetch, a push): a failure of its command
	// is then named (network.go) and not given the generic sentence.
	Network *Network
	// Run starts the commands of the action through the executor and returns what it answered.
	// It is called once, after the check, with the context of the operation. It touches nothing of
	// the model (it runs in a Cmd, Rule 110).
	Run func(ctx context.Context, repo string) (gitexec.Result, error)
}

// document is what Document says, the zero values when it is not set.
func (w Write) document() (string, bool) {
	if w.Document == nil {
		return "", false
	}
	return w.Document()
}

// effects are the lines the write says besides its outcome, each a sentence of the registry.
func (w Write) effects() []string {
	if w.Effects == nil {
		return nil
	}
	var lines []string
	for _, r := range w.Effects() {
		if r, ok := r.Checked(); ok {
			lines = append(lines, r.Text)
		}
	}
	return lines
}

func (w Write) touched() Reads {
	if w.Touched == 0 {
		return RereadEverything
	}
	return w.Touched
}

// startWrite is the one place a write begins. It returns the model and the Cmd, like the handlers of
// Update, and says why nothing started in the footer, at the level of the reason (Rule 130).
func (m Model) startWrite(w Write) (tea.Model, tea.Cmd) {
	if _, declared := gitgraph.ActionRuns(w.Op); !declared || w.Run == nil {
		log.Printf("ERROR [ui/gitgraph] a write that is not declared was asked for: %q", w.Op)
		return m, m.footer.Error("Not done — check logs")
	}
	if a, grey := m.writesRefusal(); grey {
		return m.refuse(a)
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	if m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	basis, ok := m.basis()
	if !ok {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if w.Precheck != nil {
		if r, refused := w.Precheck(m); refused {
			return m, r.Post(&m.footer)
		}
	}
	gen, ctx, ok := m.beginOperation(w.Op)
	if !ok {
		return m, gitgraph.ReasonOperationRunning.Post(&m.footer)
	}
	m.op.label, m.op.uninterruptible, m.op.note = w.Running, w.Uninterruptible, w.UninterruptibleNote
	m.op.noteWarns = w.UninterruptibleWarns
	m.op.progress = w.Progress
	repo, op, r, tool := m.repo, w.Op, m.reads, gitgraph.LFSToolOf(m.tools)
	run := jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, "", m.name, repo)
	busy := func() tea.Msg { return WriteBusyMsg{Gen: gen, Repo: repo, Op: op} }
	return m, jobs.StartExclusive(run, func(string) tea.Cmd { return writeCmd(ctx, gen, repo, w, basis, r, tool) }, busy)
}

// heldElsewhere reports whether a run holds the repository in the registry copy the view has: the
// view's own write (which is also in the registry, once admitted), a sync or a scan or a delete of
// `ws`, a scan of `:sec`, in any context (a repository is one resource of the disk). It says it with
// the registry's sentence.
func (m Model) heldElsewhere() (gitgraph.Refusal, bool) {
	if m.op.running() || len(jobs.HeldOn(m.jobs, m.repo)) > 0 {
		return gitgraph.ReasonOperationRunning, true
	}
	return gitgraph.Refusal{}, false
}

// basis is what the view displays of the repository now, and whether it displays one: a write is
// asked for on a picture the view has, never on one it is still reading or could not read.
func (m Model) basis() (Basis, bool) {
	if m.repoFail != nil || !m.haveFacts || !m.haveState || !m.haveHead {
		return Basis{}, false
	}
	if m.facts.State.Bare {
		return headBasis(m.facts.Head, true), true
	}
	if !m.statusInfo.Read {
		return Basis{}, false
	}
	b := headBasis(m.facts.Head, false)
	b.Status = m.statusInfo.Digest
	return b, true
}

// writeCmd is the Cmd of a write: it checks, runs and answers with one message. A panic in the
// story's commands becomes a failed result, so the run of the registry is always settled.
func writeCmd(ctx context.Context, gen int, repo string, w Write, basis Basis, r reader, tool gitgraph.LFSTool) tea.Cmd {
	return func() (msg tea.Msg) {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("ERROR [ui/gitgraph] %s: panic in a write: %v", w.Op, p)
				msg = GitOpResultMsg{Gen: gen, Repo: repo, Op: w.Op, Outcome: OutcomeFailed, Detail: detailGitFailed,
					Snapshot: Snapshot{Reread: RereadEverything}}
			}
		}()
		return doWrite(ctx, gen, repo, w, basis, r, tool)
	}
}

// doWrite is the body of the Cmd, apart from it so that a test runs it on its own. Whatever path built the result, it
// carries whether the write words its own stop (Write.WordsItsStop), which postResult reads after an esc.
func doWrite(ctx context.Context, gen int, repo string, w Write, basis Basis, r reader, tool gitgraph.LFSTool) GitOpResultMsg {
	msg := writeResult(ctx, gen, repo, w, basis, r, tool)
	msg.ownStop = w.WordsItsStop
	return msg
}

// writeResult checks, runs and builds the result of doWrite.
func writeResult(ctx context.Context, gen int, repo string, w Write, basis Basis, r reader, tool gitgraph.LFSTool) GitOpResultMsg {
	if err := ctx.Err(); err != nil {
		return ResultOf(gen, repo, w.Op, gitexec.Result{}, err, "", 0)
	}
	gate := w.Op
	if w.Gate != "" {
		gate = w.Gate
	}
	check := recheck(ctx, r, repo, basis, w.Refs, gate, tool, w.Converts)
	switch {
	case check.cancelled:
		return ResultOf(gen, repo, w.Op, gitexec.Result{}, context.Canceled, "", 0)
	case check.refused:
		if check.cause != nil {
			log.Printf("ERROR [ui/gitgraph] %s refused: %s", w.Op, gitgraph.Drawable(logText(check.cause)))
		}
		refused := OpRefused(gen, repo, w.Op, check.refusal).WithReread(check.reread)
		refused.LFS = check.lfs
		return refused
	}
	res, err := w.Run(ctx, repo)
	switched := w.Switched != nil && w.Switched()
	effects := w.effects()
	docName, docOpens := w.document()
	if err != nil {
		if msg, ok := refusedByTheWrite(gen, repo, w, res, err); ok {
			msg.ran, msg.switched, msg.effects = true, switched, effects
			if msg.Outcome == OutcomeFailed {
				msg.outputName, msg.outputOpens = docName, docOpens
			}
			return msg
		}
		if msg, ok := lockFailure(ctx, gen, repo, w, res, err); ok {
			msg.switched = switched
			return msg
		}
		if msg, ok := networkFailure(gen, repo, w, res, err, r); ok {
			msg.ran, msg.switched = true, switched
			return msg
		}
	}
	done := w.Done
	if err == nil && w.Say != nil {
		done = w.Say()
	}
	msg := ResultOf(gen, repo, w.Op, res, err, done, w.touched())
	msg.ran, msg.switched, msg.effects = true, switched, effects
	msg.outputName, msg.outputOpens = docName, docOpens
	if msg.Outcome == OutcomeCancelled && w.OnCancel != nil {
		if note := w.OnCancel(); note != "" {
			msg.Detail = note
		}
	}
	if err == nil && w.Keep != nil {
		msg.kept = w.Keep()
	}
	msg.warned = err == nil && w.Warned != nil && w.Warned()
	if err == nil && w.Level != nil {
		msg.level = w.Level()
	}
	msg.Notices = check.notices
	if err == nil && w.Notes != nil {
		msg.Notices = withExtraNotices(msg.Notices, w.Notes())
	}
	msg.LFS = check.lfs
	return msg
}

// withExtraNotices puts the notices a write's own reading found in front of the ones the check made (the notices
// come in priority order: what touches the network before what was left alone), each once.
func withExtraNotices(checked, extra []gitgraph.Refusal) []gitgraph.Refusal {
	out := slices.Clone(extra)
	for _, n := range checked {
		if !slices.ContainsFunc(out, func(o gitgraph.Refusal) bool { return o.Code == n.Code }) {
			out = append(out, n)
		}
	}
	return out
}

// refusalError is what a write's Run returns to say it did not do what it was asked, for a reason of
// the registry: the repository is not in a state the action may act on (a branch that diverged once
// the fetch brought what the remote has). reread is what the view reads again: a write that
// refuses after it fetched has moved references.
type refusalError struct {
	refusal gitgraph.Refusal
	reread  Reads
	// failed says the command ran and what it answered is the failure the refusal names (a push the remote
	// refused): the result is a failure with the registry's sentence, not a write that never started.
	failed bool
	// cause is what the log says of a failure.
	cause error
	// state is what a failure left behind (`HEAD is on feat, 2 files not updated`), for the line that says it after
	// the cause; the zero value says nothing was read. The log holds it with the cause.
	state gitgraph.Refusal
	// left is that state with what the view needs to recount it (switch_state.go), nil when it is not one to keep.
	left *switchLeft
	// keep is a sentence the failure leaves on the line the footer keeps (kept.go): a failure whose own sentence says why
	// (a lock) and not what state it left says the state there (GG-30).
	keep string
}

func (e *refusalError) Error() string { return "refused: " + e.refusal.Text }
func (e *refusalError) Unwrap() error { return e.cause }

// LogText is what the log says: the registry's sentence and, when there is one, the failure behind it with git's
// own words. It is never shown.
func (e *refusalError) LogText() string {
	text := e.Error()
	if e.cause != nil {
		text += ": " + logText(e.cause)
	}
	if e.state.Code != "" {
		text += " [" + e.state.Text + "]"
	}
	return text
}

// refusedByTheWrite turns the refusal a Run returned into the result of a refused write, or, for a refusal
// that says the command ran and failed, into the result of a failure with the registry's sentence.
func refusedByTheWrite(gen int, repo string, w Write, res gitexec.Result, err error) (GitOpResultMsg, bool) {
	var refusal *refusalError
	if !errors.As(err, &refusal) {
		return GitOpResultMsg{}, false
	}
	if refusal.failed {
		reread := refusal.reread
		if reread == 0 {
			reread = w.touched()
		}
		return GitOpResultMsg{Gen: gen, Repo: repo, Op: w.Op, Outcome: OutcomeFailed, Refusal: refusal.refusal, Detail: refusal.refusal.Text,
			Output: resultOutput(res), Snapshot: Snapshot{Reread: reread}, cause: refusal, left: refusal.left, kept: refusal.keep}, true
	}
	return OpRefused(gen, repo, w.Op, refusal.refusal).WithReread(refusal.reread), true
}

// localStepError marks the failure of a command of a write that talks to no remote (the
// fast-forward that follows a fetch): it is never named as a network failure, whatever git printed.
type localStepError struct{ err error }

func (e *localStepError) Error() string { return e.err.Error() }
func (e *localStepError) Unwrap() error { return e.err }

// lockFailure recognizes git's refusal of a lock in the text of a command that failed: another
// process took the lock after the check. The text is read, not shown: the result carries the
// registry's sentence for a lock, with the place when it lies under the git directory, and git's
// own words go to the log through the cause. The repository is read again (what the write touches,
// since a command that failed may have changed some of it).
func lockFailure(ctx context.Context, gen int, repo string, w Write, res gitexec.Result, err error) (GitOpResultMsg, bool) {
	if errors.Is(err, context.Canceled) || errors.Is(err, gitexec.ErrTimeout) {
		return GitOpResultMsg{}, false
	}
	text := res.Stderr
	var exit *gitexec.ExitError
	if errors.As(err, &exit) {
		text += "\n" + exit.Detail
	}
	held, ok := gitlock.InText(ctx, repo, strings.TrimSpace(text))
	if !ok {
		return GitOpResultMsg{}, false
	}
	refusal := gitgraph.LockHeld(held.Rel)
	return GitOpResultMsg{Gen: gen, Repo: repo, Op: w.Op, Outcome: OutcomeFailed, Refusal: refusal, Detail: refusal.Text,
		Output: resultOutput(res), Snapshot: Snapshot{Reread: w.touched()}, cause: err}, true
}
