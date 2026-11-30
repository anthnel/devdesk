package clusters

// ClustersListedMsg is the answer of one read of the list (Rule 109). Seq is the number of the read
// that produced it: an answer whose number is not the current one is dropped.
type ClustersListedMsg struct {
	Seq  int
	Rows []ClusterRow
	Err  error
}
