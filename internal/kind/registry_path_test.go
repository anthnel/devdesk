package kind

import "testing"

// OC-90, step 4: where the node's runtime reads the directory of a host (measurement: the host_port_
// form is the one read for host:5000; a ':' in the container path is refused by both engines).
func TestRegistryNodePath(t *testing.T) {
	for host, want := range map[string]string{
		"docker.io":      "/etc/containerd/certs.d/docker.io",
		"reg:5000":       "/etc/containerd/certs.d/reg_5000_",
		"10.0.0.5:5000":  "/etc/containerd/certs.d/10.0.0.5_5000_",
		"localhost:5000": "/etc/containerd/certs.d/localhost_5000_",
		"reg:443":        "/etc/containerd/certs.d/reg_443_",
	} {
		if got := registryNodePath(host); got != want {
			t.Errorf("registryNodePath(%q) = %q, want %q", host, got, want)
		}
	}
}
