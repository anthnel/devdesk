package docker

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
)

// The contracts of OC-09a2 (DEVDESK-943), step 9 of plan OC-09a: they reach a real
// docker or podman in a test VM, never in `go test`, where requireEngine(t) skips
// them. They create resources, so they need the lab marks (the run id of
// contract.sh and /etc/dd/current) on top of the gate, and every call goes through
// the recording runner and its argv rule.

// A running container cannot be removed without force. The exit code and the
// words are what the engine says, so they are logged and not required: the
// codes measured on 2026-11-27 (docker 1, podman 2, docs/measurements/
// 2026-11-27-engines.md) differ, and a difference is noted in a dated measure, not
// turned into a failure here.
func TestContractRemovingARunningContainerIsRefused(t *testing.T) {
	c := requireEngine(t)
	id := c.container("c1")

	var err error
	ex := c.exchange("containers", "rm-running", "rm of a running container is refused", func() {
		err = RemoveContainer(id)
	})

	if err == nil {
		t.Fatalf("RemoveContainer(%s) = nil on a running container, want the engine to refuse it", id)
	}
	if ex.Exit == 0 {
		t.Errorf("exit code = 0 for a refused removal, want non-zero")
	}
	if len(bytes.TrimSpace(ex.Stderr)) == 0 {
		t.Errorf("stderr is empty, want the engine's reason")
	}
	t.Logf("%s %s %s: rm of a running container exits %d, stderr %q",
		c.s.Engine.Tool, c.s.Engine.Version, c.s.Engine.Mode, ex.Exit, strings.TrimSpace(string(ex.Stderr)))
}

// The cleanup of a run removes the resources of that run and nothing else, with a
// real engine: the self-check that completes the one of contract.sh (a container
// created with no label at all). Here the stranger is a container that DOES carry
// a label of the same key, with the value of another run.
func TestContractCleanupTouchesOnlyThisRun(t *testing.T) {
	c := requireEngine(t)
	mine := c.container("c1")
	other := c.sibling("x")
	foreign := other.container("f1")

	removed := c.cleanupNow()

	if !slices.Contains(removed, mine) {
		t.Errorf("cleanupNow() = %q, want it to have removed %s, which this run created", removed, mine)
	}
	if slices.Contains(removed, foreign) {
		t.Errorf("cleanupNow() = %q: it removed %s, which carries the label of another run", removed, foreign)
	}
	all, err := ListContainers(true)
	if err != nil {
		t.Fatalf("ListContainers(true) = %v", err)
	}
	var mineLeft, foreignLeft bool
	for _, ctr := range all {
		mineLeft = mineLeft || strings.HasPrefix(mine, ctr.ID)
		foreignLeft = foreignLeft || strings.HasPrefix(foreign, ctr.ID)
	}
	if mineLeft {
		t.Errorf("the container of this run, %s, is still there after the cleanup", mine)
	}
	if !foreignLeft {
		t.Errorf("the container of another run, %s, is gone: the cleanup touched what is not of its run", foreign)
	}

	// Its owner removes it, by its own label.
	if got := other.cleanupNow(); !slices.Contains(got, foreign) {
		t.Errorf("the sibling's cleanupNow() = %q, want it to have removed %s", got, foreign)
	}
}

// A container with a healthcheck, once it is healthy, is listed as running with the
// health in its status. The ps output has two things that move: how long ago the
// container started and was created, and its CreatedAt; the comparer leaves both out,
// and not the health, which waitHealthy has settled. The sentinel of contract.sh is on
// the list too (its id is redacted to a fixed role, its status carries a duration).
// OC-09b1 (DEVDESK-807), scenario containers/ps-health.
func TestContractPsReportsTheHealthOfAContainer(t *testing.T) {
	c := requireEngine(t)
	id := c.healthContainer("h1")
	c.waitHealthy(id)
	c.publicImageID() // ps may print the id of the image instead of its reference
	// The CreatedAt column and the status hold the day of the recording and how long ago: a recording
	// fixes them, and verifying compares the real output through the same two kinds.
	c.normalize(enginecontract.Durations, enginecontract.Timestamps)

	var (
		list []Container
		err  error
	)
	c.exchangeListing("container", enginecontract.Tolerating(enginecontract.Durations, enginecontract.Timestamps),
		"containers", "ps-health", "ps lists a container with a healthcheck once it is healthy", func() {
			list, err = ListContainers(true)
		})

	if err != nil {
		t.Fatalf("ListContainers(true) = %v", err)
	}
	got, found := findContainer(list, id)
	if !found {
		t.Fatalf("ListContainers(true) = %d container(s), none is %s, which this run started", len(list), id)
	}
	if got.State != "running" {
		t.Errorf("State = %q, want %q", got.State, "running")
	}
	if !strings.Contains(got.Status, "(healthy)") {
		t.Errorf("Status = %q, want it to carry (healthy)", got.Status)
	}
	if !got.Facts.HasAge {
		t.Errorf("Facts = %+v for the status %q, want the age ParseStatus reads", got.Facts, got.Status)
	}
}

// Inspecting a container that was removed is refused: the exit code and the words are
// what the engine says (docker 1, podman 125 are expected), so the contract requires a
// failure and the engine's reason, and the fixture holds the rest.
// OC-09b1 (DEVDESK-807), scenario containers/inspect-absent.
func TestContractInspectOfARemovedContainerIsRefused(t *testing.T) {
	c := requireEngine(t)
	id := c.container("c1")
	if err := forceRemoveContainerForTest(id); err != nil {
		t.Fatalf("forceRemoveContainerForTest(%s) = %v, want the container gone before it is inspected", id, err)
	}

	var err error
	ex := c.exchange("containers", "inspect-absent", "inspect of a container that was removed is refused", func() {
		_, err = InspectContainer(id)
	})

	if err == nil {
		t.Fatalf("InspectContainer(%s) = nil on a removed container, want the engine to refuse it", id)
	}
	if ex.Exit == 0 {
		t.Errorf("exit code = 0 for a refused inspect, want non-zero")
	}
	if !saysAny(ex.Stderr, "no such") {
		t.Errorf("stderr = %q, want the engine to say there is no such container", strings.TrimSpace(string(ex.Stderr)))
	}
	t.Logf("%s %s %s: inspect of a removed container exits %d, stderr %q",
		c.s.Engine.Tool, c.s.Engine.Version, c.s.Engine.Mode, ex.Exit, strings.TrimSpace(string(ex.Stderr)))
}

// The list of the Containers view reads the label that makes a container a node of a local
// cluster as a ninth field of the `ps` it already runs (ListContainersWith, DEVDESK-973): the
// template is the same on both engines (`.Label`, D203). A container of the run carries the label, another does not, and
// the sentinel of contract.sh is on the list too; the one `ps` must give the value back on the
// first, nothing on the others, and no Compose project on any. An engine that refuses the field
// makes ListContainersWith ask again without it, a second exchange: the contract then ends on
// "2 engine exchanges", which is the answer the recording is there to give.
// OC-86c (DEVDESK-973), scenario containers/ps-node-label.
func TestContractPsReadsTheNodeLabelOfAContainer(t *testing.T) {
	c := requireEngine(t)
	node := c.nodeContainer("n1")
	plain := c.container("p1")

	list := c.psWithNodeLabel("containers", "ps-node-label", "ps reads the node label of a container as a ninth field")

	for _, problem := range nodeLabelProblems(list, node, plain) {
		t.Error(problem)
	}
}
