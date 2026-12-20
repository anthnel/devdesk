package gitview

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitaudit"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The check made right before a write (GG-10). The view shows a repository that another process
// may have changed since: an editor staged a file, a terminal committed, a hook added a setting.
// A write asked for on that picture would act on a repository the user never saw, so the write
// reads again, in the same Cmd that starts it and as close to the command as it can, and compares:
//
//   - the audit of the local configuration, which must accept (a write is never made without a
//     verdict, and one that refuses refuses whether or not it did when the view opened),
//   - HEAD, the branch and the digest of the status against the basis taken when the key was
//     pressed,
//   - the lock files the write could meet (gitlock.Probe).
//
// Anything that is not as it was ends in a refusal that starts nothing; a read that cannot be made
// is a refusal too, never a guess. The comparison is not atomic: what changes between the last of
// these reads and the moment git takes its own locks is not seen (the window is the time of two
// processes, a few milliseconds), and git's own lock is what protects the index and the references
// then (a lock met by the command is recognized and said the same way, lock.go).

// auditPolicy is the policy the audit judges a write under: the configuration refuses what names
// a program. The strict form, which also refuses a key nobody classified, is for the user to turn
// on once the audit has been measured on their repositories (D210).
var auditPolicy = gitaudit.RefuseProgramKeys

// verdict is the answer of the check: the refusal to say, the reads the view makes again, and the
// error behind it for the log. Nothing set means the write may start.
type verdict struct {
	refusal gitgraph.Refusal
	refused bool
	reread  Reads
	// cancelled says the context ended while checking: the write was cancelled, not refused.
	cancelled bool
	cause     error
	// notices are what the result of a write that was made says besides its own sentence (files.go).
	notices []gitgraph.Refusal
	// lfs is how the repository uses Git LFS when the check read it and the repository was the one the
	// view displayed (a repository that changed meanwhile says nothing reliable about it).
	lfs *gitread.LFSUse
}

func refuse(r gitgraph.Refusal, reread Reads, cause error) verdict {
	return verdict{refusal: r, refused: true, reread: reread, cause: cause}
}

// recheck reads the repository again and compares it with the basis. refs are the references the
// write is going to move, whose locks are looked for besides the ones every write meets. op and tool
// are what the gate of the files (files.go) decides on: an action that converts files is refused when
// Git LFS would be needed and is not there.
func recheck(ctx context.Context, r reader, repo string, basis Basis, refs []string, op keymap.GitAction, tool gitgraph.LFSTool, converts []string) verdict {
	failed := func(op string, err error) verdict {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return verdict{cancelled: true, cause: ctx.Err()}
		}
		log.Printf("ERROR [ui/gitgraph] check before a write: %s: %s", op, gitgraph.Drawable(logText(err)))
		return refuse(gitgraph.ReasonCheckFailed, 0, err)
	}

	// the audit first: a configuration that names a program ends the question, and the reads
	// below are of a repository that may not be written to at all
	verdictOfAudit, err := r.audit(ctx, repo)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return verdict{cancelled: true, cause: ctx.Err()}
		}
		log.Printf("ERROR [ui/gitgraph] check before a write: audit: %s", gitgraph.Drawable(logText(err)))
		return refuse(gitgraph.AuditUnread(), 0, err)
	}
	if f, refused := verdictOfAudit.Refusal(auditPolicy); refused {
		if sharper, ok := cleanFilterRefusal(ctx, r, repo, verdictOfAudit, converts); ok {
			return refuse(sharper, 0, nil)
		}
		if sharper, ok := signingProgramRefusal(verdictOfAudit, op); ok {
			return refuse(sharper, 0, nil)
		}
		return refuse(gitgraph.AuditRefused(f), 0, nil)
	}

	// how the repository uses Git LFS and the recursion: what the gate of the files decides on
	facts, err := filesFacts(ctx, r, repo, op, tool)
	if err != nil {
		return failed("files", err)
	}

	// the volatile reads last, so that the time between them and the command is the shortest
	var status gitread.Status
	if !basis.Bare {
		if status, err = r.status(ctx, repo, gitread.StatusRequest{}); err != nil {
			return failed("status", err)
		}
	}
	head, err := r.head(ctx, repo)
	if err != nil {
		return failed("head", err)
	}
	changed := BasisOf(head, status, basis.Bare) != basis

	held, locked, err := r.locks(ctx, repo, refs)
	if err != nil {
		return failed("locks", err)
	}
	switch {
	case locked:
		// a lock says another git process is writing: what the repository holds is moving, and
		// reading it again now would only show a picture the process is about to change
		return refuse(gitgraph.LockHeld(held.Rel), 0, nil)
	case changed:
		return refuse(gitgraph.ReasonRepositoryChanged, RereadEverything, nil)
	}
	gate := gitgraph.GateFiles(op, facts)
	if gate.Refused {
		var cause error
		if gate.Refusal.Code == gitgraph.CodeCheckFailed {
			cause = errToolsUnanswered // the sentence says "check logs": the log says what
		}
		v := refuse(gate.Refusal, 0, cause)
		v.lfs = lfsRead(facts)
		return v
	}
	return verdict{notices: gate.Notices, lfs: lfsRead(facts)}
}

