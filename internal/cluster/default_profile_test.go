package cluster_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-60b (DEVDESK-876), step 60b.1: the default profile and the table of digests it reads.
//
// Expected production API (plan 4.1):
//
//	// internal/cluster/capabilities.go: Capabilities gains a field
//	NodeImages map[string]string // key: a Tool.Version, value: "repo:tag@sha256:<64 hex>"
//
//	// internal/cluster/default_profile.go
//	const DefaultProfileLabel = "Default profile"
//	func DefaultProfile(caps Capabilities, tool Tool) Profile // pure, a fresh value at each call
//
// The profile is what a creation uses when the user picked none. It is generated in memory
// when a creation asks for it and is never written anywhere (decision 8e); the static half of
// that promise is TestTheDefaultProfileIsBuiltOnlyWhereACreationIsAsked in internal/engineguard.

const (
	// dpVersion is a version the fake backend of these tests declares an image for.
	dpVersion = "1.0.0"
	// dpImage is that image: the repository of dpCaps().DefaultImage, a tag and a digest.
	dpImage = defaultRepository + ":v1@" + pinnedDigest
)

// dpCaps is a backend that pins one version by digest, in the repository it declares as its
// default one (so the profile warns about nothing).
func dpCaps() cluster.Capabilities {
	return cluster.Capabilities{
		Platforms:      []cluster.Platform{cluster.PlatformLinux},
		Operations:     []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete},
		TestedVersions: []string{dpVersion},
		DefaultImage:   defaultRepository,
		NodeImages:     map[string]string{dpVersion: dpImage},
	}
}

// Criteria 1 and 5: one control-plane node, the API on loopback, no host port and no mount, the
// base name of the clusters.
func TestDefaultProfileHasOneControlPlaneOnLoopback(t *testing.T) {
	caps := dpCaps()
	p := cluster.DefaultProfile(caps, cluster.Tool{Path: "/usr/bin/tool", Version: dpVersion})

	if p.Name != "dev" {
		t.Errorf("Name = %q, want %q (FirstFreeName numbers it: dev, dev-2, ...)", p.Name, cluster.DefaultNameBase)
	}
	if len(p.Nodes) != 1 {
		t.Fatalf("Nodes = %+v, want exactly one control-plane node (criterion 1)", p.Nodes)
	}
	if p.Nodes[0].Role != cluster.RoleControlPlane {
		t.Errorf("Nodes[0].Role = %q, want %q", p.Nodes[0].Role, cluster.RoleControlPlane)
	}
	if p.Nodes[0].Image != dpImage {
		t.Errorf("Nodes[0].Image = %q, want the entry of NodeImages for the version, %q", p.Nodes[0].Image, dpImage)
	}
	if p.APIAddress != cluster.DefaultAPIAddress || p.APIAddress.String() != "127.0.0.1" {
		t.Errorf("APIAddress = %v, want 127.0.0.1", p.APIAddress)
	}
	if len(p.Ports) != 0 {
		t.Errorf("Ports = %+v, want none: two default clusters must not fight for a host port (criterion 5)", p.Ports)
	}
	if len(p.Mounts) != 0 {
		t.Errorf("Mounts = %+v, want none: the default profile mounts nothing of the host", p.Mounts)
	}
	if err := p.Validate(); err != nil {
		t.Errorf("Validate() = %v: a generated profile passes the checks a written one does", err)
	}
	if ws := p.Warnings(caps.ProfileChecks(nil)); len(ws) != 0 {
		t.Errorf("Warnings = %+v, want none for a version the backend pins by digest", ws)
	}
}

