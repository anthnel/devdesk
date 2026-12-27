package gitview

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// A commit whose field named hooks (GG-33a, DEVDESK-935, D243): git runs them, and the view says afterwards what they did.
// Before git it reads what a hook could change and that git does not give back (the index and the status with the
// `lstat` of their paths), after it HEAD, and gitgraph.JudgeCommitRun, which is pure, turns the facts into the sentence.
// A commit is "made" when HEAD advanced and its first parent is the HEAD from before, never because of what the trace of
// the hooks says or because git exited 0 (a hook can forge the first, and git exits 0 when post-commit fails).
//
// What a hook printed is the output of the write (GitOpResultMsg.Output) and nowhere else: the journal keeps the class of
// the failure, the codes of the trace and how many bytes of standard error there were, never a line of it.

// commitWatch is what is read before git when hooks are announced: the digest of the index, the status and the stamps
// of the paths it lists. A part that could not be read is left out and its flag says so: it is "not checked", never
// "unchanged".
type commitWatch struct {
	index    gitread.IndexDigest
	status   gitread.Status
	hasState bool
	stamps   map[string]gitread.PathStamp
	stampsOK bool
}

// readIndexDigest asks the digest of the index; a reader without the read cannot say.
func (r reader) readIndexDigest(ctx context.Context, repo string) (gitread.IndexDigest, error) {
	if r.indexDigest == nil {
		return gitread.IndexDigest{}, errNoReader
	}
	return r.indexDigest(ctx, repo)
}

// watch reads the status, the stamps of its paths and, when index is set, the digest of the index.
func (r reader) watch(ctx context.Context, repo string, index bool) commitWatch {
	var w commitWatch
	if index {
		if d, err := r.readIndexDigest(ctx, repo); err == nil {
			w.index = d
		}
	}
	if r.status == nil {
		return w
	}
	st, err := r.status(ctx, repo, gitread.StatusRequest{})
	if err != nil {
		return w
	}
	w.status, w.hasState = st, !st.Truncated && st.Skipped == 0 && st.UnreadableTotal == 0
	if r.stampPaths != nil {
		paths := make([]string, len(st.Files))
		for i, f := range st.Files {
			paths[i] = f.Path
		}
		w.stamps, w.stampsOK = r.stampPaths(repo, paths)
	}
	return w
}

// hooksAsAnnounced reads the hooks again and says they are the ones the field named: a hook added, replaced or changed since
// is refused as `repository-changed` (nothing is run), and hooks that cannot be ruled out are refused like at the press.
func (r reader) hooksAsAnnounced(ctx context.Context, repo string, announced gitread.CommitHooks) error {
	hooks, err := r.readCommitHooks(ctx, repo)
	if err != nil {
		return &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
	}
	if refusal, refused := gitgraph.CommitRefusal(gitgraph.CommitFacts{Hooks: hooks}); refused {
		return &refusalError{refusal: refusal, reread: RereadEverything}
	}
	if hooks.Print != announced.Print {
		return &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	}
	return nil
}

// commandMayHaveCommitted says the command ended in a way commitEnd does not read, and that a commit may still have been
// made: the process of git was started and the executor stopped reading it (the output cap, a failure of its own after the
// work), so the verdict is HEAD's. What went wrong before git was started (a refused Spec, a folder that is no longer the top of
// a repository, a git too old, unreadable or lacking a form, a program that could not be run), a cancellation and the time
// limit are not: they keep the executor's own sentence.
func commandMayHaveCommitted(res gitexec.Result, err error) bool {
	var tooOld gitexec.ErrGitTooOld
	var unsupported gitexec.ErrUnsupportedByGit
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, gitexec.ErrTimeout),
		errors.Is(err, gitexec.ErrInvalidSpec), errors.Is(err, gitexec.ErrWrongRepository), errors.Is(err, gitexec.ErrGitVersionUnreadable),
		errors.As(err, &tooOld), errors.As(err, &unsupported):
		return false
	}
	return res.CommandStarted
}

// commandStopped says the command was ended by esc after git was started: the executor returns context.Canceled, and that
// is all it says (it returns it even when git had finished and the commit was made, measured), so HEAD decides what was done.
// A cancellation before git started is not one: nothing ran.
func commandStopped(res gitexec.Result, err error) bool {
	return errors.Is(err, context.Canceled) && !errors.Is(err, gitexec.ErrTimeout) && res.CommandStarted
}

