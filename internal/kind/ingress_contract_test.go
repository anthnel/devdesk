package kind

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/docker"
)

// A real cluster with Ingress (DEVDESK-1093): one control plane and one worker, created by the backend with the
// routing ports 18081 and 18443, then used with the examples of the user page, stopped, started and deleted. Only
// an answer of 200 through an Ingress proves the controller's rights: a rollout and the probe of the backend both
// succeed with a rule missing (docs/measurements/2026-12-29-cluster-ingress.md).
func TestContractClusterIngress(t *testing.T) {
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

	if !t.Run("create-ingress", func(t *testing.T) {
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
		req = c.requestWorkers("i", contractWorkers)
		req.Routing = ingressLabRouting()
		c.requests["i"] = req
		volumes = c.nodeVolumes()
		networks = c.networkNames(ctx)

		var logged bytes.Buffer
		previous := log.Writer()
		log.SetOutput(io.MultiWriter(previous, &logged))
		defer log.SetOutput(previous)
		start := time.Now()
		if _, err := c.createRecorded("create-ingress", "the creation of a cluster with workers and the ports of Ingress", req); err != nil {
			t.Fatalf("Create() = %v, %s", err, cluster.LogText(err))
		}
		t.Logf("creation and install took %s", time.Since(start))
		// Create returns nil when the probe is skipped too: the log says which happened.
		if strings.Contains(logged.String(), "probe of the HTTP port skipped") || !strings.Contains(logged.String(), "Ingress installed") {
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
		for _, port := range []uint16{ingressHTTPPort, ingressHTTPSPort} {
			if !slices.ContainsFunc(cp.HostPorts, func(p cluster.HostPort) bool {
				return p.Port == port && p.Address == cluster.RoutingListenAddress()
			}) {
				t.Errorf("the control plane publishes %+v, want %d on the loopback", cp.HostPorts, port)
			}
		}
		var class struct {
			Metadata struct{ Annotations map[string]string }
			Spec     struct{ Controller string }
		}
		c.nodeGet(ctx, cp.ContainerID, &class, "ingressclass", clusterrouting.IngressClassName)
		if class.Spec.Controller != clusterrouting.IngressController ||
			class.Metadata.Annotations["ingressclass.kubernetes.io/is-default-class"] != "true" {
			t.Errorf("IngressClass = %+v, want the default class of %s", class, clusterrouting.IngressController)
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
		if pods := c.controllerPods(ctx, cp.ContainerID); len(pods) != 1 || pods[0].Spec.NodeName != cp.Name {
			t.Errorf("the controller pods = %+v, want one on %s", pods, cp.Name)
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
		c.nodeApply(ctx, cp.ContainerID, []byte(exampleIngress))
		if err := eventually(ctx, time.Minute, func(ctx context.Context) error {
			return getOnce(ctx, httpClient(nil), "http", ingressHTTPPort, nil)
		}); err != nil {
			t.Fatal(err)
		}
		if err := eventually(ctx, time.Minute, func(context.Context) error {
			var ing struct {
				Spec   struct{ IngressClassName string }
				Status struct {
					LoadBalancer struct{ Ingress []struct{ IP string } }
				}
			}
			c.nodeGet(ctx, cp.ContainerID, &ing, "-n", "default", "ingress", "whoami")
			if a := ing.Status.LoadBalancer.Ingress; ing.Spec.IngressClassName != clusterrouting.IngressClassName || len(a) != 1 || a[0].IP != "127.0.0.1" {
				return fmt.Errorf("Ingress = %+v, want the class %s and the address 127.0.0.1", ing, clusterrouting.IngressClassName)
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
		// An Ingress without tls is not served on the HTTPS port.
		if err := answersStatus(ctx, time.Minute, "https", exampleHost, ingressHTTPSPort, http.StatusNotFound); err != nil {
			t.Error(err)
		}
	}) {
		return
	}

	if !t.Run("tls-route", func(t *testing.T) {
		c := c.in(t)
		var certPEM, keyPEM []byte
		der, certPEM, keyPEM = selfSigned(t, secureHost)
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		roots = x509.NewCertPool()
		roots.AddCert(parsed)
		generation, pod := c.controllerGeneration(ctx, cp.ContainerID), c.controllerPods(ctx, cp.ContainerID)

		secret := fmt.Sprintf("apiVersion: v1\nkind: Secret\nmetadata: {name: whoami-tls, namespace: default}\ntype: kubernetes.io/tls\ndata:\n  tls.crt: %s\n  tls.key: %s\n",
			base64.StdEncoding.EncodeToString(certPEM), base64.StdEncoding.EncodeToString(keyPEM))
		c.nodeApply(ctx, cp.ContainerID, []byte(secret))
		c.nodeApply(ctx, cp.ContainerID, []byte(exampleTLSIngress))

		if err := eventually(ctx, time.Minute, func(ctx context.Context) error {
			return getHost(ctx, httpClientFor(roots, secureHost), "https", secureHost, ingressHTTPSPort, der)
		}); err != nil {
			t.Fatal(err)
		}
		// Served on HTTPS only: the annotation keeps it off the HTTP port.
		if err := answersStatus(ctx, time.Minute, "http", secureHost, ingressHTTPPort, http.StatusNotFound); err != nil {
			t.Error(err)
		}
		// The controller was not touched to serve the certificate.
		if got := c.controllerGeneration(ctx, cp.ContainerID); got != generation || got == 0 {
			t.Errorf("Deployment generation = %d, was %d", got, generation)
		}
		if got := c.controllerPods(ctx, cp.ContainerID); len(got) != 1 || len(pod) != 1 || got[0].Metadata.UID != pod[0].Metadata.UID || got[0].Metadata.UID == "" {
			t.Errorf("controller pods = %+v, were %+v", got, pod)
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
		if err := getOnce(ctx, httpClient(nil), "http", ingressHTTPPort, nil); err == nil {
			t.Error("the route answers while the cluster is stopped: what answers is not the cluster")
		}
		startCtx, cancelStart := context.WithTimeout(ctx, 4*time.Minute)
		defer cancelStart()
		if err := stopper.Start(startCtx, req.Name); err != nil {
			t.Fatalf("Start() = %v", err)
		}
		start := time.Now()
		if err := eventually(ctx, 90*time.Second, func(ctx context.Context) error {
			return getOnce(ctx, httpClient(nil), "http", ingressHTTPPort, nil)
		}); err != nil {
			t.Fatalf("after the start: %v", err)
		}
		if err := eventually(ctx, 90*time.Second-time.Since(start), func(ctx context.Context) error {
			return getHost(ctx, httpClientFor(roots, secureHost), "https", secureHost, ingressHTTPSPort, der)
		}); err != nil {
			t.Fatalf("after the start: %v", err)
		}
		t.Logf("both routes answered %s after the start returned", time.Since(start).Round(time.Millisecond))
	}) {
		return
	}

	t.Run("delete-ingress", func(t *testing.T) {
		c.in(t).deleteRouted(ctx, req, volumes, networks, ingressHTTPPort, ingressHTTPSPort)
	})
}
