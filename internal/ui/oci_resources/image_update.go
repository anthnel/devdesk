package ociresources

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/trust"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// Updating an image — G on the Images tab (§3.88).
//
// G pulls what the Update column points at — the newer patch tag, or the same
// tag's new build — then removes the image it replaces. It refuses while any
// container, running or not, was created from that image: removing it would
// break the container, and keeping it would leave the update half done. The
// check is made twice: from the engine's container count before the key (to
// grey G), and against the engine itself just before the pull, since a
// container can be created in between and podman reports no count.

// The reasons G does not apply (Rule 130).
const (
	reasonUpToDate       = "This image is already up to date"
	reasonUpdateFailed   = "The registry did not answer — no update is known (check logs)"
	reasonLocalBuild     = "Built or loaded here — there is no registry to update it from"
	reasonUntagged       = "An untagged image has nothing to update"
	reasonNoUpdate       = "No update is known for this image"
	reasonUpdateChecking = "Still checking the registry — try again in a moment"
)

// reasonUsedBy is the refusal when containers use the image.
func reasonUsedBy(n int) string {
	return fmt.Sprintf("Used by %d container(s) — remove them before updating", n)
}

// imageUpdateAction reports whether G applies to the selected image.
//
// Pending is not a no: the answer is seconds away, and greying G only to light
// it again reads as a glitch. The handler says so if it is pressed meanwhile.
func (m Model) imageUpdateAction() shortcut.Availability {
	if act := m.imageActions(); !act.Enabled() {
		return act
	}
	img := m.getSelectedImage()
	if img.ID == "" {
		return shortcut.Unavailable(reasonNoImage) // a pull's placeholder row
	}
	switch m.imageUpdate(*img).Kind {
	case imageupdate.NewPatch, imageupdate.NewBuild, imageupdate.Pending:
	case imageupdate.UpToDate:
		return shortcut.Unavailable(reasonUpToDate)
	case imageupdate.Failed:
		return shortcut.Unavailable(reasonUpdateFailed)
	case imageupdate.LocalBuild:
		return shortcut.Unavailable(reasonLocalBuild)
	case imageupdate.None:
		return shortcut.Unavailable(reasonUntagged)
	default:
		return shortcut.Unavailable(reasonNoUpdate)
	}
	if img.Containers > 0 {
		return shortcut.Unavailable(reasonUsedBy(img.Containers))
	}
	return shortcut.Availability{}
}

// updateSelectedImage starts the update of the selected image.
func (m Model) updateSelectedImage() (tea.Model, tea.Cmd) {
	if a := m.imageUpdateAction(); !a.Enabled() {
		return m, m.footer.Warn(a.Reason)
	}
	img := *m.getSelectedImage()
	status := m.imageUpdate(img)
	if status.Kind == imageupdate.Pending {
		return m, m.footer.Warn(reasonUpdateChecking)
	}
	target := img.Name()
	if status.Kind == imageupdate.NewPatch {
		target = img.Repository + ":" + status.Tag
	}
	if m.pullingImage(target) {
		return m, m.footer.Warn(PullInProgressText)
	}
	return m, jobs.Start(m.pullRun(target), updateImageCmd(target, img, m.pullDeps()))
}

// pullDeps is how this context verifies a pull (§3.82), with the engine's pull
// behind the seam tests replace.
func (m Model) pullDeps() imagepull.Deps {
	d := newPullDeps(m.config, m.deps)
	d.Pull = pullImageContext
	return d
}

// isBlocked reports a pull its signature check refused.
func isBlocked(err error) bool {
	var blocked *imagepull.BlockedError
	return errors.As(err, &blocked)
}

// The engine calls an update makes, as variables so tests run without one.
var (
	containersUsingImage = docker.ContainersUsingImage
	pullImageContext     = docker.PullImageContext
	// newPullDeps wires the verification; tests swap it so no registry or
	// cosign is reached.
	newPullDeps = imagepull.Default
	imageIDOf   = docker.ImageID
	removeImage = docker.RemoveImage
	// claimScanImageID writes the ID of the replaced image into the scan entry that records none
	// (DEVDESK-975); tests swap it so none reaches the user's cache.
	claimScanImageID = claimScanImageIDInCache
)

// claimScanImageIDInCache is cache.ImageScanCache.ClaimImageID on the user's index. It runs in a Cmd
// and reports whether it wrote.
//
// Not writing is not an error when there is nothing to mark: no entry under the name (an image
// nobody scanned) or one that already records its ID. An entry that records none and was not
// marked (the ID of the replaced image is not an image ID) is, so the update says so.
func claimScanImageIDInCache(key, id string) (bool, error) {
	c, err := cache.NewImageScanCache()
	if err != nil {
		return false, err
	}
	wrote, err := c.ClaimImageID(key, id)
	if err != nil || wrote {
		return wrote, err
	}
	if entry := c.Get(key); entry != nil && entry.ImageID == "" {
		return false, errScanMarkRefused
	}
	return false, nil
}

// errScanMarkRefused says an entry that needs the mark was left as it was.
var errScanMarkRefused = errors.New("the replaced image's ID was refused for the scan entry")

