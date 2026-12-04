package kind

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// One real cluster, from its creation to its deletion, on one engine and one line. A creation costs 70 to 130 s (a deletion 1 to 13 s)
// and failed up to one time in eight on the VMs: ONE is made, the second "cluster" of the story is the node sentinel
// contract.sh started (a container that carries the labels of a node: for the tool a cluster that is not ours).
// The steps are in order and each is a scenario of the recording; the creation goes through Backend.Create (the
// real path: the read of the clusters, the file layer, the tool, the private file) and is retried only for the one
// failure of a slow VM (createRetrying), the exchange kept being the attempt that worked. The cleanup of the run
// deletes by exact name whatever is left, failed or not (requireEngine registered it before any creation).
func TestContractClusterLifecycle(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(30 * time.Minute)
	defer cancel()
	var (
		before, afterDelete enginefixture.Exchange
		req                 cluster.Request
		volumes             int
	)

	if !t.Run("list-foreign", func(t *testing.T) {
		c := c.in(t)
		var (
			list []cluster.Cluster
			err  error
		)
		before = c.exchange("list-foreign", "the list when only the node sentinel exists", "get", nil, func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		// With HOME moved, the tool and the engine must still see the store the sentinel is in: otherwise nothing below proves anything.
		if err := requireSentinelListed(list, c.s.RunID); err != nil {
			t.Fatal(err)
		}
		c.requireOnlyTheSentinel(list)
	}) {
		return
	}

	if !t.Run("create-one-node", func(t *testing.T) {
		c := c.in(t)
		req = c.request("a")
		volumes = c.nodeVolumes()
		ex, err := c.createRecorded("create-one-node", "the creation of a cluster of one node with the default profile", req)
		if err != nil {
			t.Fatalf("Create() = %v", err)
		}
		info, statErr := os.Lstat(req.Kubeconfig) // by size only, never read (D194)
		switch {
		case statErr != nil:
			t.Errorf("the dedicated kubeconfig is not there: %v", statErr)
		case !info.Mode().IsRegular() || info.Mode().Perm() != 0o600:
			t.Errorf("the dedicated kubeconfig has mode %v, want a regular file of 0600", info.Mode())
		case info.Size() <= cluster.ResidueMaxBytes:
			t.Errorf("the dedicated kubeconfig has %d bytes, want more than %d: the residue of a deletion is not a kubeconfig", info.Size(), cluster.ResidueMaxBytes)
		}
		// The steps of the end of a creation that nobody measured: the wait ends with a check mark, then a line says how long it took.
		var waited bool
		for _, line := range strings.Split(string(ex.Stderr), "\n") {
			if step, ok := parseStepLine(line); ok && step.Text == "Waiting" && step.Mark == '✓' {
				waited = true
			}
		}
		if !waited {
			t.Error("stderr has no `✓ Waiting` step line: the end of a successful wait is not what the code reads")
		}
		if got := stepsIn(ex.Stderr); !slices.Contains(got, cluster.StepWaiting) || !slices.Contains(got, cluster.StepStartingControlPlane) {
			t.Errorf("stepsIn(stderr) = %v, want it to hold the waiting and the control plane steps", got)
		}
	}) {
		return
	}

	if !t.Run("list-one", func(t *testing.T) {
		c := c.in(t)
		var (
			list []cluster.Cluster
			err  error
		)
		c.exchange("list-one", "the list with the cluster of the run and the node sentinel", "get", nil, func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		i := slices.IndexFunc(list, func(l cluster.Cluster) bool { return l.Name == req.Name.String() })
		if i < 0 {
			t.Fatalf("List() = %d cluster(s), none is %s", len(list), req.Name)
		}
		nodes := list[i].Nodes
		if len(nodes) != 1 || nodes[0].Role != cluster.RoleControlPlane || !nodes[0].Running {
			t.Fatalf("nodes of %s = %+v, want one running control plane", req.Name, nodes)
		}
		var api bool
		for _, p := range nodes[0].HostPorts {
			api = api || (p.Address.IsLoopback() && p.Port != 0)
		}
		if !api {
			t.Errorf("the control plane publishes %+v, want the API server on the loopback", nodes[0].HostPorts)
		}
	}) {
		return
	}

	if !t.Run("create-name-taken", func(t *testing.T) {
		c := c.in(t)
		// Below the backend: Create answers a name that is listed before it starts the tool, so the tool's own refusal is asked for directly.
		kubeconfig, err := os.Lstat(req.Kubeconfig)
		if err != nil {
			t.Fatal(err)
		}
		var (
			out    outcome
			runErr error
		)
		c.exchange("create-name-taken", "the creation of a cluster whose name is taken", "create", nil, func() { out, runErr = c.rawCreate(req) })
		if runErr != nil {
			t.Fatalf("running the tool: %v", runErr)
		}
		if out.ExitCode == 0 {
			t.Errorf("the tool exited 0 for a name that is taken")
		}
		if verdict, failed := classifyCreate(req, capabilities.DefaultImage, out); !failed || verdict.Class != cluster.ClassNameTaken {
			t.Errorf("classifyCreate = %+v, %v, want a name taken: the words of the tool are not the ones the table measured", verdict, failed)
		}
		after, err := os.Lstat(req.Kubeconfig)
		if err != nil || after.Size() != kubeconfig.Size() || !after.ModTime().Equal(kubeconfig.ModTime()) {
			t.Errorf("the dedicated kubeconfig changed during a refused creation: %v, %v -> %v", err, kubeconfig.ModTime(), after)
		}
	}) {
		return
	}

	if !t.Run("delete-one-node", func(t *testing.T) {
		c := c.in(t)
		var err error
		c.exchange("delete-one-node", "the deletion of the cluster of one node", "delete", nil, func() { err = c.b.Delete(ctx, req.Name, req.Kubeconfig) })
		if err != nil {
			t.Fatalf("Delete() = %v", err)
		}
		if _, err := os.Lstat(req.Kubeconfig); !os.IsNotExist(err) {
			t.Errorf("the dedicated kubeconfig is still there after the deletion: %v", err)
		}
		if msg, enforced := volumesLeftBehind(c.s.Engine.Tool, volumes, c.nodeVolumes()); msg != "" {
			if enforced {
				t.Error(msg)
			} else {
				t.Logf("%s (not enforced on %s: the volumes of a node were never measured there)", msg, c.s.Engine.Tool)
			}
		}
		// The other cluster is what the story is about: deleting one leaves the other listed, its node running and intact.
		var list []cluster.Cluster
		afterDelete = c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if slices.ContainsFunc(list, func(l cluster.Cluster) bool { return l.Name == req.Name.String() }) {
			t.Errorf("%s is still listed after its deletion", req.Name)
		}
		if err := requireSentinelListed(list, c.s.RunID); err != nil {
			t.Error(err)
		}
		if !c.sentinelRuns() {
			t.Error("the node sentinel is not running after the deletion of the cluster of the run: the cleanup of a cluster reached another one")
		}
		if string(afterDelete.Stdout) != string(before.Stdout) {
			t.Errorf("the list after the deletion differs from the list before the creation: %q, %q", afterDelete.Stdout, before.Stdout)
		}
	}) {
		return
	}

	t.Run("delete-unknown", func(t *testing.T) {
		c := c.in(t)
		ghost := c.name("ghost")
		var err error
		ex := c.exchange("delete-unknown", "the deletion of a cluster that does not exist", "delete", nil, func() { err = c.b.Delete(ctx, ghost, c.kubeconfigOf(ghost)) })
		if err != nil || ex.Exit != 0 {
			t.Errorf("Delete(ghost) = %v, exit %d, want a success: a cluster the tool does not know is one it has nothing to delete", err, ex.Exit)
		}
		if _, err := os.Lstat(c.kubeconfigOf(ghost)); !os.IsNotExist(err) {
			t.Errorf("a dedicated kubeconfig exists for a cluster that never did: %v", err)
		}
	})
}
