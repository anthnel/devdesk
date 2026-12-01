package clusters

import "github.com/anthnel/devdesk/internal/cluster"

// ClustersListedMsg is the answer of one read of the list (Rule 109). Seq is the number of the read
// that produced it: an answer whose number is not the current one is dropped.
type ClustersListedMsg struct {
	Seq  int
	Rows []ClusterRow
	Err  error
	// Dedicated is what stands in ~/.kube under the dedicated names (cluster.ReadDedicatedFiles), read in
	// the same Cmd after a list that succeeded; nil when the list failed or the directory could not be
	// read. The creation form refuses a name by it.
	Dedicated map[string]cluster.DedicatedFile
}
