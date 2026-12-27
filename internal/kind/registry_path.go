package kind

import "strings"

// registryConfigRoot is where the node's runtime reads one directory per registry host, with no
// configuration patch (docs/measurements/2026-12-27-cluster-registry-mirror.md).
const registryConfigRoot = "/etc/containerd/certs.d"

// registryNodePath is where the node's runtime reads the directory of host: "reg:5000" gives
// root+"/reg_5000_" (the runtime's own form for a port: a ':' would break the engine's --volume
// split), "docker.io" gives root+"/docker.io".
func registryNodePath(host string) string {
	if name, port, ok := strings.Cut(host, ":"); ok {
		host = name + "_" + port + "_"
	}
	return registryConfigRoot + "/" + host
}
