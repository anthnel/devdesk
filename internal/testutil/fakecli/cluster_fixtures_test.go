package fakecli_test

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// A fixture of the cluster tool (kind, with the engine it ran on in a "provider"
// header and what it read on stdin) is served like one of an engine: the key is
// the tool the fixture names and the argv, the fake installs a kind, and the bytes
// are the recorded ones. The fake does not see the standard input: what the tool
// was given is compared by the contract and by a pure test, never here.

const (
	clusterFixtureName = "create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli"
	clusterConfigText  = "kind: Cluster\n"
	clusterLog         = "Creating cluster \"ddc-fixture-run-a\" ...\n ✓ Ensuring node image 🖼\n"
)

var clusterArgv = []string{"create", "cluster", "--name", "ddc-fixture-run-a", "--config", "-", "--wait", "5m0s"}

// clusterFixtureText is a valid cluster tool file: a creation with a stdin and a log.
func clusterFixtureText() string {
	return "# tool: kind\n# version: 0.33.0\n# mode: rootless\n# provider: podman 6.2.1\n# recorded: 2026-12-04\n" +
		"# scenario: a one-node creation\n# redacted: none\n# recorded-by: cluster-contract:record\n" +
		"# argv: [\"create\",\"cluster\",\"--name\",\"ddc-fixture-run-a\",\"--config\",\"-\",\"--wait\",\"5m0s\"]\n" +
		fmt.Sprintf("# stdin: %d bytes, text\n# exit: 0\n# stdout: 0 bytes, text\n# stderr: %d bytes, text\n\n", len(clusterConfigText), len(clusterLog)) +
		"--- stdin\n" + clusterConfigText + "\n--- stdout\n\n--- stderr\n" + clusterLog + "\n"
}

func listFixtureText() string {
	const out = "ddc-fixture-run-a\n"
	return "# tool: kind\n# version: 0.33.0\n# mode: rootless\n# provider: podman 6.2.1\n# recorded: 2026-12-04\n" +
		"# scenario: the list\n# redacted: none\n# recorded-by: cluster-contract:record\n# argv: [\"get\",\"clusters\"]\n" +
		fmt.Sprintf("# exit: 0\n# stdout: %d bytes, text\n# stderr: 0 bytes, text\n\n", len(out)) +
		"--- stdout\n" + out + "\n--- stderr\n\n"
}

func clusterFixture(t *testing.T) enginefixture.Fixture {
	t.Helper()
	f, err := enginefixture.Parse("cluster-tool", clusterFixtureName, []byte(clusterFixtureText()))
	if err != nil {
		t.Fatalf("Parse(%s): %v", clusterFixtureName, err)
	}
	return f
}

func listFixture(t *testing.T) enginefixture.Fixture {
	t.Helper()
	name := "list-one--kind-0.33.0-podman-6.2.1-rootless.cli"
	f, err := enginefixture.Parse("cluster-tool", name, []byte(listFixtureText()))
	if err != nil {
		t.Fatalf("Parse(%s): %v", name, err)
	}
	return f
}

func TestFakecliServesAClusterToolFixture(t *testing.T) {
	create, list := clusterFixture(t), listFixture(t)

	src := fakecli.Fixtures(t, create, list)

	want := []fakecli.Exchange{
		{Tool: "kind", Args: clusterArgv, Reply: fakecli.Reply{Stderr: clusterLog}},
		{Tool: "kind", Args: []string{"get", "clusters"}, Reply: fakecli.Reply{Stdout: "ddc-fixture-run-a\n"}},
	}
	if got := src.Exchanges(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Exchanges() = %+v, want %+v (no stdin in a Reply: the fake does not see it)", got, want)
	}

	fake := fakecli.Install(t, src, "kind")

	stdout, stderr, exit := raw(t, "kind", clusterArgv...)
	if len(stdout) != 0 || !bytes.Equal(stderr, []byte(clusterLog)) || exit != 0 {
		t.Errorf("kind create: got stdout %q, stderr %q, exit %d; want the recorded log", stdout, stderr, exit)
	}
	stdout, stderr, exit = raw(t, "kind", "get", "clusters")
	if string(stdout) != "ddc-fixture-run-a\n" || len(stderr) != 0 || exit != 0 {
		t.Errorf("kind get clusters: got stdout %q, stderr %q, exit %d; want the recorded list", stdout, stderr, exit)
	}
	journal := fake.Invocations()
	if len(journal) != 2 || journal[0].Tool != "kind" || !journal[0].Matched || !reflect.DeepEqual(journal[0].Args, clusterArgv) {
		t.Errorf("Invocations() = %+v, want the two kind calls, matched, in order", journal)
	}
}

// The fixture is for the tool it names: docker asked the same argv is not answered.
func TestAClusterToolFixtureAnswersOnlyKind(t *testing.T) {
	create := clusterFixture(t)
	spy := &spyT{T: t}
	fakecli.Install(spy, fakecli.Fixtures(t, create), "kind", "docker")

	_, _, exit := raw(t, "docker", clusterArgv...)
	spy.finish()

	if exit == 0 {
		t.Error("docker answered a kind fixture")
	}
	report := strings.Join(spy.errs, "\n")
	if !strings.Contains(report, "docker") || !strings.Contains(report, fmt.Sprintf("%q", clusterArgv)) {
		t.Errorf("failure report = %q, want the tool and the argv", report)
	}
}
