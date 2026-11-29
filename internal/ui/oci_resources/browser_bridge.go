package ociresources

import (
	"context"
	"errors"
	"log"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/oci"
	"github.com/anthnel/devdesk/internal/registrymgr"
	"github.com/anthnel/devdesk/internal/trust"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// openMultiRegistryBrowser opens the multi-registry browser (triggered by 'b' on Images tab).
func (m Model) openMultiRegistryBrowser() (tea.Model, tea.Cmd) {
	if len(m.registries) == 0 {
		return m, m.footer.Warn("No registries configured — add one in the Registries tab")
	}
	// Config plus cache, read here and now: no network, no waiting, no state
	// that ignores esc (D13).
	// Reopening replaces a browser that may still have a lot in flight.
	m.registryBrowser.cancelInFlight()
	m.registryBrowser = newRegistryBrowser(m.registries, m.groupCache, m.browserDeselected, m.width-2, m.height)
	m.registryBrowser.SetScanCache(m.browserScanCache())
	m.registryBrowser.SetJobs(m.jobs, m.failures, m.contextName)
	return m, nil
}

// closeMultiRegistryBrowser drops the browser, remembering what the user
// unchecked so the next visit opens on the same selection.
func (m Model) closeMultiRegistryBrowser() (tea.Model, tea.Cmd) {
	if m.registryBrowser == nil {
		return m, nil
	}
	m.registryBrowser.cancelInFlight()
	deselected := m.registryBrowser.Deselected()
	m.registryBrowser = nil

	m.browserDeselected = make(map[string]bool, len(deselected))
	for _, key := range deselected {
		m.browserDeselected[key] = true
	}
	return m, saveBrowserSelectionCmd(deselected)
}

// handleMultiRegistryTagsLoaded incorporates tag results from one registry into the browser.
func (m Model) handleMultiRegistryTagsLoaded(msg MultiRegistryTagsLoadedMsg) (tea.Model, tea.Cmd) {
	if m.registryBrowser == nil || msg.Gen != m.registryBrowser.gen {
		return m, nil
	}
	if msg.Err != nil {
		return m.handleMultiRegistryTagsFailed(msg)
	}
	m.registryBrowser.SetScanCache(m.browserScanCache())
	m.registryBrowser.AddRegistryTags(msg.EntryKey, msg.RegistryURL, msg.Alias, msg.Repo, msg.Tags)
	return m, loadMultiRegistryTagsMetaCmd(msg.Gen, msg.EntryKey, msg.RegistryURL, msg.Repo)
}

// handleMultiRegistryTagsFailed records a failed tag listing. Opened from the form or from
// the search (→), it says so at the footer, level Error: "Could not load tags", with the
// reason when there is one (DEVDESK-629, DEVDESK-667). Nothing is retried.
func (m Model) handleMultiRegistryTagsFailed(msg MultiRegistryTagsLoadedMsg) (tea.Model, tea.Cmd) {
	m.registryBrowser.AddRegistryTags(msg.EntryKey, msg.RegistryURL, msg.Alias, msg.Repo, nil)
	access := accessFor(m.registryBrowser.entryFor(msg.EntryKey), false)
	reason := registryFailureReason(msg.Err, access)
	if m.registryBrowser.tagsFromSearch {
		log.Printf("ERROR [oci_resources] registry tags on %s: %s", msg.Alias, searchErrorCause(msg.Err))
	} else {
		log.Printf("ERROR [oci_resources] registry tags %s from %s: %v", msg.Repo, oci.RedactRegistryURL(msg.RegistryURL), msg.Err)
	}
	text := tagsLoadFailedText
	if reason != "" {
		text += ": " + reason
	}
	return m, m.footer.Error(text)
}

// handleMultiRegistryTagsMeta stores tag metadata for one registry in the browser.
func (m Model) handleMultiRegistryTagsMeta(msg MultiRegistryTagsMetaMsg) (tea.Model, tea.Cmd) {
	if m.registryBrowser == nil || msg.Gen != m.registryBrowser.gen {
		return m, nil
	}
	if msg.Err != nil {
		log.Printf("INFO [oci_resources] tag meta unavailable for %s at %s: %v", msg.Repo, oci.RedactRegistryURL(msg.RegistryURL), msg.Err)
		return m, nil
	}
	if msg.Meta != nil {
		m.registryBrowser.SetMultiTagsMeta(msg.EntryKey, msg.Meta)
	}
	return m, nil
}

// PullInProgressText is the footer Warning of a pull asked for while the same reference is
// already being pulled. The router says it too, for `:pull` (OC-48).
const PullInProgressText = "Pull already in progress"

// PullCancelledText is the footer Info of a pull `K` stopped.
const PullCancelledText = "Pull cancelled"

// FooterNotice is the message this view's footer holds, with its identity: the router reads
// it after the end of a pull to say it where the user is when this view is not on screen
// (OC-48). A new message has a new id, so a stale one is told apart from the end of the pull.
func (m Model) FooterNotice() (id uint64, level sharedcomponents.Level, text string) {
	return m.footer.ID(), m.footer.Level(), m.footer.Text()
}

// handleRegistryPullRequested admits a browser pull as a job and puts the user
// where they can watch it: the Images tab, browser closed (§3.60).
//
// A pull is asked for from the browser and answered in the Images list, and
// leaving the user on the browser's own spinner meant the one screen that could
// not show either the progress or the result. The switch happens here, once, on
// the keypress that asked for it — it is not a work message dragging the screen
// around behind the user's back, which is what D67 forbids.
func (m Model) handleRegistryPullRequested(msg RegistryPullRequestedMsg) (tea.Model, tea.Cmd) {
	if m.pullingImage(msg.ImageName) {
		return m, m.footer.Warn(PullInProgressText)
	}
	start := jobs.Start(m.pullRun(msg.ImageName), pullOneImageCmd(msg.ImageName, m.pullDeps()))

	// closeMultiRegistryBrowser carries the deselection the next visit reopens
	// on, so the browser is closed through it rather than by hand.
	closed, closeCmd := m.closeMultiRegistryBrowser()
	next, ok := closed.(Model)
	if !ok {
		return closed, tea.Batch(closeCmd, start)
	}
	next.activeTab = tabImages
	next.updateImageTable()
	return next, tea.Batch(closeCmd, start)
}

// handleRegistryPullComplete processes the result of a pull.
//
// It does not depend on the browser any more: the pull outlives it now that
// asking for one closes it, and a completion that returned early on a nil
// browser would skip the refresh that makes the pulled image appear.
func (m Model) handleRegistryPullComplete(msg RegistryPullCompleteMsg) (tea.Model, tea.Cmd) {
	if msg.Replaces != "" {
		return m.handleImageUpdated(msg)
	}
	name := sharedcomponents.Printable(msg.ImageName)
	switch {
	case isBlocked(msg.Err):
		log.Printf("ERROR [oci_resources] pull %s refused: %v", msg.ImageName, msg.Err)
		return m, m.footer.Error("Pull of " + name + " refused: " + sharedcomponents.Printable(msg.Err.Error()))
	case errors.Is(msg.Err, context.Canceled):
		// `K` stopped it: the user asked for this, it is not a failure to show in red.
		log.Printf("INFO [oci_resources] pull %s cancelled", msg.ImageName)
		return m, m.footer.Info(PullCancelledText)
	}
	if message, ok := docker.UnavailableMessage(msg.Err); ok {
		log.Printf("ERROR [oci_resources] pull %s: %s", msg.ImageName, docker.LogText(msg.Err))
		return m, m.footer.Error(message)
	}
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] pull %s: %s", msg.ImageName, docker.LogText(msg.Err))
		return m, m.footer.Error("Pull failed — check logs")
	}
	if msg.Check.Decision == trust.Warn {
		return m, tea.Batch(fetchImages(), m.footer.Warn("Pulled "+name+" — "+msg.Check.Reason()))
	}
	return m, tea.Batch(fetchImages(), m.footer.Info("Image pulled: "+name))
}

