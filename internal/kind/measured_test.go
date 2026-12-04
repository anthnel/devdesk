package kind

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/fixtureleak"
)

// OC-59b (DEVDESK-970, plan D53, D54): the texts the cluster tool printed, as a DATED GO TABLE,
// not versioned fixtures. The model is unavailable_probe_test.go and removal_probe_test.go of
// internal/docker (CLAUDE.md: "a dated table, not versioned fixtures"): the format of a `.cli`
// fixture names a tool docker or podman and a recorder synthetic or contract, so a hand-written
// `.cli` for the cluster tool would break `recorded-by`, count towards minVersionedFixtures or be
// refused; OC-68 extends the format and records real ones.
//
// Rules of the table:
//
//   - A text is added ONLY if it was measured. The source is the section of
//     docs/measurements/2026-11-30-cluster-kind.md ("the measurement" below), taken byte for
//     byte (the emoji, its variation selector, trailing spaces), with test values where the
//     measurement writes a placeholder (<name> is dev, a port is 18081, an address is
//     172.18.0.2, an identifier is 64 hex). A text a design needs and nobody measured is written
//     here with the words "not measured" and is never a base for a class (plan section 0).
//   - TestMeasuredTextsAreInTheMeasurement reads the measurement and fails on an anchor that is
//     not in it, so a typo in this table cannot pass for a measured text.
//   - TestMeasuredTextsLeakNothing runs the detectors of internal/fixtureleak on every text:
//     the table is not read by TestFixturesLeakNothing (which reads `*.cli` only).
//   - A filler that only fills a buffer says "filler, not measured" and is not in this table.
//
// 59b1 holds what the read side needs (the Podman preamble, the output of `get clusters`); 59b2
// adds the texts of `delete` (section 1 and 5) and 59b3a those of `create` (sections 1, 4, 6, 7 of
// the measurement and the sections of the complementary probe, docs/measurements/
// 2026-11-30-cluster-kind-probe.md, "the probe"), in measured_create_test.go. An entry names the file
// its anchors are in (File: "" is the measurement, probeFile the probe).

const (
	measurementDate = "2026-11-30"
	measurementFile = "../../docs/measurements/2026-11-30-cluster-kind.md"
	// probeFile is the complementary probe of the same day (OC-58, cases the first measure left open).
	probeFile = "../../docs/measurements/2026-11-30-cluster-kind-probe.md"

	// measuredPodmanPreamble: section 1, row "Podman (both lines)": two lines before everything,
	// on every call, not only create (also delete and get clusters). They name the provider.
	measuredPodmanPreamble = "using podman due to KIND_EXPERIMENTAL_PROVIDER\n" +
		"enabling experimental podman provider\n"

	// measuredGetClusters: section 6, row "kind get clusters": one name per line (p, q).
	// The measurement does not say how the lines end; one name and a line feed each is what a
	// program that prints names does, and the parser trims whatever is around them.
	measuredGetClusters = "p\nq\n"

	// measuredDeleteOneNode: section 1, "stderr of a delete" (exact, Docker): the two lines the
	// tool writes when it deletes a cluster of one node. Under Podman the preamble comes first.
	// <name> is dev. Exit 0.
	measuredDeleteOneNode = "Deleting cluster \"dev\" ...\n" +
		"Deleted nodes: [\"dev-control-plane\"]\n"

	// measuredDeleteUnknown: section 1 ("For a cluster that does not exist (every engine and
	// line)") and section 5 (last rows): one line, exit 0, nothing created but, when the
	// directory of --kubeconfig is missing, that directory.
	measuredDeleteUnknown = "Deleting cluster \"dev\" ...\n"

	// measuredEmptiedKubeconfig: section 5, row "Delete the only cluster of a file made by kind":
	// the file is kept, "now 28 bytes, `apiVersion: v1` and `kind: Config`, mode still `600`".
	// The measurement gives the two lines and the size, not the bytes: two lines each ending in a
	// line feed are 15 + 13 = 28 bytes, which is the only reading that fits (a test holds the
	// sum).
	measuredEmptiedKubeconfig = "apiVersion: v1\nkind: Config\n"

	// measuredVersion033 and measuredVersion032: the stdout of `kind version`, probe section 6
	// (nothing on stderr, exit 0, on any engine and with the engine stopped). They replace the
	// documented forms (go1.25.1, go1.24.0) the plan used before the probe.
	measuredVersion033 = "kind v0.33.0 go1.26.7 linux/amd64\n"
	measuredVersion032 = "kind v0.32.0 go1.26.3 linux/amd64\n"
)

