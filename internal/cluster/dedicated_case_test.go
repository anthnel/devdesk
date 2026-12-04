package cluster_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87c (DEVDESK-983): on Windows the file system does not tell DEVDESK-DEV.YAML from
// devdesk-dev.yaml, so ReadDedicatedFiles compares the prefix `devdesk-`, the suffix `.yaml` and the
// name without regard to ASCII case there, and the name is lowered before ParseName. The comparison
// is ASCII only: strings.EqualFold folds U+017F (long s) to s and U+212A (Kelvin sign) to k, and
// `devdesk` holds both letters, so a name that merely looks like the dedicated one would be taken
// for it. Any byte of 0x80 or more is refused before anything is folded. The platform is the seam
// cluster.SwapDedicatedGOOSForTest, so the Linux CI tests the Windows rule.
//
// The seam is dedicatedGOOS (dedicated_goos.go), read by ReadDedicatedFiles. Written limit: a directory with a per-directory case-sensitive NTFS setting may
// hold two names the comparison confuses; the answer is a display, never a proof.

func TestDedicatedNamesAreComparedWithoutCaseOnWindowsOnly(t *testing.T) {
	const (
		longS  = "ſ" // U+017F, folds to s
		kelvin = "K" // U+212A, folds to k
	)
	cases := []struct {
		file        string
		onWindows   string // the name found, "" when the entry is ignored
		onOtherOSes string
	}{
		{"devdesk-dev.yaml", "dev", "dev"},
		{"DEVDESK-DEV.YAML", "dev", ""},
		{"Devdesk-Dev.Yaml", "dev", ""},
		{"devdesk-DEV.yaml", "dev", ""},
		{"DEVDESK-dev.yaml", "dev", ""},
		{"devdesk-dev.YAML", "dev", ""},
		{"devde" + longS + "k-dev.yaml", "", ""},  // long s for the s of devdesk
		{"devdes" + kelvin + "-dev.yaml", "", ""}, // Kelvin sign for the k of devdesk
		{"devdesk-dev.yaml" + kelvin, "", ""},     // a tail after the suffix
		{"devdesk-d" + "é" + "v.yaml", "", ""},    // a name ParseName refuses
		{"devdesk-dev.yam" + longS, "", ""},       // not the suffix
		{"DEVDE" + longS + "K-DEV.YAML", "", ""},  // every fold at once
		{"devdesk-dev.yml", "", ""},               // another suffix
		{"devdesk_dev.yaml", "", ""},              // another separator
		{"xdevdesk-dev.yaml", "", ""},             // another prefix
		{"devdesk-.yaml", "", ""},                 // no name
	}
	for _, goos := range []string{"windows", "linux"} {
		for _, tc := range cases {
			want := tc.onOtherOSes
			if goos == "windows" {
				want = tc.onWindows
			}
			t.Run(goos+"/"+tc.file, func(t *testing.T) {
				previous := cluster.SwapDedicatedGOOSForTest(goos)
				t.Cleanup(func() { cluster.SwapDedicatedGOOSForTest(previous) })

				home := t.TempDir()
				kube := filepath.Join(home, ".kube")
				if err := os.MkdirAll(kube, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(kube, tc.file), make([]byte, 28), 0o600); err != nil {
					t.Skipf("this file system cannot hold the name %q: %v", tc.file, err)
				}
				found, err := cluster.ReadDedicatedFiles(home)
				if err != nil {
					t.Fatalf("ReadDedicatedFiles: %v", err)
				}
				if want == "" {
					if len(found) != 0 {
						t.Errorf("found %v, want nothing: %q is not a dedicated name on %s", found, tc.file, goos)
					}
					return
				}
				if got, ok := found[want]; !ok || got != cluster.DedicatedResidue || len(found) != 1 {
					t.Errorf("found %v, want {%q: DedicatedResidue} for %q on %s", found, want, tc.file, goos)
				}
			})
		}
	}
}

// A file that holds credentials keeps its class under the Windows comparison, and a link or a
// directory is still "other": only the name rule changed.
func TestDedicatedClassesAreUnchangedByTheWindowsNameRule(t *testing.T) {
	previous := cluster.SwapDedicatedGOOSForTest("windows")
	t.Cleanup(func() { cluster.SwapDedicatedGOOSForTest(previous) })

	home := t.TempDir()
	kube := filepath.Join(home, ".kube")
	if err := os.MkdirAll(filepath.Join(kube, "DEVDESK-DIR.YAML"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kube, "DEVDESK-BIG.YAML"), make([]byte, cluster.ResidueMaxBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kube, "devdesk-small.yaml"), make([]byte, cluster.ResidueMaxBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := cluster.ReadDedicatedFiles(home)
	if err != nil {
		t.Fatalf("ReadDedicatedFiles: %v", err)
	}
	want := map[string]cluster.DedicatedFile{"dir": cluster.DedicatedOther, "big": cluster.DedicatedHeld, "small": cluster.DedicatedResidue}
	if len(found) != len(want) {
		t.Fatalf("found %v, want %v", found, want)
	}
	for name, class := range want {
		if found[name] != class {
			t.Errorf("found[%q] = %v, want %v (all: %v)", name, found[name], class, found)
		}
	}
}

func TestTheDedicatedSeamReturnsThePreviousValue(t *testing.T) {
	previous := cluster.SwapDedicatedGOOSForTest("windows")
	if got := cluster.SwapDedicatedGOOSForTest(previous); got != "windows" {
		t.Errorf("the second swap returned %q, want the value the first one set", got)
	}
}