// commitEnd says how the command of a commit ended, and false for an end the verdict does not read (a refusal to start, too
// much output, a cancellation before git started): those go the ordinary way.
func commitEnd(res gitexec.Result, err error) (gitgraph.CommitEnd, int, bool) {
	var exit *gitexec.ExitError
	switch {
	case err == nil:
		return gitgraph.EndedClean, 0, true
	case commandStopped(res, err):
		return gitgraph.EndedCancel, 0, true
	case errors.Is(err, context.Canceled) && !errors.Is(err, gitexec.ErrTimeout):
		return 0, 0, false
	case errors.As(err, &exit) && exit.Signal != "":
		return gitgraph.EndedSignal, exit.Code, true
	case errors.As(err, &exit):
		return gitgraph.EndedExit, exit.Code, true
	}
	return 0, 0, false
}

// scrubbed is the error of a command that ran hooks without the last line of its standard error, which ExitError keeps as
// its detail: that line may be a hook's, and the journal never holds a hook's words.
func scrubbed(err error) error {
	var exit *gitexec.ExitError
	if errors.As(err, &exit) && exit.Detail != "" {
		c := *exit
		c.Detail = ""
		return &c
	}
	return err
}

// hookFailed says the trace holds a hook that ended with a code other than 0.
func hookFailed(runs []gitexec.HookRun) bool {
	return slices.ContainsFunc(runs, func(r gitexec.HookRun) bool { return r.Ended && r.Code != 0 })
}

// hookJournal is what the journal keeps of a commit that ran hooks: the class, the codes the trace gave (names of the
// closed list the executor checks) and how long the standard error was. Nothing a hook printed.
func hookJournal(res gitexec.Result) string {
	var parts []string
	for _, h := range res.Hooks {
		if h.Ended {
			parts = append(parts, fmt.Sprintf("%s exit %d", h.Name, h.Code))
		} else {
			parts = append(parts, h.Name+" not ended")
		}
	}
	return fmt.Sprintf("hooks ran [%s]; %d bytes of standard error not logged", strings.Join(parts, ", "), len(res.Stderr)+int(res.StderrDropped))
}

// commitCall is what the end of the one command of a commit needs to be judged: the reads made before git, and what the
// view announced.
type commitCall struct {
	repo string
	r    reader
	t    commitTarget
	// refs are the references the write names, whose locks the probe after a stop looks for.
	refs []string
	out  *commitOutcome
	// before is what was read before git, filled only when the field named hooks (reads).
	before commitWatch
	reads  bool
	// announced says the field named hooks, which JudgeCommitRun reads to say what they did.
	announced bool
	// signs is what the configuration read right before git says of the signature: a failed signature is read from the
	// standard error only when the commit was to be signed.
	signs bool
}

// readFailure is the error of a read of runCommit that failed: the cancellation when esc ended the context (a read cut by it
// says nothing about the repository, and git was not started), else a check that failed.
func readFailure(ctx context.Context, err error) error {
	if c := ctx.Err(); c != nil {
		return c
	}
	return &refusalError{refusal: gitgraph.ReasonCheckFailed, cause: err}
}

// runAnnouncedCommit is the commit of a field that named hooks: the reads before git, the command, the reads after it and
// the verdict. The hooks are the repository's own programs, so what they print never reaches the journal (see above). The
// command runs under the context of the operation, so esc stops it with its hooks.
func runAnnouncedCommit(ctx context.Context, repo string, r reader, t commitTarget, refs []string, out *commitOutcome, signs bool) (gitexec.Result, error) {
	c := commitCall{repo: repo, r: r, t: t, refs: refs, out: out, reads: t.hooks.Any(), announced: true, signs: signs}
	if c.reads {
		c.before = r.watch(ctx, repo, true)
		// watch says nothing of a read that failed: a stop that cut it is the cancellation, and git is not started
		if err := ctx.Err(); err != nil {
			return gitexec.Result{}, err
		}
		// the reads above take several processes: a hook added or changed while they ran is caught by reading the hooks again
		// as the last thing before git
		if err := r.hooksAsAnnounced(ctx, repo, t.hooks); err != nil {
			if cancelled := ctx.Err(); cancelled != nil {
				return gitexec.Result{}, cancelled
			}
			return gitexec.Result{}, err
		}
	}
	res, err := commitRun(ctx, commitSpec(repo, t.message))
	return c.judge(ctx, res, err)
}

