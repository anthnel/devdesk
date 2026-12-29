package clusters

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// What the view knows about the creations and the deletions is the copy of the registry a jobs.ChangedMsg
// carries (D1): it never reads the registry, and derives the footer line and the activity column from the
// copy, with no timer. An operation belongs to the context it was started in, but the cluster lives on the
// engine, so a name is taken whatever the context (beingCreated, beingDeleted).

// clusterKinds are the kinds whose activity or failure a cluster row shows. A deletion is also what `:ws`,
// the file browser and the forge explorer do, so the kind alone is not enough: only the targets that start
// with clusterPrefix are about a cluster (isClusterTarget).
var clusterKinds = []jobs.Kind{jobs.KindProvision, jobs.KindDelete, jobs.KindStop, jobs.KindStart}

// clusterPrefix is the beginning of the registry identity of a cluster (cluster.Name.JobTarget); the other
// deletions have absolute paths or forge paths as targets.
const clusterPrefix = "cluster:"

// isClusterTarget reports whether a registry target names a cluster.
func isClusterTarget(target string) bool { return strings.HasPrefix(target, clusterPrefix) }

// handleJobsChanged keeps the copy of the registry and the context it was taken for, gives the rows the
// activity it implies, and, while the creation form is open, judges its name again: a creation that
// started elsewhere holds its name.
func (m Model) handleJobsChanged(msg jobs.ChangedMsg) (tea.Model, tea.Cmd) {
	m.runs = msg.Runs
	m.failures = slices.Clone(msg.Failures)
	m.jobsContext = msg.Context
	if !m.jobsFed {
		// The first registry a view sees is history: a view built after a failure (a context switch
		// rebuilds them all) does not say it again.
		m.failuresSeen = jobs.LatestFailureSeq(msg.Failures)
		m.jobsFed = true
	}
	m.releaseVanishedNames()
	m.refreshActivity()
	m.refreshForm()
	return m, nil
}

// heldName is a name held for one kind of operation of this view.
type heldName struct {
	kind jobs.Kind
	name string
}

// releaseVanishedNames frees the name of an operation this view started that the registry showed (queued or
// running) and no longer holds, when no outcome message came. That is a run the router abandoned: the lane was
// granted, then the run was cancelled from `:jobs` before the router handled its start, so nothing was created
// or deleted and no ClusterCreatedMsg or ClusterDeletedMsg exists to free the name. A name the registry has not
// shown yet is never freed: the confirmation holds it one message before the registry hears of the run, and an
// earlier run of the same name that ended is not this one. Update only.
func (m *Model) releaseVanishedNames() {
	m.inFlight = m.sweepNames(m.inFlight, jobs.KindProvision)
	m.deleting = m.sweepNames(m.deleting, jobs.KindDelete)
	m.sweepPowering()
}

// sweepPowering frees the names of a stop or a start the registry showed and no longer holds.
func (m *Model) sweepPowering() {
	for name, op := range m.powering {
		kind := powerKind(op)
		key := heldName{kind: kind, name: name}
		switch {
		case m.holds(kind, name):
			if !m.shown[key] {
				m.shown = withKey(m.shown, key, true)
			}
		case m.shown[key]:
			m.powering = maps.Clone(m.powering)
			delete(m.powering, name)
			m.shown = withKey(m.shown, key, false)
		}
	}
}

// sweepNames returns held without the names of kind that the registry showed and no longer holds, and
// records the ones it shows now. The maps are copied on write, as a Model is copied by value.
func (m *Model) sweepNames(held map[string]bool, kind jobs.Kind) map[string]bool {
	for name := range held {
		key := heldName{kind: kind, name: name}
		switch {
		case m.holds(kind, name):
			if !m.shown[key] {
				m.shown = withKey(m.shown, key, true)
			}
		case m.shown[key]:
			held = withKey(held, name, false)
			m.shown = withKey(m.shown, key, false)
		}
	}
	return held
}

// withKey returns a copy of set with key present or absent.
func withKey[K comparable](set map[K]bool, key K, present bool) map[K]bool {
	out := maps.Clone(set)
	if out == nil {
		out = map[K]bool{}
	}
	if present {
		out[key] = true
	} else {
		delete(out, key)
	}
	return out
}

// refreshActivity gives each row the state the first column shows (Rule 125): a creation of its
// cluster that runs or waits, a remembered failure of one, else what the tool says of the cluster. The
// row is found by the registry identity of its cluster, never by the name the tool printed.
func (m *Model) refreshActivity() {
	items := m.table.Items()
	if len(items) == 0 {
		return
	}
	rows := make([]ClusterRow, len(items))
	for i, row := range items {
		rows[i] = m.withActivity(row)
	}
	m.table.SetItems(rows)
}

