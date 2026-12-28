package workspaces

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// This view's knowledge of what is running is a snapshot the router hands it,
// and nothing else (D1). It replaced three maps — scanningPaths, syncingPaths,
// deletingPaths — and the syncRun that counted a batch alongside them.
//
// What the three maps could not do is the whole point: they knew only what this
// view had started. A scan launched on the same repository from `:sec` was
// invisible to busy(), so the guard let a second one through and the two wrote
// the same cache entry. The registry is one bookkeeping, so the guard now
// answers for work started anywhere.

// scanRun builds the run behind S, A and ctrl+a. Label is what `:jobs` shows,
// and the directory being worked in is what identifies the batch to a human.
func (m Model) scanRun(targets []string) jobs.Run {
	return jobs.NewRun(jobs.KindScan, command.ViewWorkspaces, "", m.runLabel(), targets...)
}

func (m Model) syncRun(targets []string) jobs.Run {
	return jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "", m.runLabel(), targets...)
}

func (m Model) deleteRun(target string) jobs.Run {
	return jobs.NewImmediateRun(jobs.KindDelete, command.ViewWorkspaces, "", pathBaseName(target), target)
}

// runLabel names a batch by the directory it was launched in.
func (m Model) runLabel() string {
	if m.currentPath != "" {
		return pathBaseName(m.currentPath)
	}
	return pathBaseName(m.getExpandedWorkspacesDir())
}

// handleJobsChanged takes the router's snapshot. It is the only writer of the
// two fields, and there is nothing to reconcile: the snapshot replaces what was
// held rather than being merged into it.
func (m Model) handleJobsChanged(msg jobs.ChangedMsg) (tea.Model, tea.Cmd) {
	m.jobs = msg.Runs
	m.failures = slices.Clone(msg.Failures)
	m.refreshRows()
	return m, nil
}

// handleFrameMsg takes the animation's frame: the blink phase, which the table
// reads at render, and the footer dot. No row is rebuilt.
func (m Model) handleFrameMsg(msg jobs.FrameMsg) (tea.Model, tea.Cmd) {
	m.table.SetBlinkPhase(msg.Blink)
	m.footer.SetBlinkPhase(msg.Blink)
	return m, nil
}

// liveRuns returns the runs this view is showing: the ones still going, whatever
// view started them.
//
// Not filtered by origin — that is the point. A scan `:sec` launched on a
// repository listed here spins on its row, because it is the same repository
// and the same work.
func (m Model) liveRuns() []jobs.Run {
	return jobs.Unfinished(m.jobs)
}

// itemState returns where a target stands in the live runs of a kind, and
// whether it is there at all.
func (m Model) itemState(kind jobs.Kind, target string) (jobs.ItemState, bool) {
	for _, run := range m.liveRuns() {
		if run.Kind != kind {
			continue
		}
		for _, item := range run.Items {
			if item.Target == target && !item.State.Terminal() {
				return item.State, true
			}
		}
	}
	return "", false
}

// working reports whether a target is queued or running under any kind.
func (m Model) working(target string) bool {
	for _, run := range m.liveRuns() {
		for _, item := range run.Items {
			if item.Target == target && !item.State.Terminal() {
				return true
			}
		}
	}
	return false
}

// anyWorking reports whether anything at all is going, which is what decides
// whether the footer's progress line carries a spinner.
func (m Model) anyWorking() bool { return len(m.liveRuns()) > 0 }

// workingKind reports whether a target is queued or running under one kind.
func (m Model) workingKind(kind jobs.Kind, target string) bool {
	_, ok := m.itemState(kind, target)
	return ok
}

// scanning, syncing and deleting are the three readings the rows need. They
// replace the three maps one for one, and they read the same source.
func (m Model) scanning(path string) bool { return m.workingKind(jobs.KindScan, path) }
func (m Model) syncing(path string) bool  { return m.workingKind(jobs.KindSync, path) }
func (m Model) deleting(path string) bool { return m.workingKind(jobs.KindDelete, path) }

// runningKind reports whether a target is being worked on right now under one
// kind. A queued item does not count: only a running one holds a cell's text.
//
// It reads jobs.ActiveOn, the source the row's dot is resolved from, so the
// fixed text and the dot filter on the same context and target key.
func (m Model) runningKind(kind jobs.Kind, target string) bool {
	for _, a := range jobs.ActiveOn(m.jobs, m.contextName, target, kind) {
		if a.Item.State == jobs.ItemRunning {
			return true
		}
	}
	return false
}

// ── The footer line (D9) ─────────────────────────────────────────────────────

// jobsStatusLine is what the footer says while work runs. The three forms and
// the reason for the third live with the shared implementation
// (components.JobsStatusLine) — the dashboard says the same sentence now, and
// two copies of a surrender would each be free to surrender differently.
func (m Model) jobsStatusLine() string {
	return sharedcomponents.JobsStatusLine(m.jobs, command.ViewWorkspaces)
}

// failureEvent is the 3-second Error for a failure the registry just recorded.
// The cause is the transition's fixed "<op> failed — check logs", never the raw
// error, which only the log carries (Rule 128).
func failureEvent(t jobs.Transition, target string) string {
	return sharedcomponents.FailureEvent(t.Kind, target, t.Detail)
}

// ── What each message tells the registry (jobs.Reporter) ─────────────────────
//
// The mapping lives here and not in the router: "a sync that was refused
// because the tree is dirty is a skip, and the reason is worth keeping" is this
// package's vocabulary, and a router that knew it would grow one branch per
// view.

// syncDetailUpdated marks the one settled outcome the item state cannot carry.
// A sync that fast-forwarded and one that had nothing to do are both done; the
// summary counts them apart, and this is the only thing that tells them apart.
const syncDetailUpdated = "updated"

