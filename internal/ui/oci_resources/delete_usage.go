package ociresources

import (
	"errors"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
)

// OC-25 (DEVDESK-823): `D` on an image, a volume or a network says why it refuses before
// asking the engine, from the usage snapshot read with the lists, and acts on the item the
// confirmation named.

// errNetworkInUse and errNetworkUsageUnknown are why a network removal was refused before
// `network rm` was run: a container is attached to it now, or the usage could not be read
// (unknown is not unused). handleNetworkAction turns them into the fixed words of the
// removal bilan; none of them holds a word of the engine's.
var (
	errNetworkInUse        = errors.New("a container is attached to the network")
	errNetworkUsageUnknown = errors.New("who uses the network could not be read")
)

// deleteTarget is what `D` froze when it opened the confirmation. key is what the table
// marks busy (the ID of an image or a network, the name of a volume), label what the
// footer and the busy marker call it; network is the whole network, the usage read before
// its removal joins on its name.
type deleteTarget struct {
	key, label string
	network    docker.Network
}

// imageLabel names an image for a sentence: repository:tag, its short ID when it has no name of
// its own (a dangling image reads <none>), and the repository with the short ID when it has no
// tag, since every untagged image of a repository carries the bare repository (DEVDESK-1083).
func imageLabel(img docker.Image) string {
	name := img.Name()
	switch {
	case name == "" || name == "<none>":
		return shortID(img.ID)
	case img.Untagged() && shortImageID(img.ID) != "":
		return name + " (" + shortImageID(img.ID) + ")"
	}
	return name
}

// readUsage starts a usage read unless one is in flight, and returns its command (nil when
// none starts). The flag is set here, in Update (Rule 110), by the caller's pointer.
func (m *Model) readUsage() tea.Cmd {
	if m.usageReading {
		return nil
	}
	m.usageReading = true
	return fetchUsage()
}

// readUsageAfterChange is readUsage for a removal, a prune or a refusal: the snapshot in
// flight, if any, may predate the change, so its answer is followed by a new read.
func (m *Model) readUsageAfterChange() tea.Cmd {
	if m.usageReading {
		m.usageStale = true
		return nil
	}
	return m.readUsage()
}

// handleContainerUsage keeps the snapshot. A failed read leaves the usage unknown (never
// unused): the engine's line goes to the log, redacted, and nothing to the footer, since
// the lists already say an engine is away and a message every 10 s would be noise.
func (m Model) handleContainerUsage(msg ContainerUsageMsg) (tea.Model, tea.Cmd) {
	m.usageReading = false
	m.usage = msg.Usage
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] container usage: %s", docker.LogText(msg.Err))
		m.usage = docker.ContainerUsage{}
	}
	m.updateImageTable()  // the Used column reads the snapshot (OC-39)
	m.updateVolumeTable() // and so does Used by (OC-43)
	if m.usageStale {
		m.usageStale = false
		cmd := m.readUsage()
		return m, cmd
	}
	return m, nil
}

// networkRemoval is the bilan of a network removal: the fixed words of OC-22, deduced from
// what the engine answered, or from the refusal made here before it was asked.
func networkRemoval(id string, err error) docker.RemovalReport {
	switch {
	case errors.Is(err, errNetworkInUse):
		return docker.RemovalReport{{Target: id, Status: docker.RemovalRefused, Reason: docker.ReasonInUse, Err: err}}
	case errors.Is(err, errNetworkUsageUnknown):
		return docker.RemovalReport{{Target: id, Status: docker.RemovalRefused, Reason: docker.ReasonOther, Err: err}}
	}
	return docker.SingleRemoval(id, err)
}
