package kind

import (
	"net"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// A creation the tool refuses for a host port that something holds: the class DevDesk gives it and what it leaves
// behind (nothing: no node, no file). The port is held by this test, on the loopback, for the whole creation, and the
// request is the default profile plus that port; nothing else on the machine is touched.
func TestContractClusterCreateRefusedForATakenPort(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(10 * time.Minute)
	defer cancel()
	holder, err := net.Listen("tcp", "127.0.0.1:18081")
	if err != nil {
		t.Skipf("the port of the scenario is not free on this machine: %v", err)
	}
	defer func() { _ = holder.Close() }()
	req := c.request("port", cluster.PortMapping{HostPort: 18081, NodePort: 30081, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "tcp"})

	_, createErr := c.createRecorded("create-port-taken", "the creation of a cluster whose published host port is held", req)

	if cluster.ClassOf(createErr) != cluster.ClassPortTaken {
		t.Errorf("Create() = %v, class %v, want a refusal of class port taken", createErr, cluster.ClassOf(createErr))
	}
	list, err := c.b.List(ctx)
	if err != nil {
		t.Fatalf("List() = %v", err)
	}
	if slices.ContainsFunc(list, func(l cluster.Cluster) bool { return l.Name == req.Name.String() }) {
		t.Errorf("%s is listed after a refused creation: the failed attempt left nodes (the cleanup deletes them by name)", req.Name)
	}
	if _, err := os.Lstat(req.Kubeconfig); !os.IsNotExist(err) {
		t.Errorf("a dedicated kubeconfig exists after a refused creation: %v", err)
	}
}