func (m WorkspaceScanStartingMsg) Transition() jobs.Transition {
	// The cancel goes with the state that says the work started, which is the
	// only moment there is anything to stop (D7).
	return jobs.Transition{
		Kind: jobs.KindScan, Target: m.RepoPath,
		State: jobs.ItemRunning, Cancel: m.Cancel,
	}
}

func (m WorkspaceScanCompleteMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindScan, Target: m.RepoPath, State: jobs.ItemDone}
	if m.Error != nil {
		t.State = jobs.ItemFailed
		t.Detail = "scan failed — check logs"
	}
	return t
}

func (m WorkspaceSyncStartingMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindSync, Target: m.RepoPath, State: jobs.ItemRunning}
}

func (m WorkspaceSyncCompleteMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindSync, Target: m.RepoPath, State: jobs.ItemDone}
	switch {
	case git.ForgeRedirected(m.Error):
		// the forge redirected a fetch that carried the token, which never follows a redirect (DEVDESK-1031):
		// the one failure whose cause is said, since the user has something to do; the summary counts it by
		// this Detail (syncSummary)
		t.State = jobs.ItemFailed
		t.Detail = git.RedirectedCause
	case m.Error != nil:
		t.State = jobs.ItemFailed
		t.Detail = "sync failed — check logs"
	case m.Outcome == git.SyncSkipped:
		// A refusal is not a failure: the fetch happened, the merge did not,
		// and the reason is what the summary names one repository by.
		t.State = jobs.ItemSkipped
		t.Detail = m.Reason
	case m.Outcome == git.SyncUpdated:
		t.Detail = syncDetailUpdated
	}
	return t
}

func (m EntryDeletedMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindDelete, Target: m.Path, State: jobs.ItemDone}
	if m.Error != nil {
		t.State = jobs.ItemFailed
		t.Detail = "delete failed — check logs"
	}
	return t
}

// Compile-time proof that every progress message this view emits can be applied
// to the registry. A message added without one would be routed, would update
// the view, and would leave its row spinning for the life of the view — which
// is precisely the failure the registry exists to remove.
var (
	_ jobs.Reporter = WorkspaceScanStartingMsg{}
	_ jobs.Reporter = WorkspaceScanCompleteMsg{}
	_ jobs.Reporter = WorkspaceSyncStartingMsg{}
	_ jobs.Reporter = WorkspaceSyncCompleteMsg{}
	_ jobs.Reporter = EntryDeletedMsg{}
)

// ── The sync summary ─────────────────────────────────────────────────────────

// syncSummary is what the footer says once a sync batch has settled.
//
// It is posted as a footer message rather than derived like the progress line,
// and the difference is Rule 128's own: progress is a state, which is why it
// cannot carry a timer, and an outcome is an event, which is exactly what a
// footer message is. The old code derived both from one struct because they
// shared a function; once progress comes from the registry, they stop needing
// to be the same thing.
func (m Model) syncSummary(run jobs.Run) string {
	var updated, upToDate, skipped, failed, redirected int
	var firstSkipped, firstSkippedReason, firstFailed, firstRedirected string

	for _, item := range run.Items {
		switch {
		case item.State == jobs.ItemFailed && item.Detail == git.RedirectedCause:
			// said by its own part, which names what to do: not counted again among the failures
			redirected++
			if firstRedirected == "" {
				firstRedirected = pathBaseName(item.Target)
			}
		case item.State == jobs.ItemFailed:
			failed++
			if firstFailed == "" {
				firstFailed = pathBaseName(item.Target)
			}
		case item.State == jobs.ItemSkipped:
			// A cancellation lands here too, and its Detail says so: the
			// registry writes "cancelled" on an item that never ran, which
			// reads correctly in "1 skipped (api: cancelled)".
			skipped++
			if firstSkipped == "" {
				firstSkipped = pathBaseName(item.Target)
				firstSkippedReason = item.Detail
			}
		case item.Detail == syncDetailUpdated:
			updated++
		default:
			upToDate++
		}
	}

	var parts []string
	if redirected > 0 {
		// first: the footer is cut from its end, and this is the one failure the user can fix from here
		parts = append(parts, redirectedPart(redirected, firstRedirected))
	}
	if updated > 0 {
		parts = append(parts, sharedcomponents.Plural(updated, "repository", "repositories")+" updated")
	}
	if upToDate > 0 {
		parts = append(parts, strconv.Itoa(upToDate)+" up to date")
	}
	if skipped > 0 {
		parts = append(parts, strconv.Itoa(skipped)+" skipped ("+firstSkipped+": "+firstSkippedReason+")")
	}
	if failed > 0 {
		parts = append(parts, strconv.Itoa(failed)+" failed ("+firstFailed+") — check logs")
	}
	if m.syncTokenWithheld > 0 {
		parts = append(parts, sharedcomponents.Plural(m.syncTokenWithheld, "repository", "repositories")+" fetched without the forge token — check logs")
	}
	if m.syncUnreadable > 0 {
		parts = append(parts, sharedcomponents.Plural(m.syncUnreadable, "directory", "directories")+" unreadable — check logs")
	}
	if len(parts) == 0 {
		return "Nothing to sync"
	}
	return strings.Join(parts, " · ")
}

// redirectedPart is the part of the summary for the repositories whose forge redirected their remote's URL
// (DEVDESK-1031): the name of the first one, or how many, and what to do. Never the URL.
func redirectedPart(n int, first string) string {
	if n == 1 {
		return "The forge redirected the remote of " + first + ": set its final URL"
	}
	return "The forge redirected the remotes of " + strconv.Itoa(n) + " repositories: set their final URL"
}
