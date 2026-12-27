package cluster

import "slices"

// KubernetesImage is one Kubernetes version a backend offers for a tested version of its tool (OC-97).
type KubernetesImage struct {
	Version string // "1.37.0": no leading v, three numbers
	Image   string // repo:v<Version>@sha256:<64 hex>, as published for that tool version
}

// KubernetesImagesFor is the list of t's version, matched exactly, as a copy; nil when the version is
// empty, untested or has no entry.
func (c Capabilities) KubernetesImagesFor(t Tool) []KubernetesImage {
	if t.Version == "" {
		return nil
	}
	return slices.Clone(c.KubernetesImages[t.Version])
}

// WithNodeImage returns a copy of p whose every node has image; "" returns p.Clone(). A profile with no
// node becomes one control plane with image. p is never modified.
func (p Profile) WithNodeImage(image string) Profile {
	out := p.Clone()
	if image == "" {
		return out
	}
	if len(out.Nodes) == 0 {
		out.Nodes = []NodeSpec{{Role: RoleControlPlane}}
	}
	for i := range out.Nodes {
		out.Nodes[i].Image = image
	}
	return out
}

// GivesNodeImage reports whether at least one node of p names an image.
func (p Profile) GivesNodeImage() bool {
	return slices.ContainsFunc(p.Nodes, func(n NodeSpec) bool { return n.Image != "" })
}

// KubernetesOf is the version of images whose image every node of p names, exactly; false when the
// nodes name none, several entries, or an image outside images.
func (p Profile) KubernetesOf(images []KubernetesImage) (string, bool) {
	for _, entry := range images {
		other := func(n NodeSpec) bool { return n.Image != entry.Image }
		if len(p.Nodes) > 0 && !slices.ContainsFunc(p.Nodes, other) {
			return entry.Version, true
		}
	}
	return "", false
}