// withActivity returns row with its activity resolved against the registry copy.
func (m Model) withActivity(row ClusterRow) ClusterRow {
	row.activity = components.RowState(m.rowQuery(row))
	row.pending = m.pendingWord(row.Cluster.Ref)
	return row
}

// rowQuery names the row for components.RowState and DescribeRow.
func (m Model) rowQuery(row ClusterRow) components.RowQuery {
	return components.RowQuery{
		Runs: m.runs, Failures: m.failures, Context: m.jobsContext,
		Target: row.Cluster.Ref.JobTarget(), Kinds: clusterKinds,
		Observed: observedCluster(row), ObservedText: m.clusterLine(row),
	}
}

// operation is one unfinished creation or deletion of a cluster and the context it was started in. cancelled
// and cancelledAt are the run's: it was asked to stop, and when (OC-64).
type operation struct {
	kind        jobs.Kind
	context     string
	item        jobs.Item
	cancelled   bool
	cancelledAt time.Time
}

// stopping reports a creation that runs and was asked to stop: the tool is being killed and what it made is
// being deleted. A queued creation that was asked to stop never ran, so there is nothing to stop.
func (o operation) stopping() bool {
	return o.kind == jobs.KindProvision && o.cancelled && o.item.State == jobs.ItemRunning
}

// pendingOperations lists the creations and deletions of a cluster that are queued or running, in the
// registry's order, whatever the context.
func (m Model) pendingOperations() []operation {
	var out []operation
	for _, run := range jobs.Unfinished(m.runs) {
		if !slices.Contains(clusterKinds, run.Kind) {
			continue
		}
		for _, item := range run.Items {
			if !item.State.Terminal() && isClusterTarget(item.Target) {
				out = append(out, operation{
					kind: run.Kind, context: run.Context, item: item,
					cancelled: run.Cancelled(), cancelledAt: run.CancelledAt(),
				})
			}
		}
	}
	return out
}

// holds reports whether an operation of that kind is queued or running for that name, in any context.
func (m Model) holds(kind jobs.Kind, name string) bool {
	if name == "" {
		return false
	}
	return slices.ContainsFunc(m.pendingOperations(), func(o operation) bool {
		return o.kind == kind && o.item.Target == clusterPrefix+name
	})
}

// beingCancelled reports whether a creation of that name runs and was asked to stop, in any context.
func (m Model) beingCancelled(name string) bool {
	return slices.ContainsFunc(m.pendingOperations(), func(o operation) bool {
		return o.stopping() && o.item.Target == clusterPrefix+name
	})
}

// beingCreated reports whether a creation of that name is queued or running, in any context.
func (m Model) beingCreated(name string) bool { return m.holds(jobs.KindProvision, name) }

// beingDeleted reports whether a deletion of that name is queued or running, in any context. A deletion of
// a directory that happens to have the name is not one (isClusterTarget).
func (m Model) beingDeleted(name string) bool { return m.holds(jobs.KindDelete, name) }

// operationWords are the words of the line of an operation, by kind: running, then waiting.
var operationWords = map[jobs.Kind]struct{ running, waiting string }{
	jobs.KindProvision: {"Creating", "Waiting to create"},
	jobs.KindDelete:    {"Deleting", "Waiting to delete"},
	jobs.KindStop:      {"Stopping", "Waiting to stop"},
	jobs.KindStart:     {"Starting", "Waiting to start"},
}

// operationLine says what is being created or deleted in the current context: the one that runs, else the
// first that waits, and how many others wait. It is the derived state of the footer, with no timer; the
// elapsed time counts from the moment the operation started running, not from its queueing, and it moves
// with the animation frame of the router, which keeps its chain while an operation is unfinished (R16).
// The name is untrusted text: it is drawn printable and cut. The duration always comes before the hint to
// :jobs, so a cut at the end of a narrow footer removes the hint and never the name or the time (R15). A
// creation that was asked to stop says so instead, counting from the key, and has no hint to :jobs: there is
// nothing left to do there (`K` is greyed).
func (m Model) operationLine() (components.Status, bool) {
	var here []operation
	for _, o := range m.pendingOperations() {
		if o.context == m.jobsContext {
			here = append(here, o)
		}
	}
	if len(here) == 0 {
		return components.Status{}, false
	}
	shown := 0
	if i := slices.IndexFunc(here, func(o operation) bool { return o.item.State == jobs.ItemRunning }); i >= 0 {
		shown = i
	}
	op := here[shown]
	name := theme.TruncateWidth(components.Printable(strings.TrimPrefix(op.item.Target, clusterPrefix)), maxNameCells)
	if op.stopping() {
		text := "Cancelling the creation of cluster '" + name + "' — " + theme.CompactDuration(now().Sub(op.cancelledAt)) +
			" · removing anything it made"
		if others := len(here) - 1; others > 0 {
			text += " · " + strconv.Itoa(others) + " more waiting"
		}
		return components.Status{Text: text, Activity: true}, true
	}
	words := operationWords[op.kind]
	text := words.waiting + " cluster '" + name + "' — another cluster operation runs first"
	if op.item.State == jobs.ItemRunning {
		text = words.running + " cluster '" + name + "' — " + theme.CompactDuration(now().Sub(op.item.RunningSince))
	}
	hint := " · see :jobs"
	if others := len(here) - 1; others > 0 {
		text += " · " + strconv.Itoa(others) + " more waiting"
	} else if op.item.State == jobs.ItemRunning {
		hint = " · runs in the background, see :jobs"
	}
	return components.Status{Text: text + hint, Activity: true}, true
}

