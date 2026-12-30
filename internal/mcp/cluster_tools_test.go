package mcp

import (
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

func useCluster(t *testing.T, b cluster.Backend, openErr error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	open, platform := openCluster, clusterPlatform
	t.Cleanup(func() { openCluster, clusterPlatform = open, platform })
	openCluster = func(string, cluster.Env) (cluster.Backend, error) { return b, openErr }
	clusterPlatform = func() cluster.Platform { return cluster.PlatformLinux }
}

func TestClustersListCarriesTheNodes(t *testing.T) {
	ref, err := cluster.ParseNewName("dev")
	if err != nil {
		t.Fatalf("ParseNewName: %v", err)
	}
	useCluster(t, clustertest.New(cluster.Cluster{Name: "dev", Ref: ref, Nodes: []cluster.Node{
		{Name: "dev-control-plane", ContainerID: "abc", Role: cluster.RoleControlPlane, Running: true,
			HostPorts: []cluster.HostPort{{Address: netip.MustParseAddr("127.0.0.1"), Port: 6443, Protocol: "tcp"}}},
		{Name: "dev-worker", ContainerID: "def", Role: cluster.RoleWorker},
	}}), nil)

	var out clustersListOut
	callTool(t, connect(t, testEnv(nil)), "clusters_list", nil, &out)

	if out.Context != "work" || len(out.Clusters) != 1 {
		t.Fatalf("answer = %+v", out)
	}
	c := out.Clusters[0]
	if c.Name != "dev" || c.State != "partial" || c.Origin != "other" || len(c.Nodes) != 2 {
		t.Errorf("cluster = %+v", c)
	}
	want := publishedPort{HostAddress: "127.0.0.1", HostPort: 6443, Protocol: "tcp"}
	if len(c.Nodes[0].Ports) != 1 || c.Nodes[0].Ports[0] != want {
		t.Errorf("ports = %+v, want %+v", c.Nodes[0].Ports, want)
	}
}

// What blocks the view is an error carrying its sentence, never an empty list.
func TestClustersListRefusesWithTheViewsSentence(t *testing.T) {
	useCluster(t, nil, cluster.ErrBackendNotLinked)

	message := callToolExpectingError(t, connect(t, testEnv(nil)), "clusters_list", nil)

	if !strings.Contains(message, cluster.ReasonNotLinked) {
		t.Errorf("error = %s, want %q", message, cluster.ReasonNotLinked)
	}
}

func TestClustersListKeepsTheCauseOfAFailedListForTheLog(t *testing.T) {
	fake := clustertest.New()
	fake.ListErr = errors.New("dial unix /run/secret.sock: refused")
	useCluster(t, fake, nil)

	message := callToolExpectingError(t, connect(t, testEnv(nil)), "clusters_list", nil)

	if !strings.Contains(message, cluster.MsgFailed) || strings.Contains(message, "secret.sock") {
		t.Errorf("error = %s, want the fixed sentence alone", message)
	}
}
