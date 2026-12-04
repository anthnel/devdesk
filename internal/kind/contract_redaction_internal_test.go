package kind

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// What a recording of the cluster tool may keep and what it replaces. A creation puts the digest of the node
// image in the configuration it reads on stdin, and the tool prints the command it ran for a node (with the
// image, digest included) when that command fails; both are public, the line of versions.env says so. The
// container a refused `run` made, and the endpoint docker names in its refusal, are ids of this run that
// nobody owns by the time the output is read, so a scenario about a refusal accepts them and Redact gives
// each a placeholder. Any other word of 64 hexadecimal characters is refused.

const (
	redactionRun    = "20261204-a1b2c3d4"
	redactionHome   = "/tmp/ddc-home-1234"
	redactionDigest = "a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"
	redactionNode   = "938670c0beffcccedf105bdceacd9aeae78952524b34b660a272dc79505c143d"
	redactionPoint  = "b986a1b517f8bfb4f4722f1bd4c300591fbe28c8fbf3f0cc47058a598034ad02"
	redactionTool   = "0.33.0"
)

func redactionCaps() cluster.Capabilities {
	return cluster.Capabilities{NodeImages: map[string]string{redactionTool: "kindest/node:v1.37.0@sha256:" + redactionDigest}}
}

func redactionFor(scenario, verb string) enginefixture.Redaction {
	return clusterRedaction(redactionRun, redactionHome, redactionCaps(), redactionTool, scenario, verb)
}

// redactionCreation is a creation of the role as the contract makes it: its configuration on stdin and what the tool
// printed.
func redactionCreation(t *testing.T, stderr string) enginefixture.Exchange {
	t.Helper()
	name, err := cluster.ParseName("ddc-" + redactionRun + "-a")
	if err != nil {
		t.Fatal(err)
	}
	req := cluster.Request{Name: name, Profile: cluster.DefaultProfile(redactionCaps(), cluster.Tool{Version: redactionTool}), Kubeconfig: redactionHome + "/.kube/devdesk-" + name.String() + ".yaml"}
	stdin, err := nativeConfig(req)
	if err != nil {
		t.Fatal(err)
	}
	return enginefixture.Exchange{
		Argv:   createArgv(name, req.Kubeconfig, waitArg(0)),
		Stdin:  stdin,
		Stderr: []byte(stderr),
	}
}

func redactedUnknown(t *testing.T, ex enginefixture.Exchange, r enginefixture.Redaction) (enginefixture.Exchange, []enginefixture.UnknownID) {
	t.Helper()
	out, _ := enginefixture.Redact(ex, r)
	return out, enginefixture.LocateUnknownEngineIDs(out, r)
}

const redactionRefusal = "ERROR: failed to create cluster: command \"docker run --name ddc-" + redactionRun + "-a-control-plane --detach kindest/node:v1.37.0@sha256:" + redactionDigest + "\" failed with error: exit status 125\n\n" +
	"Command Output: " + redactionNode + "\n" +
	"docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddc-" + redactionRun + "-a-control-plane (" + redactionPoint + "): Bind for 127.0.0.1:18081 failed: port is already allocated\n"

// The creation that worked: the one 64-hex word of its record is the digest of the node image on stdin.
func TestASuccessfulCreationIsAcceptedWithTheDigestOfTheNodeImage(t *testing.T) {
	ex := redactionCreation(t, " ✓ Ensuring node image (kindest/node:v1.37.0) 🖼\n ✓ Preparing nodes 📦\nSet kubectl context to \"kind-x\"\n")
	if !strings.Contains(string(ex.Stdin), redactionDigest) {
		t.Fatalf("the configuration holds no digest: the test does not cover the stdin\n%s", ex.Stdin)
	}
	r := redactionFor("create-one-node", "create")
	if _, unknown := redactedUnknown(t, ex, r); len(unknown) != 0 {
		t.Errorf("a creation that worked still holds unannounced ids: %v", unknown)
	}
	// The same exchange with nobody told about the digest is what the lab refused: one word, in the stdin.
	_, unknown := redactedUnknown(t, ex, enginefixture.Redaction{RunID: redactionRun, Home: redactionHome})
	if len(unknown) != 1 || unknown[0].Stream != "stdin" {
		t.Errorf("without the digest declared the refusal is %v, want the one word of the stdin", unknown)
	}
}

// The refusal of a port: the digest again (stdin and the command the tool printed), the container the `run` made
// and the endpoint docker names, which are replaced, in the order they appear, by placeholders.
func TestARefusedCreationIsAcceptedAndItsIdsAreReplaced(t *testing.T) {
	ex := redactionCreation(t, redactionRefusal)
	r := redactionFor("create-port-taken", "create")
	out, unknown := redactedUnknown(t, ex, r)
	if len(unknown) != 0 {
		t.Fatalf("a refused creation still holds unannounced ids: %v", unknown)
	}
	for _, id := range []string{redactionNode, redactionPoint} {
		if strings.Contains(string(out.Stderr), id) {
			t.Errorf("an id of the run is still in the stderr")
		}
	}
	for _, n := range []string{"anon-1", "anon-2"} {
		if !strings.Contains(string(out.Stderr), enginefixture.PlaceholderID(n)) {
			t.Errorf("the placeholder %s is not in the stderr: the fixture must read the same at every recording", n)
		}
	}
	if got := strings.Count(string(out.Stderr), redactionDigest) + strings.Count(string(out.Stdin), redactionDigest); got != 2 {
		t.Errorf("%d occurrence(s) of the digest of the node image, want the 2 that are public", got)
	}
}