// judge turns the end of the command into the result of the write. Whether the commit was made is HEAD's word, read under a
// context the stop did not end: the executor returns context.Canceled for a command esc ended, even one that had finished.
func (c commitCall) judge(ctx context.Context, res gitexec.Result, err error) (gitexec.Result, error) {
	end, code, understood := commitEnd(res, err)
	var exit *gitexec.ExitError
	if errors.As(err, &exit) && commitLockedByGit(res, exit) {
		return res, scrubbed(err) // a lock git met is the machinery's to say (lockFailure)
	}
	if !understood && !commandMayHaveCommitted(res, err) {
		return res, classifyCommit(res, scrubbed(err))
	}
	// the command is over: what is read now is read whatever esc did, each read keeping its own delay
	settle := context.WithoutCancel(ctx)
	repo, r, t := c.repo, c.r, c.t
	f := gitgraph.CommitRunFacts{
		End: end, ExitCode: code, HeadBefore: t.head, Place: t.place, Stderr: res.Stderr,
		HookRuns: res.Hooks, Announced: c.announced, Skipped: gitgraph.SkippedHooks(res.Stderr),
		// what a hook printed may have been cut when the executor stopped reading (the cap) or let go of a descendant that held
		// the output: the results are not known to be whole
		HooksIncomplete: res.HooksIncomplete || res.PipesHeld || !understood,
		Signs:           c.signs,
	}
	var gitReread Reads
	if exit != nil && !hookFailed(res.Hooks) {
		f.GitRefusal, gitReread, _ = commitGitRefusal(res, exit)
	}
	readCommitHeadAfter(settle, repo, r, &f)
	made := gitgraph.JudgeCommitRun(f).Made
	if c.reads {
		after := afterReads(settle, repo, r, c.before, made)
		f.IndexBefore, f.IndexAfter = c.before.index, after.index
		f.Touched, f.TouchedKnown = touchedBy(c.before, after)
		if made {
			f.AddedToCommit, f.AddedKnown = addedToCommit(settle, repo, r, c.before, f.HeadAfter)
		}
	}
	if end == gitgraph.EndedCancel {
		f.LockLeft = lockLeftAfterTheStop(settle, repo, r, c.refs)
	}
	v := gitgraph.JudgeCommitRun(f)
	c.out.sentence, c.out.level, c.out.notices, c.out.effects = v.Sentence, v.Level, v.Notices, v.Effects
	if c.announced {
		c.out.docName, c.out.docOpens = gitgraph.HookOutputTitle(v, f)
	}
	if v.Made {
		if err != nil && end != gitgraph.EndedCancel {
			// the commit exists whatever the executor said: HEAD decides. The class of the error is kept, and nothing a hook printed
			log.Printf("WARN [ui/gitgraph] commit: the command ended with an error after the commit was made: %s", FailureDetail(err))
		}
		return res, nil
	}
	if end == gitgraph.EndedCancel && v.Refusal.Code == gitgraph.CodeCommitHooksStopped {
		// esc stopped it and HEAD did not move: a cancellation, said with the sentence of the commit
		c.out.stopSentence = v.Sentence
		return res, err
	}
	failed := v.Refusal.Code != f.GitRefusal.Code
	reread := gitReread
	if failed {
		reread = RereadEverything
	}
	// what the journal keeps of the standard error: a signer's lines for a failed signature, nothing of what a hook printed when
	// hooks ran, and git's own lines, made drawable and masked, otherwise
	said := logBody(oneLine(boundedText(res.Stderr)))
	switch {
	case signingCode(v.Refusal.Code):
		said = signingJournal(res, c.announced)
	case c.announced:
		said = hookJournal(res)
	}
	return res, &refusalError{refusal: v.Refusal, reread: reread, failed: failed,
		cause: &commitFailure{err: scrubbed(err), said: said}}
}

// lockLeftAfterTheStop looks, with an Lstat and nothing else, for a lock of git's under the git directory after a stop: the
// check before the write proved there was none, so one found now is said and never removed. A probe that cannot answer says
// nothing (the log says why).
func lockLeftAfterTheStop(ctx context.Context, repo string, r reader, refs []string) string {
	if r.locks == nil {
		return ""
	}
	held, locked, err := r.locks(ctx, repo, refs)
	if err != nil {
		log.Printf("WARN [ui/gitgraph] commit: the locks could not be probed after the stop: %s", gitgraph.Drawable(logText(err)))
		return ""
	}
	if !locked {
		return ""
	}
	return held.Rel
}

