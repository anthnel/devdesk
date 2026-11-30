package kind

import (
	"os"
	"path/filepath"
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
// adds the texts of `delete` (section 1 and 5) and 59b3 those of `create` (sections 1, 4, 6, 7).

const (
	measurementDate = "2026-11-30"
	measurementFile = "../../docs/measurements/2026-11-30-cluster-kind.md"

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

	// documentedVersion is the form of `kind version` the tool documents (plan D49, question Q1):
	// NOT MEASURED. The probe of Q1 replaces it by the real text; until then no class and no
	// decision rests on more than "a v<major>.<minor>.<patch> somewhere in stdout".
	documentedVersion033 = "kind v0.33.0 go1.25.1 linux/amd64\n"
	documentedVersion032 = "kind v0.32.0 go1.24.0 linux/amd64\n"
)

// measuredText is one measured text with where it comes from.
type measuredText struct {
	ID      string   // a short name
	Source  string   // section of the measurement
	Engine  string   // docker, podman or "" (both)
	Anchors []string // what must be found in the measurement, byte for byte
	Stdout  string
	Stderr  string
}

var measured = []measuredText{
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
	doc := readMeasurement(t, measurementFile)
	for _, m := range measured {
		if len(m.Anchors) == 0 {
			t.Errorf("%s (%s) has no anchor: say where in the measurement it is", m.ID, m.Source)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s (%s): %q is not in the measurement of %s", m.ID, m.Source, a, measurementDate)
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
			if !fixtureleak.AllowedAuthority(authority, enginefixture.AllowedHosts) {
				rules = append(rules, "host-not-allowed")
			}
		}
		if fixtureleak.LocalAddresses(line, enginefixture.EngineBridgeNets) {
			rules = append(rules, "private-or-link-local-address")
		}
		if len(fixtureleak.InternalHostNames(line)) > 0 {
			rules = append(rules, "internal-name")
		}
	}
	return rules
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
		"a token":           "ERROR: ghp_" + strings.Repeat("a", 36),
		"a JWT":             "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"a URL with a user": "pulling https://user:pw@registry.example.com/x",
		"a LAN address":     "dial tcp 192.168.1.20:6443: connect: connection refused",
		"an internal host":  "failed to reach nexus.home.arpa",
	} {
		if len(leakIn(text)) == 0 {
			t.Errorf("the leak check did not see %s in %q", name, text)
		}
	}
	for name, text := range map[string]string{
		"the node network of docker": "dial tcp 172.18.0.2:6443: connect: connection refused",
		"a loopback URL":             "https://127.0.0.1:36331/apis",
	} {
		if rules := leakIn(text); len(rules) > 0 {
			t.Errorf("the leak check refused %s (%q): %v", name, text, rules)
		}
	}
}
