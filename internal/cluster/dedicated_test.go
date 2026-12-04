package cluster_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63a2 (DEVDESK-880), step 11 of the amended plan, X2 and X3: what is in ~/.kube under the dedicated
// names, looked at without opening a file, so the creation form can refuse a name before the backend
// does. What the production code must provide for this package to compile:
//
//	dedicated.go
//	  const ResidueMaxBytes = 64                   // the largest file taken for the residue of a deletion
//	  type DedicatedFile int                       // DedicatedResidue, DedicatedHeld, DedicatedOther
//	  func ReadDedicatedFiles(home string) (map[string]DedicatedFile, error)
//
// It is I/O: only a Cmd calls it (Rule 110). It lists <home>/.kube by name, looks at each entry that is
// devdesk-<name>.yaml with a name ParseName accepts through the lstat of its directory entry, and never
// opens a file (OC-66 criterion 4). The key is the name.

func writeSized(t *testing.T, home, name string, size int, mode os.FileMode) string {
	t.Helper()
	path := dedicatedPath(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheResidueThresholdIs64Bytes(t *testing.T) {
	if cluster.ResidueMaxBytes != 64 {
		t.Errorf("ResidueMaxBytes = %d, want 64: the tool keeps a 28-byte file and a kubeconfig with credentials is larger (OC-58)", cluster.ResidueMaxBytes)
	}
}

func TestReadDedicatedFilesJudgesBySize(t *testing.T) {
	home := t.TempDir()
	writeSized(t, home, "emptied", 28, 0o600)
	writeSized(t, home, "edge", cluster.ResidueMaxBytes, 0o600)
	writeSized(t, home, "over", cluster.ResidueMaxBytes+1, 0o600)
	writeSized(t, home, "held", 200, 0o600)
	writeSized(t, home, "zero", 0, 0o600)

	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil {
		t.Fatalf("ReadDedicatedFiles: %v", err)
	}
	want := map[string]cluster.DedicatedFile{
		"emptied": cluster.DedicatedResidue, "edge": cluster.DedicatedResidue, "zero": cluster.DedicatedResidue,
		"over": cluster.DedicatedHeld, "held": cluster.DedicatedHeld,
	}
	if len(got) != len(want) {
		t.Errorf("got %d entries %v, want %d", len(got), got, len(want))
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %v, want %v", name, got[name], w)
		}
	}
}

// Only devdesk-<name>.yaml with a name the rule of listed names accepts is looked at.
func TestReadDedicatedFilesIgnoresWhatIsNotADedicatedName(t *testing.T) {
	// "devdesk-Bad.yaml" is a refused name under the case-sensitive rule; the Windows rule folds it
	// to "bad" (dedicated_case_test.go), so this case pins the rule of the other systems.
	previous := cluster.SwapDedicatedGOOSForTest("linux")
	t.Cleanup(func() { cluster.SwapDedicatedGOOSForTest(previous) })

	home := t.TempDir()
	writeSized(t, home, "dev", 200, 0o600)
	kube := filepath.Join(home, ".kube")
	for _, name := range []string{
		"devdesk-Bad.yaml", "devdesk-.yaml", "devdesk-a..b.yaml", "other.yaml", "config", "devdesk-dev.yml", "devdesk-dev.yaml.bak", "xdevdesk-ci.yaml",
	} {
		if err := os.WriteFile(filepath.Join(kube, name), []byte(strings.Repeat("x", 200)), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil {
		t.Fatalf("ReadDedicatedFiles: %v", err)
	}
	if len(got) != 1 || got["dev"] != cluster.DedicatedHeld {
		t.Errorf("got %v, want only dev", got)
	}
}

func TestReadDedicatedFilesWithoutKubeDir(t *testing.T) {
	got, err := cluster.ReadDedicatedFiles(t.TempDir())
	if err != nil {
		t.Errorf("a missing ~/.kube is an answer, not an error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %v, want an empty map", got)
	}
}

func TestReadDedicatedFilesWithARelativeHome(t *testing.T) {
	// A relative home would read the directory of the process: refused before any I/O.
	dir := t.TempDir()
	t.Chdir(dir)
	writeSized(t, dir, "dev", 200, 0o600) // ./.kube/devdesk-dev.yaml, which a relative "." would find

	got, err := cluster.ReadDedicatedFiles(".")
	if err == nil {
		t.Fatalf("ReadDedicatedFiles(\".\") = %v, want an error", got)
	}
	if len(got) != 0 {
		t.Errorf("got %v with the error: nothing was read", got)
	}
	if _, err := cluster.ReadDedicatedFiles(""); err == nil {
		t.Error("an empty home was accepted")
	}
}
