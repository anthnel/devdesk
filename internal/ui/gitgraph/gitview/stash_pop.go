package gitview

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// What Apply runs (GG-36b, D248): the record and the stack are read, the paths of the entry are looked for in the work
// tree, `stash apply -q <full SHA>` runs, and only when it exits 0 the entry is dropped the way D does it. A failed apply
// never drops, and what it left is read from the status, never from git's text.

// notePopUninterruptible is what esc says while the commands run.
const notePopUninterruptible = "Applying a stash entry can't be interrupted once started"

// errStashPathsCut is why a pop was refused with the check-failed sentence: an ignored file may stand on a path not listed.
var errStashPathsCut = errors.New("the list of the paths of the entry was cut at its cap")

// popReport is what Run leaves for Say, Level and Keep, in the closure they share (Rule 110: Run is a Cmd).
type popReport struct{ notRecorded, entryGone bool }

// popWrite is the Write of the pop, from copies of what was frozen (Rule 110).
func (m Model) popWrite(t stashTarget) Write {
	reads := m.reads
	out := &popReport{}
	return Write{
		Op:                   keymap.ActPop,
		Refs:                 []string{"refs/stash"},
		Touched:              RereadEverything,
		Running:              "Applying stash entry...",
		Uninterruptible:      true,
		UninterruptibleNote:  notePopUninterruptible,
		UninterruptibleWarns: true,
		Precheck: func(m Model) (gitgraph.Refusal, bool) {
			if r, refused := m.dropPrecheck(t); refused {
				return r, true
			}
			return m.popRefusal(selection{target: keymap.GitOwnStash, has: true})
		},
		Say: func() string {
			switch {
			case out.entryGone:
				return gitgraph.ReasonStashAppliedEntryGone.Text
			case out.notRecorded:
				return gitgraph.AppliedRecordNotUpdated(t.sha)
			}
			return gitgraph.AppliedSentence(t.sha)
		},
		Level: func() components.Level {
			if out.notRecorded || out.entryGone {
				return components.LevelWarning
			}
			return components.LevelInfo
		},
		Keep: func() string {
			if out.entryGone {
				return "" // this pop dropped nothing
			}
			return gitgraph.DroppedSentence(t.sha)
		},
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runPop(ctx, repo, reads, t, out)
		},
	}
}

// runPop applies the entry and then drops it. Once git has started nothing stops it.
func runPop(ctx context.Context, repo string, reads reader, t stashTarget, out *popReport) (gitexec.Result, error) {
	if _, err := resolveStashEntry(ctx, repo, reads, t.common, t.sha); err != nil {
		return gitexec.Result{}, err
	}
	if err := checkStashPaths(ctx, repo, reads, t.sha); err != nil {
		return gitexec.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	ctx = context.WithoutCancel(ctx)
	res, err := stashRun(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "stash apply", Opts: []string{"-q"}, Revs: []string{t.sha},
	})
	if err != nil {
		return res, classifyApply(ctx, repo, reads, res, err)
	}
	log.Printf("INFO [ui/gitgraph] pop: applied stash entry %s", t.sha)
	return popDrop(ctx, repo, reads, t, out)
}

// checkStashPaths refuses an entry that would write where something stands: at a path it creates, or at a name git copies
// a side of a conflict to. The tree has no local change at this point, so what stands there is an ignored file, which git
// would overwrite or stop half way on.
func checkStashPaths(ctx context.Context, repo string, reads reader, sha string) error {
	if reads.stashPaths == nil {
		return checkRefusal(ctx, errNoReader)
	}
	paths, err := reads.stashPaths(ctx, repo, sha)
	if err != nil {
		return checkRefusal(ctx, err)
	}
	if paths.Truncated {
		return checkRefusal(ctx, errStashPathsCut)
	}
	lstat := func(rel string) (fs.FileMode, error) {
		info, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(rel)))
		if err != nil {
			return 0, err
		}
		return info.Mode(), nil
	}
	inWay, err := gitgraph.InTheWay(slices.Concat(paths.Added, paths.Untracked), paths.Removed, lstat,
		func(dir string, file func(rel string) bool) error { return filesUnder(repo, dir, file) })
	if err != nil {
		return checkRefusal(ctx, err)
	}
	copies, err := gitgraph.CopiesInTheWay(paths.Changed, lstat)
	if err != nil {
		return checkRefusal(ctx, err)
	}
	inWay = append(inWay, copies...)
	if len(inWay) > 0 {
		return &refusalError{refusal: gitgraph.StashIgnoredInWay(inWay, len(inWay))}
	}
	return nil
}

// filesUnder calls file for each thing under dir that is not a directory, until it answers false. A link is not followed.
func filesUnder(repo, dir string, file func(rel string) bool) error {
	return filepath.WalkDir(filepath.Join(repo, filepath.FromSlash(dir)), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(repo, path)
		if err != nil {
			return err
		}
		if !file(filepath.ToSlash(rel)) {
			return fs.SkipAll
		}
		return nil
	})
}

// popFailure is a failure once git was asked to apply: everything is read again.
func popFailure(r gitgraph.Refusal, cause error) *refusalError {
	return &refusalError{refusal: r, reread: RereadEverything, failed: true, cause: cause}
}

// classifyApply says what an apply git ended with an error left. A lock is left to the machinery (lockFailure).
func classifyApply(ctx context.Context, repo string, reads reader, res gitexec.Result, err error) error {
	if _, held := gitlock.InText(ctx, repo, strings.TrimSpace(boundedText(res.Stderr))); held {
		return err
	}
	status, readErr := reads.status(ctx, repo, gitread.StatusRequest{})
	if readErr != nil {
		log.Printf("WARN [ui/gitgraph] pop: the status after a failed apply could not be read: %s", gitgraph.Drawable(logText(readErr)))
		return popFailure(gitgraph.ReasonStashApplyFailedChanged, err)
	}
	var unmerged []string
	for _, f := range status.Files {
		if f.Conflicted() {
			unmerged = append(unmerged, f.Path)
		}
	}
	switch {
	case len(unmerged) > 0:
		return popFailure(gitgraph.StashApplyConflict(unmerged, len(unmerged)), err)
	case status.Total == 0 && status.Skipped == 0 && !status.Truncated:
		return popFailure(gitgraph.ReasonStashApplyFailedUnchanged, err)
	}
	return popFailure(gitgraph.ReasonStashApplyFailedChanged, err)
}

// popDrop drops the applied entry and words what the drop did for a pop: the files are there whatever it says.
func popDrop(ctx context.Context, repo string, reads reader, t stashTarget, out *popReport) (gitexec.Result, error) {
	d := dropResolved(ctx, repo, reads, t)
	switch {
	case d.gone:
		if err := stashForget(t.common, t.sha); err != nil {
			log.Printf("WARN [ui/gitgraph] pop: the record of %s could not be updated: %s", abbrev7(t.sha), gitgraph.Drawable(logText(err)))
		}
		// the files are there and nothing is left to drop: a success, said at Warn
		out.entryGone = true
		return d.res, nil
	case d.other != "":
		failure := popFailure(gitgraph.StashAppliedDroppedOther(d.other), d.err)
		failure.keep = gitgraph.DroppedSentence(d.other)
		return d.res, failure
	case d.err != nil:
		failure := popFailure(gitgraph.ReasonStashAppliedNotDropped, d.err)
		var drop *refusalError
		if errors.As(d.err, &drop) {
			failure.keep = drop.keep
		}
		return d.res, failure
	}
	out.notRecorded = d.notRecorded
	return d.res, nil
}