// Only the scenarios about a refusal accept ids nobody owns: the same output in any other scenario is refused,
// and so is a third id in the refusal of a port.
func TestAnUnannouncedIDIsStillRefused(t *testing.T) {
	stranger := strings.Repeat("ab", 32)
	for _, tt := range []struct {
		name, scenario, stderr string
		want                   int
	}{
		{"an id in a creation that is not about a refusal", "create-one-node", "Command Output: " + redactionNode + "\n", 1},
		{"a third id in the refusal of a port", "create-port-taken", redactionRefusal + stranger + "\n", 1},
		{"an id in the refusal of a name", "create-name-taken", "Command Output: " + redactionNode + "\n", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, unknown := redactedUnknown(t, redactionCreation(t, tt.stderr), redactionFor(tt.scenario, "create"))
			if len(unknown) != tt.want {
				t.Errorf("%d unannounced id(s) %v, want %d", len(unknown), unknown, tt.want)
			}
		})
	}
}

// The digest that is public is the one of the line under test, read from the table the backend declares: another
// digest, the one of the other line included, is an unknown word.
func TestThePublicDigestComesFromTheNodeImagesOfTheLine(t *testing.T) {
	caps := cluster.Capabilities{NodeImages: map[string]string{
		"1.0.0": "kindest/node:v1@sha256:" + strings.Repeat("1", 64),
		"2.0.0": "kindest/node:v2@sha256:" + strings.Repeat("2", 64),
	}}
	for version, digest := range map[string]string{"1.0.0": strings.Repeat("1", 64), "2.0.0": strings.Repeat("2", 64)} {
		r := clusterRedaction(redactionRun, redactionHome, caps, version, "create-one-node", "create")
		if len(r.Public) != 1 || r.Public[0] != digest {
			t.Errorf("Public for %s = %v, want [%s]", version, r.Public, digest)
		}
	}
	for _, version := range []string{"", "3.0.0"} {
		if r := clusterRedaction(redactionRun, redactionHome, caps, version, "create-one-node", "create"); len(r.Public) != 0 {
			t.Errorf("Public for the version %q = %v, want nothing: the table has no entry, nothing is guessed", version, r.Public)
		}
	}
	// A real table of the backend: whichever line runs, its creation is accepted.
	declared := (&Backend{}).Capabilities()
	for version, image := range declared.NodeImages {
		_, digest, _ := strings.Cut(image, "@sha256:")
		if r := clusterRedaction(redactionRun, redactionHome, declared, version, "create-one-node", "create"); len(r.Public) != 1 || r.Public[0] != digest {
			t.Errorf("Public for kind %s = %v, want the digest of %s", version, r.Public, image)
		}
	}
}

// The other runs hold no id of the node image: a digest is declared for a creation only.
func TestOnlyACreationDeclaresTheDigest(t *testing.T) {
	for _, verb := range []string{"version", "get", "delete"} {
		if r := redactionFor("some-scenario", verb); len(r.Public) != 0 || r.Anonymous != 0 {
			t.Errorf("%s: Public = %v, Anonymous = %d, want neither", verb, r.Public, r.Anonymous)
		}
	}
}

// No id of a container of the run or of the sentinel is ever declared public: an id is announced by a role, or is
// refused.
func TestNoContainerIDIsDeclaredPublic(t *testing.T) {
	for _, scenario := range []string{"create-one-node", "create-port-taken", "create-name-taken"} {
		for _, id := range redactionFor(scenario, "create").Public {
			if id != redactionDigest {
				t.Errorf("%s: %s declared public, want the digest of the node image alone", scenario, id)
			}
		}
	}
}

// The tool picks the host port of the API server at every run and prints it in the command of a node that failed
// to start; the port the profile asked for is part of the request and stays. Verify redacts the live output with
// the same Redaction as Record, so two runs read the same.
func TestTheAPIPortOfARefusalIsFixedAndTheRequestedPortStays(t *testing.T) {
	refusal := func(apiPort string) string {
		return strings.Replace(redactionRefusal, "--detach", "--detach --publish=127.0.0.1:18081:30081/TCP --publish=127.0.0.1:"+apiPort+":6443/TCP", 1)
	}
	for _, scenario := range []string{"create-port-taken", "create-name-taken", "create-one-node"} {
		a, _ := redactedUnknown(t, redactionCreation(t, refusal("42349")), redactionFor(scenario, "create"))
		b, _ := redactedUnknown(t, redactionCreation(t, refusal("40525")), redactionFor(scenario, "create"))
		if string(a.Stderr) != string(b.Stderr) {
			t.Errorf("%s: two runs read differently:\n%s\n%s", scenario, a.Stderr, b.Stderr)
		}
		if !strings.Contains(string(a.Stderr), "--publish=127.0.0.1:0:6443/TCP") || !strings.Contains(string(a.Stderr), "--publish=127.0.0.1:18081:30081/TCP") {
			t.Errorf("%s: the API port was not fixed, or the requested one was touched:\n%s", scenario, a.Stderr)
		}
	}
	// Only a creation prints the command; the other runs fix nothing.
	for _, verb := range []string{"version", "get", "delete"} {
		if redactionFor("x", verb).FixedAPIPort {
			t.Errorf("%s: FixedAPIPort is on", verb)
		}
	}
}