// cleanFilterRefusal sharpens the audit's refusal of a stage (GG-31, Q1 b): the audit refuses every write in a repository
// whose own configuration declares a filter, and says so with the key. When a refused finding of the verdict is the clean or process program
// of a driver and the files the action stages go through such a driver, the refusal says that, which is what the user
// needs to know. The two reads are made only now, when the audit already refused, so a stage the audit accepts pays for
// neither; a read that fails, a path the repository's drivers are not routed to and a missing read keep the audit's own
// sentence. A folder counts as routed whenever the repository declares a driver: the attribute of the folder, not of the
// files in it, is what a read of the paths says.
func cleanFilterRefusal(ctx context.Context, r reader, repo string, v gitaudit.Verdict, converts []string) (gitgraph.Refusal, bool) {
	if len(converts) == 0 || r.repoFilters == nil || r.pathFilters == nil || !declaresCleanProgram(v) {
		return gitgraph.Refusal{}, false
	}
	drivers, err := r.repoFilters(ctx, repo)
	if err != nil || len(drivers) == 0 {
		return gitgraph.Refusal{}, false
	}
	var folders []string
	var files []string
	for _, p := range converts {
		if strings.HasSuffix(p, "/") {
			folders = append(folders, p)
		} else {
			files = append(files, p)
		}
	}
	routed := len(folders)
	if len(files) > 0 {
		attrs, _, err := r.pathFilters(ctx, repo, files)
		if err != nil {
			return gitgraph.Refusal{}, false
		}
		for _, a := range attrs {
			if slices.Contains(drivers, a.Driver) {
				routed++
			}
		}
	}
	if routed == 0 {
		return gitgraph.Refusal{}, false
	}
	return gitgraph.StageCleanFilter(make([]string, routed)), true
}

// declaresCleanProgram says one of the refused settings of the verdict is the clean or process program of a driver, wherever
// it stands in the listing: the audit's own refusal names the first refused setting, which can be the smudge program of
// the same driver, and that must not hide the one that matters to a stage. A setting past the bound of the findings is
// not seen, and the audit's sentence stays.
func declaresCleanProgram(v gitaudit.Verdict) bool {
	return slices.ContainsFunc(v.Findings, func(f gitaudit.Finding) bool {
		return f.Class == gitaudit.Refused && isCleanFilterKey(f.Key)
	})
}

// isCleanFilterKey says the shape of a finding is the program a driver runs when a file is staged.
func isCleanFilterKey(key string) bool {
	return strings.HasPrefix(key, "filter.") && (strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".process"))
}

