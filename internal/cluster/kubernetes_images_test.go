package cluster_test

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-97 (DEVDESK-1058), step 1: the neutral model of the Kubernetes versions a backend offers.
//
// Expected production API (plan, step 1):
//
//	// internal/cluster/kubernetes_images.go
//	type KubernetesImage struct{ Version, Image string }
//	func (c Capabilities) KubernetesImagesFor(t Tool) []KubernetesImage // exact match, a copy; nil otherwise
//	func (p Profile) WithNodeImage(image string) Profile               // a copy; "" is p.Clone()
//	func (p Profile) GivesNodeImage() bool
//	func (p Profile) KubernetesOf(images []KubernetesImage) (string, bool)
//
//	// internal/cluster/capabilities.go
//	Capabilities.KubernetesImages map[string][]KubernetesImage

const (
	kiImage137 = "docker.io/acme/node:v1.37.0@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	kiImage136 = "docker.io/acme/node:v1.36.4@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func kiTable() []cluster.KubernetesImage {
	return []cluster.KubernetesImage{
		{Version: "1.37.0", Image: kiImage137},
		{Version: "1.36.4", Image: kiImage136},
	}
}

func TestKubernetesImagesForMatchesTheToolVersionExactly(t *testing.T) {
	caps := cluster.Capabilities{KubernetesImages: map[string][]cluster.KubernetesImage{
		"0.33.0": kiTable(),
		// A backend that declares an empty key is not to be believed: an unreadable version has no list.
		"": kiTable(),
	}}

	tests := []struct {
		version string
		want    []cluster.KubernetesImage
	}{
		{"0.33.0", kiTable()},
		{"0.33.1", nil},
		{"0.33", nil},
		{"v0.33.0", nil},
		{"0.32.0", nil},
		{"", nil},
	}
	for _, tt := range tests {
		got := caps.KubernetesImagesFor(cluster.Tool{Path: "/x/tool", Version: tt.version})
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("KubernetesImagesFor(%q) = %+v, want %+v", tt.version, got, tt.want)
		}
	}

	if got := (cluster.Capabilities{}).KubernetesImagesFor(cluster.Tool{Version: "0.33.0"}); got != nil {
		t.Errorf("KubernetesImagesFor with no table = %+v, want nil", got)
	}
}

func TestKubernetesImagesForReturnsACopy(t *testing.T) {
	caps := cluster.Capabilities{KubernetesImages: map[string][]cluster.KubernetesImage{"0.33.0": kiTable()}}
	tool := cluster.Tool{Version: "0.33.0"}

	first := caps.KubernetesImagesFor(tool)
	if len(first) != 2 {
		t.Fatalf("KubernetesImagesFor = %+v, want the two entries", first)
	}
	first[0] = cluster.KubernetesImage{Version: "9.9.9", Image: "docker.io/evil/node:v9"}

	if got := caps.KubernetesImagesFor(tool); !reflect.DeepEqual(got, kiTable()) {
		t.Errorf("after an edit of a previous result = %+v, want %+v", got, kiTable())
	}
}

func kiProfile(nodes ...cluster.NodeSpec) cluster.Profile {
	return cluster.Profile{
		Name:       "dev",
		Nodes:      nodes,
		Ports:      []cluster.PortMapping{{HostPort: 8080, NodePort: 30080, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "tcp"}},
		Mounts:     []cluster.Mount{{HostPath: absPath("srv", "data"), NodePath: "/data", ReadOnly: true}},
		APIAddress: netip.MustParseAddr("127.0.0.1"),
	}
}

func kiCP(image string) cluster.NodeSpec {
	return cluster.NodeSpec{Role: cluster.RoleControlPlane, Image: image}
}

func kiWK(image string) cluster.NodeSpec {
	return cluster.NodeSpec{Role: cluster.RoleWorker, Image: image}
}

