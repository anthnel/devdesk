package kind

import "github.com/anthnel/devdesk/internal/cluster"

// capabilities is what this backend does and nothing more: it detects, lists and deletes, and each
// story that delivers an operation adds it here, so that a view greys what is not offered.
// TestedVersions are KIND_N_VERSION and KIND_N1_VERSION of tools/engine-vms/versions.env
// (a test holds them equal). The default node image is the tool's: that it pins it by digest
// is not measured, so it is not claimed (a Warn too many, never one too few).
var capabilities = cluster.Capabilities{
	Platforms:          []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2},
	Operations:         []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpDelete},
	TestedVersions:     []string{"0.33.0", "0.32.0"},
	DefaultImage:       "docker.io/kindest/node",
	DefaultImagePinned: false,
}
