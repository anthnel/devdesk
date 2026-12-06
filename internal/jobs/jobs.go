// Package jobs holds what the application knows about work that outlives the
// moment it was started: a scan, a sync, a clone, a pull, a delete.
//
// Before it, four bookkeepings ran in parallel and none could see the others —
// workspaces kept three maps of paths, oci_resources a map of image names, the
// security inventory a flag per row, and the clone screen five states per
// repository. A scan started from `:sec` was therefore invisible to the `busy()`
// guard in `ws`, and the two wrote the same cache entry. Each of them also
// ran its own spinner chain, which is four chains to keep alive and four
// ways for one to die unnoticed.
//
// The registry is owned by the router and read by the views through a snapshot
// carried in a message — never through a shared pointer. See D1 in
// .claude/plans/jobs-registry.plan.md for why, and internal/app/jobs.go for the
// broadcast.
package jobs

import (
	"context"
	"time"

	"github.com/anthnel/devdesk/internal/command"
)

// Kind is what a run does. It decides the icon, the footer verb and — at
// poste 8 — whether the run can be cancelled at all.
type Kind string

const (
	KindScan   Kind = "scan"
	KindSync   Kind = "sync"
	KindClone  Kind = "clone"
	KindPull   Kind = "pull"
	KindCreate Kind = "create"
	KindDelete Kind = "delete"
	// KindIndex is the walk that lists everything a forge session can see
	// (internal/forgeindex). The router starts it when a session opens — no
	// view does — and it is the one kind with a single target that is not a
	// path the user picked, but the forge itself.
	KindIndex Kind = "index"
	// KindLifecycle is a stop, start, restart, pause, resume or delete applied to
	// several containers (OC-52, DEVDESK-867): one run, one target per container, in the
	// order of the preview.
	KindLifecycle Kind = "lifecycle"
	// KindProvision is a local cluster created from :clusters (OC-63a, DEVDESK-880): one run, one
	// target, `cluster:<name>`. A cluster deletion is a KindDelete run.
	KindProvision Kind = "provision"
	// KindStop and KindStart are the stop and the start of a local cluster (OC-70): one run, one target,
	// `cluster:<name>`.
	KindStop  Kind = "stop"
	KindStart Kind = "start"
	// KindGitWrite is a change the git view makes to a repository (GG-11, DEVDESK-915): a local write,
	// and the fetch and the push the view starts too (one type for "the git view changes a repository"):
	// one run, one target, the path of the repository, the one `ws` uses for its own rows, so what `ws` asks
	// busy() of the registry sees it and no second lock exists. The value is part of the contract the
	// MCP tools and `:jobs` read, and cannot change.
	KindGitWrite Kind = "git-write"
)

// Kinds returns every declared kind, in the order a view should offer them.
// It exists to be walked by a test: a kind without an icon or without a verb
// is a hole that only shows up on the screen that needed it.
func Kinds() []Kind {
	return []Kind{KindScan, KindSync, KindClone, KindPull, KindCreate, KindDelete, KindIndex, KindLifecycle, KindProvision, KindStop, KindStart, KindGitWrite}
}

// Cancellable reports whether stopping a run of this kind leaves the machine in
// a state the user asked for.
//
// The queue always stops — nothing further starts, whatever the kind — so this
// answers the narrower question of whether work already in flight can be cut.
// It is the table from D7, kept next to the kinds so a new kind cannot be added
// without answering it:
//
//	scan    yes  Trivy and Gitleaks read; cutting leaves nothing behind
//	pull    yes  a docker pull resumes by layer
//	sync    no   the queue stops, a fast-forward in flight is waited out
//	clone   no   a cut git clone leaves half a repository on disk
//	create  no   a request already sent cannot be un-sent
//	delete  no   half deleted is worse than deleted
//	index   yes  the walk only reads; a cut one leaves the previous index
//	lifecycle yes  the engine call carries the run's context; a cut call is reported as
//	               not processed, and the daemon may still finish what it was asked (OC-52)
//	provision  yes  the tool is killed by its context, then what it made is removed by one compensating delete, inside the cluster lane (OC-64)
//	stop       no   an engine call that went out is finished by the daemon whatever we cut (OC-70)
//	start      no   the nodes run once started; the wait for the API server only reads (OC-70)
//	git-write  no   a git command that went out is waited for, and what it made stays; esc in the git
//	                view is the one way to end it: it ends the process group and the place is kept
//	                until the result says what was made (GG-11, D220, D221)
//
// A run whose kind answers no still accepts Cancel: the queue stopping is worth
// having on its own. What the answer gates is whether a view offers the key on
// a single item (Rule 130 — greyed, with a named reason, never silent).
func (k Kind) Cancellable() bool {
	return k == KindScan || k == KindPull || k == KindIndex || k == KindLifecycle || k == KindProvision
}

