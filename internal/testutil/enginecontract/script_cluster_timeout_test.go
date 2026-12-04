package enginecontract_test

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The node image is pulled by its qualified name, like CONTRACT_IMAGE: the value of versions.env stays the short one the
// table of the backend pins, and only the pull adds the registry.
func TestScriptClusterSuitePullsTheNodeImageByItsQualifiedName(t *testing.T) {
	lines := scriptCode(t)
	pull := first(lines, regexp.MustCompile(`\bpull\b.*\$\{?node_image\}?`), 0)
	if pull < 0 {
		t.Fatal(`contract.sh never pulls "$node_image"`)
	}
	if !regexp.MustCompile(`"docker\.io/\$\{?node_image\}?"`).MatchString(lines[pull].text) {
		t.Errorf("contract.sh:%d pulls %q: want \"docker.io/$node_image\", as CONTRACT_IMAGE is qualified", lines[pull].n, strings.TrimSpace(lines[pull].text))
	}
}

// The test binary of the cluster suite must outlive the longest contract: a binary that panics on its own timeout runs no
// t.Cleanup, and the cluster of the run stays in the VM. The lifecycle bounds its own steps with a context of N minutes and
// the creation and the raw creation have contexts of their own, so the script gives the binary twice N; the engine suite keeps
// its 30 minutes.
func TestScriptClusterSuiteTimeoutOutlivesTheLifecycle(t *testing.T) {
	root := repoRoot(t)
	lifecycle := readFile(t, filepath.Join(root, "internal", "kind", "lifecycle_contract_test.go"))
	m := regexp.MustCompile(`c\.context\((\d+) \* time\.Minute\)`).FindStringSubmatch(lifecycle)
	if m == nil {
		t.Fatal("lifecycle_contract_test.go bounds its steps with no c.context(N * time.Minute): the test would pass on nothing")
	}
	bound, _ := strconv.Atoi(m[1])

	script := readFile(t, filepath.Join(root, "tools", "engine-vms", "contract.sh"))
	var flagLines int
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || !strings.Contains(line, "-test.timeout") {
			continue
		}
		flagLines++
		if !strings.Contains(line, `-test.timeout "$test_timeout"`) {
			t.Errorf("contract.sh: %q gives the binary a timeout of its own: both suites read $test_timeout", trimmed)
		}
	}
	if flagLines == 0 {
		t.Fatal("contract.sh never passes -test.timeout")
	}
	assign := regexp.MustCompile(`(?m)^test_timeout=(\d+)m$`).FindStringSubmatch(script)
	cluster := regexp.MustCompile(`(?m)^if \[\[ \$suite == cluster \]\]; then test_timeout=(\d+)m; fi$`).FindStringSubmatch(script)
	if assign == nil || cluster == nil {
		t.Fatalf("contract.sh does not set test_timeout to a default and then to a value for the cluster suite (default %v, cluster %v)", assign, cluster)
	}
	engineMinutes, _ := strconv.Atoi(assign[1])
	clusterMinutes, _ := strconv.Atoi(cluster[1])
	if engineMinutes != 30 {
		t.Errorf("the engine suite timeout is %dm, want its 30m unchanged", engineMinutes)
	}
	if clusterMinutes < 2*bound {
		t.Errorf("the cluster suite gives the binary %dm and the lifecycle bounds itself at %dm: want at least %dm, or a slow case panics without running its cleanup", clusterMinutes, bound, 2*bound)
	}
}
