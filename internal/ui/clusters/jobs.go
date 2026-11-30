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

// handleJobsChanged keeps the copy of the registry and the context it was taken for, and gives the
// rows the activity it implies.
func (m Model) handleJobsChanged(msg jobs.ChangedMsg) (tea.Model, tea.Cmd) {
	m.runs = msg.Runs
	m.failures = slices.Clone(msg.Failures)
	m.jobsContext = msg.Context
	m.refreshActivity()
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
// elapsed time counts from the moment the creation started running, not from its queueing. The name
// is untrusted text: it is drawn printable and cut.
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
	if others := len(here) - 1; others > 0 {
		text += " · " + strconv.Itoa(others) + " more waiting"
	}
	return components.Status{Text: text, Activity: true}, true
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
		notice = m.footer.Info("Cluster '" + msg.Name.String() + "' is ready")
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
