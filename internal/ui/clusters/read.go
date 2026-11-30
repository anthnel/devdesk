package clusters

import (
	"context"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
)

// listTimeout bounds one read of the list: an engine listing, a grouped inspect and one short process
// of the cluster tool. The detection the router makes has 10 s.
const listTimeout = 30 * time.Second

// requestPrerequisites asks the router for the verdict on the prerequisites. Without refresh a known
// answer is sent again and nothing runs; with it the tool is detected again.
func requestPrerequisites(refresh bool) tea.Cmd {
	return func() tea.Msg { return shared.ClusterPrerequisitesRequestMsg{Refresh: refresh} }
}

// startList numbers a new read and returns its Cmd, or nil when there is no backend to ask or the
// prerequisites block: no process starts when something stands in the way. It runs in Update and does
// no I/O.
func (m *Model) startList() tea.Cmd {
	if m.backend == nil || m.prereq == nil || m.prereq.Blocks() {
		return nil
	}
	m.listSeq++
	m.listing = true
	return listClustersCmd(m.listSeq, m.backend)
}

// listClustersCmd reads the list with the backend that was judged, then looks at the dedicated
// kubeconfig of each cluster (cluster.ReadOrigin: an os.Lstat, the file is never opened). A home
// directory that cannot be found leaves the origins unknown. It touches no model field (Rule 110).
func listClustersCmd(seq int, b cluster.Backend) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
		defer cancel()
		found, err := b.List(ctx)
		if err != nil {
			return ClustersListedMsg{Seq: seq, Err: err}
		}
		home, _ := os.UserHomeDir()
		rows := make([]ClusterRow, len(found))
		for i, c := range found {
			origin, path := cluster.ReadOrigin(home, c.Ref)
			rows[i] = ClusterRow{Cluster: c, Origin: origin, Kubeconfig: path}
		}
		return ClustersListedMsg{Seq: seq, Rows: rows}
	}
}
