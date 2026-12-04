// Package clusters is the `:clusters` screen: the local Kubernetes clusters on the machine and the
// state of their nodes (OC-62, DEVDESK-879). The clusters are the first level; → opens the nodes of the
// selected one, from the list already read.
//
// It lists and starts nothing. The backend and the verdict on the prerequisites come from the router
// (shared.ClusterPrerequisitesMsg), the list is read in a Cmd with that backend, once per entry into
// the view and once per ctrl+r, and the rows carry what the read learned about this machine. Every
// name the tool or the engine reports is untrusted text, drawn through components.Printable. No
// sentence of this package names the cluster tool (guard G10).
package clusters

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// ClusterRow is one listed cluster with what the read learned about it from this machine.
type ClusterRow struct {
	Cluster cluster.Cluster
	// Origin is a display, never a proof (cluster.ReadOrigin).
	Origin cluster.Origin
	// Kubeconfig is the dedicated path, "" when it cannot be computed. It is never read. It is
	// read from this machine at list time and carries no authority: `Y` (OC-66) and `D` (OC-65) must
	// never take it as an argument; they compute the path again and check it again when they act.
	Kubeconfig string

	// activity is what the first column shows: a creation of this cluster that runs or waits, a
	// remembered failure of one, else what the tool says of it. refreshActivity sets it (Rule 125).
	activity indicator.State
	// pending is `stopping` or `starting` while a stop or a start of this cluster runs (OC-70).
	pending string
}

// level is what the view shows: the clusters, or the nodes of one of them.
type level int

const (
	levelClusters level = iota
	levelNodes
)

// Model is the Clusters view.
type Model struct {
	// backend and prereq are the last answer of the router; prereq is nil until the first one, and
	// not knowing is not knowing it is a no.
	backend cluster.Backend
	prereq  *cluster.Prerequisites
	// noticed is the answer the Info of an untested version was posted for: the same answer
	// broadcast again (each entry into the view) does not post it again, a new detection does.
	noticed *shared.ClusterState

	// engineDown is the derived state of an engine that could not be asked at all (OC-24).
	engineDown components.EngineDown

	// listSeq numbers the reads: an answer carrying another number is dropped. listing is true while
	// the read of the current number is in flight; settled turns true once something has answered,
	// so a new view says it is loading until then.
	listSeq int
	listing bool
	settled bool

	// level is the table on screen. At levelNodes, openName is the Cluster.Name of the cluster whose
	// nodes nodeTable holds: they come from the rows of table, never from a read of their own.
	level    level
	openName string

	table     datatable.Model[ClusterRow]
	nodeTable datatable.Model[nodeRow]
	footer    components.FooterMessage

	// runs, failures and jobsContext are the copy of the registry the router last broadcast
	// (jobs.ChangedMsg) and the context it was taken for.
	runs        []jobs.Run
	failures    []jobs.Failure
	jobsContext string
	// selectAfterList is the cluster whose creation succeeded: the cursor goes onto it when the next
	// list arrives, once.
	selectAfterList string
	// profiles are the profiles of the context that are valid, in file order, and droppedProfiles how many
	// were left out; both are read when the view is built (OC-60a, OC-63a2).
	profiles        []cluster.Profile
	droppedProfiles int
	// dedicated is what the last list that succeeded found under the dedicated names in ~/.kube: the
	// creation form refuses a name by it without any I/O of its own.
	dedicated map[string]cluster.DedicatedFile
	// proxyPort is network.proxy_port of the context, 0 when it is unset or outside 1..65535: the create
	// form says a profile port that is DevDesk's proxy port (OC-61b2).
	proxyPort uint16
	// form is the creation form, nil while it is closed.
	form *createForm
	// failuresSeen is the highest failure number the user has had the chance to read, and jobsFed says
	// the view has seen the registry once: the first broadcast is history (R18).
	failuresSeen uint64
	jobsFed      bool
	// inFlight holds the names whose creation was started by this view and has no outcome yet: a name
	// is decided in the same Update that starts it, before the registry's broadcast says so. Copied on
	// write, since a Model is copied by value.
	inFlight map[string]bool
	// deleting holds the names whose deletion was started by this view and has no outcome yet, as inFlight
	// does for the creations (OC-65a). Copied on write.
	deleting map[string]bool
	// powering holds the names whose stop or start was started by this view and has no outcome yet.
	powering map[string]cluster.Operation
	// deleteModal is the confirmation that asks for the name of the cluster again, nil while it is closed;
	// deleteTarget is what it froze when it opened (OC-65b).
	deleteModal *components.TypedConfirmModal
	// copyChoice is the choice `Y` opens, nil while it is closed; copyTarget is the cluster it was opened on.
	copyChoice *components.ChoiceModal
	copyTarget *copyTarget
	// powerChoice is the choice `K` opens, nil while it is closed; powerTarget is what it froze (OC-70).
	powerChoice  *components.ChoiceModal
	powerTarget  *powerTarget
	deleteTarget *deleteTarget
	// leftoverClass is the class of the compensation that failed, by cluster name; awaitingReturn names the
	// clusters whose compensation worked and whose delayed read has not answered (0: the read is not started,
	// else the number of that read); cameBack names the ones that the delayed read listed again (OC-64a2). All
	// three are copied on write.
	leftoverClass  map[string]cluster.Class
	awaitingReturn map[string]int
	cameBack       map[string]bool
	// shown holds the held names (inFlight, deleting) the registry has shown as queued or running: a name
	// whose run vanished from the registry after that, with no outcome message, was abandoned and is freed
	// (releaseVanishedNames). Copied on write.
	shown map[heldName]bool

	width, height int
}

