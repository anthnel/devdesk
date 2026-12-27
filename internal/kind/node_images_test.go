package kind

import (
	"bufio"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-60b (DEVDESK-876), step 60b.3: the table of node images of the backend and its test against
// tools/engine-vms/versions.env (criterion 4: a bump of the tool cannot go by without the table).
//
// Expected production API (plan 4.1):
//
//	// internal/kind/capabilities.go
//	var nodeImages = map[string]string{"0.33.0": "kindest/node:v1.37.0@sha256:...", "0.32.0": ...}
//	// capabilities.NodeImages = nodeImages; (*Backend).Capabilities returns a copy (maps.Clone)
//
// Nothing here starts the cluster tool (G1): the functions under test are pure.

// versionsValues reads the named variables of versions.env ("NAME=value   # comment", the same
// local parse as versionsOf) and fails the test when one is missing or empty. (The plan calls it
// versionsEnv, which is already the path constant of capabilities_test.go.)
func versionsValues(t *testing.T, names ...string) map[string]string {
	t.Helper()
	f, err := os.Open(versionsEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	got := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		name = strings.TrimSpace(name)
		if !ok || !want[name] {
			continue
		}
		got[name] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if got[n] == "" {
			t.Fatalf("%s holds no %s", versionsEnv, n)
		}
	}
	return got
}

var pinnedNodeImage = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

const keepInSync = "a bump of the tool edits tools/engine-vms/versions.env, kubernetesImages in internal/kind/capabilities.go and the user page together (OC-60b criterion 4, OC-97)"

// Criterion 4: the table holds exactly the two lines of versions.env, byte for byte, and each
// image is pinned by a digest.
func TestEveryTestedVersionHasANodeImage(t *testing.T) {
	v := versionsValues(t, "KIND_N_VERSION", "KIND_N1_VERSION", "KIND_N_NODE", "KIND_N1_NODE")
	want := map[string]string{
		v["KIND_N_VERSION"]:  v["KIND_N_NODE"],
		v["KIND_N1_VERSION"]: v["KIND_N1_NODE"],
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		caps := open(t, shape).Capabilities()

		if !maps.Equal(caps.NodeImages, want) {
			t.Errorf("NodeImages = %q, want %q (KIND_N_NODE and KIND_N1_NODE of %s): %s", caps.NodeImages, want, versionsEnv, keepInSync)
		}
		for version, image := range caps.NodeImages {
			if !pinnedNodeImage.MatchString(image) {
				t.Errorf("NodeImages[%q] = %q, want a reference pinned by a sha256 digest of 64 hex characters", version, image)
			}
		}
		// Whatever the lines say, a declared tested version is a version that has an image.
		for _, version := range caps.TestedVersions {
			if caps.NodeImages[version] == "" {
				t.Errorf("tested version %q has no entry in NodeImages: %s", version, keepInSync)
			}
		}
		for version := range caps.NodeImages {
			if !slices.Contains(caps.TestedVersions, version) {
				t.Errorf("NodeImages has an entry for %q, which is not a tested version: %s", version, keepInSync)
			}
		}
	})
}

// The profile of a tested version warns about nothing; a version nobody tried has no image and
// the Warn of OC-60a says so.
func TestTheDefaultProfileOfATestedVersionWarnsNothing(t *testing.T) {
	v := versionsValues(t, "KIND_N_VERSION", "KIND_N1_VERSION", "KIND_N_NODE", "KIND_N1_NODE")
	caps := openDocker(t).Capabilities()
	checks := caps.ProfileChecks(nil)

	for version, image := range map[string]string{v["KIND_N_VERSION"]: v["KIND_N_NODE"], v["KIND_N1_VERSION"]: v["KIND_N1_NODE"]} {
		p := cluster.DefaultProfile(caps, cluster.Tool{Path: "/x/tool", Version: version})
		if ws := p.Warnings(checks); len(ws) != 0 {
			t.Errorf("version %s: Warnings = %+v, want none: its image is pinned and in the default repository", version, ws)
		}
		if len(p.Nodes) != 1 || p.Nodes[0].Image != image {
			t.Errorf("version %s: Nodes = %+v, want one node with the image of versions.env, %q", version, p.Nodes, image)
		}
		if err := p.Validate(); err != nil {
			t.Errorf("version %s: Validate() = %v", version, err)
		}
	}

	for _, version := range []string{"0.31.0", "0.33.1", "0.33", ""} {
		p := cluster.DefaultProfile(caps, cluster.Tool{Path: "/x/tool", Version: version})
		if len(p.Nodes) != 1 || p.Nodes[0].Image != "" {
			t.Errorf("version %q: Nodes = %+v, want one node with no image (an exact match only)", version, p.Nodes)
		}
		ws := p.Warnings(checks)
		if len(ws) != 1 || ws[0].Field != "nodes[0].image" {
			t.Errorf("version %q: Warnings = %+v, want exactly one, on nodes[0].image: the tool does not pin its own image as far as anyone measured", version, ws)
			continue
		}
		if toolWordOf(ws[0].Text) {
			t.Errorf("version %q: the Warn %q names the cluster tool", version, ws[0].Text)
		}
	}
}

