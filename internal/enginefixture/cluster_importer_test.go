package enginefixture_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// Importing what the cluster contract recorder wrote: one configuration is a
// version of the tool, the engine it ran on with its version, and the mode; the
// versions of the tool and of its engine must be on one line of versions.env; and
// what the tool read on stdin is read by the leak check like everything else.

const clusterCampaign = "cluster-tool"

// putCluster writes a cluster tool fixture under root as the recorder would.
func putCluster(t *testing.T, root string, c cl) string {
	t.Helper()
	return impPutBytes(t, root, clusterCampaign, c.name(), []byte(c.text()))
}

func clusterID(c cl) string { return clusterCampaign + "/" + strings.TrimSuffix(c.name(), ".cli") }

// requireImportable fails the test unless the fixture alone is a valid batch: a
// refusal of a mixed or a leaking batch means something only when each part was fine.
func requireImportable(t *testing.T, c cl) {
	t.Helper()
	from := t.TempDir()
	putCluster(t, from, c)
	if _, err := impImport(from, t.TempDir()); err != nil {
		t.Fatalf("test bug or missing support: %s alone is refused: %v", clusterID(c), err)
	}
}

func clusterBatch() []cl { return []cl{defaultCl(), listCl()} }

func TestImportWritesAClusterBatch(t *testing.T) {
	from, into := t.TempDir(), t.TempDir()
	batch := clusterBatch()
	for _, c := range batch {
		putCluster(t, from, c)
	}

	got, err := impImport(from, into)

	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	for _, want := range []string{"kind 0.33.0", "podman 6.2.1", "rootless"} {
		if !strings.Contains(got.Engine, want) {
			t.Errorf("Engine = %q, want it to say %q", got.Engine, want)
		}
	}
	if want := []string{clusterID(batch[0]), clusterID(batch[1])}; !slices.Equal(got.Written, want) {
		t.Errorf("Written = %v, want %v", got.Written, want)
	}
	for _, c := range batch {
		data, err := os.ReadFile(filepath.Join(into, clusterCampaign, c.name()))
		if err != nil {
			t.Fatalf("%s is not in the target: %v", clusterID(c), err)
		}
		if !bytes.Equal(data, []byte(c.text())) {
			t.Errorf("%s was not written byte for byte as the recorder produced it (stdin included)", clusterID(c))
		}
	}
}

// Each provider and each line is a configuration of its own: the supported ones
// are imported, the others are refused with nothing written.
func TestImportChecksTheVersionsOfTheToolAndOfItsProvider(t *testing.T) {
	tests := []struct {
		name        string
		kindVersion string
		prov        string
		provVersion string
		mode        string
		ok          bool
	}{
		{"N on a docker N", "0.33.0", "docker", "29.10.1", "rootful", true},
		{"N on a podman N", "0.33.0", "podman", "6.2.1", "rootless", true},
		{"N-1 on a docker N-1", "0.32.0", "docker", "28.5.2", "rootful", true},
		{"N-1 on a podman N-1", "0.32.0", "podman", "5.8.11", "rootless", true},
		{"N on a podman N-1", "0.33.0", "podman", "5.8.11", "rootless", false},
		{"N-1 on a docker N", "0.32.0", "docker", "29.10.1", "rootful", false},
		{"a tool that is neither N nor N-1", "0.31.0", "podman", "5.8.11", "rootless", false},
		{"a provider that is neither N nor N-1", "0.32.0", "docker", "27.0.0", "rootful", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, into := t.TempDir(), t.TempDir()
			c := defaultCl()
			c.kindVersion, c.provTool, c.provVersion, c.mode = tt.kindVersion, tt.prov, tt.provVersion, tt.mode
			putCluster(t, from, c)

			got, err := impImport(from, into)

			if tt.ok {
				if err != nil || !slices.Equal(got.Written, []string{clusterID(c)}) {
					t.Fatalf("Import = %+v, %v, want %s written", got, err, clusterID(c))
				}
				return
			}
			if err == nil {
				t.Fatalf("Import accepted the batch: %+v", got)
			}
			if !strings.Contains(err.Error(), "provider") && !strings.Contains(err.Error(), "versions.env") {
				t.Errorf("error %q says neither which line nor where the versions are", err)
			}
			if n := impCountFixtures(impSnapshot(t, into)); n != 0 {
				t.Errorf("the target holds %d fixtures after a refused import", n)
			}
		})
	}
}

