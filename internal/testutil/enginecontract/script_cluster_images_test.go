package enginecontract_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// OC-97 (DEVDESK-1058): contract.sh --suite cluster verify ... --all-node-images, the opt-in check of
// every node image of a line. It pulls the three images that are not the default one and tells the
// contracts, in the VM only, to create a cluster with each image.

const allNodeImages = "--all-node-images"

func TestTheAllNodeImagesFlagIsRefusedOutsideClusterVerify(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"record", []string{"--suite", "cluster", "record", "kind", "n", "--engine", "docker", allNodeImages}, allNodeImages + " is refused with record"},
		{"the engine suite, verify", []string{"verify", "docker", "n", allNodeImages}, allNodeImages},
		{"the engine suite, record", []string{"record", "docker", "n", allNodeImages}, allNodeImages},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, code := runScript(t, clusterEnv(), tt.args...)

			if code != 2 || !strings.Contains(out, tt.want) {
				t.Errorf("exit code = %d, want 2 (usage) and %q\n%s", code, tt.want, out)
			}
			noRemoteTrace(t, out)
		})
	}
}

// scriptCopy runs a copy of the scripts from a directory that is no git repository: past the checks of
// versions.env the script finds no contract file and dies, so nothing is built and no VM is reached.
func scriptCopy(t *testing.T, edit func(versions string) string, args ...string) (string, int) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "tools", "engine-vms")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"contract.sh", "lib.sh", "unpack_recorded.sh", "versions.env"} {
		data := readFile(t, filepath.Join(repoRoot(t), "tools", "engine-vms", name))
		if name == "versions.env" {
			data = edit(data)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return runScriptAt(t, root, filepath.Join(dir, "contract.sh"), clusterEnv("GIT_CEILING_DIRECTORIES="+filepath.Dir(root)), args...)
}

const pastTheChecks = "no *_contract_test.go file"

func TestTheAllNodeImagesFlagChecksEveryImageBeforeAnyRemoteCall(t *testing.T) {
	intact := func(v string) string { return v }
	broken := func(key string) func(string) string {
		return func(v string) string {
			return regexp.MustCompile(`(?m)^`+key+`=.*$`).ReplaceAllString(v, key+"=kindest/node:latest")
		}
	}
	verify := func(line string, more ...string) []string {
		return append([]string{"--suite", "cluster", "verify", "kind", line, "--no-reset"}, more...)
	}

	t.Run("the flag is accepted with verify", func(t *testing.T) {
		out, _ := scriptCopy(t, intact, verify("n", "--engine", "docker", allNodeImages)...)
		if !strings.Contains(out, pastTheChecks) {
			t.Errorf("the run did not get past its checks:\n%s", out)
		}
		noRemoteTrace(t, out)
	})
	for line, prefix := range map[string]string{"n": "KIND_N_NODE_", "n1": "KIND_N1_NODE_"} {
		for _, i := range []string{"2", "3", "4"} {
			key := prefix + i
			t.Run(key, func(t *testing.T) {
				out, code := scriptCopy(t, broken(key), verify(line, "--engine", "podman", allNodeImages)...)
				if code != 1 || strings.Contains(out, pastTheChecks) || !strings.Contains(out, "sha256") {
					t.Errorf("exit %d, want 1 and a refusal of the shape of %s before anything is built:\n%s", code, key, out)
				}
				noRemoteTrace(t, out)

				out, _ = scriptCopy(t, broken(key), verify(line, "--engine", "podman")...)
				if !strings.Contains(out, pastTheChecks) {
					t.Errorf("without %s the script must not read %s:\n%s", allNodeImages, key, out)
				}
			})
		}
	}
	// Without --engine the script runs itself once per engine: the flag must go with each run.
	t.Run("both engines get the flag", func(t *testing.T) {
		out, _ := scriptCopy(t, broken("KIND_N_NODE_3"), verify("n", allNodeImages)...)
		if strings.Contains(out, pastTheChecks) || strings.Count(out, "sha256") != 2 {
			t.Errorf("want the refusal of KIND_N_NODE_3 from each of the two runs:\n%s", out)
		}
		noRemoteTrace(t, out)
	})
}

func TestScriptPullsEveryNodeImageAfterTheDefaultOne(t *testing.T) {
	lines := scriptCode(t)
	def := first(lines, regexp.MustCompile(`\bpull\b.*\$\{?node_image\}?`), 0)
	run := first(lines, reContractsRun, 0)
	if def < 0 || run < 0 {
		t.Fatalf("contract.sh lacks the pull of the default image (%d) or the contracts (%d)", def, run)
	}
	extra := first(lines, reWordPull, def+1)
	if extra < 0 || extra > run {
		t.Fatalf("contract.sh has no other pull between the default node image (line %d) and the contracts (line %d)", lines[def].n, lines[run].n)
	}
	if stmt := statement(lines, extra); !strings.Contains(stmt, "vm_as_mode") || !strings.Contains(stmt, "docker.io/") {
		t.Errorf("contract.sh:%d pulls the other node images outside vm_as_mode or by a short name:\n%s", lines[extra].n, stmt)
	}
}

func TestScriptTellsTheContractsAboutTheFlagAndGivesThemTime(t *testing.T) {
	text := scriptText(t)
	if !strings.Contains(text, "DEVDESK_CLUSTER_CONTRACT_IMAGES=all") {
		t.Error("contract.sh never passes DEVDESK_CLUSTER_CONTRACT_IMAGES=all: every version is skipped in the VM")
	}
	if regexp.MustCompile(`\$\{?DEVDESK_CLUSTER_CONTRACT_IMAGES`).MatchString(text) {
		t.Error("contract.sh reads DEVDESK_CLUSTER_CONTRACT_IMAGES from its environment: only the flag may set it")
	}
	if !strings.Contains(text, "test_timeout=200m") {
		t.Error("contract.sh does not give the run of every node image test_timeout=200m")
	}
}
