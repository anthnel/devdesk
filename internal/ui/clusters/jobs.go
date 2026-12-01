package clusters

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// What the view knows about the creations is the copy of the registry a jobs.ChangedMsg carries (D1):
// it never reads the registry, and derives the footer line and the activity column from the copy, with
// no timer. A creation belongs to the context it was started in, but the cluster lives on the engine,
// so a name is taken whatever the context (beingCreated).

// provisionKinds is the one kind whose activity or failure a cluster row shows.
var provisionKinds = []jobs.Kind{jobs.KindProvision}

// provisionPrefix is the beginning of the registry identity of a cluster (cluster.Name.JobTarget).
const provisionPrefix = "cluster:"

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
	m.refreshActivity()
	m.refreshForm()
	return m, nil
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
	return row
}

// rowQuery names the row for components.RowState and DescribeRow.
func (m Model) rowQuery(row ClusterRow) components.RowQuery {
	return components.RowQuery{
		Runs: m.runs, Failures: m.failures, Context: m.jobsContext,
		Target: row.Cluster.Ref.JobTarget(), Kinds: provisionKinds,
		Observed: observedCluster(row), ObservedText: m.clusterLine(row),
	}
}

// pendingCreations lists the creations that are queued or running, in the registry's order, whatever
// the context.
func (m Model) pendingCreations() []creation {
	var out []creation
	for _, run := range jobs.Unfinished(m.runs) {
		if run.Kind != jobs.KindProvision {
			continue
		}
		for _, item := range run.Items {
			if !item.State.Terminal() {
				out = append(out, creation{context: run.Context, item: item})
			}
		}
	}
	return out
}

// creation is one unfinished provision item and the context it was started in.
type creation struct {
	context string
	item    jobs.Item
}

// beingCreated reports whether a creation of that name is queued or running, in any context.
func (m Model) beingCreated(name string) bool {
	if name == "" {
		return false
	}
	return slices.ContainsFunc(m.pendingCreations(), func(c creation) bool {
		return c.item.Target == provisionPrefix+name
	})
}

// creationLine says what is being created in the current context: the one that runs, else the first
// that waits, and how many others wait. It is the derived state of the footer, with no timer; the
// elapsed time counts from the moment the creation started running, not from its queueing, and it moves
// with the animation frame of the router, which keeps its chain while a creation is unfinished (R16).
// The name is untrusted text: it is drawn printable and cut. The duration always comes before the hint to
// :jobs, so a cut at the end of a narrow footer removes the hint and never the name or the time (R15).
func (m Model) creationLine() (components.Status, bool) {
	var here []creation
	for _, c := range m.pendingCreations() {
		if c.context == m.jobsContext {
			here = append(here, c)
		}
	}
	if len(here) == 0 {
		return components.Status{}, false
	}
	shown := 0
	if i := slices.IndexFunc(here, func(c creation) bool { return c.item.State == jobs.ItemRunning }); i >= 0 {
		shown = i
	}
	item := here[shown].item
	name := theme.TruncateWidth(components.Printable(strings.TrimPrefix(item.Target, provisionPrefix)), maxNameCells)
	text := "Waiting to create cluster '" + name + "' — another cluster operation runs first"
	if item.State == jobs.ItemRunning {
		text = "Creating cluster '" + name + "' — " + theme.CompactDuration(now().Sub(item.RunningSince))
	}
	hint := " · see :jobs"
	if others := len(here) - 1; others > 0 {
		text += " · " + strconv.Itoa(others) + " more waiting"
	} else if item.State == jobs.ItemRunning {
		hint = " · runs in the background, see :jobs"
	}
	return components.Status{Text: text + hint, Activity: true}, true
}

