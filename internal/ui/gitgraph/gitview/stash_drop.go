package gitview

import (
	"context"
	"errors"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// `D` at the Stash level (GG-36a, DEVDESK-934, D247): drop an entry the view made, found by its SHA at the moment of the
// action. git takes no SHA there, so the Run reads the record and the stack again and gives git `refs/stash@{n}`. Between
// that read and git's lock another process can move the ranks: the line git prints says which commit went, and another one
// than the target is said, with its SHA.

// noteDropUninterruptible is what esc says while the command runs.
const noteDropUninterruptible = "Dropping can't be interrupted once started"

// stashForget is the one call that forgets a dropped entry; a test replaces it to make it fail or to count.
var stashForget = stashmem.RemoveOwned

// stashRecordRefusal is why the record cannot say whose an entry is, and false when it can.
func (m Model) stashRecordRefusal() (gitgraph.Refusal, bool) {
	switch {
	case !m.stashOwnedRead:
		return reasonStateUnread, true
	case m.stashOwnedErr != nil:
		return gitgraph.ReasonStashMemoryUnread, true
	}
	return gitgraph.Refusal{}, false
}

// dropRefusal is why D does nothing at the Stash level, and false when it acts: the platform, a bare repository, no row,
// then who made the entry. It is the ONE reading of the header and the key (Rule 130).
func (m Model) dropRefusal(s selection) (gitgraph.Refusal, bool) {
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository, true
	case !s.has:
		return reasonNothingSelected, true
	}
	if r, unread := m.stashRecordRefusal(); unread {
		return r, true
	}
	if a, foreign := m.cell(keymap.Delete, s); foreign {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	return gitgraph.Refusal{}, false
}

// dropAvailability is D at the Stash level.
func (m Model) dropAvailability(s selection) shortcut.Availability {
	if r, refused := m.dropRefusal(s); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// dropPrecheck is what startWrite asks: the entry is still displayed, and still the view's.
func (m Model) dropPrecheck(t stashTarget) (gitgraph.Refusal, bool) {
	switch {
	case !slices.Contains(stashCommits(m.stashes.Items()), t.sha):
		return gitgraph.ReasonStashGone, true
	case !m.ownsStash(t.sha):
		return gitgraph.ReasonRepositoryChanged, true
	}
	return gitgraph.Refusal{}, false
}

// dropOutcome is what Run leaves for Say, Level and Keep, in the closure they share (Rule 110: Run is a Cmd).
type dropOutcome struct{ notRecorded bool }

// dropWrite is the Write of the drop, from copies of what was frozen (Rule 110).
func (m Model) dropWrite(t stashTarget) Write {
	reads := m.reads
	out := &dropOutcome{}
	return Write{
		Op:                   keymap.ActDrop,
		Refs:                 []string{"refs/stash"},
		Touched:              RereadStashes,
		Running:              "Dropping stash entry...",
		Uninterruptible:      true,
		UninterruptibleNote:  noteDropUninterruptible,
		UninterruptibleWarns: true,
		Precheck:             func(m Model) (gitgraph.Refusal, bool) { return m.dropPrecheck(t) },
		Say: func() string {
			if out.notRecorded {
				return gitgraph.RecordNotUpdated(t.sha).Text
			}
			return gitgraph.DroppedSentence(t.sha)
		},
		Level: func() components.Level {
			if out.notRecorded {
				return components.LevelWarning
			}
			return components.LevelInfo
		},
		Keep: func() string { return gitgraph.DroppedSentence(t.sha) },
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runDrop(ctx, repo, reads, t, out)
		},
	}
}

// runDrop finds the rank of the entry, drops it and reads what git says it dropped. Once git has started nothing stops it.
func runDrop(ctx context.Context, repo string, reads reader, t stashTarget, out *dropOutcome) (gitexec.Result, error) {
	d := dropResolved(ctx, repo, reads, t)
	out.notRecorded = d.notRecorded
	return d.res, d.err
}

// dropResult is what a drop did, for D and for the drop that ends a pop.
type dropResult struct {
	res gitexec.Result
	err error
	// gone says the stack, read whole before git was asked, no longer held the entry.
	gone bool
	// other is the SHA of the entry git dropped in place of the one asked for.
	other string
	// notRecorded says the entry was dropped and DevDesk's record could not be updated.
	notRecorded bool
}

// dropResolved resolves the entry, drops it by its rank, reads git's line and forgets the entry.
func dropResolved(ctx context.Context, repo string, reads reader, t stashTarget) dropResult {
	rank, err := resolveStashEntry(ctx, repo, reads, t.common, t.sha)
	if err != nil {
		var refusal *refusalError
		gone := errors.As(err, &refusal) && refusal.refusal.Code == gitgraph.CodeStashGone
		if refusal != nil && refusal.refusal.Code == gitgraph.CodeRepositoryChanged {
			// another instance may have removed the entry and its record: the stack says which
			_, gone = lookForStash(ctx, repo, reads, t.sha)
		}
		return dropResult{err: err, gone: gone}
	}
	if err := ctx.Err(); err != nil {
		return dropResult{err: &localStepError{err: err}}
	}
	ctx = context.WithoutCancel(ctx)
	res, err := stashRun(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "stash drop", Revs: []string{gitgraph.StashRevision(rank)},
	})
	if err != nil {
		return dropResult{res: res, err: classifyDrop(ctx, repo, reads, t.sha, res, err)}
	}
	_, dropped, ok := parseStashDropped(res.Stdout)
	switch {
	case !ok:
		log.Printf("WARN [ui/gitgraph] drop: git's answer is not the line that was measured")
		if present, absent := lookForStash(ctx, repo, reads, t.sha); !absent {
			failure := dropFailure(gitgraph.ReasonStashDropFailed, nil)
			if !present {
				failure.keep = gitgraph.CheckStashSentence(t.sha)
			}
			return dropResult{res: res, err: failure}
		}
	case dropped != t.sha:
		log.Printf("ERROR [ui/gitgraph] drop: git dropped %s, the entry asked for is %s", dropped, t.sha)
		failure := dropFailure(gitgraph.DroppedOther(dropped), nil)
		failure.keep = gitgraph.DroppedSentence(dropped)
		return dropResult{res: res, err: failure, other: dropped}
	}
	d := dropResult{res: res}
	if err := stashForget(t.common, t.sha); err != nil {
		log.Printf("WARN [ui/gitgraph] drop: the record of %s could not be updated: %s", abbrev7(t.sha), gitgraph.Drawable(logText(err)))
		d.notRecorded = true
	}
	// the footer's line goes at the next full read and a drop cannot be undone: the log keeps the name
	log.Printf("INFO [ui/gitgraph] drop: dropped stash entry %s", t.sha)
	return d
}