// Compensates reports whether stopping work of this kind in flight is followed by a step that
// removes what it made (OC-64): a cancelled creation is deleted before its lane is released. A
// view reads it to say so when the key is pressed, and to tell a clean-up that failed from a
// plain cancellation (Run.Leftover).
func (k Kind) Compensates() bool { return k == KindProvision }

// RefusesCancelOnceStarted reports whether cancelling a run of this kind once an item runs is refused by the
// callers that cannot say what the cut does (the MCP server): a cluster stop or start has nothing to cut and
// nothing to compensate, so a cancellation would only make the run read cancelled while the engine goes on;
// a git write is stopped by the git view alone (esc), which knows what the write made.
// A run still waiting for its turn is stopped like any queue. Every other kind keeps D7: the queue stops, and
// the work in flight is cut or waited out as Cancellable says.
func (k Kind) RefusesCancelOnceStarted() bool {
	return k == KindStop || k == KindStart || k == KindGitWrite
}

// Exclusive reports whether a run of this kind takes its targets alone: while one is unfinished, the
// router admits no run of any kind on those targets (the git view's writes: the work tree and the
// index of a repository are one resource, and a sync or a scan started by another view, or by an MCP
// call, must not run under a write). The refusal is made where runs are admitted (App.handleStartJobs).
func (k Kind) Exclusive() bool { return k == KindGitWrite }

// Verb is what a kind is called while it runs — present participle, English US
// (Rule 129). It lives here rather than in a view because two now say it: the
// footer of the view that launched the run, and the `:jobs` list.
//
// A kind that reaches the default is a kind added without answering this, which
// is what walking Kinds() in a test catches.
func (k Kind) Verb() string {
	switch k {
	case KindScan:
		return "Scanning"
	case KindSync:
		return "Syncing"
	case KindClone:
		return "Cloning"
	case KindPull:
		return "Pulling"
	case KindCreate:
		return "Creating"
	case KindDelete:
		return "Deleting"
	case KindIndex:
		return "Indexing"
	case KindLifecycle:
		return "Applying"
	case KindProvision:
		return "Creating"
	case KindStop:
		return "Stopping"
	case KindStart:
		return "Starting"
	case KindGitWrite:
		return "Writing"
	}
	return "Working"
}

// ItemState is where one target stands.
//
// queued and running are distinguished on purpose (D6): the semaphore already
// knows the difference, the clone screen already shows it, and "4 running, 8
// waiting" is the one sentence a jobs view exists to say. Collapsing them would
// make the clone screen the only honest view in the application.
type ItemState string

const (
	ItemQueued  ItemState = "queued"
	ItemRunning ItemState = "running"
	ItemDone    ItemState = "done"
	ItemSkipped ItemState = "skipped"
	ItemFailed  ItemState = "failed"
)

// Terminal reports whether the state is one the item will not leave.
func (s ItemState) Terminal() bool {
	return s == ItemDone || s == ItemSkipped || s == ItemFailed
}

// RunState is derived from the items, never stored. A field would be a second
// source of truth for a question the items already answer, and the two would
// drift the first time a transition was missed.
type RunState string

const (
	RunQueued    RunState = "queued"
	RunRunning   RunState = "running"
	RunDone      RunState = "done"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
)

// JobID identifies a run for the life of the session.
type JobID int

// Item is one target inside a run: a repository path, an image reference, a
// group path.
type Item struct {
	// Target is the identity transitions are addressed to, and it is unique
	// within a run.
	Target string
	// Display is what a view shows — a registry alias applied, a path
	// shortened. Empty means "show the target".
	Display string
	State   ItemState
	// Detail carries what the state alone cannot say: "already there", the
	// reason a scan failed.
	Detail string
	// RunningSince is when the registry first saw the item running, by its own clock: zero while the
	// item is queued and for one that never ran. It is what lets a footer say how long a creation
	// has been going without counting the wait for the cluster lane (Run.StartedAt includes it).
	RunningSince time.Time

	// cancel is unexported and deliberately does not travel: Snapshot clears it
	// on the copies it hands out, so a view holding a snapshot cannot stop a job
	// behind the router's back. Cancelling goes through Registry.Cancel, which
	// the owner runs — the same asymmetry as the snapshot itself (D1).
	cancel context.CancelFunc
}