// updateImageCmd pulls target and removes old, reporting through the pull's
// own pair of messages so the row spins and `K` can stop the pull.
func updateImageCmd(target string, old docker.Image, deps imagepull.Deps) tea.Cmd {
	// The signature to continue is the replaced image's, not the target's —
	// a newer tag is not on disk yet (§3.82).
	deps = deps.Replacing(imagepull.LocalDigest(old.Name(), old.RepoDigests))
	ctx, cancel := context.WithCancel(context.Background())
	return tea.Sequence(
		func() tea.Msg { return RegistryPullStartingMsg{ImageName: target, Cancel: cancel} },
		func() tea.Msg {
			defer cancel()
			done := RegistryPullCompleteMsg{ImageName: target, Replaces: old.Name()}
			users, err := containersUsingImage(old.ID)
			if err != nil {
				done.Err = err
				return done
			}
			if len(users) > 0 {
				done.InUse = users
				return done
			}
			if done.Check, done.Err = imagepull.Pull(ctx, target, deps); done.Err != nil {
				return done
			}
			// The same tag pulled again can bring the same image: removing
			// "the old one" would then remove the one just pulled.
			if id, err := imageIDOf(target); err == nil && docker.SameImageID(id, old.ID) {
				done.Unchanged = true
				return done
			}
			// The name designated old.ID until this pull: the proof an entry that records no ID
			// needs to be told apart from the new image's scan. Bookkeeping only, it fails nothing.
			stampReplacedScan(&done, old)
			done.RemoveErr = removeImage(old.ID)
			return done
		},
	)
}

// stampReplacedScan records the ID of the image an update replaces on the scan entry cached under
// its name, when that entry has none (DEVDESK-975). The entry and the stored report stay on disk:
// every reader hides them from then on, nothing is deleted.
func stampReplacedScan(done *RegistryPullCompleteMsg, old docker.Image) {
	wrote, err := claimScanImageID(old.Name(), old.ID)
	if err != nil {
		log.Printf("ERROR [oci_resources] mark the scan of %s as the replaced image's: %v", old.Name(), err)
		done.StampFailed = true
		return
	}
	if wrote {
		done.Stamped = old.ID
	}
}

// handleImageUpdated reports how an update ended. Every refusal and failure
// says why in the footer.
func (m Model) handleImageUpdated(msg RegistryPullCompleteMsg) (tea.Model, tea.Cmd) {
	m.applyStamp(msg)
	switch {
	case len(msg.InUse) > 0:
		return m, m.footer.Warn(fmt.Sprintf("Cannot update %s: used by %s — remove them first",
			msg.Replaces, containerList(msg.InUse)))
	case isBlocked(msg.Err):
		log.Printf("ERROR [oci_resources] update %s to %s refused: %v", msg.Replaces, msg.ImageName, msg.Err)
		return m, m.footer.Error("Update of " + msg.Replaces + " refused: " + msg.Err.Error())
	case msg.Err != nil:
		log.Printf("ERROR [oci_resources] update %s to %s: %v", msg.Replaces, msg.ImageName, msg.Err)
		return m, m.footer.Error("Update of " + msg.Replaces + " failed — check logs")
	case msg.Unchanged:
		return m, tea.Batch(fetchImages(), m.footer.Info(msg.ImageName+" is already the newest — nothing replaced"))
	case msg.RemoveErr != nil:
		log.Printf("ERROR [oci_resources] remove %s after update: %v", msg.Replaces, msg.RemoveErr)
		return m, tea.Batch(fetchImages(), m.footer.Warn("Pulled "+msg.ImageName+", but the old image was kept — check logs"+unmarkedNote(msg)))
	}
	text := "Updated " + msg.ImageName + " — old image removed"
	if msg.Replaces != msg.ImageName {
		text = "Updated " + msg.Replaces + " → " + msg.ImageName + " — old image removed"
	}
	if msg.Check.Decision == trust.Warn {
		return m, tea.Batch(fetchImages(), m.footer.Warn(text+" — "+msg.Check.Reason()+unmarkedNote(msg)))
	}
	if msg.StampFailed {
		return m, tea.Batch(fetchImages(), m.footer.Warn(text+unmarkedNote(msg)))
	}
	return m, tea.Batch(fetchImages(), m.footer.Info(text))
}

// unmarkedNote is what an update adds when it could not mark the scan of the image it replaced: the
// scan may still show on the row of the new image, and scanning it again is the way out.
func unmarkedNote(msg RegistryPullCompleteMsg) string {
	if !msg.StampFailed {
		return ""
	}
	return " — the old scan could not be marked: scan it again"
}

// containerList names up to three containers, and counts the rest.
func containerList(names []string) string {
	if len(names) <= 3 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:3], ", "), len(names)-3)
}

// applyStamp mirrors in the model what the update wrote on disk (Rule 110: the Cmd reports, Update
// changes the model), so the row of the new image and the registry browser stop reading the scan of
// the replaced one without waiting for the cache to be loaded again.
func (m *Model) applyStamp(msg RegistryPullCompleteMsg) {
	if msg.Stamped == "" {
		return
	}
	entry, ok := m.scanCache[msg.Replaces]
	if !ok || entry.ImageID != "" {
		return
	}
	entry.ImageID = msg.Stamped
	// The map is shared with the copies of the model: replace it instead of writing in it.
	cached := make(map[string]cache.ImageScanEntry, len(m.scanCache))
	for k, v := range m.scanCache {
		cached[k] = v
	}
	cached[msg.Replaces] = entry
	m.scanCache = cached
	m.updateImageTable()
	if m.registryBrowser != nil {
		m.registryBrowser.SetScanCache(m.browserScanCache())
	}
}