func dropFailure(r gitgraph.Refusal, cause error) *refusalError {
	return &refusalError{refusal: r, reread: RereadStashes, failed: true, cause: cause}
}

// classifyDrop says how a drop git ended with an error left the stack. A lock is left to the machinery (lockFailure).
// Unless the entry is read back in the stack, git may have removed it: its SHA is kept, without saying it was dropped.
func classifyDrop(ctx context.Context, repo string, reads reader, sha string, res gitexec.Result, err error) error {
	if _, held := gitlock.InText(ctx, repo, strings.TrimSpace(boundedText(res.Stderr))); held {
		return err
	}
	present, absent := lookForStash(ctx, repo, reads, sha)
	failure := dropFailure(gitgraph.ReasonStashDropFailed, err)
	if absent {
		failure.refusal = gitgraph.ReasonStashGone
	}
	if !present {
		log.Printf("WARN [ui/gitgraph] drop: the entry %s is not read back in the stack after git failed", sha)
		failure.keep = gitgraph.CheckStashSentence(sha)
	}
	return failure
}

// readStack is the commits of the stack as it is now, newest first.
func readStack(ctx context.Context, repo string, reads reader) (stack []string, truncated bool, err error) {
	if reads.stashes == nil {
		return nil, false, errNoReader
	}
	list, err := reads.stashes(ctx, repo)
	if err != nil {
		return nil, false, err
	}
	for _, e := range list.Entries {
		stack = append(stack, e.Commit)
	}
	return stack, list.Truncated, nil
}

// lookForStash reads the stack for sha: present when it holds it, absent when it was read whole and does not. Both are
// false when the stack cannot say.
func lookForStash(ctx context.Context, repo string, reads reader, sha string) (present, absent bool) {
	stack, truncated, err := readStack(ctx, repo, reads)
	if err != nil {
		return false, false
	}
	present = slices.Contains(stack, sha)
	return present, !present && !truncated
}

// resolveStashEntry is the read right before a write that names an entry: the record still holds the commit and the stack
// holds it once. It returns the rank, or a *refusalError.
func resolveStashEntry(ctx context.Context, repo string, reads reader, common, sha string) (int, error) {
	refused := func(r gitgraph.Refusal) (int, error) {
		return 0, &refusalError{refusal: r, reread: RereadStashes}
	}
	if reads.owned == nil {
		return 0, checkRefusal(ctx, errNoReader)
	}
	owned, err := reads.owned(common)
	if err != nil {
		return 0, checkRefusal(ctx, err)
	}
	if !slices.ContainsFunc(owned, func(e stashmem.Entry) bool { return e.SHA == sha }) {
		return refused(gitgraph.ReasonRepositoryChanged)
	}
	stack, truncated, err := readStack(ctx, repo, reads)
	if err != nil {
		return 0, checkRefusal(ctx, err)
	}
	rank, found, unique := gitgraph.StashRank(stack, sha)
	switch {
	case !found && truncated:
		return refused(gitgraph.ReasonCheckFailed)
	case !found:
		return refused(gitgraph.ReasonStashGone)
	case !unique:
		return refused(gitgraph.ReasonRepositoryChanged)
	}
	return rank, nil
}

// droppedLine is the line git prints for a drop: the reference it was given and the full SHA of the commit.
var droppedLine = regexp.MustCompile(`(?m)^Dropped refs/stash@\{(0|[1-9][0-9]{0,5})\} \(([0-9a-f]{40}|[0-9a-f]{64})\)$`)

// parseStashDropped reads that line, whole and once. What cannot be read is never a success.
func parseStashDropped(stdout string) (rank int, sha string, ok bool) {
	found := droppedLine.FindAllStringSubmatch(stdout, 2)
	if len(found) != 1 {
		return 0, "", false
	}
	rank, err := strconv.Atoi(found[0][1])
	if err != nil {
		return 0, "", false
	}
	return rank, found[0][2], true
}