// One recording is one configuration: a version of the tool, one engine with its
// version, one mode. Anything mixed is refused, with the target untouched.
func TestImportRefusesTwoClusterConfigurations(t *testing.T) {
	other := func(edit func(*cl)) cl {
		c := listCl()
		edit(&c)
		return c
	}
	tests := []struct {
		name  string
		other cl
	}{
		{"another version of the tool", other(func(c *cl) {
			c.kindVersion, c.provVersion, c.provTool, c.mode = "0.32.0", "5.8.11", "podman", "rootless"
		})},
		{"another engine", other(func(c *cl) { c.provTool, c.provVersion, c.mode = "docker", "29.10.1", "rootless" })},
		{"another mode", other(func(c *cl) { c.mode = "rootful" })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireImportable(t, defaultCl())
			requireImportable(t, tt.other)
			from, into := t.TempDir(), t.TempDir()
			putCluster(t, from, defaultCl())
			putCluster(t, from, tt.other)

			_, err := impImport(from, into)

			if err == nil {
				t.Fatal("Import accepted a batch of two configurations")
			}
			if !strings.Contains(err.Error(), clusterID(tt.other)) && !strings.Contains(err.Error(), clusterID(defaultCl())) {
				t.Errorf("error %q names neither of the files", err)
			}
			if n := impCountFixtures(impSnapshot(t, into)); n != 0 {
				t.Errorf("the target holds %d fixtures after a refused import", n)
			}
		})
	}

	t.Run("an engine fixture with a cluster tool fixture", func(t *testing.T) {
		requireImportable(t, defaultCl())
		from, into := t.TempDir(), t.TempDir()
		putCluster(t, from, defaultCl())
		impPut(t, from, impPodmanFx("containers", "ps", "2026-12-04", "x\n"))

		if _, err := impImport(from, into); err == nil {
			t.Error("Import accepted a batch of an engine and a cluster tool")
		}
	})
}

// Each recorder stamps its own files: the cluster one writes the cluster tool, the
// engine one the engines, and the importer does not take one for the other.
func TestImportChecksWhoStampedAClusterBatch(t *testing.T) {
	requireImportable(t, defaultCl()) // stamped by the cluster recorder: the rest is refused for its stamp alone
	t.Run("the cluster tool stamped by the engine recorder", func(t *testing.T) {
		from, into := t.TempDir(), t.TempDir()
		c := defaultCl()
		c.recordedBy = enginefixture.RecordedByContract
		putCluster(t, from, c)

		if _, err := impImport(from, into); err == nil {
			t.Error("a cluster tool fixture stamped engine-contract:record was imported")
		}
	})
	t.Run("an engine stamped by the cluster recorder", func(t *testing.T) {
		from, into := t.TempDir(), t.TempDir()
		f := impPodmanFx("containers", "ps", "2026-12-04", "x\n")
		f.Meta.RecordedBy = enginefixture.RecordedByClusterContract
		impPut(t, from, f)

		if _, err := impImport(from, into); err == nil {
			t.Error("an engine fixture stamped cluster-contract:record was imported")
		}
	})
	t.Run("a hand-written stamp", func(t *testing.T) {
		from, into := t.TempDir(), t.TempDir()
		c := defaultCl()
		c.recordedBy = "synthetic"
		putCluster(t, from, c)

		if _, err := impImport(from, into); err == nil {
			t.Error("a cluster tool fixture stamped synthetic was imported")
		}
	})
}

