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
	w.status, w.hasState = st, !st.Truncated && st.Skipped == 0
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

// commitEnd says how the command of a commit ended, and false for an end the verdict does not read (a refusal to start, too
// much output, a cancellation): those go the ordinary way.
func commitEnd(err error) (gitgraph.CommitEnd, int, bool) {
	var exit *gitexec.ExitError
	switch {
	case err == nil:
		return gitgraph.EndedClean, 0, true
	case errors.Is(err, context.Canceled) && !errors.Is(err, gitexec.ErrTimeout):
		return 0, 0, false
	case errors.Is(err, gitexec.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return gitgraph.EndedTimeout, 0, true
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

// runAnnouncedCommit is the commit of a field that named hooks: the reads before git, the command, the reads after it and
// the verdict. The hooks are the repository's own programs, so what they print never reaches the journal (see above).
func runAnnouncedCommit(ctx context.Context, repo string, r reader, t commitTarget, out *commitOutcome) (gitexec.Result, error) {
	reads := t.hooks.Any()
	var before commitWatch
	if reads {
		before = r.watch(ctx, repo, true)
		// the reads above take several processes: a hook added or changed while they ran is caught by reading the hooks again
		// as the last thing before git
		if err := r.hooksAsAnnounced(ctx, repo, t.hooks); err != nil {
			return gitexec.Result{}, err
		}
	}
	res, err := commitRun(context.WithoutCancel(ctx), commitSpec(repo, t.message))
	end, code, understood := commitEnd(err)
	var exit *gitexec.ExitError
	if errors.As(err, &exit) && commitLockedByGit(res, exit) {
		return res, scrubbed(err) // a lock git met is the machinery's to say (lockFailure)
	}
	if !understood && !commandMayHaveCommitted(res, err) {
		return res, classifyCommit(res, scrubbed(err))
	}
	f := gitgraph.CommitRunFacts{
		End: end, ExitCode: code, HeadBefore: t.head, Place: t.place, Stderr: res.Stderr,
		HookRuns: res.Hooks, Announced: true, Skipped: gitgraph.SkippedHooks(res.Stderr),
		// what a hook printed may have been cut when the executor stopped reading (the cap) or let go of a descendant that held
		// the output: the results are not known to be whole
		HooksIncomplete: res.HooksIncomplete || res.PipesHeld || !understood,
	}
	var gitReread Reads
	if exit != nil && !hookFailed(res.Hooks) {
		f.GitRefusal, gitReread, _ = commitGitRefusal(res, exit)
	}
	readCommitHeadAfter(ctx, repo, r, &f)
	made := gitgraph.JudgeCommitRun(f).Made
	var after commitWatch
	if reads {
		after = afterReads(ctx, repo, r, before, made)
		f.IndexBefore, f.IndexAfter = before.index, after.index
		f.Touched, f.TouchedKnown = touchedBy(before, after)
		if made {
			f.AddedToCommit, f.AddedKnown = addedToCommit(ctx, repo, r, before, f.HeadAfter)
		}
	}
	v := gitgraph.JudgeCommitRun(f)
	out.sentence, out.level, out.notices, out.effects = v.Sentence, v.Level, v.Notices, v.Effects
	out.docName, out.docOpens = gitgraph.HookOutputTitle(v, f)
	if v.Made {
		if err != nil {
			// the commit exists whatever the executor said: HEAD decides. The class of the error is kept, and nothing a hook printed
			log.Printf("WARN [ui/gitgraph] commit: the command ended with an error after the commit was made: %s", FailureDetail(err))
		}
		return res, nil
	}
	failed := v.Refusal.Code != f.GitRefusal.Code
	reread := gitReread
	if failed {
		reread = RereadEverything
	}
	return res, &refusalError{refusal: v.Refusal, reread: reread, failed: failed,
		cause: &commitFailure{err: scrubbed(err), said: hookJournal(res)}}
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
	w.status, w.hasState = st, !st.Truncated && st.Skipped == 0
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