// unreadFailure is the latest failure of a creation or a deletion of a cluster of this context whose
// number is above the one acknowledged by a key, if any (R18).
func (m Model) unreadFailure() (jobs.Failure, bool) {
	var latest jobs.Failure
	found := false
	for _, f := range m.failures {
		if !slices.Contains(clusterKinds, f.Kind) || !isClusterTarget(f.Target) || f.Context != m.jobsContext || f.Seq <= m.failuresSeen {
			continue
		}
		if !found || f.Seq > latest.Seq {
			latest, found = f, true
		}
	}
	return latest, found
}

// failureLine says again the failure of an operation that the user has not had the chance to read: the
// latest one of this context whose number is above the one acknowledged by a key (R18). It is derived on
// every render and has no timer: a message shown for three seconds is gone when the user comes back from
// another view. The failure of a clean-up after a stop is said by leftoverSentence, from the state of the list.
func (m Model) failureLine() (components.Status, bool) {
	latest, found := m.unreadFailure()
	if !found {
		return components.Status{}, false
	}
	if latest.Kind == jobs.KindProvision && latest.Detail == cluster.MsgCancelLeftover {
		if text, ok := m.leftoverSentence(strings.TrimPrefix(latest.Target, clusterPrefix)); ok {
			return components.Status{Text: text, Level: components.LevelError}, true
		}
	}
	if latest.Kind == jobs.KindProvision {
		if text, ok := m.routingFooter(strings.TrimPrefix(latest.Target, clusterPrefix), latest.Detail); ok {
			return components.Status{Text: text, Level: components.LevelError}, true
		}
	}
	return components.Status{Text: components.FailureEvent(latest.Kind, latest.Display, latest.Detail), Level: components.LevelError}, true
}

// acknowledgeShownFailure marks the unread failure as read, but only when the line the screen showed (shown,
// the text of status() taken before the key changed anything) is that failure: one the state of the engine, a
// notice at Error or the load of an empty table stands in front of was not read, so a key must not take it
// away. Update only.
func (m *Model) acknowledgeShownFailure(shown string) {
	latest, found := m.unreadFailure()
	if !found {
		return
	}
	if line, _ := m.failureLine(); shown == line.Text {
		m.failuresSeen = latest.Seq
	}
}

// handleCreated is the bilan of a creation. The name is free again whatever the outcome. A creation of
// another context says nothing here (its own context's view does) and reads nothing. A creation that was
// stopped says how it ended (handleCompensated, and one Info for a stop before the tool began); one that never
// ran says nothing (`:jobs` does). A success says the cluster is ready, or that it was created before the
// cancellation arrived, and, when the list is read again, moves the cursor onto it once the list comes back; a
// failure says the fixed sentence of its class and logs the cause. Either way the list is read again, since a
// failed creation may leave a cluster behind, and again later when nodes may still appear.
func (m Model) handleCreated(msg ClusterCreatedMsg) (tea.Model, tea.Cmd) {
	if m.inFlight[msg.Name.String()] {
		m.inFlight = withKey(m.inFlight, msg.Name.String(), false)
	}
	m.shown = withKey(m.shown, heldName{kind: jobs.KindProvision, name: msg.Name.String()}, false)
	if msg.Context != m.jobsContext {
		return m, nil
	}
	if msg.Undone {
		return m.handleCompensated(msg)
	}
	if isCancelled(msg.Err) {
		if !msg.Started {
			return m, nil
		}
		// Stopped before the tool began: nothing was made, and the line that said it was stopping is gone.
		return m, m.footer.Info(cancelledBilan(msg.Name))
	}
	var notice, later tea.Cmd
	if msg.Err == nil {
		notice = m.footer.Info(m.createdSentence(msg))
	} else {
		log.Printf("ERROR [ui/clusters] create %s: %s", msg.Name, cluster.LogText(msg.Err))
		text, routing := m.routingFooter(msg.Name.String(), msg.failureDetail())
		if !routing {
			text = components.FailureEvent(jobs.KindProvision, msg.Name.JobDisplay(), cluster.UserMessage(msg.Err))
		}
		notice = m.footer.Error(text)
		if cluster.NodesMayRemain(msg.Err) || errors.Is(msg.Err, context.DeadlineExceeded) {
			later = relistLaterCmd(relistAfter, msg.Name)
		}
	}
	read := m.startList()
	_, _, unrouted := cluster.RoutingOf(msg.Err) // the cluster is there
	if read != nil && (msg.Err == nil || unrouted) {
		m.selectAfterList = msg.Name.String()
	}
	return m, tea.Batch(notice, read, later)
}