// unreadFailure is the latest failure of a creation of this context whose number is above the one
// acknowledged by a key, if any (R18).
func (m Model) unreadFailure() (jobs.Failure, bool) {
	var latest jobs.Failure
	found := false
	for _, f := range m.failures {
		if f.Kind != jobs.KindProvision || f.Context != m.jobsContext || f.Seq <= m.failuresSeen {
			continue
		}
		if !found || f.Seq > latest.Seq {
			latest, found = f, true
		}
	}
	return latest, found
}

// failureLine says again the failure of a creation that the user has not had the chance to read: the
// latest one of this context whose number is above the one acknowledged by a key (R18). It is derived on
// every render and has no timer: a message shown for three seconds is gone when the user comes back from
// another view.
func (m Model) failureLine() (components.Status, bool) {
	latest, found := m.unreadFailure()
	if !found {
		return components.Status{}, false
	}
	return components.Status{Text: components.FailureEvent(jobs.KindProvision, latest.Display, latest.Detail), Level: components.LevelError}, true
}

// acknowledgeShownFailure marks the unread failure as read, but only when status() puts it on screen: one
// the state of the engine, a notice at Error or the load of an empty table stands in front of was not
// read, so a key must not take it away. Update only.
func (m *Model) acknowledgeShownFailure() {
	latest, found := m.unreadFailure()
	if !found {
		return
	}
	if line, _ := m.failureLine(); m.status().Text == line.Text {
		m.failuresSeen = latest.Seq
	}
}

// handleCreated is the bilan of a creation. The name is free again whatever the outcome. A creation of
// another context says nothing here (its own context's view does) and reads nothing. A cancellation says
// nothing (the creation never started, `:jobs` says so). A success says the cluster is ready and, when the
// list is read again, moves the cursor onto it once the list comes back; a failure says the fixed
// sentence of its class and logs the cause. Either way the list is read again, since a failed creation
// may leave a cluster behind, and again later when nodes may still appear.
func (m Model) handleCreated(msg ClusterCreatedMsg) (tea.Model, tea.Cmd) {
	if m.inFlight[msg.Name.String()] {
		m.inFlight = maps.Clone(m.inFlight)
		delete(m.inFlight, msg.Name.String())
	}
	if isCancelled(msg.Err) || msg.Context != m.jobsContext {
		return m, nil
	}
	var notice, later tea.Cmd
	if msg.Err == nil {
		notice = m.footer.Info("Cluster '" + msg.Name.String() + "' is ready — " + keymap.Copy + " copies the KUBECONFIG export")
	} else {
		log.Printf("ERROR [ui/clusters] create %s: %s", msg.Name, cluster.LogText(msg.Err))
		notice = m.footer.Error(components.FailureEvent(jobs.KindProvision, msg.Name.JobDisplay(), cluster.UserMessage(msg.Err)))
		if cluster.NodesMayRemain(msg.Err) || errors.Is(msg.Err, context.DeadlineExceeded) {
			later = relistLaterCmd(relistAfter, msg.Name)
		}
	}
	read := m.startList()
	if read != nil && msg.Err == nil {
		m.selectAfterList = msg.Name.String()
	}
	return m, tea.Batch(notice, read, later)
}

// handleRelist is the delayed read: the same read as any other, started only when there is a backend
// to ask.
func (m Model) handleRelist(clustersRelistMsg) (tea.Model, tea.Cmd) {
	read := m.startList()
	return m, read
}

// isCancelled reports an error that is a cancellation: the work never started or was stopped by its
// owner, which is no failure.
func isCancelled(err error) bool { return err != nil && errors.Is(err, context.Canceled) }

// operationLine says what is being created or deleted in the current context (OC-65a). Compile stub of
// the test-first step: it still says the creations only.
func (m Model) operationLine() (components.Status, bool) { return m.creationLine() }

// beingDeleted reports whether a deletion of that name is queued or running, in any context.
func (m Model) beingDeleted(name string) bool { return false }

// handleDeleted is the bilan of a deletion.
func (m Model) handleDeleted(msg ClusterDeletedMsg) (tea.Model, tea.Cmd) { return m, nil }
