package ociresources

import (
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/scan"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// What the selected row allows, computed once and read by both halves of
// the view: GetShortcuts to gray out, the handlers to refuse (Rule 130).
// Two computations for one question eventually stop agreeing, and the
// symptom is a grayed-out key that acts anyway.

// The reasons, written once so the header, the footer and the tests cannot
// drift apart on the wording (Rule 129 — English US).
const (
	reasonNoImage      = "No image selected"
	reasonNoVolume     = "No volume selected"
	reasonImagePulling = "This image is still being pulled"
	reasonImageScanned = "This image is being scanned"
	reasonNoRegistry   = "No registry selected"
	reasonInsideGroup  = "These rows are discovered members — edit the group instead"
	reasonNotAGroup    = "This entry is a registry, not a group"
	reasonAtTopLevel   = "Already at the registry list"
	reasonNoTags       = "No scan results for this tag yet"
	reasonNoScanner    = "Nothing can scan an image — install Trivy, or check scan settings"
	// reasonAmbiguousImage is a rescan of a name with no tag whose entry says not which image it
	// was: every untagged image of the repository carries that name (DEVDESK-1083).
	reasonAmbiguousImage = "Several untagged images share this name — scan the row instead"
)

// imageActions reports whether N, S and D apply to the selected image.
//
// One state for the three because they share one condition: a row that is not
// in the middle of a scan. A scan reads the image while a delete removes it,
// and launching from an image being scanned is the same race one step removed.
func (m Model) imageActions() shortcut.Availability {
	img := m.getSelectedImage()
	switch {
	case img == nil:
		return shortcut.Unavailable(reasonNoImage)
	case m.scanningImageRow(*img):
		return shortcut.Unavailable(reasonImageScanned)
	}
	return shortcut.Availability{}
}

// imageNew reports whether N applies to the selected image: imageActions, and a local image
// behind the row. Run container and Add tag both act on an image the engine holds, so the
// placeholder row of a pull (no ID yet) greys N with the reason of the pull (OC-49).
func (m Model) imageNew() shortcut.Availability {
	if act := m.imageActions(); !act.Enabled() {
		return act
	}
	return m.imageLocal()
}

// imageDelete reports whether D applies to the selected image: imageActions, then the
// usage snapshot. An image a container uses, stopped ones included, is greyed with the
// sentence the footer shows when D is pressed (OC-25). A usage that was never read, or
// whose last read failed, is unknown: D stays enabled and the confirmation opens, the
// engine's own refusal being the net.
func (m Model) imageDelete() shortcut.Availability {
	if act := m.imageActions(); !act.Enabled() {
		return act
	}
	img := m.getSelectedImage()
	if users, known := m.usage.ImageUsers(img.ID); known && len(users) > 0 {
		return shortcut.Unavailable(sharedcomponents.InUseRefusal(sharedcomponents.RefusalImage, imageLabel(*img), users))
	}
	return shortcut.Availability{}
}

// imageJump reports whether J has an image to lead from: a row, and a local image behind it.
// The placeholder row of a pull whose image is not local yet has no ID to look the users up
// by, so it is greyed with its reason. A scan under way or a usage that is not known greys
// nothing (the key then says why in the footer), since J only reads (OC-39).
func (m Model) imageJump() shortcut.Availability { return m.imageLocal() }

// imageLocal reports whether the selected row is a local image: a row, and an ID behind it.
// J and → both lead from it (OC-39, OC-41).
func (m Model) imageLocal() shortcut.Availability {
	img := m.getSelectedImage()
	switch {
	case img == nil:
		return shortcut.Unavailable(reasonNoImage)
	case img.ID == "":
		return shortcut.Unavailable(reasonImagePulling)
	}
	return shortcut.Availability{}
}

// volumeJump reports whether J has a volume to lead from: a row, nothing else. A usage that
// is not known greys nothing (the key then says why in the footer), since J only reads
// (OC-43). The header and the handler both read it (Rule 130).
func (m Model) volumeJump() shortcut.Availability {
	if m.getSelectedVolume() == nil {
		return shortcut.Unavailable(reasonNoVolume)
	}
	return shortcut.Availability{}
}

// volumeInspect reports whether enter has a volume to open: a row, nothing else. A volume
// being removed still opens: reading it removes nothing, and the engine says for itself when
// it is gone (OC-44). The header and the handler both read it (Rule 130).
func (m Model) volumeInspect() shortcut.Availability {
	if m.getSelectedVolume() == nil {
		return shortcut.Unavailable(reasonNoVolume)
	}
	return shortcut.Availability{}
}

// volumeDelete reports whether D applies to the selected volume: not while a container,
// stopped ones included, mounts it (OC-25). With no row it does not refuse, as before.
func (m Model) volumeDelete() shortcut.Availability {
	vol := m.getSelectedVolume()
	if vol == nil {
		return shortcut.Availability{}
	}
	if users, known := m.usage.VolumeUsers(vol.Name); known && len(users) > 0 {
		return shortcut.Unavailable(sharedcomponents.InUseRefusal(sharedcomponents.RefusalVolume, vol.Name, users))
	}
	return shortcut.Availability{}
}

// networkDelete reports whether D applies to the selected network: not while a container,
// stopped ones included, is connected to it (OC-25). With no row it does not refuse, as
// before.
func (m Model) networkDelete() shortcut.Availability {
	net := m.getSelectedNetwork()
	if net == nil {
		return shortcut.Availability{}
	}
	if users, known := m.usage.NetworkUsers(*net); known && len(users) > 0 {
		return shortcut.Unavailable(sharedcomponents.InUseRefusal(sharedcomponents.RefusalNetwork, net.Name, users))
	}
	return shortcut.Availability{}
}

// imageScan reports whether S applies to the selected image.
//
// It is imageActions plus one condition that belongs to S alone: scanning an
// *image* from a container means inspecting one the host engine holds, which
// needs that engine's socket mounted into Trivy. Rootless podman has none
// unless `podman system service` is running (§3.67), and that is knowable
// before the keypress — so it is greyed with its reason rather than attempted
// and failed (Rule 130).
//
// N and D do not consult it: launching and deleting go through the engine's
// CLI, not through a container, and greying them for a missing socket would
// refuse actions that work.
//
// Not knowing is not knowing it is a no: while deps is nil nothing has looked
// yet, and greying S out for three frames to un-grey it afterwards reads as a
// fault. Same reasoning as workspaces' scannerState.
func (m Model) imageScan() shortcut.Availability {
	if act := m.imageActions(); !act.Enabled() {
		return act
	}
	// The Containers view's S asks the same question (OC-46): one guard.
	return ImageScanGuard(m.deps, m.config)
}

// imageOpen reports whether enter has an image to open the details of.
func (m Model) imageOpen() shortcut.Availability {
	if m.getSelectedImage() == nil {
		return shortcut.Unavailable(reasonNoImage)
	}
	return shortcut.Availability{}
}

// imageEnter reports whether enter applies to the selected image, and it is the one reading of the
// header and of the handler (Rule 130). On a row that shows a scan it opens the details, which needs
// nothing more than a row; on a row that shows none it does what S does (DEVDESK-975: the report
// stored under the name may be the one of the image the tag named before an update), so it is
// refused for the reasons S is.
func (m Model) imageEnter() shortcut.Availability {
	if open := m.imageOpen(); !open.Enabled() {
		return open
	}
	if m.imageShowsScan() {
		return shortcut.Availability{}
	}
	return m.imageScan()
}

// imageShowsScan reports whether the selected row shows a scan, the condition that decides what
// enter does with it.
func (m Model) imageShowsScan() bool {
	img := m.getSelectedImage()
	if img == nil {
		return false
	}
	_, _, ok := lookupScan(m.scanCache, *img)
	return ok
}

// imageEnterLabel is what the header says enter does on the selected row.
func (m Model) imageEnterLabel() string {
	if m.imageShowsScan() {
		return "Scan details"
	}
	return "Scan"
}

// registryEntryActions reports whether the four config actions apply.
//
// Inside a group the rows are cached members rather than config entries: there
// is nothing to edit, log into or remove, and nothing to add beside them.
func (m Model) registryEntryActions() shortcut.Availability {
	if m.registryGroupSlug != "" {
		return shortcut.Unavailable(reasonInsideGroup)
	}
	if m.getSelectedRegistry() == nil {
		return shortcut.Unavailable(reasonNoRegistry)
	}
	return shortcut.Availability{}
}

// registryCreate reports whether N applies. It differs from the three others in
// that it needs no selected row — only a list that accepts new entries.
func (m Model) registryCreate() shortcut.Availability {
	if m.registryGroupSlug != "" {
		return shortcut.Unavailable(reasonInsideGroup)
	}
	return shortcut.Availability{}
}

// registryDrillIn reports whether → has a group to enter.
func (m Model) registryDrillIn() shortcut.Availability {
	if m.registryGroupSlug != "" {
		return shortcut.Unavailable(reasonInsideGroup)
	}
	reg := m.getSelectedRegistry()
	if reg == nil || reg.Kind != config.KindGroup {
		return shortcut.Unavailable(reasonNotAGroup)
	}
	return shortcut.Availability{}
}

// registryDrillOut reports whether ← has a level to leave.
func (m Model) registryDrillOut() shortcut.Availability {
	if m.registryGroupSlug == "" {
		return shortcut.Unavailable(reasonAtTopLevel)
	}
	return shortcut.Availability{}
}

// scanOptions is the one place this view assembles scan options: the context's
// settings, on the router's detection so a scan does not probe the machine
// again (§3.86).
func (m Model) scanOptions() scan.ScanOptions {
	opts := scan.OptionsFromConfig(m.config)
	opts.Detected = m.deps
	return opts
}
