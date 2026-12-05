package scan

import (
	"os"
	"testing"
	"time"
)

// TestToolVersionHangs is not a test: it is the child of TestAToolThatHangsOnVersionDoesNotHoldDetect, a
// tool that never answers `--version`. Without the variable it is skipped.
func TestToolVersionHangs(t *testing.T) {
	if os.Getenv("DEVDESK_SCAN_VERSION_HANG") != "1" {
		t.Skip("the child process of the version timeout test")
	}
	time.Sleep(time.Minute)
}

// A tool that does not answer `--version` is given up on after versionTimeout, and the version is
// empty: Detect, which probes at start-up and on a context switch, is never held by one.
func TestAToolThatHangsOnVersionDoesNotHoldDetect(t *testing.T) {
	old := versionTimeout
	versionTimeout = 200 * time.Millisecond
	t.Cleanup(func() { versionTimeout = old })
	t.Setenv("DEVDESK_SCAN_VERSION_HANG", "1")
	start := time.Now()
	got := toolVersion(os.Args[0], "-test.run=^TestToolVersionHangs$")
	if got != "" {
		t.Errorf("version = %q, want empty for a tool that never answers", got)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("toolVersion waited %v for a hung tool", d)
	}
}