// createdSentence is what a creation that succeeded says. A run the user asked to stop whose creation
// finished first is not "ready" to them: it says so, and that `D` deletes it.
func (m Model) createdSentence(msg ClusterCreatedMsg) string {
	name := msg.Name.String()
	if !m.latestRunCancelled(name, msg.Context) {
		return "Cluster '" + name + "' is ready — " + keymap.Copy + " copies the KUBECONFIG export"
	}
	lead := "Cluster '" + shownName(name) + "' was created before the cancellation arrived — "
	if m.withoutCreationsOf(name).deleteAvailabilityFor(msg.Name).Enabled() {
		return lead + keymap.Delete + " deletes it"
	}
	return lead + "delete it once " + keymap.Delete + " is available"
}

// withoutCreationsOf is a copy of the model whose registry copy holds no creation of that name. The outcome of
// a creation may reach the view before the registry's broadcast that ends its run, and a run still counted as
// being created or cancelled would grey `D` for the very creation that just ended: the availability asked of
// this copy is the one `D` will have once the registry has caught up.
func (m Model) withoutCreationsOf(name string) Model {
	m.runs = slices.DeleteFunc(slices.Clone(m.runs), func(run jobs.Run) bool {
		return run.Kind == jobs.KindProvision &&
			slices.ContainsFunc(run.Items, func(it jobs.Item) bool { return it.Target == clusterPrefix+name })
	})
	return m
}

// handleRelist is the delayed read: the same read as any other, started only when there is a backend
// to ask. When it is the one a compensation armed for 30 seconds later, its number is kept so that its
// answer, and only its answer, looks for a cluster that came back (noteReturns).
func (m Model) handleRelist(msg clustersRelistMsg) (tea.Model, tea.Cmd) {
	read := m.startList()
	name := msg.name.String()
	if seq, armed := m.awaitingReturn[name]; armed && seq == 0 {
		if read == nil {
			m.awaitingReturn = withoutValue(m.awaitingReturn, name)
		} else {
			m.awaitingReturn = withValue(m.awaitingReturn, name, m.listSeq)
		}
	}
	return m, read
}

// isCancelled reports an error that is a cancellation: the work never started or was stopped by its
// owner, which is no failure.
func isCancelled(err error) bool { return err != nil && errors.Is(err, context.Canceled) }

// handleDeleted is the bilan of a deletion. The name is free again whatever the outcome. A deletion of
// another context says nothing here (its own context's view does) and reads nothing. A cancellation says
// nothing (the deletion never started, `:jobs` says so). A success says the cluster was deleted, a failure
// says the fixed sentence of its class and logs the cause. Either way the list is read again at once: a
// failed deletion may leave a half-deleted cluster, and the list shows it as it is. A deletion that timed
// out is read again later too: the engine may still be removing nodes when the tool was stopped.
func (m Model) handleDeleted(msg ClusterDeletedMsg) (tea.Model, tea.Cmd) {
	name := msg.Name.String()
	if m.deleting[name] {
		m.deleting = withKey(m.deleting, name, false)
	}
	m.shown = withKey(m.shown, heldName{kind: jobs.KindDelete, name: name}, false)
	if isCancelled(msg.Err) || msg.Context != m.jobsContext {
		return m, nil
	}
	if msg.Err == nil {
		m.cameBack = withoutValue(m.cameBack, name)
		m.leftoverClass = withoutValue(m.leftoverClass, name)
	}
	var notice, later tea.Cmd
	if msg.Err == nil {
		notice = m.footer.Succeeded("Deleted cluster", components.ItemCluster, name)
	} else {
		log.Printf("ERROR [ui/clusters] delete %s: %s", msg.Name, cluster.LogText(msg.Err))
		notice = m.footer.Error(components.FailureEvent(jobs.KindDelete, msg.Name.JobDisplay(), cluster.UserMessage(msg.Err)))
		if cluster.ClassOf(msg.Err) == cluster.ClassTimeout {
			later = relistLaterCmd(relistAfter, msg.Name)
		}
	}
	read := m.startList()
	return m, tea.Batch(notice, read, later)
}