// Criterion 2 and decision 60b-D4: the version is matched exactly; with no entry the node has
// no image (the tool picks its own) and the Warn of OC-60a applies as it is.
func TestDefaultProfileWithoutAKnownDigestHasNoImage(t *testing.T) {
	const noImageWarning = "A node has no image: the cluster tool picks its own default, which it does not pin by digest"
	for _, tc := range []struct {
		name    string
		version string
		images  map[string]string
	}{
		{"a version that is not in the table", "9.9.9", map[string]string{dpVersion: dpImage}},
		{"a patch of a tested version", "1.0.1", map[string]string{dpVersion: dpImage}},
		{"a prefix of a tested version", "1.0", map[string]string{dpVersion: dpImage}},
		{"the same version with a prefix", "v1.0.0", map[string]string{dpVersion: dpImage}},
		{"an unreadable version", "", map[string]string{dpVersion: dpImage}},
		{"no table at all", "9.9.9", nil},
		{"an empty table", dpVersion, map[string]string{}},
		{"no table and no version", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps := dpCaps()
			caps.NodeImages = tc.images
			p := cluster.DefaultProfile(caps, cluster.Tool{Version: tc.version})

			if len(p.Nodes) != 1 || p.Nodes[0].Role != cluster.RoleControlPlane {
				t.Fatalf("Nodes = %+v, want one control-plane node even with no image", p.Nodes)
			}
			if p.Nodes[0].Image != "" {
				t.Errorf("Nodes[0].Image = %q, want none: a digest belongs to one version of the tool, an image that was not tried is never presented as pinned", p.Nodes[0].Image)
			}
			if err := p.Validate(); err != nil {
				t.Errorf("Validate() = %v: a profile without an image is valid", err)
			}

			ws := p.Warnings(caps.ProfileChecks(nil))
			if len(ws) != 1 || ws[0].Field != "nodes[0].image" || ws[0].Text != noImageWarning {
				t.Errorf("Warnings = %+v, want exactly the one Warn %q on nodes[0].image", ws, noImageWarning)
			}

			caps.DefaultImagePinned = true
			if ws := p.Warnings(caps.ProfileChecks(nil)); len(ws) != 0 {
				t.Errorf("Warnings with DefaultImagePinned = %+v, want none: the tool pins its own image then", ws)
			}
		})
	}
}

// The profile does not depend on anything but its two arguments, and it does not borrow them.
func TestDefaultProfileIsAFreshValue(t *testing.T) {
	caps := dpCaps()
	tool := cluster.Tool{Path: "/usr/bin/tool", Version: dpVersion}

	first := cluster.DefaultProfile(caps, tool)
	second := cluster.DefaultProfile(caps, tool)
	if !reflect.DeepEqual(first, second) {
		t.Errorf("two calls differ: %+v and %+v (the function is pure)", first, second)
	}

	first.Nodes[0].Image = "docker.io/other/node:v2"
	first.Nodes[0].Role = cluster.RoleWorker
	first.Nodes = append(first.Nodes, cluster.NodeSpec{Role: cluster.RoleWorker})
	first.Ports = append(first.Ports, cluster.PortMapping{HostPort: 8080, NodePort: 80})
	first.Mounts = append(first.Mounts, cluster.Mount{HostPath: "/etc", NodePath: "/etc"})
	first.Name = "changed"

	// Compare with values written down, not with another call: two results that alias the same
	// memory would agree with each other and both be wrong.
	third := cluster.DefaultProfile(caps, tool)
	for name, p := range map[string]cluster.Profile{"an earlier result": second, "a later call": third} {
		if len(p.Nodes) != 1 || p.Nodes[0].Role != cluster.RoleControlPlane || p.Nodes[0].Image != dpImage {
			t.Errorf("%s = %+v, want one control-plane node with %q: editing a returned profile changed another", name, p.Nodes, dpImage)
		}
		if len(p.Ports) != 0 || len(p.Mounts) != 0 || p.Name != "dev" {
			t.Errorf("%s = %+v: editing a returned profile changed another", name, p)
		}
	}
	if got := caps.NodeImages[dpVersion]; got != dpImage {
		t.Errorf("NodeImages[%q] = %q after the profile was edited, want it untouched", dpVersion, got)
	}
}

