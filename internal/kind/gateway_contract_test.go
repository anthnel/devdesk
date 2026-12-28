package kind

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/docker"
)

// A real cluster with Gateway API (DEVDESK-1076): one control plane and one worker, created by the backend with
// the routing ports 18080 and 18443, then used as the user page says (testdata of internal/clusterrouting), stopped,
// started and deleted. It runs first in file order and deletes its cluster: one real cluster at a time.
func TestContractClusterGatewayAPI(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(30 * time.Minute)
	defer cancel()
	var (
		req      cluster.Request
		cp       cluster.Node
		volumes  int
		networks []string
		der      []byte
		roots    *x509.CertPool
	)

	if !t.Run("create-gateway", func(t *testing.T) {
		c := c.in(t)
		var (
			list []cluster.Cluster
			err  error
		)
		c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if err := requireSentinelListed(list, c.s.RunID); err != nil {
			t.Fatal(err)
		}
		c.requireOnlyTheSentinel(list)
		req = c.requestWorkers("g", contractWorkers)
		req.Routing = labRouting()
		c.requests["g"] = req
		volumes = c.nodeVolumes()
		networks = c.networkNames(ctx)

		var logged bytes.Buffer
		previous := log.Writer()
		log.SetOutput(io.MultiWriter(previous, &logged))
		defer log.SetOutput(previous)
		start := time.Now()
		if _, err := c.createRecorded("create-gateway", "the creation of a cluster with workers and the ports of Gateway API", req); err != nil {
			t.Fatalf("Create() = %v, %s", err, cluster.LogText(err))
		}
		t.Logf("creation and install took %s", time.Since(start))
		// Create returns nil when the probe is skipped too: the log says which happened.
		if strings.Contains(logged.String(), "probe of the HTTP port skipped") || !strings.Contains(logged.String(), "Gateway API installed") {
			t.Errorf("the install did not probe the HTTP port: %q", logged.String())
		}
	}) {
		return
	}

	if !t.Run("installed", func(t *testing.T) {
		c := c.in(t)
		nodes := c.nodesOfRun(ctx, req.Name)
		i := slices.IndexFunc(nodes, func(n cluster.Node) bool { return n.Role == cluster.RoleControlPlane })
		if len(nodes) != 1+contractWorkers || i < 0 {
			t.Fatalf("nodes = %+v, want 1 control plane and %d worker(s)", nodes, contractWorkers)
		}
		cp = nodes[i]
		for _, port := range []uint16{gatewayHTTPPort, gatewayHTTPSPort} {
			if !slices.ContainsFunc(cp.HostPorts, func(p cluster.HostPort) bool {
				return p.Port == port && p.Address == cluster.RoutingListenAddress()
			}) {
				t.Errorf("the control plane publishes %+v, want %d on the loopback", cp.HostPorts, port)
			}
		}
		var class, gateway gatewayObject
		c.nodeGet(ctx, cp.ContainerID, &class, "gatewayclass", clusterrouting.GatewayClassName)
		c.nodeGet(ctx, cp.ContainerID, &gateway, "-n", clusterrouting.GatewayNamespace, "gateway", clusterrouting.GatewayName)
		if !class.has("Accepted") {
			t.Errorf("the GatewayClass is not Accepted: %+v", class.Status)
		}
		if !gateway.has("Programmed") || len(gateway.Status.Addresses) != 1 || gateway.Status.Addresses[0].Value != "127.0.0.1" {
			t.Errorf("the Gateway is not Programmed at 127.0.0.1: %+v", gateway.Status)
		}
		var services struct {
			Items []struct {
				Metadata struct{ Name, Namespace string }
				Spec     struct{ Type string }
			}
		}
		c.nodeGet(ctx, cp.ContainerID, &services, "services", "-A")
		if len(services.Items) == 0 {
			t.Fatal("no Service was listed: the check of the types would pass on nothing")
		}
		for _, s := range services.Items {
			if s.Spec.Type == "LoadBalancer" {
				t.Errorf("Service %s/%s is of type LoadBalancer", s.Metadata.Namespace, s.Metadata.Name)
			}
		}
		// The nodeSelector: with a worker in the cluster the controller still runs on the control plane.
		var pods struct {
			Items []struct{ Spec struct{ NodeName string } }
		}
		c.nodeGet(ctx, cp.ContainerID, &pods, "-n", clusterrouting.Namespace, "pods")
		if len(pods.Items) != 1 || pods.Items[0].Spec.NodeName != cp.Name {
			t.Errorf("the controller pods = %+v, want one on %s", pods.Items, cp.Name)
		}
	}) {
		return
	}

	if !t.Run("http-route", func(t *testing.T) {
		c := c.in(t)
		c.nodeApply(ctx, cp.ContainerID, []byte(exampleApp))
		failed, err := docker.RolloutInNode(ctx, cp.ContainerID, nodeKubeconfig, "default", "whoami", 5*time.Minute)
		if failed != nil || err != nil {
			t.Fatalf("the example application did not roll out: %v, %v", failed, err)
		}
		c.nodeApply(ctx, cp.ContainerID, []byte(exampleHTTPRoute))
		if err := answersHTTP(ctx, time.Minute); err != nil {
			t.Error(err)
		}
	}) {
		return
	}

	if !t.Run("tls-route", func(t *testing.T) {
		c := c.in(t)
		var certPEM, keyPEM []byte
		der, certPEM, keyPEM = selfSigned(t, exampleHost)
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		roots = x509.NewCertPool()
		roots.AddCert(parsed)
		secret := fmt.Sprintf("apiVersion: v1\nkind: Secret\nmetadata: {name: my-tls, namespace: default}\ntype: kubernetes.io/tls\ndata:\n  tls.crt: %s\n  tls.key: %s\n",
			base64.StdEncoding.EncodeToString(certPEM), base64.StdEncoding.EncodeToString(keyPEM))
		c.nodeApply(ctx, cp.ContainerID, []byte(secret))
		c.nodeApply(ctx, cp.ContainerID, []byte(exampleTLSGateway))
		if err := answersHTTPS(ctx, time.Minute, roots, der); err != nil {
			t.Error(err)
		}
	}) {
		return
	}

	if !t.Run("stop-start", func(t *testing.T) {
		c := c.in(t)
		stopper := c.stopper()
		stopCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		if err := stopper.Stop(stopCtx, req.Name); err != nil {
			t.Fatalf("Stop() = %v", err)
		}
		if err := getOnce(ctx, httpClient(nil), "http", gatewayHTTPPort, nil); err == nil {
			t.Error("the route answers while the cluster is stopped: what answers is not the cluster")
		}
		startCtx, cancelStart := context.WithTimeout(ctx, 4*time.Minute)
		defer cancelStart()
		if err := stopper.Start(startCtx, req.Name); err != nil {
			t.Fatalf("Start() = %v", err)
		}
		start := time.Now()
		if err := answersHTTP(ctx, 90*time.Second); err != nil {
			t.Fatalf("after the start: %v", err)
		}
		if err := answersHTTPS(ctx, 90*time.Second-time.Since(start), roots, der); err != nil {
			t.Fatalf("after the start: %v", err)
		}
		t.Logf("both routes answered %s after the start returned", time.Since(start).Round(time.Millisecond))
	}) {
		return
	}

	t.Run("delete-gateway", func(t *testing.T) {
		c := c.in(t)
		var err error
		c.observe("delete", func() { err = c.b.Delete(ctx, req.Name, req.Kubeconfig) })
		if err != nil {
			t.Fatalf("Delete() = %v", err)
		}
		if _, err := os.Lstat(req.Kubeconfig); !os.IsNotExist(err) {
			t.Errorf("the dedicated kubeconfig is still there after the deletion: %v", err)
		}
		left, err := c.engineOutput(ctx, "ps", "-a", "--quiet", "--filter", "label="+labelCluster+"="+req.Name.String())
		if err != nil || len(bytes.TrimSpace(left)) != 0 {
			t.Errorf("containers of the cluster after the deletion: %v: %q", err, left)
		}
		if msg, enforced := volumesLeftBehind(c.s.Engine.Tool, volumes, c.nodeVolumes()); msg != "" {
			if enforced {
				t.Error(msg)
			} else {
				t.Logf("%s (not enforced on %s)", msg, c.s.Engine.Tool)
			}
		}
		// The nodes share one network of the tool, which outlives a cluster; nothing else may appear.
		for _, n := range c.networkNames(ctx) {
			if n != "kind" && !slices.Contains(networks, n) {
				t.Errorf("the network %q was left behind", n)
			}
		}
		for _, port := range []int{gatewayHTTPPort, gatewayHTTPSPort} {
			l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err != nil {
				t.Errorf("port %d is still held after the deletion: %v", port, err)
				continue
			}
			_ = l.Close()
		}
		var list []cluster.Cluster
		c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		c.requireOnlyTheSentinel(list)
		if !c.sentinelRuns() {
			t.Error("the node sentinel is not running after the deletion of the cluster of the run")
		}
	})
}