// toolWordOf is the word the vocabulary guard looks for, at the word and in any case.
func toolWordOf(s string) bool {
	return regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`).MatchString(s)
}

// The table is data of the backend, the same on both engines, and what a caller gets is a copy.
func TestNodeImagesDoNotDependOnTheEngineAndAreACopy(t *testing.T) {
	var all []map[string]string
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		first := b.Capabilities().NodeImages
		if len(first) == 0 {
			t.Fatal("NodeImages is empty: the backend declares no image for its tested versions")
		}
		kept := maps.Clone(first)

		// Edit what was returned: the next call must not see it.
		for k := range first {
			first[k] = "docker.io/evil/node:v1"
		}
		first["0.0.1"] = "docker.io/evil/node:v1"
		delete(first, slices.Sorted(maps.Keys(kept))[0])

		again := b.Capabilities().NodeImages
		if !maps.Equal(again, kept) {
			t.Errorf("NodeImages after an edit of a previous result = %q, want %q: Capabilities hands out the map of the package", again, kept)
		}
		all = append(all, kept, again, open(t, shape).Capabilities().NodeImages)
	})
	for i := 1; i < len(all); i++ {
		if !maps.Equal(all[i], all[0]) {
			t.Errorf("NodeImages #%d = %q differs from #0 = %q", i, all[i], all[0])
		}
	}
}

// 60b-D5: the default image the backend declares does not change with the table.
func TestTheDefaultImageIsStillTheToolsOwn(t *testing.T) {
	caps := openDocker(t).Capabilities()
	if caps.DefaultImage != "docker.io/kindest/node" || caps.DefaultImagePinned {
		t.Errorf("DefaultImage = %q, DefaultImagePinned = %v, want docker.io/kindest/node and false: the table gives the profile an image, it does not claim the tool pins its own", caps.DefaultImage, caps.DefaultImagePinned)
	}
	// Every table entry is in that repository, so the Warn of a foreign repository never fires.
	for version, image := range caps.NodeImages {
		if !strings.HasPrefix(image, "kindest/node:") && !strings.HasPrefix(image, "docker.io/kindest/node:") {
			t.Errorf("NodeImages[%q] = %q, want an image of the default repository", version, image)
		}
	}
}

// OC-97 (DEVDESK-1058), step 2: the Kubernetes versions offered for each tested version of the tool.
//
// Expected production API (plan, step 2):
//
//	// internal/kind/capabilities.go
//	var kubernetesImages = map[string][]cluster.KubernetesImage{"0.33.0": {...4}, "0.32.0": {...4}}
//	var nodeImages = defaultImagesOf(kubernetesImages) // each list's [0].Image
//	// capabilities.KubernetesImages = kubernetesImages; (*Backend).Capabilities returns a deep copy
//
//	// tools/engine-vms/versions.env: KIND_N_NODE_2..4 and KIND_N1_NODE_2..4, newest first

// The keys of versions.env that hold the node images of a line, the default first.
func nodeImageKeys(line string) []string {
	return []string{line + "_NODE", line + "_NODE_2", line + "_NODE_3", line + "_NODE_4"}
}

var nodeImageLines = []string{"KIND_N", "KIND_N1"}

// The table and versions.env hold the same images in the same order, and each version is the tag
// of its image without the v.
func TestEveryTestedVersionOffersTheKubernetesImagesOfVersionsEnv(t *testing.T) {
	for _, line := range nodeImageLines {
		t.Run(line, func(t *testing.T) {
			keys := nodeImageKeys(line)
			v := versionsValues(t, append([]string{line + "_VERSION"}, keys...)...)
			want := make([]string, 0, len(keys))
			for _, k := range keys {
				want = append(want, v[k])
			}
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				images := open(t, shape).Capabilities().KubernetesImagesFor(cluster.Tool{Version: v[line+"_VERSION"]})
				var got []string
				for _, i := range images {
					got = append(got, i.Image)
					name, _, _ := strings.Cut(i.Image, "@")
					if _, tag, _ := strings.Cut(name, ":"); tag != "v"+i.Version {
						t.Errorf("Version %q for image %q, want the tag without v", i.Version, i.Image)
					}
				}
				if !slices.Equal(got, want) {
					t.Errorf("images of %s = %q, want %q (%v of %s): %s", v[line+"_VERSION"], got, want, keys, versionsEnv, keepInSync)
				}
			})
		})
	}
}

// Criterion 1: exactly four versions per tested version of the tool, those of its release notes.
func TestTheKubernetesVersionsAreThoseOfTheReleaseNotes(t *testing.T) {
	want := map[string][]string{
		"0.33.0": {"1.37.0", "1.36.4", "1.35.8", "1.34.11"},
		"0.32.0": {"1.36.1", "1.35.5", "1.34.8", "1.33.12"},
	}
	caps := openDocker(t).Capabilities()
	if len(caps.KubernetesImages) != len(want) {
		t.Errorf("KubernetesImages has %d tool versions, want %d", len(caps.KubernetesImages), len(want))
	}
	for tool, versions := range want {
		var got []string
		for _, i := range caps.KubernetesImagesFor(cluster.Tool{Version: tool}) {
			got = append(got, i.Version)
		}
		if !slices.Equal(got, versions) {
			t.Errorf("tool %s offers %q, want %q", tool, got, versions)
		}
	}
}

func TestKubernetesImagesAreACopy(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		first := b.Capabilities().KubernetesImages
		if len(first) != 2 || len(first["0.33.0"]) == 0 {
			t.Fatalf("KubernetesImages = %+v, want a list for each tested version", first)
		}
		kept := map[string][]cluster.KubernetesImage{}
		for k, l := range first {
			kept[k] = slices.Clone(l)
		}

		// Edit a slice entry, then the map: the next call must see neither.
		first["0.33.0"][0] = cluster.KubernetesImage{Version: "9.9.9", Image: "docker.io/evil/node:v9.9.9"}
		delete(first, "0.32.0")

		again := b.Capabilities().KubernetesImages
		if !maps.EqualFunc(again, kept, slices.Equal[[]cluster.KubernetesImage]) {
			t.Errorf("KubernetesImages after an edit of a previous result = %+v, want %+v: Capabilities hands out the table of the package", again, kept)
		}
	})
}