// DefaultProfile reads the table, it never writes it.
func TestDefaultProfileLeavesTheTableAlone(t *testing.T) {
	caps := dpCaps()
	before := map[string]string{dpVersion: dpImage}
	_ = cluster.DefaultProfile(caps, cluster.Tool{Version: "9.9.9"})
	_ = cluster.DefaultProfile(caps, cluster.Tool{Version: dpVersion})
	if !reflect.DeepEqual(caps.NodeImages, before) {
		t.Errorf("NodeImages = %v, want %v: the function modified the declaration of the backend", caps.NodeImages, before)
	}
}

// Criterion 5: several default clusters get different names, and none asks for a host port, so
// they cannot collide.
func TestDefaultClustersDoNotCollide(t *testing.T) {
	caps := dpCaps()
	tool := cluster.Tool{Version: dpVersion}
	base := cluster.DefaultProfile(caps, tool)

	for _, tc := range []struct {
		taken []string
		want  string
	}{
		{nil, "dev"},
		{[]string{"dev"}, "dev-2"},
		{[]string{"dev", "dev-2"}, "dev-3"},
		{[]string{"dev-2"}, "dev"},
	} {
		got, err := cluster.FirstFreeName(base.Name, takenSet(tc.taken...))
		if err != nil {
			t.Fatalf("FirstFreeName(%q, %v) = %v", base.Name, tc.taken, err)
		}
		if got.String() != tc.want {
			t.Errorf("name with %v taken = %q, want %q", tc.taken, got, tc.want)
		}
	}

	// The profile of the second cluster is the same value as the first's, under its own name:
	// the name lives in the request, and there is no port to differ.
	second := cluster.DefaultProfile(caps, tool)
	for i, p := range []cluster.Profile{base, second} {
		for _, port := range p.Ports {
			t.Errorf("default profile #%d publishes host port %d, two of them would collide", i, port.HostPort)
		}
	}
	if !reflect.DeepEqual(base.Nodes, second.Nodes) || base.APIAddress != second.APIAddress {
		t.Errorf("two default profiles differ (%+v and %+v): only the cluster name may", base, second)
	}
}

// The profile a default cluster is created from passes the choke point every backend calls.
func TestDefaultProfileMakesAValidRequest(t *testing.T) {
	p := cluster.DefaultProfile(dpCaps(), cluster.Tool{Version: dpVersion})
	req := validRequest(t)
	req.Profile = p
	if err := req.Validate(); err != nil {
		t.Errorf("Request.Validate() = %v for the default profile", err)
	}

	name, err := cluster.ParseNewName(p.Name)
	if err != nil {
		t.Fatalf("ParseNewName(%q) = %v: the name of the default profile is a creatable one", p.Name, err)
	}
	if name.String() != "dev" {
		t.Errorf("name = %q, want dev", name)
	}
}

// OC-63a shows this label as the entry of N. It says nothing of the tool (G10).
func TestDefaultProfileLabel(t *testing.T) {
	if cluster.DefaultProfileLabel != "Default profile" {
		t.Errorf("DefaultProfileLabel = %q, want %q", cluster.DefaultProfileLabel, "Default profile")
	}
	if toolWord.MatchString(cluster.DefaultProfileLabel) {
		t.Errorf("DefaultProfileLabel = %q names the cluster tool", cluster.DefaultProfileLabel)
	}
}

// Whatever the version, nothing the function produces or says names the tool.
func TestDefaultProfileSaysNothingOfTheTool(t *testing.T) {
	caps := dpCaps()
	for _, version := range []string{dpVersion, "9.9.9", ""} {
		p := cluster.DefaultProfile(caps, cluster.Tool{Version: version})
		for _, w := range p.Warnings(caps.ProfileChecks(nil)) {
			if toolWord.MatchString(w.Text) {
				t.Errorf("version %q: the Warn %q names the cluster tool", version, w.Text)
			}
		}
		if toolWord.MatchString(strings.ToLower(p.Name)) {
			t.Errorf("version %q: the name %q names the cluster tool", version, p.Name)
		}
	}
}
