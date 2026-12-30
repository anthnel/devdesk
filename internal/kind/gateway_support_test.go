package kind

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// What the routing contracts (gateway_contract_test.go, ingress_contract_test.go) need: a contract file holds
// its scenarios only.

const (
	gatewayHTTPPort  = 18080
	gatewayHTTPSPort = 18443
	exampleHost      = "whoami.localhost"

	ingressHTTPPort  = 18081
	ingressHTTPSPort = 18443
	secureHost       = "secure.localhost" // the host of example-tls-ingress.yaml
)

// ingressLabRouting is the routing of the Ingress scenario.
func ingressLabRouting() cluster.Routing {
	return cluster.Routing{Mode: cluster.RoutingIngress, HTTPPort: ingressHTTPPort, HTTPSPort: ingressHTTPSPort}
}

// gatewayRouting is the routing of the scenario.
func labRouting() cluster.Routing {
	return cluster.Routing{Mode: cluster.RoutingGatewayAPI, HTTPPort: gatewayHTTPPort, HTTPSPort: gatewayHTTPSPort}
}

// gatewayObject is what the contract reads of a GatewayClass or a Gateway.
type gatewayObject struct {
	Status struct {
		Conditions []struct{ Type, Status string }
		Addresses  []struct{ Value string }
	}
}

func (o gatewayObject) has(condition string) bool {
	return slices.ContainsFunc(o.Status.Conditions, func(c struct{ Type, Status string }) bool {
		return c.Type == condition && c.Status == "True"
	})
}

// nodeGet reads objects with the client of the node, as JSON.
func (c *clusterContract) nodeGet(ctx context.Context, id string, into any, words ...string) {
	c.t.Helper()
	args := append([]string{"exec", id, "kubectl", "--kubeconfig", nodeKubeconfig, "get", "-o", "json"}, words...)
	out, err := c.engineOutput(ctx, args...)
	if err != nil {
		c.t.Fatalf("get %v: %v: %s", words, err, out)
	}
	if err := json.Unmarshal(out, into); err != nil {
		c.t.Fatalf("get %v: %v: %s", words, err, out)
	}
}

// nodeApply applies a manifest inside the node.
func (c *clusterContract) nodeApply(ctx context.Context, id string, manifest []byte) {
	c.t.Helper()
	failed, err := docker.ApplyInNode(ctx, id, nodeKubeconfig, manifest, 2*time.Minute)
	if failed != nil || err != nil {
		c.t.Fatalf("apply: %v, %v", failed, err)
	}
}

// networkNames is the networks of the engine.
func (c *clusterContract) networkNames(ctx context.Context) []string {
	c.t.Helper()
	out, err := c.engineOutput(ctx, "network", "ls", "--format", "{{.Name}}")
	if err != nil {
		c.t.Fatalf("network ls: %v: %s", err, out)
	}
	return strings.Fields(string(out))
}

// httpClient reaches the loopback without any proxy; roots, when given, is the only authority it trusts.
func httpClient(roots *x509.CertPool) *http.Client { return httpClientFor(roots, exampleHost) }

// httpClientFor is httpClient asking for the certificate of host.
func httpClientFor(roots *x509.CertPool, host string) *http.Client {
	transport := netproxy.NewTransport(noProxy)
	if roots != nil {
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12}
	}
	transport.DisableKeepAlives = true
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

// getOnce asks the example host on a routing port: nil for a 200 of the example application, served with the
// certificate der when it is given.
func getOnce(ctx context.Context, client *http.Client, scheme string, port int, der []byte) error {
	return getHost(ctx, client, scheme, exampleHost, port, der)
}

// getHost is getOnce for another host.
func getHost(ctx context.Context, client *http.Client, scheme, host string, port int, der []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if err != nil {
		return err
	}
	req.Host = host
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("Hostname:")) {
		return fmt.Errorf("%s answered %d, not the example application: %q", req.URL, resp.StatusCode, body)
	}
	if der != nil && (resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 || !bytes.Equal(resp.TLS.PeerCertificates[0].Raw, der)) {
		return fmt.Errorf("%s did not serve the certificate of the Secret", req.URL)
	}
	return nil
}

// eventually runs ask once a second until it succeeds or d elapsed.
func eventually(ctx context.Context, d time.Duration, ask func(context.Context) error) error {
	limited, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for {
		err := ask(limited)
		if err == nil {
			return nil
		}
		select {
		case <-limited.Done():
			return fmt.Errorf("no good answer in %s: %w", d, err)
		case <-time.After(time.Second):
		}
	}
}

func answersHTTP(ctx context.Context, d time.Duration) error {
	return eventually(ctx, d, func(ctx context.Context) error {
		return getOnce(ctx, httpClient(nil), "http", gatewayHTTPPort, nil)
	})
}

func answersHTTPS(ctx context.Context, d time.Duration, roots *x509.CertPool, der []byte) error {
	return eventually(ctx, d, func(ctx context.Context) error {
		return getOnce(ctx, httpClient(roots), "https", gatewayHTTPSPort, der)
	})
}

// selfSigned is a certificate for host made by the test, in DER and PEM, with its key.
func selfSigned(t testing.TB, host string) (der, certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: host},
		DNSNames:              []string{host},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err = x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return der, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw})
}

// statusOf is the status a routing port answers for host. No certificate is verified: it reads what the
// controller answers with its own, built-in one.
func statusOf(ctx context.Context, scheme, host string, port int) (int, error) {
	transport := netproxy.NewTransport(noProxy)
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, ServerName: host, MinVersion: tls.VersionTLS12} //nolint:gosec // the loopback of the lab, a status only
	transport.DisableKeepAlives = true
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if err != nil {
		return 0, err
	}
	req.Host = host
	resp, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// answersStatus waits until a routing port answers want for host.
func answersStatus(ctx context.Context, d time.Duration, scheme, host string, port, want int) error {
	return eventually(ctx, d, func(ctx context.Context) error {
		got, err := statusOf(ctx, scheme, host, port)
		if err == nil && got != want {
			err = fmt.Errorf("%s on port %d answered %d for %s, want %d", scheme, port, got, host, want)
		}
		return err
	})
}

// deleteRouted deletes the routed cluster of the run and checks that nothing of it is left: no file, no
// container, no volume, no network, no held port.
func (c *clusterContract) deleteRouted(ctx context.Context, req cluster.Request, volumes int, networks []string, ports ...int) {
	t := c.t
	t.Helper()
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
	for _, port := range ports {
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
}

// controllerPod is what a contract reads of a pod of the controller.
type controllerPod struct {
	Metadata struct{ UID string }
	Spec     struct{ NodeName string }
}

func (c *clusterContract) controllerPods(ctx context.Context, id string) []controllerPod {
	c.t.Helper()
	var pods struct{ Items []controllerPod }
	c.nodeGet(ctx, id, &pods, "-n", clusterrouting.Namespace, "pods")
	return pods.Items
}

// controllerGeneration is the generation of the Deployment of the controller: it moves with its spec.
func (c *clusterContract) controllerGeneration(ctx context.Context, id string) int64 {
	c.t.Helper()
	var deployment struct{ Metadata struct{ Generation int64 } }
	c.nodeGet(ctx, id, &deployment, "-n", clusterrouting.Namespace, "deployment", clusterrouting.Deployment)
	return deployment.Metadata.Generation
}
