package clustertest_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-60b (DEVDESK-876), step 60b.2: the conformance suite checks the table of node images a
// backend declares (Capabilities.NodeImages, plan 3.1 decision 60b-D9) and the invariant "the
// default profile of a tested version produces no Warn". It is called from CheckBackend
// (checkNodeImages), so a second backend inherits it without a test of its own.
//
// Each case is a backend that breaks one rule, run through the recording TB of
// conformance_test.go (problemsOf): the suite must report something, and it must be about the
// table or the default profile (not another check that fails by accident).

const (
	niDigest    = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	niRepo      = "docker.io/acme/node"
	niGoodImage = niRepo + ":v1.2.3@" + niDigest
)

// niBackend is the fake with the capabilities of a backend that tests one version, 1.0.0.
func niBackend(mutate func(c *cluster.Capabilities)) func(testing.TB) cluster.Backend {
	return func(testing.TB) cluster.Backend {
		f := clustertest.New()
		f.Caps = cluster.Capabilities{
			Platforms:      []cluster.Platform{cluster.PlatformLinux},
			Operations:     []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete},
			TestedVersions: []string{"1.0.0"},
			DefaultImage:   niRepo,
			NodeImages:     map[string]string{"1.0.0": niGoodImage},
			KubernetesImages: map[string][]cluster.KubernetesImage{
				"1.0.0": {{Version: "1.2.3", Image: niGoodImage}},
			},
		}
		if mutate != nil {
			mutate(&f.Caps)
		}
		return f
	}
}

// mentionsTheTable reports whether a problem is about the node images or the default profile.
func mentionsTheTable(problems []string) bool {
	for _, p := range problems {
		lower := strings.ToLower(p)
		if strings.Contains(lower, "nodeimages") || strings.Contains(lower, "default profile") {
			return true
		}
	}
	return false
}

func TestCheckBackendAcceptsAConformingTableOfNodeImages(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(c *cluster.Capabilities)
	}{
		{"a table that covers the tested version", nil},
		{"no tested version and no table (the fake's default)", func(c *cluster.Capabilities) {
			c.TestedVersions, c.NodeImages, c.KubernetesImages = nil, nil, nil
		}},
		{"an image of the default repository written without its registry", func(c *cluster.Capabilities) {
			c.NodeImages = map[string]string{"1.0.0": "acme/node:v1.2.3@" + niDigest}
			c.KubernetesImages["1.0.0"][0].Image = "acme/node:v1.2.3@" + niDigest
		}},
		{"a tested version without an entry when the tool pins its own image", func(c *cluster.Capabilities) {
			c.DefaultImagePinned = true
			c.NodeImages, c.KubernetesImages = nil, nil
		}},
		{"two tested versions, two entries", func(c *cluster.Capabilities) {
			c.TestedVersions = []string{"1.0.0", "0.9.0"}
			c.NodeImages = map[string]string{"1.0.0": niGoodImage, "0.9.0": niRepo + ":v0.9.0@" + niDigest}
			c.KubernetesImages["0.9.0"] = []cluster.KubernetesImage{{Version: "0.9.0", Image: niRepo + ":v0.9.0@" + niDigest}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if problems := problemsOf(t, niBackend(tt.mutate)); len(problems) != 0 {
				t.Errorf("CheckBackend reported %q on a conforming backend", problems)
			}
		})
	}
}

func TestCheckBackendFailsOnABadTableOfNodeImages(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(c *cluster.Capabilities)
	}{
		{"an entry with an empty version", func(c *cluster.Capabilities) {
			c.NodeImages[""] = niGoodImage
		}},
		{"an entry for a version that is not tested", func(c *cluster.Capabilities) {
			c.NodeImages["2.0.0"] = niRepo + ":v2@" + niDigest
		}},
		{"an image with no digest", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = niRepo + ":v1"
		}},
		{"an empty image", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = ""
		}},
		{"an image that reads as an option", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = "-x@" + niDigest
		}},
		{"an image with a character a backend could not pass on", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = niRepo + ":v1 --privileged@" + niDigest
		}},
		{"a digest that is not 64 hex characters", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = niRepo + ":v1@sha256:abc"
		}},
		{"a table with no default image to compare its repositories with", func(c *cluster.Capabilities) {
			c.DefaultImage = ""
		}},
		{"an image of a registry other than the default one", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = "quay.io/other/node@" + niDigest
		}},
		{"an image of a repository other than the default one", func(c *cluster.Capabilities) {
			c.NodeImages["1.0.0"] = "docker.io/other/node:v1@" + niDigest
		}},
		{"a tested version that has no entry", func(c *cluster.Capabilities) {
			c.TestedVersions = []string{"1.0.0", "0.9.0"}
		}},
		{"no table at all while a version is tested", func(c *cluster.Capabilities) {
			c.NodeImages = nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := problemsOf(t, niBackend(tt.mutate))
			if len(problems) == 0 {
				t.Fatal("CheckBackend reported nothing: the suite does not check the table of node images")
			}
			if !mentionsTheTable(problems) {
				t.Errorf("CheckBackend reported %q, want a problem that says NodeImages or the default profile", problems)
			}
		})
	}
}

// The check reads the table the backend declares each time it is asked, not once: a backend
// whose Capabilities change between two calls is judged on each.
func TestCheckBackendJudgesTheCapabilitiesItIsGiven(t *testing.T) {
	good := problemsOf(t, niBackend(nil))
	bad := problemsOf(t, niBackend(func(c *cluster.Capabilities) { c.NodeImages["1.0.0"] = niRepo + ":v1" }))
	if len(good) != 0 || !mentionsTheTable(bad) {
		t.Errorf("good = %q, bad = %q: the suite must tell a pinned image from an unpinned one", good, bad)
	}
}
