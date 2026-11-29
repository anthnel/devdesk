package ociresources

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/theme"
)

// noContainerMountsVolume is the Info line of a volume the usage snapshot says nobody mounts.
const noContainerMountsVolume = "No container uses this volume"

// ContainersOfVolumeRequestMsg asks the router to open the Containers view filtered on the
// containers that mount one volume (keymap.Jump on the Volumes tab, OC-43, DEVDESK-854).
//
// Volume is the raw name of the volume, the one `volume rm` would receive (an anonymous
// volume is drawn shortened by the receiver, never here). Names are the names of the
// containers that mount it, stopped ones included, as docker.ContainerUsage.VolumeUsers
// reports them: the join is the one the Used by column and D already use (OC-25), never a
// second reading of the engine.
type ContainersOfVolumeRequestMsg struct {
	Volume string
	Names  []string
}

// VolumeLabel is how a volume is named on screen outside this view: its name, or for an
// anonymous one its first 12 digits, an ellipsis and `(anonymous)`, as the confirmation of
// `P` draws it. Display only: the request carries the full name.
func VolumeLabel(name string) string { return volumePreviewLabel(name) }

// usedByCell is the Used by cell of a volume: the one user's name, the first name in order
// and how many more (`api +2`) when several mount it, and a dash when nobody does or the
// usage is unknown (a cell cannot say more than J does). With several users the name is
// shortened so that the whole cell fits usedByColumnWidth; a lone name keeps the table's
// own truncation.
func usedByCell(r volumeRow) string {
	if len(r.Users) == 0 {
		return "-"
	}
	first := slices.Min(r.Users)
	if len(r.Users) == 1 {
		return first
	}
	// The suffix is what says there are more: the name gives way for it, never the other
	// way round, so a long name cannot push `+N` out of the column.
	suffix := fmt.Sprintf(" +%d", len(r.Users)-1)
	return theme.TruncateWidth(first, usedByColumnWidth-theme.StringWidth(suffix)) + suffix
}

// jumpToVolumeContainers answers J on the Volumes tab from the usage snapshot the view holds,
// without asking the engine anything. A volume with users sends the request; one with none
// says so (Info) and stays; an unknown usage says that (Warn) and sends nothing, never the
// sentence of an unused volume.
func (m Model) jumpToVolumeContainers() (tea.Model, tea.Cmd) {
	if act := m.volumeJump(); !act.Enabled() {
		return m, m.footer.Warn(act.Reason)
	}
	vol := m.getSelectedVolume()
	users, known := m.usage.VolumeUsers(vol.Name)
	switch {
	case !known:
		return m, m.footer.Warn(usageNotAvailable)
	case len(users) == 0:
		return m, m.footer.Info(noContainerMountsVolume)
	}
	req := ContainersOfVolumeRequestMsg{Volume: vol.Name, Names: users}
	return m, func() tea.Msg { return req }
}