// handleRegistryTagDirectScan starts a direct remote Trivy scan without pulling the image.
func (m Model) handleRegistryTagDirectScan(msg RegistryTagDirectScanMsg) (tea.Model, tea.Cmd) {
	if m.scanningImage(msg.ImageName) {
		return m, m.footer.Warn("Scan already in progress")
	}
	job := imageScanJob{Name: msg.ImageName, Target: msg.ImageName}
	return m, jobs.Start(
		m.scanRun([]string{msg.ImageName}),
		batchScanCmd([]imageScanJob{job}, m.scanOptions()),
	)
}

// unscannedCount returns the number of images not yet scanned
func (m *Model) unscannedCount() int {
	count := 0
	for _, img := range m.images {
		if img.Repository == "<none>" {
			continue
		}
		if _, ok := scanEntryFor(m.scanCache, img); !ok {
			count++
		}
	}
	return count
}

// handleRegistryGroupDetected records a discovery. Nothing forwards it to the
// browser any more: the browser reads the cache when it opens, so a refresh is
// something the Registries tab does and the Members column reports.
//
// Three outcomes (DEVDESK-510): a listing, even an empty one, replaces the entry
// and clears any refusal; a refusal is held beside the listing, which it leaves
// alone; any other error changes nothing and says so in red. The instant is
// msg.At, the one the Cmd wrote to disk.
func (m Model) handleRegistryGroupDetected(msg RegistryGroupDetectedMsg) (tea.Model, tea.Cmd) {
	delete(m.refreshingGroups, msg.Slug)

	var refused *registrymgr.MembersRefusedError
	switch {
	case msg.Err == nil:
		return m.handleGroupListed(msg)
	case errors.As(msg.Err, &refused):
		return m.handleGroupRefused(msg.Slug, refused, msg.At)
	}
	log.Printf("INFO [oci_resources] group detection failed for %s: %v", oci.RedactRegistryURL(msg.RegistryURL), msg.Err)
	// The cache keeps what was last known rather than being emptied by an
	// unreachable manager, so the column keeps showing it — stale, and
	// visibly so. A refusal held in memory stays too: it is still the last
	// fact known about this group.
	m.updateRegistryTable()
	return m, m.footer.Error("Group refresh failed — check logs")
}

