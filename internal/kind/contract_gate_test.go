package kind

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engineguard"
)

// The contracts of the cluster tool create clusters for minutes, in a test VM, with the cluster suite on. Outside
// that run none of them does anything: the proof is a child process, this test binary run again with the
// contracts selected the way contract.sh selects them (-test.run '^TestContract'), in an environment cleaned of
// every variable that steers a gate.
//
//	nothing set                                           every contract SKIP, exit 0, no PASS, no FAIL
//	the engine gate open, no cluster suite                every contract SKIP (never FAIL, never a panic) and the message
//	  (DEVDESK_ENGINE_CONTRACT=1 and ..._TOOL=docker)     names DEVDESK_CLUSTER_CONTRACT_TOOL: `mise run engine-contract`
//	                                                      must not create a cluster
//	the cluster suite on, no engine named                 every contract FAIL naming DEVDESK_ENGINE_CONTRACT_TOOL
//	the suite named something else (docker, Kind, ...)    every contract FAIL naming DEVDESK_CLUSTER_CONTRACT_TOOL
//	CI=true and everything open                           every contract FAIL "refused" before any call to the engine
//
// The PATH of the child is an empty directory: even a gate that opened by mistake would find no engine and no
// tool. The name of this test does not start with TestContract: the child would select it, and a TestContract*
// function outside a *_contract_test.go file breaks guard G5 (R3).

func childEnvironment(t *testing.T, kv ...string) []string {
	t.Helper()
	var out []string
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		switch {
		case slices.Contains(engineguard.CIMarkers(), name), name == "PATH", strings.HasPrefix(name, "DEVDESK_ENGINE_"),
			strings.HasPrefix(name, "DEVDESK_CLUSTER_"), strings.HasPrefix(name, "DEVDESK_FIXTURE_"), strings.HasPrefix(name, "FAKECLI_"):
			continue
		}
		out = append(out, e)
	}
	out = append(out, "PATH="+t.TempDir())
	return append(out, kv...)
}

func runChild(t *testing.T, env []string, args ...string) (string, int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	default:
		t.Fatalf("running the test binary again: %v", err)
		return "", -1
	}
}

func listedContracts(t *testing.T) []string {
	t.Helper()
	out, code := runChild(t, childEnvironment(t), "-test.list=^TestContract")
	if code != 0 {
		t.Fatalf("-test.list exited %d:\n%s", code, out)
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "TestContract") {
			names = append(names, strings.TrimSpace(line))
		}
	}
	if len(names) < 3 {
		t.Fatalf("%d TestContract* function(s) in this package, want at least the three of the cluster contracts (the version, the empty list, the lifecycle): the checks below would pass on too little:\n%s", len(names), out)
	}
	return names
}

func verdicts(out, kind string) map[string]bool {
	found := map[string]bool{}
	re := regexp.MustCompile(`(?m)^--- ` + kind + `: (\S+) \(`)
	for _, m := range re.FindAllStringSubmatch(out, -1) {
		found[m[1]] = true
	}
	return found
}

