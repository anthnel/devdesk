package cluster_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-90, step 2: the Warns of a profile with registries. A missing directory and a path that is not a
// directory are refusals of the creation (internal/kind), so their Warn text is not pinned here.
//
// Expected production API: RegistryDirState and RegistryDirWarning; Checks.RegistryDir;
// Checks.CheckedImages, filled by Capabilities.ProfileChecks from KubernetesImages.

const (
	warnLink      = "The configuration directory of registry 'reg' is a link — DevDesk did not check where it leads"
	warnUnchecked = "DevDesk cannot check the configuration directory of registry 'reg'"
	warnImage     = "Registry directories were checked with the node images DevDesk lists; this node image was not checked"
	checkedImage  = "example.com/node:v1@" + pinnedDigest
)

func registryChecks(state cluster.RegistryDirState) cluster.Checks {
	return cluster.Checks{
		DefaultImagePinned: true,
		CheckedImages:      []string{checkedImage},
		RegistryDir:        func(string) cluster.RegistryDirState { return state },
	}
}

func registryProfile(hosts ...string) cluster.Profile {
	p := cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: checkedImage}}}
	for _, h := range hosts {
		p.Registries = append(p.Registries, registry(h))
	}
	return p
}

func TestRegistryDirWarnings(t *testing.T) {
	for _, tt := range []struct {
		name  string
		state cluster.RegistryDirState
		want  []cluster.Warning
	}{
		{"fine", cluster.RegistryDirFine, nil},
		{"link", cluster.RegistryDirLink, []cluster.Warning{{Field: "registries[0].config_dir", Text: warnLink}}},
		{"unchecked", cluster.RegistryDirUnchecked, []cluster.Warning{{Field: "registries[0].config_dir", Text: warnUnchecked}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := registryProfile("reg").Warnings(registryChecks(tt.state)); !slices.Equal(got, tt.want) {
				t.Errorf("Warnings = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// Measurement, section D: the mode bits of the user's own directory change nothing (0000 was read on both
// engines, rootful reads everything). What failed is a directory of another user under a rootless engine.
func TestRegistryDirNoAccessWordingMatchesTheMeasurement(t *testing.T) {
	text := cluster.RegistryDirWarning("reg", cluster.RegistryDirNoAccess)
	for _, want := range []string{"'reg'", "another user", "rootless", "may not"} {
		if !strings.Contains(text, want) {
			t.Errorf("warning = %q, want it to hold %q", text, want)
		}
	}
	if strings.Contains(text, "do not let you list") || theToolWord.MatchString(text) {
		t.Errorf("warning = %q", text)
	}
}

func TestRegistryDirWarningIsEmptyWhenFineAndPrintsTheHost(t *testing.T) {
	if got := cluster.RegistryDirWarning("reg", cluster.RegistryDirFine); got != "" {
		t.Errorf("fine = %q", got)
	}
	if got := cluster.RegistryDirWarning("re\x1bg\u202e", cluster.RegistryDirUnchecked); got != warnUnchecked {
		t.Errorf("an unvalidated host is not made printable: %q", got)
	}
}

func TestNoRegistryDirReaderChecksNothing(t *testing.T) {
	c := registryChecks(cluster.RegistryDirLink)
	c.RegistryDir = nil
	if got := registryProfile("reg").Warnings(c); len(got) != 0 {
		t.Errorf("Warnings = %+v, want none", got)
	}
}

func TestRegistryWarningOrder(t *testing.T) {
	p := registryProfile("one", "two")
	p.Mounts = []cluster.Mount{{HostPath: absPath("srv", "data"), NodePath: "/data"}}
	c := registryChecks(cluster.RegistryDirLink)
	c.SensitiveMount = func(path string) (string, bool) { return "sensitive " + path, true }
	c.Running = cluster.RunningClustersWarnAt

	var fields []string
	for _, w := range p.Warnings(c) {
		fields = append(fields, w.Field)
	}
	want := []string{
		"mounts[0].host_path",
		"registries[0].config_dir", "registries[0].config_dir",
		"registries[1].config_dir", "registries[1].config_dir",
		"",
	}
	if !slices.Equal(fields, want) {
		t.Errorf("fields = %q, want %q", fields, want)
	}
	if got := p.Warnings(c)[1].Text; got != "sensitive "+absPath("certs", "corp") {
		t.Errorf("the S4 reason comes first: %q", got)
	}
}

func TestUncheckedNodeImageWarning(t *testing.T) {
	other := cluster.NodeSpec{Role: cluster.RoleWorker, Image: "example.com/other:v1@" + pinnedDigest}
	none := cluster.NodeSpec{Role: cluster.RoleWorker}
	checked := cluster.NodeSpec{Role: cluster.RoleControlPlane, Image: checkedImage}
	unchecked := []cluster.Warning{{Field: "registries", Text: warnImage}}
	for _, tt := range []struct {
		name  string
		nodes []cluster.NodeSpec
		want  []cluster.Warning
	}{
		{"listed", []cluster.NodeSpec{checked}, nil},
		{"another image, said once", []cluster.NodeSpec{checked, other, other}, unchecked},
		{"a node with no image", []cluster.NodeSpec{checked, none}, unchecked},
		{"no node at all", nil, unchecked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := cluster.Profile{Nodes: tt.nodes, Registries: []cluster.Registry{registry("reg")}}
			if got := p.Warnings(registryChecks(cluster.RegistryDirFine)); !slices.Equal(got, tt.want) {
				t.Errorf("Warnings = %+v, want %+v", got, tt.want)
			}
			p.Registries = nil
			if got := p.Warnings(registryChecks(cluster.RegistryDirLink)); len(got) != 0 {
				t.Errorf("no registries: %+v", got)
			}
		})
	}
}

func TestProfileChecksListsTheCheckedImages(t *testing.T) {
	caps := cluster.Capabilities{KubernetesImages: map[string][]cluster.KubernetesImage{
		"1": {{Version: "1.0.0", Image: "a"}, {Version: "0.9.0", Image: "b"}},
		"2": {{Version: "1.1.0", Image: "c"}},
	}}
	got := slices.Clone(caps.ProfileChecks(nil).CheckedImages)
	slices.Sort(got)
	if !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("CheckedImages = %q", got)
	}
}
