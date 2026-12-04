package kind

import (
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// Contracts of the cluster tool against the real one, in a test VM (mise run cluster-contract). Nothing here
// runs in `go test`: every contract starts with requireEngine(t), which skips outside a cluster run and
// refuses in CI. They never spell an argument of the tool: they call the backend, whose argv is G4's.

// The tool answers `version` with the version of the line the VM is on: the first exchange of a recording.
func TestContractClusterToolAnswersItsVersion(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(time.Minute)
	defer cancel()
	var (
		tool cluster.Tool
		err  error
	)

	c.exchange("tool-version", "the version of the cluster tool", "version", nil, func() { tool, err = c.b.Detect(ctx) })

	if err != nil {
		t.Fatalf("Detect() = %v, want the tool to answer", err)
	}
	if tool.Version != c.toolVersion {
		t.Errorf("Detect().Version = %q, want %q, the one of the line of the VM", tool.Version, c.toolVersion)
	}
	if !tool.Tested(c.b.Capabilities()) {
		t.Errorf("version %q is not one of the tested ones %v: a bump of versions.env edits capabilities.go too", tool.Version, c.b.Capabilities().TestedVersions)
	}
}

// `get clusters` on a machine with no cluster: the only moment the list is empty, which is why contract.sh runs this
// contract alone and first. It lifts a hypothesis the code relies on and nobody measured: that the tool says nothing, and
// exits 0, when there is nothing to list.
func TestContractClusterListEmpty(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(time.Minute)
	defer cancel()
	var (
		list []cluster.Cluster
		err  error
	)

	ex := c.exchange("list-empty", "the list of clusters when there is none", "get", nil, func() { list, err = c.b.List(ctx) })

	if err != nil {
		t.Fatalf("List() = %v, want an empty list and no error", err)
	}
	if len(list) != 0 {
		t.Errorf("List() = %d cluster(s), want none: this contract runs before the node sentinel exists, on a restored VM", len(list))
	}
	if ex.Exit != 0 {
		t.Errorf("exit code = %d, want 0 for an empty list", ex.Exit)
	}
}