func TestEveryClusterContractIsSkippedOutsideAClusterRun(t *testing.T) {
	contracts := listedContracts(t)
	run := []string{"-test.run=^TestContract", "-test.v", "-test.count=1"}

	allSkipped := func(t *testing.T, out string, code int) {
		t.Helper()
		if code != 0 {
			t.Errorf("exit code = %d, want 0: a skipped contract is not a failure\n%s", code, out)
		}
		skipped := verdicts(out, "SKIP")
		for _, name := range contracts {
			if !skipped[name] {
				t.Errorf("%s was not reported as skipped:\n%s", name, out)
			}
		}
		for _, kind := range []string{"PASS", "FAIL"} {
			if got := verdicts(out, kind); len(got) != 0 {
				t.Errorf("contracts reported as %s: %v\n%s", kind, got, out)
			}
		}
		for _, banned := range []string{"engineguard:", "panic:"} {
			if strings.Contains(out, banned) {
				t.Errorf("the output contains %q: nothing may reach the engine, or the tool, outside a cluster run:\n%s", banned, out)
			}
		}
	}
	allFailed := func(t *testing.T, out string, code int, mentions ...string) {
		t.Helper()
		if code == 0 {
			t.Errorf("exit code = 0, want non-zero: a refused contract fails\n%s", out)
		}
		failed := verdicts(out, "FAIL")
		for _, name := range contracts {
			if !failed[name] {
				t.Errorf("%s was not reported as failed:\n%s", name, out)
			}
		}
		for _, kind := range []string{"PASS", "SKIP"} {
			if got := verdicts(out, kind); len(got) != 0 {
				t.Errorf("contracts reported as %s: %v\n%s", kind, got, out)
			}
		}
		for _, want := range mentions {
			if !strings.Contains(out, want) {
				t.Errorf("the output does not contain %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "panic:") {
			t.Errorf("a contract panicked instead of being refused:\n%s", out)
		}
	}

	t.Run("no gate at all, skipped with a message", func(t *testing.T) {
		out, code := runChild(t, childEnvironment(t), run...)

		allSkipped(t, out, code)
		if !strings.Contains(out, "DEVDESK_ENGINE_CONTRACT=1") {
			t.Errorf("the skip does not say how to run the contracts:\n%s", out)
		}
	})

	t.Run("the engine gate open and no cluster suite, skipped: engine-contract creates no cluster", func(t *testing.T) {
		env := childEnvironment(t, "DEVDESK_ENGINE_CONTRACT=1", "DEVDESK_ENGINE_CONTRACT_TOOL=docker")

		out, code := runChild(t, env, run...)

		allSkipped(t, out, code)
		if !strings.Contains(out, "DEVDESK_CLUSTER_CONTRACT_TOOL") {
			t.Errorf("the skip does not name the variable of the cluster suite:\n%s", out)
		}
	})

	t.Run("the engine gate open, a recording session and no cluster suite, still skipped", func(t *testing.T) {
		out, code := runChild(t, childEnvironment(t, "DEVDESK_ENGINE_CONTRACT=1", "DEVDESK_ENGINE_CONTRACT_TOOL=podman",
			"DEVDESK_FIXTURE_RECORDING=1", "DEVDESK_FIXTURE_OUT="+t.TempDir()), run...)

		allSkipped(t, out, code)
	})

	t.Run("the cluster suite named but the engine gate closed, skipped", func(t *testing.T) {
		out, code := runChild(t, childEnvironment(t, "DEVDESK_CLUSTER_CONTRACT_TOOL=kind"), run...)

		allSkipped(t, out, code)
		if !strings.Contains(out, "DEVDESK_ENGINE_CONTRACT=1") {
			t.Errorf("the skip does not say how to run the contracts:\n%s", out)
		}
	})

	t.Run("the cluster suite on and no engine named, refused", func(t *testing.T) {
		out, code := runChild(t, childEnvironment(t, "DEVDESK_ENGINE_CONTRACT=1", "DEVDESK_CLUSTER_CONTRACT_TOOL=kind"), run...)

		allFailed(t, out, code, "DEVDESK_ENGINE_CONTRACT_TOOL")
	})

	for _, value := range []string{"docker", "Kind", "k3d", "kind,k3d"} {
		t.Run("the suite named "+value+", refused", func(t *testing.T) {
			env := childEnvironment(t, "DEVDESK_ENGINE_CONTRACT=1", "DEVDESK_ENGINE_CONTRACT_TOOL=docker", "DEVDESK_CLUSTER_CONTRACT_TOOL="+value)

			out, code := runChild(t, env, run...)

			allFailed(t, out, code, "DEVDESK_CLUSTER_CONTRACT_TOOL")
		})
	}

	t.Run("in CI, refused even with everything open, before any call to the engine", func(t *testing.T) {
		env := childEnvironment(t, "CI=true", "DEVDESK_ENGINE_CONTRACT=1", "DEVDESK_ENGINE_CONTRACT_TOOL=docker", "DEVDESK_CLUSTER_CONTRACT_TOOL=kind")

		out, code := runChild(t, env, run...)

		allFailed(t, out, code, "refused", "CI")
		if strings.Contains(out, "engineguard:") {
			t.Errorf("the output contains %q: the refusal must come before the engine is reached:\n%s", "engineguard:", out)
		}
	})
}