// Name returns what a view should print for the item.
func (i Item) Name() string {
	if i.Display != "" {
		return i.Display
	}
	return i.Target
}

// Run is one batch of work, started in one go from one view.
type Run struct {
	ID   JobID
	Kind Kind
	// Origin is the view that started the run: where `:jobs` sends the user
	// back, and what decides whether a footer keeps its detailed line (D9).
	Origin command.ViewType
	// Context is stamped at launch and never re-read. It is what lets `:jobs`
	// filter on the current context instead of purging on a switch — which
	// would contradict keeping runs for the session (D8) — and it is what stops
	// a batch outliving a context switch from writing its results into the
	// wrong cache.
	Context string
	// Label names the run for a human: "~/work/perso", "nexus.example.com/team".
	Label     string
	Items     []Item
	StartedAt time.Time
	EndedAt   time.Time

	// cancelled records that someone asked for this run to stop. Without it a
	// cancelled run reads as done once its items settle, and a jobs view that
	// cannot tell "finished" from "you stopped it" is missing the one fact the
	// user is looking for.
	cancelled bool

	// cancelledAt is when the registry was first asked to stop the run, by its own clock; zero
	// until then. A run that is stopping is not settled, and how long it has been stopping is
	// what a view says (OC-64).
	cancelledAt time.Time

	// open says the target list is still being discovered (D3). An open run is
	// never finished, however its items stand: a clone whose walk has found
	// three repositories and cloned all three is not done — the walk is still
	// going, and settling it there would stop the animation chain and print a
	// summary the next repository contradicts.
	//
	// Every other kind knows its full list when it is admitted, which is what
	// makes "8 waiting" sayable at all (D10). The clone is the exception
	// because its walk *is* the work that finds them.
	open bool

	// cancel stops the run's queue. Cleared by Snapshot, like Item.cancel.
	cancel context.CancelFunc
}

// NewRun builds a run with every target queued. StartedAt is left to the
// registry, which stamps it when the run is admitted.
func NewRun(kind Kind, origin command.ViewType, contextName, label string, targets ...string) Run {
	items := make([]Item, len(targets))
	for i, target := range targets {
		items[i] = Item{Target: target, State: ItemQueued}
	}
	return Run{
		Kind:    kind,
		Origin:  origin,
		Context: contextName,
		Label:   label,
		Items:   items,
	}
}

// NewImmediateRun builds a single-target run whose item is already running.
//
// It is for work that goes out with its start message (a create, a delete):
// nothing queues in front of it, so showing the item as queued would be a lie
// for as long as the first transition takes to arrive.
func NewImmediateRun(kind Kind, origin command.ViewType, contextName, label, target string) Run {
	run := NewRun(kind, origin, contextName, label, target)
	run.Items[0].State = ItemRunning
	return run
}

// NewOpenRun builds a run whose targets are not known yet.
//
// It is the clone's shape and only the clone's: the walk that discovers
// repositories is itself the slow part, so a run that waited for the full list
// would show nothing for the minutes that matter. Targets arrive through
// Registry.Discover, and Registry.Seal says there will be no more.
func NewOpenRun(kind Kind, origin command.ViewType, contextName, label string) Run {
	return Run{
		Kind:    kind,
		Origin:  origin,
		Context: contextName,
		Label:   label,
		open:    true,
	}
}

// Open reports whether the run is still discovering its targets.
func (r Run) Open() bool { return r.open }

// WithDisplay names how one target should be printed. It is separate from
// NewRun because only some kinds have one — an image reference goes through a
// registry alias, a repository path does not.
func (r Run) WithDisplay(target, display string) Run {
	items := make([]Item, len(r.Items))
	copy(items, r.Items)
	for i := range items {
		if items[i].Target == target {
			items[i].Display = display
		}
	}
	r.Items = items
	return r
}

// State derives where the run stands from its items.
//
// The order of the three settled answers is the order in which they matter: a
// run that was cancelled reads cancelled even though its items failed for that
// very reason, and one failure is enough to make the whole run a failure.
func (r Run) State() RunState {
	var running, terminal, failed int
	for _, item := range r.Items {
		switch {
		case item.State == ItemRunning:
			running++
		case item.State.Terminal():
			terminal++
			if item.State == ItemFailed {
				failed++
			}
		}
	}

	// An open run is unsettled whatever its items say: more of them are coming.
	if r.open || terminal < len(r.Items) {
		if running > 0 || terminal > 0 {
			return RunRunning
		}
		return RunQueued
	}

	switch {
	case r.cancelled:
		return RunCancelled
	case failed > 0:
		return RunFailed
	default:
		return RunDone
	}
}

