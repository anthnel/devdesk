package kind

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87g (DEVDESK-986), criterion 4: a drive-letter host path reaches the tool exactly as the user
// wrote it (measurement, "Mounts": the engine reports the path as given, backslashes, slashes and
// a space alike, and the node reads the file). The native configuration converts nothing: no
// slash is turned into a backslash, no drive letter changes case, nothing is quoted by hand
// (yaml.v3 writes the scalar). A guard on what is already true, so a later normalization of the
// path for the classification never leaks into the configuration.
func TestNativeConfigWritesAWindowsHostPathAsWritten(t *testing.T) {
	paths := []string{
		`C:\ddmeasure\work\mnt`,
		`C:/ddmeasure/work/mnt`,
		`c:\Users\dd\with space`,
		`D:\Work\Project`,
	}
	var mounts []cluster.Mount
	for _, p := range paths {
		mounts = append(mounts, cluster.Mount{HostPath: p, NodePath: "/data"})
	}
	d, _ := configOf(t, cluster.Profile{Mounts: mounts})
	got := listAt(t, nodesOf(t, d)[0], "extraMounts")
	if len(got) != len(paths) {
		t.Fatalf("%d mounts, want %d", len(got), len(paths))
	}
	for i, p := range paths {
		if got[i]["hostPath"] != p {
			t.Errorf("mounts[%d].hostPath = %q, want %q as written", i, got[i]["hostPath"], p)
		}
	}
}