// handleGroupListed records a successful listing, empty or not, and drops the
// refusal it supersedes.
func (m Model) handleGroupListed(msg RegistryGroupDetectedMsg) (tea.Model, tea.Cmd) {
	if msg.Slug != "" {
		m.groupCache[msg.Slug] = cache.RegistryGroupEntry{
			Members:      toCachedMembers(msg.Members),
			DiscoveredAt: msg.At,
		}
		delete(m.groupRefusals, msg.Slug)
	}
	m.updateRegistryTable()
	return m, nil
}

// handleGroupRefused records that the manager refused to list the members. The
// listing last known stays as it is: a refusal says nothing about the members.
func (m Model) handleGroupRefused(slug string, e *registrymgr.MembersRefusedError, at time.Time) (tea.Model, tea.Cmd) {
	r := refusalRecord(e, at)
	if slug != "" {
		if m.groupRefusals == nil {
			m.groupRefusals = make(map[string]cache.RegistryGroupRefusal)
		}
		m.groupRefusals[slug] = r
	}
	log.Printf("INFO [oci_resources] group members refused (status %d, anonymous %t)", r.Status, r.Anonymous)
	m.updateRegistryTable()
	return m, m.footer.Warn(refusedFooterText(m.refusalView(slug, r)))
}

// toCachedMembers converts what the detector returned into what the cache and
// the table hold.
func toCachedMembers(members []registrymgr.GroupMember) []cache.RegistryGroupMember {
	out := make([]cache.RegistryGroupMember, 0, len(members))
	for _, m := range members {
		out = append(out, cache.RegistryGroupMember{Alias: m.Alias, URL: m.URL, RepoPrefix: m.RepoPrefix, Type: m.Type})
	}
	return out
}

// handleRegistryGroupCacheLoaded takes the discoveries read from disk.
func (m Model) handleRegistryGroupCacheLoaded(msg RegistryGroupCacheLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.Entries != nil {
		m.groupCache = msg.Entries
	}
	if msg.Refusals != nil {
		m.groupRefusals = msg.Refusals
	}
	m.updateRegistryTable()
	return m, nil
}
