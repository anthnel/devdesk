package cluster_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3b (DEVDESK-970), step B2 (plan E37): the classification of a creation that could not pull
// an image confirms the image the tool names by its REPOSITORY (registry and repository, no tag, no
// digest) against the images the profile asked for: the form the tool prints for an image
// pinned by digest is not measured, and Podman prints `docker.io/` where Docker prints nothing
// (probe section 2). So the unexported splitReference of profile.go is exported as
//
//	func ImageRepository(ref string) (registry, repo string, ok bool)
//
// with the same rule: the first component is a registry when it holds a "." or a ":" or is
// "localhost", else the registry is docker.io, and a single name of docker.io lives under library/.
// ok is false for an empty reference.

func TestImageRepository(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	tests := []struct {
		ref        string
		registry   string
		repo       string
		wantFound  bool
		comment    string
		sameAsNext bool
	}{
		{"", "", "", false, "empty", false},
		{"nginx", "docker.io", "library/nginx", true, "a single name lives under library/", false},
		{"nginx:1.27", "docker.io", "library/nginx", true, "the tag is dropped", false},
		{"kindest/node", "docker.io", "kindest/node", true, "", false},
		{"kindest/node:v0.0.0-probe", "docker.io", "kindest/node", true, "the image of the probe, as Docker prints it", false},
		{"docker.io/kindest/node:v0.0.0-probe", "docker.io", "kindest/node", true, "the same, as Podman prints it", false},
		{"docker.io/library/nginx", "docker.io", "library/nginx", true, "", false},
		{"kindest/node:v1.37.0" + digest, "docker.io", "kindest/node", true, "tag and digest are dropped", false},
		{"kindest/node" + digest, "docker.io", "kindest/node", true, "a digest alone", false},
		{"ghcr.io/x/node:1", "ghcr.io", "x/node", true, "a registry with a dot", false},
		{"localhost/x/node", "localhost", "x/node", true, "localhost is a registry", false},
		{"localhost:5000/a/b:1", "localhost:5000", "a/b", true, "a port makes a registry; the tag after the last slash only", false},
		{"registry.local:5000/app", "registry.local:5000", "app", true, "", false},
		{"registry.local:5000/app:2" + digest, "registry.local:5000", "app", true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.ref, func(t *testing.T) {
			registry, repo, ok := cluster.ImageRepository(tt.ref)
			if registry != tt.registry || repo != tt.repo || ok != tt.wantFound {
				t.Errorf("ImageRepository(%q) = (%q, %q, %v), want (%q, %q, %v) %s",
					tt.ref, registry, repo, ok, tt.registry, tt.repo, tt.wantFound, tt.comment)
			}
		})
	}
}

// What the classification relies on: the two spellings of the one image of the probe are the same
// repository, and the balancer image of the tool is another.
func TestTheTwoSpellingsOfOneImageShareARepository(t *testing.T) {
	r1, p1, _ := cluster.ImageRepository("kindest/node:v0.0.0-probe")
	r2, p2, _ := cluster.ImageRepository("docker.io/kindest/node:v0.0.0-probe")
	if r1 != r2 || p1 != p2 {
		t.Errorf("(%q, %q) and (%q, %q) differ", r1, p1, r2, p2)
	}
	r3, p3, _ := cluster.ImageRepository("docker.io/envoyproxy/envoy:v1.36.2")
	if r3 == r1 && p3 == p1 {
		t.Error("the balancer image is taken for the node image")
	}
}

// Warnings keeps its reading of a reference: the exported function is the one it uses (a Warn for
// a foreign registry or repository still comes out the same).
func TestWarningsStillReadTheReferenceTheSameWay(t *testing.T) {
	p := cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "ghcr.io/x/node:1"}}}
	got := p.Warnings(cluster.Checks{DefaultImage: "docker.io/kindest/node", DefaultImagePinned: false})
	found := false
	for _, w := range got {
		if strings.Contains(w.Text, "registry 'ghcr.io'") {
			found = true
		}
	}
	if !found {
		t.Errorf("Warnings = %+v, want the foreign registry reported", got)
	}
}