// measuredText is one measured text with where it comes from.
type measuredText struct {
	ID      string   // a short name
	Source  string   // section of the measurement or of the probe
	Engine  string   // docker, podman or "" (both)
	File    string   // the document the anchors are in: "" is the measurement, probeFile the probe
	Anchors []string // what must be found in that document, byte for byte
	Stdout  string
	Stderr  string
	Exit    int // the exit code of the call (0 when not set)
}

// measured is every dated text: the ones of the read side and of delete (here) and the ones of a
// creation (measured_create_test.go).
var measured = slices.Concat(measuredBase, measuredCreate, measuredPortHeld, measuredWindows)

var measuredBase = []measuredText{
	{
		ID: "podman preamble", Source: "section 1, table of differences, row Podman", Engine: engine.Podman,
		Anchors: []string{"`using podman due to KIND_EXPERIMENTAL_PROVIDER` and `enabling experimental podman provider`"},
		Stderr:  measuredPodmanPreamble,
	},
	{
		ID: "get clusters", Source: "section 6, row kind get clusters",
		Anchors: []string{"| `kind get clusters` | one name per line (`p`, `q`) |"},
		Stdout:  measuredGetClusters,
	},
	{
		ID: "delete, one node", Source: "section 1, stderr of a delete", Engine: engine.Docker,
		Anchors: []string{"Deleting cluster \"<name>\" ...\nDeleted nodes: [\"<name>-control-plane\"]\n"},
		Stderr:  measuredDeleteOneNode,
	},
	{
		ID: "delete, one node, podman", Source: "section 1, stderr of a delete, and the Podman preamble of every call", Engine: engine.Podman,
		Anchors: []string{
			"Deleting cluster \"<name>\" ...\nDeleted nodes: [\"<name>-control-plane\"]\n",
			"`using podman due to KIND_EXPERIMENTAL_PROVIDER` and `enabling experimental podman provider`",
		},
		Stderr: measuredPodmanPreamble + measuredDeleteOneNode,
	},
	{
		ID: "delete, unknown cluster", Source: "section 1 (a cluster that does not exist) and section 5",
		Anchors: []string{"For a cluster that does not exist (every engine and line): `Deleting cluster \"<name>\" ...` only, **exit 0**."},
		Stderr:  measuredDeleteUnknown,
	},
	{
		ID: "delete, unknown cluster, podman", Source: "section 1 (a cluster that does not exist) and the Podman preamble", Engine: engine.Podman,
		Anchors: []string{"For a cluster that does not exist (every engine and line): `Deleting cluster \"<name>\" ...` only, **exit 0**."},
		Stderr:  measuredPodmanPreamble + measuredDeleteUnknown,
	},
	{
		// A file the tool leaves behind, not a stream: it sits in the table for the anchor and the
		// leak check (Stdout holds the content of the file).
		ID: "the file kept by a delete", Source: "section 5, row 'Delete the only cluster of a file made by kind'",
		Anchors: []string{"the file is **kept**, now 28 bytes, `apiVersion: v1` and `kind: Config`, mode still `600`"},
		Stdout:  measuredEmptiedKubeconfig,
	},
}

// engineDown are the answers of an engine that cannot be asked, the probes of OC-24
// (docs/measurements/2026-11-28-engine-unavailable.md), the same texts as
// internal/docker/unavailable_probe_test.go: the cluster tool is never started when the engine
// read says this. Cases D1 (docker 29.10.1 and 28.5.2: DK-A) and P2a (podman 6.2.1, rootless,
// remote client, socket absent: PM-A).
var engineDown = []struct {
	Engine, ID, Stderr string
	Anchors            []string
}{
	{engine.Docker, "D1 (DK-A)", "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n",
		[]string{"Cannot connect to the Docker daemon at <endpoint>. Is the docker daemon running?"}},
	{engine.Podman, "P2a (PM-A, 6.2.1)",
		"Cannot connect to Podman. Please verify your connection to the Linux system using `podman system connection list`, " +
			"or try `podman machine init` and `podman machine start` to manage a new Linux VM\n" +
			"Error: unable to connect to Podman socket: Get \"http://d/v6.2.1/libpod/_ping\": dial unix /run/user/2000/podman/podman.sock: connect: no such file or directory\n",
		[]string{"Cannot connect to Podman. Please verify your connection to the Linux system using `podman system connection list`, " +
			"or try `podman machine init` and `podman machine start` to manage a new Linux VM"}},
}

