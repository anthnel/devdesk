package ociresources

import (
	"context"
	"errors"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-45 (DEVDESK-856): the Size column of the Volumes tab. `volume ls` carries no size, so
// the sizes come from ONE `system df -v` (docker.ListVolumeSizes), read apart from the list
// with the lists at Init and on ctrl+r of the Volumes tab, never by the 10 s tick: a read can
// last up to its 5 s deadline and walks every volume's directory. Its answer, a failure
// included, never touches the list: the rows, the cursor and every key stay as they were.

const (
	// sizesSlowSentence is the Warn line of a read that outlived its deadline.
	sizesSlowSentence = "Volume sizes are taking too long — shown as -"
	// sizesFailedSentence is the Warn line of a read that failed for a reason nobody classifies.
	sizesFailedSentence = "Volume sizes could not be read — check logs"
	// sizesPodmanSentence is the state the Volumes tab shows under podman, whose per-volume size
	// is not known to be readable (OC-01 has not measured it).
	sizesPodmanSentence = "Volume size is not available with this engine"
)

// VolumeSizesMsg carries the sizes `system df -v` gave, read in one pass for every volume
// (OC-45). A failed or slow read is Err, and every size is then unknown.
type VolumeSizesMsg struct {
	Sizes docker.VolumeSizes
	Err   error
}

// fetchVolumeSizes reads the sizes of the volumes, or nothing under an engine whose size is
// not read (podman): no engine call, no message.
func fetchVolumeSizes() tea.Cmd {
	if engine.Current().Name == engine.Podman {
		return nil
	}
	return func() tea.Msg {
		sizes, err := docker.ListVolumeSizes()
		return VolumeSizesMsg{Sizes: sizes, Err: err}
	}
}

// readVolumeSizes starts a size read unless one is in flight, and returns its command (nil
// when none starts). The flag is set here, in Update (Rule 110), by the caller's pointer.
// Init cannot set it (value receiver): a ctrl+r before the answer to Init's own read starts
// a second one, once.
func (m *Model) readVolumeSizes() tea.Cmd {
	if m.sizesReading {
		return nil
	}
	cmd := fetchVolumeSizes()
	m.sizesReading = cmd != nil
	return cmd
}

// handleVolumeSizes keeps the sizes of a good read. A failed one ends the wait, keeps the
// sizes already known (older ones say more than dashes) and says why in a fixed sentence;
// the engine's own line goes to the log only. It never marks the engine as down: the list
// is the one that says so.
func (m Model) handleVolumeSizes(msg VolumeSizesMsg) (tea.Model, tea.Cmd) {
	m.sizesReading = false
	if msg.Err == nil {
		m.volumeSizes = msg.Sizes
		m.updateVolumeTable()
		return m, nil
	}
	log.Printf("ERROR [oci_resources] volume sizes: %s", docker.LogText(msg.Err))
	if sentence, typed := docker.UnavailableMessage(msg.Err); typed {
		return m, m.footer.Error(sentence)
	}
	switch {
	case errors.Is(msg.Err, docker.ErrVolumeSizeUnsupported):
		return m, nil // the state says it (status), not a message
	case errors.Is(msg.Err, context.DeadlineExceeded):
		return m, m.footer.Warn(sizesSlowSentence)
	}
	return m, m.footer.Warn(sizesFailedSentence)
}

// volumeSizeStatus is the derived line of the Volumes tab under podman: a state, so it
// outlives the footer's timers.
func (m Model) volumeSizeStatus() (sharedcomponents.Status, bool) {
	if m.activeTab != tabVolumes || engine.Current().Name != engine.Podman {
		return sharedcomponents.Status{}, false
	}
	return sharedcomponents.Status{Text: sizesPodmanSentence, Level: sharedcomponents.LevelInfo}, true
}

// volumeSizeCell is the Size cell: the size the engine gave, `-` when it gave none. A size of
// zero is a size (an empty volume).
func volumeSizeCell(v volumeRow) string {
	if !v.SizeKnown {
		return "-"
	}
	return formatBytes(v.Size)
}

// frozenVolumeSizes freezes the sizes of the volumes a prune is about to remove, from what
// the view knows when the confirmation opens: the known ones only, by name. A later answer
// does not change what the confirmation showed or what the bilan sums.
func (m Model) frozenVolumeSizes(names []string) map[string]int64 {
	sizes := make(map[string]int64, len(names))
	for _, name := range names {
		if size, ok := m.volumeSizes[name]; ok {
			sizes[name] = size
		}
	}
	return sizes
}

// volumePreviewSizes decorates the labels of the confirmation of `P` with the frozen sizes and
// returns the line that sums them, `About <sum> in total (sizes as last read).`, only when the
// size of EVERY listed volume is known. The sizes were read at Init or on ctrl+r, not when the
// confirmation opened, and a volume may have grown since: the sum is an estimate, never an
// upper bound, so it never says "up to". With no size at all it changes nothing.
func volumePreviewSizes(names, labels []string, sizes map[string]int64) (decorated []string, total string) {
	decorated = make([]string, len(labels))
	var sum int64
	for i, label := range labels {
		decorated[i] = label
		if size, ok := sizes[names[i]]; ok {
			decorated[i] += "  " + formatBytes(size)
			sum += size
		}
	}
	if len(names) > 0 && len(sizes) == len(names) {
		total = "About " + formatBytes(sum) + " in total (sizes as last read)."
	}
	return decorated, total
}

// volumesPrunedAbout is the estimate, in bytes, of the space the volumes a prune removed
// held (never a bound: the sizes may be older than the removal, OC-45): the sum of the sizes frozen when the confirmation opened, counted for the volumes
// that were removed and for no other. It reports false, and the bilan then carries no size,
// when nothing was removed or when the size of any removed volume was not known. A known zero
// is a term (an empty volume), unlike for images.
func volumesPrunedAbout(report docker.RemovalReport, sizes map[string]int64) (int64, bool) {
	var sum int64
	removed := 0
	for _, r := range report {
		if r.Status != docker.RemovalRemoved {
			continue
		}
		size, ok := sizes[r.Target]
		if !ok {
			return 0, false
		}
		sum += size
		removed++
	}
	return sum, removed > 0
}
