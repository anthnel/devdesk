package kind

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-90, step 4: one read-only mount per registry on every node of the native configuration.

func TestNativeConfigMountsRegistriesOnEveryNode(t *testing.T) {
	d, text := configOf(t, cluster.Profile{
		Nodes:  []cluster.NodeSpec{controlPlane(""), worker(""), worker("")},
		Ports:  []cluster.PortMapping{{HostPort: 8080, NodePort: 30080}},
		Mounts: []cluster.Mount{{HostPath: "/srv/data", NodePath: "/data"}},
		Registries: []cluster.Registry{
			{Host: "reg:5000", ConfigDir: "/srv/certs/corp"},
			{Host: "docker.io", ConfigDir: "/srv/certs/hub"},
		},
	})
	wantKeys(t, "the document", d, "kind", "apiVersion", "networking", "nodes")
	for _, forbidden := range []string{"containerdConfigPatches", "kubeadmConfigPatches"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("the configuration holds %s:\n%s", forbidden, text)
		}
	}
	nodes := nodesOf(t, d)
	if len(nodes) != 3 {
		t.Fatalf("%d nodes", len(nodes))
	}
	for i, node := range nodes {
		mounts := listAt(t, node, "extraMounts")
		if i == 0 {
			wantKeys(t, "the first control plane", node, "role", "extraMounts", "extraPortMappings")
			if len(mounts) != 3 || mounts[0]["hostPath"] != "/srv/data" {
				t.Fatalf("control plane mounts = %v, want the user mount first then two registries", mounts)
			}
			mounts = mounts[1:]
		} else {
			wantKeys(t, "a worker", node, "role", "extraMounts")
		}
		if len(mounts) != 2 {
			t.Fatalf("node %d: %d registry mounts, want 2: %v", i, len(mounts), mounts)
		}
		for j, want := range [][2]string{
			{"/srv/certs/corp", "/etc/containerd/certs.d/reg_5000_"},
			{"/srv/certs/hub", "/etc/containerd/certs.d/docker.io"},
		} {
			if mounts[j]["hostPath"] != want[0] || mounts[j]["containerPath"] != want[1] || mounts[j]["readOnly"] != true {
				t.Errorf("node %d mount %d = %v, want %v read-only", i, j, mounts[j], want)
			}
		}
	}
}

// A profile that lists no node is one control plane: it gets the registries too.
func TestNativeConfigRegistriesOnTheImplicitControlPlane(t *testing.T) {
	d, _ := configOf(t, cluster.Profile{Registries: []cluster.Registry{{Host: "reg", ConfigDir: "/srv/certs"}}})
	if mounts := listAt(t, nodesOf(t, d)[0], "extraMounts"); len(mounts) != 1 {
		t.Errorf("mounts = %v", mounts)
	}
}

// nativeConfig does not validate: whatever string reaches it stays one scalar.
func TestNativeConfigRegistryPathIsOneScalar(t *testing.T) {
	for _, v := range []string{"/a: b", "/a\n- role: worker", "/a\n---\nkind: Evil", "{flow: map}", `C:\certs\corp`, `C:/certs/corp`, "/a # c"} {
		d, _ := configOf(t, cluster.Profile{Registries: []cluster.Registry{{Host: "reg", ConfigDir: v}}})
		nodes := nodesOf(t, d)
		if len(nodes) != 1 {
			t.Fatalf("%q: %d nodes", v, len(nodes))
		}
		mounts := listAt(t, nodes[0], "extraMounts")
		if len(mounts) != 1 || mounts[0]["hostPath"] != v {
			t.Errorf("%q: mounts = %v, want the value as written", v, mounts)
		}
	}
}

func TestNativeConfigRefusesAUserMountOnARegistryNodePath(t *testing.T) {
	for _, nodePath := range []string{
		"/etc/containerd/certs.d/reg_5000_",
		"/etc/containerd/certs.d/reg_5000_/",
		"/etc/containerd//certs.d/./reg_5000_",
	} {
		req := cluster.Request{Name: mustNewName(t, "dev"), Profile: cluster.Profile{
			Mounts:     []cluster.Mount{{HostPath: "/srv/data", NodePath: nodePath}},
			Registries: []cluster.Registry{{Host: "docker.io", ConfigDir: "/a"}, {Host: "reg:5000", ConfigDir: "/b"}},
		}}
		b, err := nativeConfig(req)
		var refused *cluster.ProfileError
		if !errors.As(err, &refused) || refused.Field != "registries[1].host" || refused.Reason != cluster.ReasonRegistryNodePathTaken {
			t.Errorf("%q: error = %v, want registries[1].host: %s", nodePath, err, cluster.ReasonRegistryNodePathTaken)
		}
		if len(b) != 0 {
			t.Errorf("%q: a configuration was generated", nodePath)
		}
	}
}