func TestWithNodeImageSetsTheImageOfEveryNode(t *testing.T) {
	p := kiProfile(kiCP("docker.io/acme/node:a"), kiWK("docker.io/acme/node:b"))
	before := p.Clone()

	got := p.WithNodeImage(kiImage136)

	want := kiProfile(kiCP(kiImage136), kiWK(kiImage136))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WithNodeImage = %+v, want %+v (name, ports, mounts and API address kept)", got, want)
	}
	if !reflect.DeepEqual(p, before) {
		t.Errorf("the profile was modified: %+v, want %+v", p, before)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("Validate() = %v", err)
	}

	got.Nodes[0].Image = "edited"
	got.Ports[0].HostPort = 1
	got.Mounts[0].HostPath = "/edited"
	if !reflect.DeepEqual(p, before) {
		t.Errorf("the result shares a slice with the profile: %+v, want %+v", p, before)
	}
}

func TestWithNodeImageWithNoImageIsACopy(t *testing.T) {
	p := kiProfile(kiCP("docker.io/acme/node:a"), kiWK(""))
	before := p.Clone()

	got := p.WithNodeImage("")
	if !reflect.DeepEqual(got, before) {
		t.Errorf(`WithNodeImage("") = %+v, want %+v`, got, before)
	}
	got.Nodes[0].Image = "edited"
	got.Ports[0].HostPort = 1
	got.Mounts[0].HostPath = "/edited"
	if !reflect.DeepEqual(p, before) {
		t.Errorf(`WithNodeImage("") shares a slice with the profile: %+v`, p)
	}
}

func TestWithNodeImageGivesAProfileWithNoNodeOneControlPlane(t *testing.T) {
	p := kiProfile()
	got := p.WithNodeImage(kiImage136)

	if want := []cluster.NodeSpec{kiCP(kiImage136)}; !reflect.DeepEqual(got.Nodes, want) {
		t.Errorf("Nodes = %+v, want %+v", got.Nodes, want)
	}
	if p.Nodes != nil {
		t.Errorf("the profile was given nodes: %+v", p.Nodes)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("Validate() = %v", err)
	}
}

func TestGivesNodeImage(t *testing.T) {
	tests := []struct {
		name  string
		nodes []cluster.NodeSpec
		want  bool
	}{
		{"no node", nil, false},
		{"no image on any node", []cluster.NodeSpec{kiCP(""), kiWK("")}, false},
		{"an image on a worker only", []cluster.NodeSpec{kiCP(""), kiWK(kiImage136)}, true},
		{"an image on every node", []cluster.NodeSpec{kiCP(kiImage136), kiWK(kiImage136)}, true},
	}
	for _, tt := range tests {
		if got := kiProfile(tt.nodes...).GivesNodeImage(); got != tt.want {
			t.Errorf("%s: GivesNodeImage() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestKubernetesOfNamesTheVersionOnlyWhenEveryNodeIsOnOneEntry(t *testing.T) {
	// A tag alone is not the entry: the digest is part of the image.
	tagOnly, _, _ := strings.Cut(kiImage136, "@")

	tests := []struct {
		name  string
		nodes []cluster.NodeSpec
		want  string
		ok    bool
	}{
		{"every node on one entry", []cluster.NodeSpec{kiCP(kiImage136), kiWK(kiImage136)}, "1.36.4", true},
		{"one node", []cluster.NodeSpec{kiCP(kiImage137)}, "1.37.0", true},
		{"mixed entries", []cluster.NodeSpec{kiCP(kiImage137), kiWK(kiImage136)}, "", false},
		{"an image outside the table", []cluster.NodeSpec{kiCP("registry.example.com/node:v1")}, "", false},
		{"the tag without the digest", []cluster.NodeSpec{kiCP(tagOnly)}, "", false},
		{"one node without an image", []cluster.NodeSpec{kiCP(kiImage136), kiWK("")}, "", false},
		{"no image at all", []cluster.NodeSpec{kiCP(""), kiWK("")}, "", false},
		{"no node", nil, "", false},
	}
	for _, tt := range tests {
		got, ok := kiProfile(tt.nodes...).KubernetesOf(kiTable())
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s: KubernetesOf = (%q, %v), want (%q, %v)", tt.name, got, ok, tt.want, tt.ok)
		}
	}
	if got, ok := kiProfile(kiCP(kiImage136)).KubernetesOf(nil); got != "" || ok {
		t.Errorf("KubernetesOf with no table = (%q, %v), want none", got, ok)
	}
}