// readCommitHeadAfter fills HEAD after the command and, when it moved, the first parent of the new commit. The new commit
// is read by itself (reader.headCommit, ONE `log --max-count=1`), never searched for in a page of the commit list: that list
// is ordered by date among every tip, so the commit just made can be past its first page. Hash and parent come from that one
// read, so they describe the same commit; a read that is missing or fails leaves the commit not proved.
func readCommitHeadAfter(ctx context.Context, repo string, r reader, f *gitgraph.CommitRunFacts) {
	if r.head == nil {
		return
	}
	head, err := r.head(ctx, repo)
	if err != nil {
		return
	}
	f.HeadAfter = head.Commit
	if head.Commit == "" || head.Commit == f.HeadBefore {
		f.HeadRead = true
		return
	}
	if r.headCommit == nil {
		return
	}
	hc, err := r.headCommit(ctx, repo)
	if err != nil || !hc.Born {
		return
	}
	f.HeadAfter, f.HeadRead = hc.Hash, true
	if len(hc.Parents) > 0 {
		f.ParentOfAfter = hc.Parents[0]
	}
}

// afterReads is what is read after git: the digest of the index when the commit was not made (a made commit says nothing
// of the staged files that were not committed), and the status with the stamps of the paths read before.
func afterReads(ctx context.Context, repo string, r reader, before commitWatch, made bool) commitWatch {
	var w commitWatch
	if !made {
		if d, err := r.readIndexDigest(ctx, repo); err == nil {
			w.index = d
		}
	}
	if r.status == nil {
		return w
	}
	st, err := r.status(ctx, repo, gitread.StatusRequest{})
	if err != nil {
		return w
	}
	w.status, w.hasState = st, !st.Truncated && st.Skipped == 0 && st.UnreadableTotal == 0
	if r.stampPaths != nil && before.stampsOK {
		paths := make([]string, 0, len(before.stamps))
		for p := range before.stamps {
			paths = append(paths, p)
		}
		w.stamps, w.stampsOK = r.stampPaths(repo, paths)
	}
	return w
}

// touchedBy counts the files of the work tree the hooks touched, and whether the count is known.
func touchedBy(before, after commitWatch) (int, bool) {
	complete := before.hasState && after.hasState && before.stampsOK && after.stampsOK
	return gitgraph.HookTouched(before.status.Files, after.status.Files, before.stamps, after.stamps, complete)
}

// addedToCommit counts the files of the new commit that were not staged when the commit began: what the hooks staged.
func addedToCommit(ctx context.Context, repo string, r reader, before commitWatch, commit string) (int, bool) {
	if r.files == nil || !before.hasState || commit == "" {
		return 0, false
	}
	list, err := r.files(ctx, repo, gitread.CommitFilesRequest{Commit: commit})
	if err != nil || list.Truncated {
		return 0, false
	}
	staged := map[string]bool{}
	for _, f := range before.status.Files {
		if f.Staged() {
			staged[f.Path] = true
		}
	}
	n := 0
	for _, f := range list.Files {
		if !staged[f.Path] {
			n++
		}
	}
	return n, true
}

// signingCode says a refusal is one of a failed signature.
func signingCode(c gitgraph.Code) bool {
	switch c {
	case gitgraph.CodeCommitSigningPassphrase, gitgraph.CodeCommitSigningPassphraseSSH, gitgraph.CodeCommitSigningFailed:
		return true
	}
	return false
}

// signerLine says a line of the standard error is of the family of the lines git and the signing programs print for a failed
// signature (git's `error:` and `fatal:`, gpg's `gpg:` and `[GNUPG:]`, ssh's prompt and key lines). A hook can print the same
// shapes, so this only narrows what is logged when hooks ran.
func signerLine(line string) bool {
	for _, p := range []string{"error: ", "fatal: ", "gpg: ", "[GNUPG:] ", "Enter passphrase for ", "Load key "} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// signingJournal is what the journal keeps of a failed signature, the user's decision (Q6): the footer says one sentence of a
// closed list and the lines of the signing programs go to the journal, made drawable, with the credentials of a URL masked and
// bounded (logBody), never raw. When hooks ran their output is in the same standard error and is never logged (hookJournal says
// how many bytes there were): only the lines of the family of a signer's are kept.
func signingJournal(res gitexec.Result, hooksRan bool) string {
	lines := textLines(boundedText(res.Stderr))
	if hooksRan {
		lines = slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return !signerLine(l) })
		return hookJournal(res) + "; signing: " + logBody(oneLine(strings.Join(lines, "\n")))
	}
	return "signing: " + logBody(oneLine(strings.Join(lines, "\n")))
}
