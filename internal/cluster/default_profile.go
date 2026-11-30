package cluster

// DefaultProfileLabel is the entry of the profile list that stands for the default profile
// (OC-60b, DEVDESK-876). It names no tool (guard G10).
const DefaultProfileLabel = "Default profile"

// DefaultProfile is the profile a creation uses when the user picked none: one control-plane
// node whose image is caps.NodeImages[tool.Version] (none when the version has no entry or is
// unreadable: the profile Warn of OC-60a then applies as it is), the API server on
// DefaultAPIAddress, no host port, no mount, and the name DefaultNameBase.
//
// It is pure and returns a fresh value at each call. It is generated only when a creation asks
// for it and is never written anywhere, the context included (decision 8e); the version is
// matched exactly, because a digest belongs to one version of the tool.
func DefaultProfile(caps Capabilities, tool Tool) Profile {
	node := NodeSpec{Role: RoleControlPlane}
	if tool.Version != "" {
		node.Image = caps.NodeImages[tool.Version]
	}
	return Profile{
		Name:       DefaultNameBase,
		Nodes:      []NodeSpec{node},
		APIAddress: DefaultAPIAddress,
	}
}
