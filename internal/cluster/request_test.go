package cluster_test

import (
	"errors"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

func validRequest(t *testing.T) cluster.Request {
	t.Helper()
	name, err := cluster.ParseNewName("dev")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	kubeconfig, err := cluster.KubeconfigPath(home, name)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: name, Kubeconfig: kubeconfig, Wait: time.Minute}
}

func TestRequestValidateAccepts(t *testing.T) {
	addr := func(s string) netip.Addr { return netip.MustParseAddr(s) }
	tests := []struct {
		name   string
		modify func(*cluster.Request)
	}{
		{"the minimum", func(*cluster.Request) {}},
		{"no wait (DefaultWait)", func(r *cluster.Request) { r.Wait = 0 }},
		{"a zero API address", func(r *cluster.Request) { r.Profile.APIAddress = netip.Addr{} }},
		{"an IPv4 loopback API address", func(r *cluster.Request) { r.Profile.APIAddress = addr("127.0.0.1") }},
		{"an IPv6 loopback API address", func(r *cluster.Request) { r.Profile.APIAddress = addr("::1") }},
		{"a full profile", func(r *cluster.Request) {
			r.Profile = cluster.Profile{
				Name:   "default",
				Nodes:  []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleWorker, Image: "registry.example/node@sha256:abc"}},
				Ports:  []cluster.PortMapping{{HostPort: 8080, NodePort: 30080, Protocol: "tcp"}},
				Mounts: []cluster.Mount{{HostPath: absPath("data"), NodePath: "/data", ReadOnly: true}},
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := validRequest(t)
			tt.modify(&r)
			if err := r.Validate(); err != nil {
				t.Errorf("Validate = %v, want it accepted", err)
			}
		})
	}
}

func TestRequestValidateRefuses(t *testing.T) {
	addr := func(s string) netip.Addr { return netip.MustParseAddr(s) }
	reported, err := cluster.ParseName("my.cluster")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		modify func(*cluster.Request)
	}{
		{"a zero name", func(r *cluster.Request) { r.Name = cluster.Name{} }},
		{"a name only the reported rule accepts (the strict rule again)", func(r *cluster.Request) {
			r.Name = reported
			r.Kubeconfig = filepath.Join(filepath.Dir(r.Kubeconfig), "devdesk-my.cluster.yaml")
		}},
		{"a relative kubeconfig", func(r *cluster.Request) { r.Kubeconfig = ".kube/devdesk-dev.yaml" }},
		{"no kubeconfig", func(r *cluster.Request) { r.Kubeconfig = "" }},
		{"a kubeconfig that is another file of the home", func(r *cluster.Request) {
			r.Kubeconfig = filepath.Join(filepath.Dir(filepath.Dir(r.Kubeconfig)), ".ssh", "config")
		}},
		{"the user's own kubeconfig", func(r *cluster.Request) {
			r.Kubeconfig = filepath.Join(filepath.Dir(r.Kubeconfig), "config")
		}},
		{"the dedicated file of another cluster", func(r *cluster.Request) {
			r.Kubeconfig = filepath.Join(filepath.Dir(r.Kubeconfig), "devdesk-other.yaml")
		}},
		{"a kubeconfig with a dot-dot", func(r *cluster.Request) {
			r.Kubeconfig = filepath.Dir(r.Kubeconfig) + string(filepath.Separator) + ".." + string(filepath.Separator) + "x"
		}},
		{"a kubeconfig that is not clean", func(r *cluster.Request) {
			r.Kubeconfig = filepath.Dir(r.Kubeconfig) + string(filepath.Separator) + "." + string(filepath.Separator) + filepath.Base(r.Kubeconfig)
		}},
		{"a kubeconfig whose parent is not .kube", func(r *cluster.Request) {
			r.Kubeconfig = filepath.Join(filepath.Dir(filepath.Dir(r.Kubeconfig)), "kube", filepath.Base(r.Kubeconfig))
		}},
		{"an API address open to the network (0.0.0.0)", func(r *cluster.Request) { r.Profile.APIAddress = addr("0.0.0.0") }},
		{"an API address that is a LAN address", func(r *cluster.Request) { r.Profile.APIAddress = addr("192.168.1.2") }},
		{"an IPv6 unspecified API address", func(r *cluster.Request) { r.Profile.APIAddress = addr("::") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := validRequest(t)
			tt.modify(&r)
			if err := r.Validate(); err == nil {
				t.Errorf("Validate accepted %+v, want an error", r)
			}
		})
	}
}

func TestRequestValidateNamesTheKubeconfigPathError(t *testing.T) {
	r := validRequest(t)
	r.Kubeconfig = filepath.Join(filepath.Dir(r.Kubeconfig), "config")
	if err := r.Validate(); !errors.Is(err, cluster.ErrKubeconfigPath) {
		t.Errorf("Validate = %v, want an error that matches ErrKubeconfigPath", err)
	}
}
