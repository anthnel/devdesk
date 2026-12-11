package gitview

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// F in the view (GG-22): fetch the remote of the upstream, then fast-forward the current branch and
// nothing else. It is the same action as F of `ws`, and the same code: Run is git.SyncContext, which
// `ws` calls too (with the token of the forge, which this view does not hold), so the remote, the
// executor, the refusals and the hardening are one. It is never `git pull`: the fast-forward is
// `merge --ff-only @{u}`, so `pull.rebase`, `pull.ff`, `branch.<b>.rebase` and
// `branch.<b>.mergeOptions` cannot make it a merge or a rebase, and no autostash exists
// (TestTheViewNeverPulls). The fetch moves no tag and deletes no reference (git.SyncContext).
//
// The key is the confirmation: the action never loses work (a fast-forward moves a branch to a
// commit that contains it, and a work tree with changes or a diverged branch is refused untouched), so
// no modal comes first. What the user sees before the action is the remote, which the footer names
// while the fetch runs ("Fetching origin...").
//
// Order: the key is greyed or lit by fetchAvailability (one reading for the header and the key);
// startWrite reads the platform, the registry and the display; the Precheck refuses a work tree with
// changes and a diverged branch from the display, with no process; the check right before the command
// (recheck.go: audit, files, status, HEAD, locks) holds the basis; and Run fetches, counts and merges
// in one Cmd with one result.

// handleFetch is the F key.
func (m Model) handleFetch(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if !a.Enabled() {
		return m.refuse(a)
	}
	t := m.tracking()
	if !t.Known || !t.RemoteKnown || !m.haveHead {
		// the references have not told which remote the upstream is on: say so, start nothing
		return m, reasonStateUnread.Post(&m.footer)
	}
	return m.startWrite(m.fetchWrite(t))
}

// fetchWrite is the Write of F, from copies of what the view displays (Rule 110): the branch, its
// upstream and the remote the references named.
func (m Model) fetchWrite(t tracking) Write {
	branch, upstream, remote := m.facts.Head.Branch, t.Upstream, t.Remote
	var outcome fetchOutcome
	return Write{
		Op:       keymap.ActFetch,
		Refs:     m.fetchRefs(branch, upstream, remote),
		Network:  &Network{Op: gitnet.Fetch, Remote: remote},
		Running:  "Fetching " + gitgraph.Subject(remote) + "...",
		Precheck: fetchPrecheck,
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return outcome.run(ctx, repo, branch, remote)
		},
		Say: func() string { return outcome.say(branch, remote) },
	}
}

// maxFetchLocks bounds the references of the remote whose lock the check looks for.
const maxFetchLocks = 256

// fetchRefs are the references whose lock the check before the write looks for: the branch the merge
// moves and the remote-tracking references the fetch writes, which are every `refs/remotes/<remote>/*`.
// The prefix cannot be probed (a lock is a file of a known name), so each one the references read
// know of is declared, the upstream first, at most maxFetchLocks: a reference the fetch creates, or one
// past the bound, is met by git itself, and the failure that says it cannot lock one is read as the
// registry's lock sentence (lockFailure).
func (m Model) fetchRefs(branch, upstream, remote string) []string {
	refs := []string{"refs/heads/" + branch, "refs/remotes/" + upstream}
	for _, r := range m.refs.Remotes {
		if len(refs) >= maxFetchLocks {
			break
		}
		if strings.HasPrefix(r.Name, remote+"/") && r.Full != refs[1] && gitlock.ValidRef(r.Full) {
			refs = append(refs, r.Full)
		}
	}
	return refs
}

