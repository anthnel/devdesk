package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The command imports a batch of the cluster contract recorder as it does one of
// the engine recorder: it reads the versions of the tool and of its engine from
// versions.env, and names the recorder, the tool and the engine it came from.

const clusterBatchName = "create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli"

// clusterBatchText is a valid recording of a creation: a stdin and a log.
func clusterBatchText(recordedBy string) string {
	const stdin = "kind: Cluster\n"
	const log = "Creating cluster \"ddc-fixture-run-a\" ...\n"
	return "# tool: kind\n# version: 0.33.0\n# mode: rootless\n# provider: podman 6.2.1\n# recorded: 2026-12-04\n" +
		"# scenario: a one-node creation\n# redacted: none\n# recorded-by: " + recordedBy + "\n" +
		"# argv: [\"create\",\"cluster\",\"--name\",\"ddc-fixture-run-a\",\"--config\",\"-\"]\n" +
		fmt.Sprintf("# stdin: %d bytes, text\n# exit: 0\n# stdout: 0 bytes, text\n# stderr: %d bytes, text\n\n", len(stdin), len(log)) +
		"--- stdin\n" + stdin + "\n--- stdout\n\n--- stderr\n" + log + "\n"
}

func putClusterBatch(t *testing.T, root, recordedBy string) {
	t.Helper()
	dir := filepath.Join(root, "cluster-tool")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, clusterBatchName), []byte(clusterBatchText(recordedBy)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRunImportsAClusterBatchAndSaysWhichRecorderToolAndEngineItWas(t *testing.T) {
	from, into := t.TempDir(), t.TempDir()
	putClusterBatch(t, from, "cluster-contract:record")

	code, stdout, stderr := invoke(t, noEnv, "--from", from, "--into", into, "--versions", versionsFile(t))

	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q, want 0 and nothing on stderr", code, stderr)
	}
	first, _, _ := strings.Cut(stdout, "\n")
	for _, want := range []string{"cluster-contract:record", "kind 0.33.0", "podman 6.2.1", "rootless", "1 written"} {
		if !strings.Contains(first, want) {
			t.Errorf("first line of stdout = %q, want it to say %q", first, want)
		}
	}
	if strings.HasPrefix(first, "engine-contract:record") {
		t.Errorf("first line of stdout = %q, names the engine recorder for a cluster tool batch", first)
	}
	if !strings.Contains(stdout, "cluster-tool/create-one-node--kind-0.33.0-podman-6.2.1-rootless") {
		t.Errorf("stdout does not list the fixture:\n%s", stdout)
	}
	if got, want := listing(t, into), []string{"cluster-tool/" + clusterBatchName}; !slices.Equal(got, want) {
		t.Errorf("files written = %v, want %v", got, want)
	}
	if data, err := os.ReadFile(filepath.Join(into, "cluster-tool", clusterBatchName)); err != nil || string(data) != clusterBatchText("cluster-contract:record") {
		t.Errorf("the fixture was not written byte for byte (stdin included): %v", err)
	}
}

// A batch the other recorder stamped is not a recording of this one.
func TestRunRefusesAClusterBatchStampedByTheEngineRecorder(t *testing.T) {
	from, into := t.TempDir(), t.TempDir()
	putClusterBatch(t, from, "engine-contract:record")

	code, stdout, stderr := invoke(t, noEnv, "--from", from, "--into", into, "--versions", versionsFile(t))

	if code != 1 || stdout != "" || !strings.Contains(stderr, "recorded-by") {
		t.Errorf("exit %d, stdout %q, stderr %q, want 1, nothing, and the stamp named", code, stdout, stderr)
	}
	if got := listing(t, into); len(got) != 0 {
		t.Errorf("files written = %v, want none", got)
	}
}