// Finished reports whether every item has settled. An empty *sealed* run is
// finished: there is nothing left for it to do, and reporting it as running
// would leave the animation chain alive forever. An empty *open* one is not — it
// has found nothing yet, which is where every clone starts.
func (r Run) Finished() bool {
	state := r.State()
	return state != RunRunning && state != RunQueued
}

// Cancelled reports whether the run was asked to stop, whether or not its items
// have settled yet.
func (r Run) Cancelled() bool { return r.cancelled }

// CancelledAt is when the run was first asked to stop, on the registry's clock; zero for a run
// nobody stopped.
func (r Run) CancelledAt() time.Time { return r.cancelledAt }

// Leftover reports a cancelled run of a kind that compensates whose clean-up failed: the item
// ended failed instead of skipped, so what the creation made may still be there (OC-64). Its
// State stays cancelled; this is the one fact the state does not carry.
func (r Run) Leftover() bool {
	if !r.Kind.Compensates() || r.State() != RunCancelled {
		return false
	}
	for _, it := range r.Items {
		if it.State == ItemFailed {
			return true
		}
	}
	return false
}

// Total is the first half of the "3/12" a footer prints.
func (r Run) Total() int { return len(r.Items) }

// Done is the second half. Both are derived rather than counted alongside,
// which is what removes the need for a scanRun struct beside the existing
// syncRun — the two were the same pair of integers maintained by hand.
//
// It counts the items that have settled, whichever way they settled: a skipped
// repository and a failed one are both finished with, which is what a progress
// line reports on.
func (r Run) Done() int {
	n := 0
	for _, item := range r.Items {
		if item.State.Terminal() {
			n++
		}
	}
	return n
}

// Stoppable reports whether asking this run to stop would change anything.
//
// It is D7 read as a question about *this* run rather than about its kind,
// which is what a view needs to decide whether to offer the key (Rule 130):
//
//   - a settled run has nothing left to stop;
//   - a kind whose work can be cut always has something — whatever is in flight;
//   - a run still discovering has its walk to stop, even with nothing queued;
//   - anything else can still have its queue stopped, if there is a queue.
//
// A delete falls through all four while it runs: one item, in flight, of a kind
// that must never be cut. That is the case the key is greyed for, and it is the
// reason this is a method rather than `!Finished()`. A create answers the same
// way and for the same reason.
//
// A run that was already asked to stop is not stoppable either: asking again changes nothing, and
// a creation being compensated must not be cut a second time (OC-64, D8).
func (r Run) Stoppable() bool {
	switch {
	case r.Finished(), r.cancelled:
		return false
	case r.Kind.Cancellable(), r.open:
		return true
	}
	for _, item := range r.Items {
		if item.State == ItemQueued {
			return true
		}
	}
	return false
}

// ItemStoppable reports whether one target can be stopped on its own.
//
// Narrower than Stoppable on purpose: stopping the run stops its queue whatever
// the kind, but cutting one target in flight is only offered where cutting
// leaves nothing behind (Kind.Cancellable). A half-written clone is the case
// that decides it. Once the run was asked to stop, no target is stoppable (Stoppable).
func (r Run) ItemStoppable(item Item) bool {
	return !item.State.Terminal() && r.Kind.Cancellable() && !r.cancelled
}

// Counts returns how many items sit in each state, for a view that wants to say
// more than "3/12".
func (r Run) Counts() map[ItemState]int {
	out := make(map[ItemState]int, 5)
	for _, item := range r.Items {
		out[item.State]++
	}
	return out
}

// FilterContext keeps the runs stamped with the given context.
//
// It is a function over a snapshot rather than a second registry method: the
// snapshot is what travels in the message, so this is where every view that
// needs the filter already has the data (D8).
func FilterContext(runs []Run, contextName string) []Run {
	out := make([]Run, 0, len(runs))
	for _, run := range runs {
		if run.Context == contextName {
			out = append(out, run)
		}
	}
	return out
}

// Unfinished keeps the runs that are still going.
func Unfinished(runs []Run) []Run {
	out := make([]Run, 0, len(runs))
	for _, run := range runs {
		if !run.Finished() {
			out = append(out, run)
		}
	}
	return out
}

// Remembered reports whether a failed item of this kind is kept in the
// registry's failure memory. Every kind is: a failure nobody saw is worth
// showing whatever the operation was.
func (k Kind) Remembered() bool { return true }

// CancelledDetail is the Detail of a queued item that `esc` skipped before it
// started; views read it to tell it from an item already on disk.
const CancelledDetail = "cancelled"