// Column indexes of the table: only the one the table opens sorted by is named.
const columnName = 1

// New builds the view.
func New(cfg *config.Config) Model {
	m := Model{
		table: datatable.New(datatable.Config[ClusterRow]{
			Columns:    columns(),
			SortColumn: columnName,
		}),
		nodeTable: newNodeTable(),
	}
	if cfg != nil {
		// A profile that does not validate is not offered; the form says how many were left out.
		m.profiles, _ = cfg.Kubernetes.Neutral()
		m.droppedProfiles = len(cfg.Kubernetes.Profiles) - len(m.profiles)
		// Range-checked as an int first: a conversion would wrap 65536+8080 onto 8080.
		if p := cfg.Network.ProxyPort; p >= 1 && p <= 65535 {
			m.proxyPort = uint16(p)
		}
	}
	return m
}

// columns describes the table: the activity column, then Name, Origin, Nodes and State. There is no
// API, engine or version column: the tool's version is in the header and every cluster listed is on
// the engine in use.
func columns() []datatable.Column[ClusterRow] {
	return []datatable.Column[ClusterRow]{
		datatable.IndicatorColumn(func(r ClusterRow) indicator.State { return r.activity }, restIcon, restStyle),
		{
			Title: "Name", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 48, Flex: 2,
			Cell:   func(r ClusterRow) string { return nameOf(r) },
			Less:   func(a, b ClusterRow) bool { return strings.ToLower(nameOf(a)) < strings.ToLower(nameOf(b)) },
			Search: func(r ClusterRow) string { return nameOf(r) },
		},
		{
			Title: "Origin", Sizing: datatable.SizingFixed, MinWidth: 8,
			Cell:   originCell,
			Style:  func(r ClusterRow) lipgloss.Style { return dimIf(originCell(r) == placeholder) },
			Less:   func(a, b ClusterRow) bool { return originRank(a.Origin) < originRank(b.Origin) },
			Search: originCell,
		},
		{
			Title: "Nodes", Sizing: datatable.SizingContent, MinWidth: 11,
			Cell:  nodesCell,
			Style: func(r ClusterRow) lipgloss.Style { return dimIf(nodesCell(r) == placeholder) },
			Less:  lessNodes,
			// No Search: "0/3 running" would make a filter on running find a stopped cluster; the
			// state word is what /running reads.
		},
		{
			Title: "State", Sizing: datatable.SizingFixed, MinWidth: 8,
			Cell:   stateCell,
			Style:  stateStyle,
			Less:   func(a, b ClusterRow) bool { return stateCell(a) < stateCell(b) },
			Search: stateCell,
		},
	}
}

// placeholder is the cell of a value there is nothing to say about: a dash, dimmed (Rule 122).
const placeholder = "-"

// nameOf is the name a row is drawn, searched and sorted by: untrusted text made printable.
func nameOf(r ClusterRow) string { return components.Printable(r.Cluster.Name) }

func originCell(r ClusterRow) string {
	if s := r.Origin.String(); s != "" {
		return s
	}
	return placeholder
}

// originRank puts the clusters DevDesk created first and the unknown ones last.
func originRank(o cluster.Origin) int {
	switch o {
	case cluster.OriginDevDesk:
		return 0
	case cluster.OriginOther:
		return 1
	}
	return 2
}

func nodesCell(r ClusterRow) string {
	running, total := r.Cluster.RunningNodes()
	if total == 0 {
		return placeholder
	}
	return strconv.Itoa(running) + "/" + strconv.Itoa(total) + " running"
}

// lessNodes orders by the nodes that run, then by the nodes there are.
func lessNodes(a, b ClusterRow) bool {
	ar, at := a.Cluster.RunningNodes()
	br, bt := b.Cluster.RunningNodes()
	if ar != br {
		return ar < br
	}
	return at < bt
}

func stateCell(r ClusterRow) string {
	if r.pending != "" {
		return r.pending
	}
	return string(r.Cluster.State())
}

func dimIf(dim bool) lipgloss.Style {
	if dim {
		return theme.DimStyle
	}
	return lipgloss.NewStyle()
}