// signingProgramRefusal sharpens the audit's refusal of a commit (GG-34): when a refused finding is a signing program the
// repository's own configuration names, the sentence is the commit's own (`The repository sets gpg.ssh.program: refusing to run
// it`), the same the press gave. Another write keeps the audit's sentence, which names the key. The shape is the audit's, in
// lower case, and the registry spells defaultKeyCommand as git does; a shape the registry has no sentence for keeps the audit's.
func signingProgramRefusal(v gitaudit.Verdict, op keymap.GitAction) (gitgraph.Refusal, bool) {
	if op != keymap.ActCommit {
		return gitgraph.Refusal{}, false
	}
	for _, f := range v.Findings {
		if f.Class != gitaudit.Refused {
			continue
		}
		shape := f.Key
		if shape == "gpg.ssh.defaultkeycommand" {
			shape = "gpg.ssh.defaultKeyCommand"
		}
		if r := gitgraph.SigningProgramRefused(shape); r.Code != "" {
			if _, ok := r.Checked(); ok {
				return r, true
			}
		}
	}
	return gitgraph.Refusal{}, false
}

// lfsRead is what the check read of the use of Git LFS, to be told to the view.
func lfsRead(f gitgraph.FilesFacts) *gitread.LFSUse {
	if !f.LFSRead {
		return nil
	}
	u := f.LFS
	return &u
}

// skipsTheLFSScan answers, for a stage only, from the one cheap question whether the `lfs` filter has a program, so that a
// repository that declares none does not pay for the scan of every tracked path at each stage. The gate decides on
// `LFSUse.Active`, which needs that program, so the decision is the one the scan would give; what is returned is not a
// reading of how the repository uses LFS (LFSRead stays false), so nothing is taught to the view. A read that fails, a
// reader with no such read and a declared program all keep the full scan.
func skipsTheLFSScan(ctx context.Context, r reader, repo string, op keymap.GitAction, f *gitgraph.FilesFacts) bool {
	if (op != keymap.ActStage && op != keymap.ActStageAll) || r.lfsFilter == nil {
		return false
	}
	defined, err := r.lfsFilter(ctx, repo)
	if err != nil || defined {
		return false
	}
	f.LFS = gitread.LFSUse{Complete: true}
	return true
}

// errLFSUnreadable is why a push was refused with the check-failed sentence when the view has no read of how
// the repository uses Git LFS.
var errLFSUnreadable = errors.New("how the repository uses Git LFS cannot be read")

// errToolsUnanswered is why a write on files LFS would convert was refused with the check-failed sentence:
// the router's detection of the tools had not answered, so whether git-lfs is there is not known.
var errToolsUnanswered = errors.New("git-lfs detection has not answered")

// filesFacts reads what the gate of the files decides on, and only what the action needs: how the
// repository uses Git LFS for an action that converts files, the user's recursion setting for an
// action it would reach. Any other action reads nothing (no process), and the same goes for a read
// the view was not given.
func filesFacts(ctx context.Context, r reader, repo string, op keymap.GitAction, tool gitgraph.LFSTool) (gitgraph.FilesFacts, error) {
	f := gitgraph.FilesFacts{Tool: tool}
	var err error
	if gitgraph.NeedsLFSFacts(op) {
		if skipsTheLFSScan(ctx, r, repo, op, &f) {
			// nothing to scan: LFSUse.Active needs a program of the filter, and none is declared
			return f, nil
		}
		switch {
		case r.lfs != nil:
			if f.LFS, err = r.lfs(ctx, repo); err != nil {
				return f, err
			}
			f.LFSRead = true
		case op == keymap.ActPublish:
			// a push is refused where DevDesk cannot tell whether the repository uses LFS: a view built with
			// no read of it lets nothing through
			return f, errLFSUnreadable
		}
	}
	if gitgraph.RecursesSubmodules(op) && r.recursion != nil {
		// the setting only gives a notice: a read that fails is no reason to refuse the write (the
		// repository itself is read, and refused, by everything else the check does), but a cancellation
		// is the check's own
		if f.Recursion, err = r.recursion(ctx, repo); err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return f, err
			}
			log.Printf("WARN [ui/gitgraph] %s: the submodule recursion setting could not be read: %s", op, gitgraph.Drawable(logText(err)))
			f.Recursion = false
		}
	}
	return f, nil
}