// fetchPrecheck is the check startWrite makes before it numbers the operation: the same availability
// the header and the key read, read again, so a write asked for by another path than the key meets the
// same refusals. A reason of fetchAvailability is posted at Warn, as the key says it.
func fetchPrecheck(m Model) (gitgraph.Refusal, bool) {
	if a := m.fetchAvailability(); !a.Enabled() {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	return gitgraph.Refusal{}, false
}

// fetchRefusal is what greys F from what the view displays: a work tree with changes (staged,
// unstaged, untracked or in conflict: `merge --ff-only` may overwrite or refuse them, and a tool that
// fast-forwards over someone's edits has lost them) and a branch that has commits its upstream lacks
// and the other way round. The check right before the command holds that display (a status that moved
// is a refusal of its own) and the sync decides again from what it reads once it has fetched. The fetch
// is not started for either: a refused F touches nothing, the remote-tracking references included.
//
// The divergence is read from the remote-tracking references the view displays, which are as old as
// the last fetch: an upstream force-pushed backwards since can leave a branch that looks diverged
// refused until something fetches (F of ws does, and a fetch-only action is not delivered yet). The
// help of the view and the documentation say so.
func fetchRefusal(m Model) (gitgraph.Refusal, bool) {
	if m.statusInfo.Read && m.dirty() {
		paths, total := m.changedPaths()
		return gitgraph.LocalChanges(paths, total), true
	}
	if t := m.tracking(); t.HasCounts && t.Ahead > 0 && t.Behind > 0 {
		return gitgraph.Diverged(m.facts.Head.Branch, t.Upstream), true
	}
	return gitgraph.Refusal{}, false
}

// dirty says the status the view holds lists something: what git printed (Total, which counts the
// files past the cap of the Changes level) or an output it had to cut or could not read in full.
func (m Model) dirty() bool {
	d := m.statusInfo.Digest
	return d.Total > 0 || d.Entries > 0 || d.Truncated || d.Skipped > 0
}

// changedPaths is the files the Changes level holds, each once whatever the areas it is in, in the
// order the table shows them, and how many files git said there are.
func (m Model) changedPaths() (paths []string, total int) {
	seen := map[string]bool{}
	for _, row := range m.changes.Items() {
		if !row.all && !seen[row.File.Path] {
			seen[row.File.Path] = true
			paths = append(paths, row.File.Path)
		}
	}
	return paths, max(m.statusInfo.Digest.Total, len(paths))
}

// fetchOutcome is what Run learned and Say tells. It lives in the closure of one Write and is read
// and written by the one Cmd of that write, one step after the other.
type fetchOutcome struct {
	result git.SyncResult
}

// run is the sync: the one the workspaces' F runs, for the one remote the view displayed. A refusal
// of the sync, a failure of the fetch and a failure of the fast-forward are told apart because they
// are said apart: the first is a reason of the registry, the second is named as a network failure,
// the third never is.
func (o *fetchOutcome) run(ctx context.Context, repo, branch, remote string) (gitexec.Result, error) {
	res, err := git.SyncContext(ctx, repo, git.SyncOptions{Remote: remote})
	if err != nil {
		return syncFailure(err)
	}
	o.result = res
	if res.Outcome != git.SyncSkipped {
		return gitexec.Result{}, nil
	}
	// the sync fetched and then declined: the references moved, so everything is read again
	if res.Skip == git.SkipDiverged {
		return gitexec.Result{}, &refusalError{refusal: gitgraph.DivergedFetched(branch, res.Upstream), reread: RereadEverything}
	}
	if res.Skip == git.SkipUpstreamElsewhere {
		return gitexec.Result{}, &refusalError{refusal: gitgraph.RemoteNotFetchable(gitgraph.WhyUpstreamElsewhere), reread: RereadEverything}
	}
	// detached, no upstream, a dirty tree: none of these can be, the check right before the command
	// holds them. If one is, the repository is not what the view showed.
	return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
}

// say is the sentence of a success.
func (o *fetchOutcome) say(branch, remote string) string {
	if o.result.Outcome == git.SyncUpdated {
		return "Fast-forwarded " + gitgraph.Subject(branch) + ": " + components.Plural(o.result.Behind, "commit", "commits")
	}
	return "Fetched " + gitgraph.Subject(remote) + ": already up to date"
}

// syncFailure sorts what the sync returned. The fetch's own error goes up as the executor gave it,
// with what the command printed, so the failure is classified (network.go); a failure of the
// fast-forward or of a read is the repository's and never is.
func syncFailure(err error) (gitexec.Result, error) {
	switch {
	case errors.Is(err, git.ErrRemoteChanged):
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	case errors.Is(err, git.ErrRemoteNotConfigured):
		return gitexec.Result{}, &refusalError{refusal: gitgraph.RemoteNotFetchable(gitgraph.WhyRemoteNotConfigured)}
	case errors.Is(err, git.ErrInvalidRemoteName):
		return gitexec.Result{}, &refusalError{refusal: gitgraph.RemoteNotFetchable(gitgraph.WhyRemoteNameNotValid)}
	}
	var syncErr *git.SyncError
	if errors.As(err, &syncErr) {
		if syncErr.Step == git.StepFetch {
			return syncErr.Result, syncErr.Err
		}
		return syncErr.Result, &localStepError{err: syncErr.Err}
	}
	return gitexec.Result{}, &localStepError{err: err}
}
