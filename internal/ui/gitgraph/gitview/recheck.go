package gitview

import (
	"context"
	"errors"
	"log"

	"github.com/anthnel/devdesk/internal/gitaudit"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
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
}

func refuse(r gitgraph.Refusal, reread Reads, cause error) verdict {
	return verdict{refusal: r, refused: true, reread: reread, cause: cause}
}

// recheck reads the repository again and compares it with the basis. refs are the references the
// write is going to move, whose locks are looked for besides the ones every write meets.
func recheck(ctx context.Context, r reader, repo string, basis Basis, refs []string) verdict {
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
		return refuse(gitgraph.AuditRefused(f), 0, nil)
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
	return verdict{}
}
