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
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// What the Gateway API contract (gateway_contract_test.go) needs: a contract file holds its scenarios only.

const (
	gatewayHTTPPort  = 18080
	gatewayHTTPSPort = 18443
	exampleHost      = "whoami.localhost"
)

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
func httpClient(roots *x509.CertPool) *http.Client {
	transport := netproxy.NewTransport(noProxy)
	if roots != nil {
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: exampleHost, MinVersion: tls.VersionTLS12}
	}
	transport.DisableKeepAlives = true
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

// getOnce asks the example host on a routing port: nil for a 200 of the example application, served with the
// certificate der when it is given.
func getOnce(ctx context.Context, client *http.Client, scheme string, port int, der []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if err != nil {
		return err
	}
	req.Host = exampleHost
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