// The leak check reads what the tool was given: a path of the recording user in
// the configuration refuses the batch, names file, line and rule, and never
// repeats what it found.
func TestImportRefusesAStdinThatLeaks(t *testing.T) {
	for name, stdin := range map[string][]byte{
		"text":   []byte("kind: Cluster\nnodes:\n- role: control-plane\n  extraMounts:\n  - hostPath: /home/someone/work\n"),
		"base64": []byte("\xff\x00 /home/someone/work"),
	} {
		t.Run(name, func(t *testing.T) {
			clean := defaultCl()
			clean.stdin = []byte("kind: Cluster\n")
			requireImportable(t, clean)
			from, into := t.TempDir(), t.TempDir()
			c := defaultCl()
			c.stdin = stdin
			putCluster(t, from, c)

			_, err := impImport(from, into)

			if err == nil {
				t.Fatal("Import accepted a stdin that holds a personal path")
			}
			if !strings.Contains(err.Error(), clusterID(c)) || !strings.Contains(err.Error(), "personal-path") {
				t.Errorf("error %q does not name the file and the rule", err)
			}
			if strings.Contains(err.Error(), "someone") {
				t.Errorf("error %q repeats what it found", err)
			}
			if n := impCountFixtures(impSnapshot(t, into)); n != 0 {
				t.Errorf("the target holds %d fixtures after a refused import", n)
			}
		})
	}
}

// What the tool read is part of the fixture: another stdin is another fixture, the
// same one with another date is the one already there.
func TestImportComparesTheStdin(t *testing.T) {
	into := t.TempDir()
	first := t.TempDir()
	putCluster(t, first, defaultCl())
	if _, err := impImport(first, into); err != nil {
		t.Fatal(err)
	}
	before := impSnapshot(t, into)

	sameLater := t.TempDir()
	c := defaultCl()
	putCluster(t, sameLater, c)
	later := strings.Replace(c.text(), "# recorded: 2026-12-04", "# recorded: 2027-01-02", 1)
	impPutBytes(t, sameLater, clusterCampaign, c.name(), []byte(later))
	got, err := impImport(sameLater, into)
	if err != nil || !slices.Equal(got.Unchanged, []string{clusterID(c)}) || len(got.Written) != 0 {
		t.Fatalf("Import of the same fixture on another day = %+v, %v, want it unchanged", got, err)
	}
	if !equalSnapshots(before, impSnapshot(t, into)) {
		t.Error("the target changed although only the date differs")
	}

	another := defaultCl()
	another.stdin = []byte("kind: Cluster\nnodes:\n- role: control-plane\n- role: worker\n")
	changed := t.TempDir()
	putCluster(t, changed, another)
	got, err = impImport(changed, into)
	if err != nil || !slices.Equal(got.Written, []string{clusterID(c)}) || len(got.Unchanged) != 0 {
		t.Fatalf("Import with another stdin = %+v, %v, want it written", got, err)
	}
	data, _ := os.ReadFile(filepath.Join(into, clusterCampaign, c.name()))
	if !bytes.Equal(data, []byte(another.text())) {
		t.Error("the target does not hold the fixture with the new stdin")
	}
}

// The fixtures of the same configuration that the batch did not produce are listed
// and never deleted; those of another engine or another version of the tool are
// not even listed.
func TestImportListsOnlyTheSameClusterConfigurationAsNotProduced(t *testing.T) {
	into := t.TempDir()
	gone := defaultCl()
	gone.scenario = "gone-scenario"
	otherEngine := defaultCl()
	// The same tool version and the same mode: only the engine it ran on differs.
	otherEngine.provTool, otherEngine.provVersion, otherEngine.scenario = "docker", "29.10.1", "other-engine"
	otherLine := defaultCl()
	otherLine.kindVersion, otherLine.provVersion, otherLine.scenario = "0.32.0", "5.8.11", "other-line"
	for _, c := range []cl{gone, otherEngine, otherLine} {
		putCluster(t, into, c)
	}
	from := t.TempDir()
	putCluster(t, from, defaultCl())

	got, err := impImport(from, into)

	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if want := []string{clusterID(gone)}; !slices.Equal(got.NotProduced, want) {
		t.Errorf("NotProduced = %v, want %v", got.NotProduced, want)
	}
	for _, c := range []cl{gone, otherEngine, otherLine} {
		if _, err := os.Stat(filepath.Join(into, clusterCampaign, c.name())); err != nil {
			t.Errorf("%s was deleted from the target: %v", clusterID(c), err)
		}
	}
}
