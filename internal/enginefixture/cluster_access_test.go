package enginefixture_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// Support for the tests of the cluster tool fixtures: a fixture of the cluster
// tool (kind) says which engine it ran on in a "provider" header, may carry what
// the tool read on its standard input, and its output carries a closing line and
// durations that move at every run.
//
// The file format (headers in this order, the new ones in capitals):
//
//	tool, version, mode, PROVIDER, recorded, scenario, redacted, record,
//	recorded-by, argv, STDIN, exit, stdout, stderr
//
// "# provider: <docker|podman> <version>" is required when the tool is kind and
// refused for an engine; the file name is
// <scenario>--kind-<version>-<provider>-<provider version>-<mode>.cli. "# stdin:
// <n> bytes, text|base64" is written only for a non-empty stdin, with the same
// encoding rules as the two other streams, and the body holds "--- stdin" before
// "--- stdout".

const (
	clusterName   = "create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli"
	clusterConfig = "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnodes:\n- role: control-plane\n" +
		"  image: kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5\n"
	// clusterKubeconfig is the dedicated kubeconfig of the cluster the fixtures create.
	clusterKubeconfig = "/home/fixture-user/.kube/devdesk-ddc-fixture-run-a.yaml"
)

// clusterFooter is the end of a successful creation, as redacted: the closing line
// is the one that is different at every run.
const clusterFooter = "Set kubectl context to \"kind-ddc-fixture-run-a\"\n" +
	"You can now use your cluster with:\n" +
	"\n" +
	"kubectl cluster-info --context kind-ddc-fixture-run-a --kubeconfig " + clusterKubeconfig + "\n" +
	"\n"

// clusterStderr is the log of a creation as the recorder stores it.
const clusterStderr = "Creating cluster \"ddc-fixture-run-a\" ...\n" +
	" ✓ Ensuring node image (kindest/node:v1.37.0) 🖼\n" +
	" ✓ Preparing nodes 📦 \n" +
	" ✓ Writing configuration 📜 \n" +
	" ✓ Starting control-plane 🕹\ufe0f \n" +
	" ✓ Installing CNI 🔌 \n" +
	" ✓ Installing StorageClass 💾 \n" +
	" ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳ \n" +
	" • Ready after 0s 💚\n" +
	clusterFooter + "<closing line>\n"

// cl describes a cluster tool fixture; clusterText writes it as the format does.
type cl struct {
	kindVersion, provTool, provVersion, mode string
	scenario, redacted, recordedBy, record   string
	argv                                     []string
	stdin                                    []byte
	exit                                     int
	stdout, stderr                           []byte
}

// defaultCl is a creation of one node by kind 0.33.0 on podman 6.2.1 rootless.
func defaultCl() cl {
	return cl{
		kindVersion: "0.33.0", provTool: "podman", provVersion: "6.2.1", mode: "rootless",
		scenario: "create-one-node", redacted: "closing-line, go-durations, home, run",
		recordedBy: enginefixture.RecordedByClusterContract,
		argv: []string{"create", "cluster", "--name", "ddc-fixture-run-a",
			"--kubeconfig", clusterKubeconfig, "--config", "-", "--wait", "5m0s"},
		stdin:  []byte(clusterConfig),
		stderr: []byte(clusterStderr),
	}
}

// listCl is `get clusters`: no stdin.
func listCl() cl {
	c := defaultCl()
	c.scenario, c.redacted = "list-one", "none"
	c.argv, c.stdin, c.stderr = []string{"get", "clusters"}, nil, nil
	c.stdout = []byte("ddc-fixture-run-a\n")
	return c
}

// name is the file name the headers ask for.
func (c cl) name() string {
	return c.scenario + "--kind-" + c.kindVersion + "-" + c.provTool + "-" + c.provVersion + "-" + c.mode + ".cli"
}

func textSafeBytes(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r != '\n' && r != '\t' && (r < 0x20 || (r >= 0x7f && r <= 0x9f)) {
			return false
		}
	}
	return true
}

// wrap76 is canonical base64: padded, 76 columns per line.
func wrap76(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var lines []string
	for len(enc) > 76 {
		lines = append(lines, enc[:76])
		enc = enc[76:]
	}
	return strings.Join(append(lines, enc), "\n")
}

// streamOf is the header value and the body of a stream, as the format writes them.
func streamOf(data []byte) (header, body string) {
	if textSafeBytes(data) {
		return fmt.Sprintf("%d bytes, text", len(data)), string(data)
	}
	return fmt.Sprintf("%d bytes, base64", len(data)), wrap76(data)
}

func argvJSON(argv []string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(argv); err != nil {
		panic(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (c cl) text() string {
	var b strings.Builder
	header := func(k, v string) { fmt.Fprintf(&b, "# %s: %s\n", k, v) }
	header("tool", "kind")
	header("version", c.kindVersion)
	header("mode", c.mode)
	header("provider", c.provTool+" "+c.provVersion)
	header("recorded", "2026-12-04")
	header("scenario", "a test of "+c.scenario)
	header("redacted", c.redacted)
	if c.record != "" {
		header("record", c.record)
	}
	if c.recordedBy != "" {
		header("recorded-by", c.recordedBy)
	}
	header("argv", argvJSON(c.argv))
	if len(c.stdin) > 0 {
		in, _ := streamOf(c.stdin)
		header("stdin", in)
	}
	header("exit", fmt.Sprint(c.exit))
	outH, outB := streamOf(c.stdout)
	errH, errB := streamOf(c.stderr)
	header("stdout", outH)
	header("stderr", errH)
	b.WriteString("\n")
	if len(c.stdin) > 0 {
		_, body := streamOf(c.stdin)
		b.WriteString("--- stdin\n" + body + "\n")
	}
	b.WriteString("--- stdout\n" + outB + "\n--- stderr\n" + errB + "\n")
	return b.String()
}

// parseCluster parses a cluster fixture text under the name its headers ask for.
func parseCluster(t testing.TB, c cl) enginefixture.Fixture {
	t.Helper()
	f, err := enginefixture.Parse("cluster-tool", c.name(), []byte(c.text()))
	if err != nil {
		t.Fatalf("Parse(%s): %v", c.name(), err)
	}
	return f
}

// clusterFx is a parsed fixture of one configuration and scenario of the selection tests.
func clusterFx(t testing.TB, kindVersion string, prov enginefixture.Tool, provVersion string, mode enginefixture.Mode, scenario string) enginefixture.Fixture {
	t.Helper()
	c := defaultCl()
	if scenario == "list-one" {
		c = listCl()
	}
	c.kindVersion, c.provTool, c.provVersion, c.mode = kindVersion, string(prov), provVersion, string(mode)
	c.scenario = scenario
	return parseCluster(t, c)
}

// nameOf lists the names of fixtures, in order.
func namesOf(fixtures []enginefixture.Fixture) []string {
	out := make([]string, 0, len(fixtures))
	for _, f := range fixtures {
		out = append(out, f.Name)
	}
	return out
}