const engineDownMeasurement = "../../docs/measurements/2026-11-28-engine-unavailable.md"

func readMeasurement(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(file))
	if err != nil {
		t.Fatalf("reading the measurement %s: %v", file, err)
	}
	return string(b)
}

// Every anchor of the table is in the measurement it cites: the table is a copy, and a copy
// that drifted from its source is the failure this guards.
func TestMeasuredTextsAreInTheMeasurement(t *testing.T) {
	docs := map[string]string{}
	for _, m := range measured {
		file := m.File
		if file == "" {
			file = measurementFile
		}
		doc, ok := docs[file]
		if !ok {
			doc = readMeasurement(t, file)
			docs[file] = doc
		}
		if len(m.Anchors) == 0 {
			t.Errorf("%s (%s) has no anchor: say where in the measurement it is", m.ID, m.Source)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s (%s): %q is not in %s of %s", m.ID, m.Source, a, file, measurementDate)
			}
		}
	}
	engineDoc := readMeasurement(t, engineDownMeasurement)
	for _, p := range engineDown {
		for _, a := range p.Anchors {
			if !strings.Contains(engineDoc, a) {
				t.Errorf("engine probe %s: %q is not in the measurement of OC-24", p.ID, a)
			}
		}
	}
}

// The file the tool keeps is 28 bytes, as measured: the two lines and their line feeds.
func TestTheEmptiedKubeconfigIsTwentyEightBytes(t *testing.T) {
	if got := len(measuredEmptiedKubeconfig); got != 28 {
		t.Errorf("len(measuredEmptiedKubeconfig) = %d, want 28 (measurement OC-58, section 5)", got)
	}
}

// The measured delete texts are the ones of the measurement, and Podman's are the Docker ones
// behind the two preamble lines (section 1: the preamble is on every call).
func TestTheMeasuredDeleteTextsAreWhatTheMeasurementSays(t *testing.T) {
	if measuredDeleteOneNode != "Deleting cluster \"dev\" ...\nDeleted nodes: [\"dev-control-plane\"]\n" {
		t.Errorf("measuredDeleteOneNode = %q", measuredDeleteOneNode)
	}
	if measuredDeleteUnknown != "Deleting cluster \"dev\" ...\n" {
		t.Errorf("measuredDeleteUnknown = %q", measuredDeleteUnknown)
	}
	for _, m := range measured {
		if m.Engine == engine.Podman && strings.HasPrefix(m.ID, "delete") && !strings.HasPrefix(m.Stderr, measuredPodmanPreamble) {
			t.Errorf("%s: the Podman text does not start with the preamble", m.ID)
		}
	}
}

// The preamble is what the table says, line for line: two lines, in this order, each ending in a
// line feed, and the same on both lines of kind (section 1: "the same lines, preceded by two").
func TestThePodmanPreambleIsTwoLines(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(measuredPodmanPreamble, "\n"), "\n")
	if len(lines) != 2 || lines[0] != "using podman due to KIND_EXPERIMENTAL_PROVIDER" || lines[1] != "enabling experimental podman provider" {
		t.Errorf("preamble lines = %q", lines)
	}
	if !strings.HasSuffix(measuredPodmanPreamble, "\n") {
		t.Error("the preamble does not end with a line feed")
	}
}

// ── The leak check (D54) ─────────────────────────────────────────────────────

