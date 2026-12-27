package clustertest_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-97 (DEVDESK-1058), step 1: CheckBackend judges Capabilities.KubernetesImages
// (checkKubernetesImages, called from checkNodeImages): every key is a tested version, every
// tested version has at least one entry unless DefaultImagePinned, the first entry is
// NodeImages[v], versions are three numbers, unique and strictly descending, each image is pinned
// by digest in the DefaultImage repository with the tag v<Version>. A failure says
// "KubernetesImages".

const (
	kiDigestB = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	kiOlder   = niRepo + ":v1.1.9@" + kiDigestB
	kiOldest  = niRepo + ":v1.1.2@" + kiDigestB
)

// kiBackend is niBackend with a table of three versions, newest first.
func kiBackend(mutate func(c *cluster.Capabilities)) func(testing.TB) cluster.Backend {
	return niBackend(func(c *cluster.Capabilities) {
		c.KubernetesImages = map[string][]cluster.KubernetesImage{"1.0.0": {
			{Version: "1.2.3", Image: niGoodImage},
			{Version: "1.1.9", Image: kiOlder},
			{Version: "1.1.2", Image: kiOldest},
		}}
		if mutate != nil {
			mutate(c)
		}
	})
}

func TestCheckBackendAcceptsAConformingTableOfKubernetesImages(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(c *cluster.Capabilities)
	}{
		{"three versions, newest first", nil},
		{"versions compared as numbers, not as text", func(c *cluster.Capabilities) {
			c.KubernetesImages["1.0.0"] = []cluster.KubernetesImage{
				{Version: "1.2.3", Image: niGoodImage},
				{Version: "1.2.0", Image: niRepo + ":v1.2.0@" + kiDigestB},
				{Version: "1.1.11", Image: niRepo + ":v1.1.11@" + kiDigestB},
				{Version: "1.1.9", Image: kiOlder},
			}
		}},
		{"no table when the tool pins its own image", func(c *cluster.Capabilities) {
			c.DefaultImagePinned = true
			c.NodeImages, c.KubernetesImages = nil, nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if problems := problemsOf(t, kiBackend(tt.mutate)); len(problems) != 0 {
				t.Errorf("CheckBackend reported %q on a conforming backend", problems)
			}
		})
	}
}

func TestCheckBackendFailsOnABadTableOfKubernetesImages(t *testing.T) {
	set := func(i int, version, image string) func(c *cluster.Capabilities) {
		return func(c *cluster.Capabilities) {
			c.KubernetesImages["1.0.0"][i] = cluster.KubernetesImage{Version: version, Image: image}
		}
	}
	tests := []struct {
		name   string
		mutate func(c *cluster.Capabilities)
	}{
		{"entries out of order", func(c *cluster.Capabilities) {
			l := c.KubernetesImages["1.0.0"]
			l[1], l[2] = l[2], l[1]
		}},
		{"a duplicate version", set(2, "1.1.9", kiOlder)},
		{"a version with a leading v", set(1, "v1.1.9", kiOlder)},
		{"a version of two numbers", set(1, "1.1", niRepo+":v1.1@"+kiDigestB)},
		{"a tag that is not v<Version>", set(1, "1.1.9", niRepo+":v1.1.8@"+kiDigestB)},
		{"no tag", set(1, "1.1.9", niRepo+"@"+kiDigestB)},
		{"the first entry differs from NodeImages", set(0, "1.2.3", niRepo+":v1.2.3@"+kiDigestB)},
		{"an image with no digest", set(1, "1.1.9", niRepo+":v1.1.9")},
		{"a foreign repository", set(1, "1.1.9", "docker.io/other/node:v1.1.9@"+kiDigestB)},
		{"a key that is not a tested version", func(c *cluster.Capabilities) {
			c.KubernetesImages["2.0.0"] = []cluster.KubernetesImage{{Version: "1.1.9", Image: kiOlder}}
		}},
		{"an empty list for a tested version", func(c *cluster.Capabilities) {
			c.KubernetesImages["1.0.0"] = nil
		}},
		{"no table while a version is tested", func(c *cluster.Capabilities) {
			c.KubernetesImages = nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := problemsOf(t, kiBackend(tt.mutate))
			for _, p := range problems {
				if strings.Contains(p, "KubernetesImages") {
					return
				}
			}
			t.Errorf("CheckBackend reported %q, want a problem that says KubernetesImages", problems)
		})
	}
}
