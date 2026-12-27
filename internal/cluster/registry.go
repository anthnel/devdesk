package cluster

import (
	"regexp"
	"strconv"
	"strings"
)

// Private registries and mirrors of a profile (OC-90, DEVDESK-993).

// Registry is a registry host and the directory of this machine that tells the nodes how to reach it.
type Registry struct {
	Host      string // "registry.corp:5000", "docker.io": lowercase host or IPv4, optional port
	ConfigDir string // absolute host path of a directory DevDesk never opens
}

// MaxRegistries bounds the registries of a profile, hence the mounts of each node.
const MaxRegistries = 16

// maxHostBytes bounds a host name, port excluded.
const maxHostBytes = 253

var registryHostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// ValidRegistryHost reports whether s is a lowercase host name or IPv4 address with an optional
// port from 1 to 65535, written without a leading zero. An IPv6 address is refused.
func ValidRegistryHost(s string) bool {
	name, port, hasPort := strings.Cut(s, ":")
	if len(name) > maxHostBytes || !registryHostName.MatchString(name) {
		return false
	}
	if !hasPort {
		return true
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0 && port[0] != '0'
}

// validConfigDir is validHostPath plus no ':', which both engines refuse in the host side of a
// mount; on Windows the colon of the drive letter is the only one allowed.
func validConfigDir(dir string) (reason string, ok bool) {
	if reason, ok := validHostPath(dir, ReasonProfileConfigDir); !ok {
		return reason, false
	}
	if profileGOOS == "windows" {
		dir = dir[2:] // the drive, "C:": validHostPath accepted it
	}
	if strings.Contains(dir, ":") {
		return ReasonProfileConfigDirColon, false
	}
	return "", true
}