// leakIn runs the detectors of internal/fixtureleak on the text and returns the rules it
// breaks. The allowed hosts and networks are the engines' own (enginefixture): a measured text
// holds the node network of the engine (172.17-31.x.x, 10.88.x.x) and nothing of the machine.
//
// Three things a creation prints are not the machine's and are let through, each for a reason a
// reviewer can disagree with (OC-59b3a): the address of the node on the engine's own bridge as the
// host of an https URL (the API server of the node, `https://172.18.0.2:6443/...`, section 1
// of the measurement), the pseudo host `d` of the URL Podman's client uses for its unix socket
// (`http://d/v6.2.1/libpod/_ping`, probe section 4), and the IPv6 subnet the tool gives its own
// network, the same on every machine (`fc00:f853:ccd:e793::/64`, section 7 of the measurement).
func leakIn(text string) []string {
	var rules []string
	for _, line := range strings.Split(text, "\n") {
		if fixtureleak.SecretFormat(line) {
			rules = append(rules, "secret-token-format")
		}
		if fixtureleak.JWTLike(line) {
			rules = append(rules, "jwt-like-value")
		}
		for _, authority := range fixtureleak.URLAuthorities(line) {
			if !fixtureleak.AllowedAuthority(authority, enginefixture.AllowedHosts) && !engineOwnAuthority(authority) {
				rules = append(rules, "host-not-allowed")
			}
		}
		if fixtureleak.LocalAddresses(strings.ReplaceAll(line, toolOwnIPv6Subnet, ""), enginefixture.EngineBridgeNets) {
			rules = append(rules, "private-or-link-local-address")
		}
		if len(fixtureleak.InternalHostNames(line)) > 0 {
			rules = append(rules, "internal-name")
		}
	}
	return rules
}

// toolOwnIPv6Subnet is the subnet the tool gives the network it creates, a constant of the tool.
const toolOwnIPv6Subnet = "fc00:f853:ccd:e793::/64"

// engineOwnAuthority reports the authority of a URL that is the engine's own: no user info, and
// either an address inside the default networks of the engines or Podman's socket pseudo host.
func engineOwnAuthority(authority string) bool {
	if strings.Contains(authority, "@") {
		return false
	}
	host := authority
	if h, _, err := net.SplitHostPort(authority); err == nil {
		host = h
	}
	if host == "d" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	for _, n := range enginefixture.EngineBridgeNets {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

func TestMeasuredTextsLeakNothing(t *testing.T) {
	if len(measured) == 0 {
		t.Fatal("the table of measured texts is empty: the check would pass for nothing")
	}
	for _, m := range measured {
		for what, text := range map[string]string{"stdout": m.Stdout, "stderr": m.Stderr} {
			if rules := leakIn(text); len(rules) > 0 {
				t.Errorf("%s (%s) %s breaks %v", m.ID, m.Source, what, rules)
			}
		}
	}
}

// The check is not vacuous: it sees a leak when there is one.
func TestTheLeakCheckSeesALeak(t *testing.T) {
	for name, text := range map[string]string{
		"a token":                            "ERROR: ghp_" + strings.Repeat("a", 36),
		"a JWT":                              "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"a URL with a user":                  "pulling https://user:pw@registry.example.com/x",
		"a LAN address":                      "dial tcp 192.168.1.20:6443: connect: connection refused",
		"an internal host":                   "failed to reach nexus.home.arpa",
		"a LAN address as the host of a URL": "dial https://192.168.1.20:6443/apis: refused",
		"an unknown host":                    "GET http://registry.example.com/v2/",
		"an address of another ULA":          "dial tcp [fd12:3456:789a::1]:6443: refused",
		"a URL with user info on the node":   "https://user:pw@172.18.0.2:6443/",
	} {
		if len(leakIn(text)) == 0 {
			t.Errorf("the leak check did not see %s in %q", name, text)
		}
	}
	for name, text := range map[string]string{
		"the node network of docker": "dial tcp 172.18.0.2:6443: connect: connection refused",
		"a loopback URL":             "https://127.0.0.1:36331/apis",
		"the API server of a node":   "Post \"https://172.18.0.2:6443/apis/rbac.authorization.k8s.io/v1/clusterrolebindings?timeout=10s\": dial tcp 172.18.0.2:6443: connect: connection refused",
		"the socket host of podman":  "Get \"http://d/v6.2.1/libpod/_ping\": dial unix /nonexistent.sock: connect: no such file or directory",
		"the subnet of the tool":     "command \"podman network create -d=bridge --ipv6 --subnet fc00:f853:ccd:e793::/64 kind\" failed",
	} {
		if rules := leakIn(text); len(rules) > 0 {
			t.Errorf("the leak check refused %s (%q): %v", name, text, rules)
		}
	}
}
