package clusters

import (
	"context"
	"errors"
	"log"
	"os"
	"syscall"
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

// readOrigin, readDedicated and listContext are seams for the tests: the one call to cluster.ReadOrigin,
// the one to cluster.ReadDedicatedFiles and the context of one read.
var (
	readOrigin    = cluster.ReadOrigin
	readDedicated = cluster.ReadDedicatedFiles
	listContext   = func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), listTimeout)
	}
)

// listClustersCmd reads the list with the backend that was judged, then looks at the dedicated
// kubeconfig of each cluster (cluster.ReadOrigin: an os.Lstat, the file is never opened). A home
// directory that cannot be found leaves the origins unknown. The context is checked before each
// look, so a read whose deadline passed (or that was cancelled) does no more I/O and answers with the
// context's error; an os.Lstat that blocks on a hard NFS mount cannot be interrupted, which is a
// known limit. It touches no model field (Rule 110).
func listClustersCmd(seq int, b cluster.Backend) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := listContext()
		defer cancel()
		found, err := b.List(ctx)
		if err != nil {
			return ClustersListedMsg{Seq: seq, Err: err}
		}
		home, homeErr := os.UserHomeDir()
		rows := make([]ClusterRow, len(found))
		for i, c := range found {
			if err := ctx.Err(); err != nil {
				return ClustersListedMsg{Seq: seq, Err: err}
			}
			origin, path := readOrigin(home, c.Ref)
			rows[i] = ClusterRow{Cluster: c, Origin: origin, Kubeconfig: path}
		}
		return ClustersListedMsg{Seq: seq, Rows: rows, Dedicated: dedicatedOrNil(home, homeErr)}
	}
}

// dedicatedOrNil reads the dedicated kubeconfigs for a list that succeeded. A home directory that cannot
// be found or a directory that cannot be read leaves the answer nil and is logged, never shown: the engine
// decides at Create. The log holds a fixed word for the operation and the errno, never the text of the
// error: a *fs.PathError carries the path, so the home of the user and their name.
func dedicatedOrNil(home string, homeErr error) map[string]cluster.DedicatedFile {
	if homeErr != nil {
		return nil
	}
	found, err := readDedicated(home)
	if err != nil {
		log.Printf("ERROR [ui/clusters] dedicated kubeconfigs: %s", errnoText(err))
		return nil
	}
	return found
}

// errnoText is the errno of an error of the file system (`permission denied`) and nothing else, or
// `unreadable` for an error that carries none.
func errnoText(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno.Error()
	}
	return "unreadable"
}
