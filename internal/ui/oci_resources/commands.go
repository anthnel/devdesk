package ociresources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/anthnel/devdesk/internal/clipboard"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/oci"
	"github.com/anthnel/devdesk/internal/registrymgr"
	"github.com/anthnel/devdesk/internal/scan"
)

// refreshInterval is a var so a test can shorten it (testutil.FastTimers).
var refreshInterval = 10 * time.Second

// tickCmd returns a tick command for periodic refresh
func tickCmd() tea.Cmd {
	return tea.Tick(refreshInterval, func(t time.Time) tea.Msg {
		return RefreshTickMsg(t)
	})
}

// fetchImages fetches the image list
func fetchImages() tea.Cmd {
	return func() tea.Msg {
		images, err := docker.ListImages()
		return ImagesListMsg{Images: images, Err: err}
	}
}

// checkImageUpdates asks the registries about image references. A variable so
// tests answer without a network.
var checkImageUpdates = func(refs []string) map[string]imageupdate.Facts {
	return imageupdate.Check(imageupdate.Default(), refs, time.Now())
}

// checkImageUpdatesCmd checks the given references, off Update (Rule 110).
func checkImageUpdatesCmd(refs []string) tea.Cmd {
	if len(refs) == 0 {
		return nil
	}
	return func() tea.Msg { return ImageUpdatesCheckedMsg{Facts: checkImageUpdates(refs)} }
}

// loadScanCache loads the image scan cache from disk
func loadScanCache() tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewImageScanCache()
		if err != nil {
			return ScanCacheLoadedMsg{Entries: nil}
		}
		return ScanCacheLoadedMsg{Entries: c.GetAll()}
	}
}

// deleteScanCacheCmd removes the given image keys from the disk cache (Rule 126: scan all purges cache)
func deleteScanCacheCmd(keys []string) tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewImageScanCache()
		if err != nil {
			return nil
		}
		for _, key := range keys {
			_ = c.Delete(key)
		}
		return nil
	}
}

// fetchUsage reads who uses what, stopped containers included: one `ps -a` and one
// grouped `inspect` (OC-25). A failed read is the message's Err, and the usage is then
// unknown, never unused.
func fetchUsage() tea.Cmd {
	return func() tea.Msg {
		usage, err := docker.ListContainerUsage()
		return ContainerUsageMsg{Usage: usage, Err: err}
	}
}

// removeImageCmd removes a Docker image
func removeImageCmd(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.RemoveImage(id)
		return ImageActionMsg{Action: "remove", ID: id, Name: name, Err: err}
	}
}

// imageUsersDeadline bounds the whole read of "which containers use these images". A
// variable so a test can make it expire.
var imageUsersDeadline = 60 * time.Second

// readImageUsersCmd asks the engine which containers were created from each candidate
// image (docker.ImagesInUse): the preview of `P` on the Images tab is computed from
// the answer. The candidates travel on the message so a refresh of the table cannot
// change what the user is shown.
//
// The read costs one engine call per candidate, so it has a deadline for the whole
// loop (imageUsersDeadline): past it the answer is an error, which is "could not
// tell", never "unused".
func readImageUsersCmd(candidates []string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), imageUsersDeadline)
		defer cancel()
		users, err := docker.ImagesInUse(ctx, candidates)
		return ImagePruneUsersMsg{Candidates: candidates, Users: users, Err: err}
	}
}

// removeImagesCmd removes the images the confirmation showed, each by its own ID
// (OC-22). ids is the list frozen when the modal opened.
func removeImagesCmd(ids []string) tea.Cmd {
	return func() tea.Msg {
		return PruneCompleteMsg{Report: docker.RemoveImages(ids)}
	}
}

// imageScanJob pairs a cache key with the actual Trivy scan target. For untagged
// images both are the short image ID: Trivy resolves it locally instead of pulling
// "repo:latest", and the key names that one image (DEVDESK-1083).
type imageScanJob struct {
	Name   string // cache key and run target
	Target string // Trivy scan target (may differ from Name for untagged images)
	// ImageID is the ID of the image behind Name, recorded in the cache entry so a reader can
	// join on the image and not on the tag (OC-46). Empty when the caller does not know it.
	ImageID string
	// Display is what `:jobs` calls the run's item when Name is not the image's name (an untagged
	// image keyed by its short ID, DEVDESK-1083). Empty otherwise.
	Display string
}

// scanOneImageCmd scans a single image, using a semaphore to limit concurrency.
// It emits ImageScanStartingMsg before scanning and ImageScanFinishedMsg after.
func scanOneImageCmd(job imageScanJob, opts scan.ScanOptions, sem chan struct{}) tea.Cmd {
	// The context the scan runs under, so `K` can stop it (D7). It travels on
	// the starting message, which is the same Update that marks the item
	// running — two steps would leave a window where the row is running and
	// cannot be stopped.
	ctx, cancel := context.WithCancel(context.Background())

	return tea.Sequence(
		// The starting message waits for its turn in the pool, which is what
		// makes queued and running mean different things (D6). Emitted before
		// the wait — as it was — every image in a batch reported itself running
		// the instant the batch was dispatched, so twelve rows spun on four
		// workers.
		func() tea.Msg {
			sem <- struct{}{}
			return ImageScanStartingMsg{ImageName: job.Name, Cancel: cancel}
		},
		func() tea.Msg {
			defer func() { <-sem }()
			// Releases the context whether the scan was cancelled or ran to the
			// end; the registry drops its copy when the item settles.
			defer cancel()

			scanner := scan.NewScanner(opts)
			result, err := scanner.Scan(ctx, job.Target, scan.TargetImage)
			if err != nil {
				log.Printf("ERROR: Scan failed for %s: %v", job.Name, err)
				return ImageScanFinishedMsg{ImageName: job.Name, Err: err}
			}

			// Scan() never returns a non-nil error; scanner errors land in result.Errors.
			// If every scanner failed (errors present, no findings), surface it as an error.
			if len(result.Errors) > 0 && result.TotalFindings() == 0 {
				combined := strings.Join(result.Errors, "; ")
				log.Printf("ERROR: Scan errors for %s: %s", job.Name, combined)
				return ImageScanFinishedMsg{ImageName: job.Name, Err: fmt.Errorf("%s", combined)}
			}

			entry := cache.ImageScanEntry{
				ImageID:  job.ImageID,
				Critical: result.Counts.Critical,
				High:     result.Counts.High,
				Medium:   result.Counts.Medium,
				Low:      result.Counts.Low,
				// Trivy reads an image's layers, which Gitleaks cannot do: that is
				// what gives an image scan a secrets stage, and therefore a
				// verdict to record.
				Sensitive: result.SecretVerdict(),
				Misconfig: result.MisconfigVerdict(),
				ScannedAt: result.EndTime,
			}
			scanCache, cErr := cache.NewImageScanCache()
			if cErr != nil {
				log.Printf("ERROR: Failed to open scan cache: %v", cErr)
			} else if sErr := scanCache.Set(job.Name, entry); sErr != nil {
				log.Printf("ERROR: Failed to cache scan for %s: %v", job.Name, sErr)
			}
			// Rule 126: persist full result so Enter can load it without re-scanning
			if sErr := cache.SaveImageScanResult(job.Name, result); sErr != nil {
				log.Printf("ERROR: Failed to save full scan result for %s: %v", job.Name, sErr)
			}
			return ImageScanFinishedMsg{ImageName: job.Name, Entry: entry}
		},
	)
}

// batchScanCmd scans all provided images in parallel using a worker pool
// of runtime.NumCPU()/2 workers (minimum 1).
func batchScanCmd(jobs []imageScanJob, opts scan.ScanOptions) tea.Cmd {
	numWorkers := max(runtime.NumCPU()/2, 1)
	sem := make(chan struct{}, numWorkers)

	cmds := make([]tea.Cmd, len(jobs))
	for i, job := range jobs {
		cmds[i] = scanOneImageCmd(job, opts, sem)
	}
	return tea.Batch(cmds...)
}

// fetchNetworks fetches the Docker network list
func fetchNetworks() tea.Cmd {
	return func() tea.Msg {
		networks, err := docker.ListNetworks()
		return NetworksListMsg{Networks: networks, Err: err}
	}
}

// createNetworkCmd creates a Docker network
func createNetworkCmd(name, driver string) tea.Cmd {
	return func() tea.Msg {
		err := docker.CreateNetwork(name, driver)
		return NetworkActionMsg{Action: "create", Err: err}
	}
}

// removeUnusedNetworkCmd removes a Docker network behind the usage read of
// removeNetworkIfUnused (OC-25). It is the only way this view removes a network: a path
// that skipped the read would protect nothing.
func removeUnusedNetworkCmd(n docker.Network) tea.Cmd {
	return func() tea.Msg {
		return NetworkActionMsg{Action: "remove", ID: n.ID, Name: n.Name, Err: removeNetworkIfUnused(n)}
	}
}

// removeNetworkIfUnused reads who uses the network and removes it only when nobody does.
//
// The engine's own refusal is no net here: `network rm` removes a network a STOPPED
// container is attached to (docker 29 and 28), and podman accepts the full ID of an
// attached one (docs/measurements/2026-11-28-container-usage-shapes.md). So the usage
// is read AGAIN right before the argv, in this same Cmd, and the removal is refused with
// nothing run when the read says the network is used or cannot say.
func removeNetworkIfUnused(n docker.Network) error {
	usage, err := docker.ListContainerUsage()
	if err != nil {
		return fmt.Errorf("%w: %w", errNetworkUsageUnknown, err)
	}
	users, known := usage.NetworkUsers(n)
	switch {
	case !known:
		return errNetworkUsageUnknown
	case len(users) > 0:
		return errNetworkInUse
	}
	return docker.RemoveNetwork(n.ID)
}

// pruneNetworksCmd prunes unused Docker networks
func pruneNetworksCmd() tea.Cmd {
	return func() tea.Msg {
		output, err := docker.PruneNetworks()
		return NetworkPruneCompleteMsg{Output: output, Err: err}
	}
}

// fetchVolumes fetches the Docker volume list
func fetchVolumes() tea.Cmd {
	return func() tea.Msg {
		volumes, err := docker.ListVolumes()
		return VolumesListMsg{Volumes: volumes, Err: err}
	}
}

// createVolumeCmd creates a Docker volume
func createVolumeCmd(name, driver string) tea.Cmd {
	return func() tea.Msg {
		err := docker.CreateVolume(name, driver)
		return VolumeActionMsg{Action: "create", Err: err}
	}
}

// removeVolumeCmd removes a Docker volume by name
func removeVolumeCmd(name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.RemoveVolume(name)
		return VolumeActionMsg{Action: "remove", Name: name, Err: err}
	}
}

// readVolumeUsersCmd asks the engine which containers use which volumes (one
// `ps -a` and one grouped `inspect`). volumes is the snapshot the preview is
// computed from: it travels on the message so a refresh of the table in between
// cannot change what the user is shown.
func readVolumeUsersCmd(volumes []docker.Volume) tea.Cmd {
	return func() tea.Msg {
		users, err := docker.ListVolumeUsers()
		return VolumePruneUsersMsg{Volumes: volumes, Users: users, Err: err}
	}
}

// removeVolumesCmd removes the volumes the confirmation showed, each by its own
// name (OC-22). names is the list frozen when the modal opened.
func removeVolumesCmd(names []string) tea.Cmd {
	return func() tea.Msg {
		return VolumePruneCompleteMsg{Report: docker.RemoveVolumes(names)}
	}
}

// fetchImageExposedPortsCmd fetches EXPOSE ports from an image for the launch form
func fetchImageExposedPortsCmd(imageName string) tea.Cmd {
	return func() tea.Msg {
		ports, err := docker.GetImageExposedPorts(imageName)
		return ImageExposedPortsMsg{ImageName: imageName, Ports: ports, Err: err}
	}
}

// launchContainerCmd runs a container with the given options
func launchContainerCmd(opts docker.ContainerLaunchOptions) tea.Cmd {
	return func() tea.Msg {
		id, err := docker.LaunchContainer(opts)
		return ContainerLaunchCompleteMsg{ContainerID: id, Err: err}
	}
}

// registryLoginCmd runs `docker login` for the given registry.
// If password is empty, attempts login without a password (uses stored credentials).
func registryLoginCmd(registryURL, username, password string) tea.Cmd {
	return func() tea.Msg {
		log.Printf("INFO [oci_resources] docker login %s (user: %s)", oci.RedactRegistryURL(registryURL), username)
		err := docker.RegistryLogin(registryURL, username, password)
		return RegistryLoginCompleteMsg{RegistryURL: registryURL, Err: err}
	}
}

// checkRegistryLoginStatusCmd reads the engine's auth file for all provided
// registry URLs: whether each is logged in, and where its secret is kept.
func checkRegistryLoginStatusCmd(urls []string) tea.Cmd {
	return func() tea.Msg {
		status := make(map[string]docker.LoginState, len(urls))
		for _, url := range urls {
			status[url] = docker.RegistryLoginState(url)
		}
		return RegistryLoginStatusMsg{Status: status, AuthFile: docker.AuthFilePath()}
	}
}

// registryLogoutCmd runs `docker logout` for the given registry URL.
func registryLogoutCmd(registryURL string) tea.Cmd {
	return func() tea.Msg {
		log.Printf("INFO [oci_resources] docker logout %s", oci.RedactRegistryURL(registryURL))
		err := docker.RegistryLogout(registryURL)
		return RegistryLogoutCompleteMsg{RegistryURL: registryURL, Err: err}
	}
}

// inspectNetworkCmd fetches the containers connected to a Docker network
func inspectNetworkCmd(networkID, networkName string) tea.Cmd {
	return func() tea.Msg {
		containers, err := docker.InspectNetwork(networkID)
		return NetworkInspectLoadedMsg{
			NetworkID:   networkID,
			NetworkName: networkName,
			Containers:  containers,
			Err:         err,
		}
	}
}

// loadLaunchOptionsCmd loads cached launch options for an image from disk.
func loadLaunchOptionsCmd(imageKey string) tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewLaunchOptionsCache()
		if err != nil {
			log.Printf("ERROR [oci_resources] load launch options cache: %v", err)
			return LaunchOptionsCacheLoadedMsg{ImageName: imageKey, Entry: nil}
		}
		return LaunchOptionsCacheLoadedMsg{ImageName: imageKey, Entry: c.Get(imageKey)}
	}
}

// migrateLaunchOptionsCmd opens the launch options cache once, so a file written
// by an older build loses its environment values at startup and not only when a
// launch form opens (OC-17). It returns no message (Rule 110: I/O only).
func migrateLaunchOptionsCmd() tea.Cmd {
	return func() tea.Msg {
		if _, err := cache.NewLaunchOptionsCache(); err != nil {
			log.Printf("ERROR [oci_resources] open launch options cache: %v", err)
		}
		return nil
	}
}

// saveLaunchOptionsCmd saves launch options for an image to disk (fire-and-forget).
func saveLaunchOptionsCmd(imageKey string, entry cache.LaunchOptionsEntry) tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewLaunchOptionsCache()
		if err != nil {
			log.Printf("ERROR [oci_resources] open launch options cache: %v", err)
			return nil
		}
		if err := c.Set(imageKey, entry); err != nil {
			log.Printf("ERROR [oci_resources] save launch options for %s: %v", imageKey, err)
		}
		return nil
	}
}

// writeClipboard is the clipboard seam: tests replace it so no test touches the
// clipboard of the machine.
var writeClipboard = clipboard.WriteAll

// copyToClipboardCmd writes the given text to the system clipboard (Rule 110: I/O in Cmd).
func copyToClipboardCmd(text string) tea.Cmd {
	return func() tea.Msg {
		err := writeClipboard(text)
		return ClipboardCopyMsg{Err: err}
	}
}

// verifyEntrypointCmd checks if an entrypoint binary exists inside an image.
// Uses a 600ms debounce delay so rapid keystrokes don't flood docker.
// The seq parameter guards against stale results: results are discarded if seq
// no longer matches the form's current verifySeq when the message is received.
func verifyEntrypointCmd(seq int, image, entrypoint string) tea.Cmd {
	return func() tea.Msg {
		time.Sleep(600 * time.Millisecond)
		ok, _ := docker.VerifyEntrypoint(image, entrypoint)
		return EntrypointVerifyFinishedMsg{Seq: seq, OK: ok}
	}
}

// ---- Registry browser commands ----

var ociHTTPClient = &http.Client{Timeout: 15 * time.Second}

// maxHubTagsMetaResponse bounds one Docker Hub tags page in memory. Measured on
// 2026-11-16 with the request fetchDockerHubTagsMeta builds (page_size=100): the
// largest page was 530629 bytes (library/postgres; library/node 259560,
// library/python 443387), so 4 MiB is about 7.9 times the largest one seen.
const maxHubTagsMetaResponse = 4 << 20

// registryAPIURL converts a user-specified registry URL into a v2 API base URL.
//
// This is the one place that *keeps* a scheme rather than stripping it: an
// explicit `http://` is how a registry on a plain-HTTP port is reached, and
// upgrading it would break that registry rather than fix anything. Everything
// Docker-facing goes through oci.RegistryHost instead (D39).
func registryAPIURL(registryURL string) string {
	base := strings.TrimSuffix(strings.TrimSpace(registryURL), "/")
	if oci.IsDockerHub(base) {
		return "https://registry-1.docker.io"
	}
	lower := strings.ToLower(base)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return "https://" + base
	}
	return base
}

// searchRegistryTagsCmd fetches tags from one registry and returns a MultiRegistryTagsLoadedMsg.
//
// ctx belongs to the browser's lot: the command never cancels it. gen is echoed
// on the message so Update can drop an answer a newer lot or a closed browser left behind.
func searchRegistryTagsCmd(ctx context.Context, gen uint64, entryKey, registryURL, alias, apiURL, repo, username, password string) tea.Cmd {
	return func() tea.Msg {
		tags, err := listRegistryTags(ctx, apiURL, repo, username, password)
		return MultiRegistryTagsLoadedMsg{
			Gen: gen, EntryKey: entryKey, RegistryURL: registryURL, Alias: alias, Repo: repo, Tags: tags, Err: err,
		}
	}
}

// fetchDockerHubTagsMeta fetches last_updated times from the Docker Hub public API.
// Works for public repos (no auth needed). Returns nil and an error when the page
// cannot be read in full (a page over maxHubTagsMetaResponse wraps
// oci.ErrBodyTooLarge) or parsed; there is no partial result.
func fetchDockerHubTagsMeta(namespace, repo string) (map[string]time.Time, error) {
	endpoint := fmt.Sprintf("https://hub.docker.com/v2/repositories/%s/%s/tags?page_size=100&ordering=last_updated", namespace, repo)
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := ociHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub API returned %d", resp.StatusCode)
	}
	body, err := oci.ReadAllLimited(resp.Body, maxHubTagsMetaResponse)
	if err != nil {
		return nil, fmt.Errorf("hub API: %w", err)
	}
	var result struct {
		Results []struct {
			Name        string `json:"name"`
			LastUpdated string `json:"last_updated"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	meta := make(map[string]time.Time, len(result.Results))
	for _, r := range result.Results {
		if t, err := time.Parse(time.RFC3339Nano, r.LastUpdated); err == nil {
			meta[r.Name] = t
		}
	}
	return meta, nil
}

// loadMultiRegistryTagsMetaCmd fetches tag metadata for one registry in the background.
// For Docker Hub it uses the Hub API; other registries return empty (no error).
func loadMultiRegistryTagsMetaCmd(gen uint64, entryKey, registryURL, repo string) tea.Cmd {
	return func() tea.Msg {
		empty := MultiRegistryTagsMetaMsg{Gen: gen, EntryKey: entryKey, RegistryURL: registryURL, Repo: repo}
		// oci.IsDockerHub accepts a scheme, a trailing slash and either Hub host.
		if !oci.IsDockerHub(registryURL) {
			return empty
		}
		parts := strings.SplitN(repo, "/", 2)
		if len(parts) != 2 {
			return empty
		}
		meta, err := fetchDockerHubTagsMeta(parts[0], parts[1])
		return MultiRegistryTagsMetaMsg{
			Gen: gen, EntryKey: entryKey, RegistryURL: registryURL, Repo: repo, Meta: meta, Err: err,
		}
	}
}

// pullOneImageCmd pulls a Docker image to the local store, emitting
// RegistryPullStartingMsg before and RegistryPullCompleteMsg after — the pair
// jobs.Start needs to track the run (mirrors scanOneImageCmd).
//
// The pull is verified first (§3.82): deps says how, and a pull its signature
// check blocks comes back as an imagepull.BlockedError.
func pullOneImageCmd(imageName string, deps imagepull.Deps) tea.Cmd {
	// The context the pull runs under, so `K` can stop it (D7). It travels on
	// the starting message, which is the same Update that marks the item
	// running — two steps would leave a window where the row is running and
	// cannot be stopped.
	ctx, cancel := context.WithCancel(context.Background())

	return tea.Sequence(
		func() tea.Msg { return RegistryPullStartingMsg{ImageName: imageName, Cancel: cancel} },
		func() tea.Msg {
			// Releases the context whether the pull was cancelled or ran to the
			// end; the registry drops its copy when the item settles.
			defer cancel()

			check, err := imagepull.Pull(ctx, imageName, deps)
			return RegistryPullCompleteMsg{ImageName: imageName, Err: err, Check: check}
		},
	)
}

// groupDetectTimeout bounds one group discovery. A variable so a test can shorten it.
var groupDetectTimeout = 8 * time.Second

// refusalRecord is the one conversion from a typed refusal to what the cache and
// the model hold, so the disk and the memory cannot disagree.
func refusalRecord(e *registrymgr.MembersRefusedError, at time.Time) cache.RegistryGroupRefusal {
	return cache.RegistryGroupRefusal{At: at, Status: e.Status, Anonymous: e.Anonymous}
}

// cacheGroupRefusal records a refusal beside the listing, without touching it:
// what was last listed stays, because a refusal says nothing about the members.
func cacheGroupRefusal(slug string, r cache.RegistryGroupRefusal) {
	if slug == "" {
		return
	}
	c, err := cache.NewRegistryGroupCache()
	if err != nil {
		log.Printf("ERROR [oci_resources] open the registry group cache: %v", err)
		return
	}
	if err := c.SetRefusal(slug, r); err != nil {
		log.Printf("ERROR [oci_resources] save the group refusal for %q: %v", slug, err)
	}
}

// detectRegistryGroupCmd calls the generic registrymgr.DetectGroup to determine
// whether reg is a group repository and enumerate its members.
// Always emits RegistryGroupDetectedMsg (Members==nil means not a group).
//
// Three outcomes, one write at most, one instant (msg.At) shared by the disk and
// the model: a listing (even an empty one) is written and clears any refusal; a
// refusal (*registrymgr.MembersRefusedError) is written beside the listing, which
// it never touches (a 401 or 403, or the 404 Nexus answers with "Repository not
// found"); any other error (network, deadline, a 404 other than Nexus's
// Repository not found, 5xx, unreadable reply) writes nothing, because not
// being able to ask says nothing about the group.
func detectRegistryGroupCmd(reg config.RegistryItem, password string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), groupDetectTimeout)
		defer cancel()

		username := reg.Username
		// D12: a registry the user marked anonymous is probed anonymously.
		// Docker keys credentials by host, so without this gate the credentials
		// stored for any registry on that host went out to all of them — which,
		// for a Nexus instance, is every repository it serves.
		if config.UsesCredentials(config.ResolveAuthMode(reg, nil)) {
			username, password = discoveryCreds(reg, username, password)
		} else {
			username, password = "", ""
		}

		info := registrymgr.RegistryInfo{
			Provider:      reg.Provider,
			URL:           reg.URL,
			ManagementURL: reg.ManagementURL,
			Username:      username,
			Password:      password,
		}
		members, err := registrymgr.DetectGroup(ctx, info)
		at := time.Now()
		var refused *registrymgr.MembersRefusedError
		switch {
		case err == nil:
			cacheGroupMembers(reg.Slug, members, at)
		case errors.As(err, &refused):
			cacheGroupRefusal(reg.Slug, refusalRecord(refused, at))
		}
		return RegistryGroupDetectedMsg{RegistryURL: reg.URL, Slug: reg.Slug, Members: members, Err: err, At: at}
	}
}

// cacheGroupMembers records what a discovery found, so the next open reads it
// from disk instead of the network (§3.8, decision 3).
//
// A discovery that found nothing is stored too: "asked, and it is not a group"
// is an answer, and not storing it is what makes a non-group get probed forever.
// An error is not stored — an unreachable manager must not overwrite what was
// last known. at is the instant the discovery ended: the handler records the same.
func cacheGroupMembers(slug string, members []registrymgr.GroupMember, at time.Time) {
	if slug == "" {
		return
	}
	c, err := cache.NewRegistryGroupCache()
	if err != nil {
		log.Printf("ERROR [oci_resources] open the registry group cache: %v", err)
		return
	}
	entry := cache.RegistryGroupEntry{Members: toCachedMembers(members), DiscoveredAt: at}
	if err := c.Set(slug, entry); err != nil {
		log.Printf("ERROR [oci_resources] save group members for %q: %v", slug, err)
	}
}

// loadBrowserSelectionCmd reads the registries this context had unchecked.
func loadBrowserSelectionCmd() tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewBrowserSelectionCache()
		if err != nil {
			log.Printf("ERROR [oci_resources] open the browser selection cache: %v", err)
			return BrowserSelectionLoadedMsg{}
		}
		ctx, err := config.GetCurrentContext()
		if err != nil {
			ctx = "default"
		}
		return BrowserSelectionLoadedMsg{Deselected: c.Deselected(ctx)}
	}
}

// saveBrowserSelectionCmd records what the user unchecked, for this context.
func saveBrowserSelectionCmd(deselected []string) tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewBrowserSelectionCache()
		if err != nil {
			log.Printf("ERROR [oci_resources] open the browser selection cache: %v", err)
			return nil
		}
		ctx, err := config.GetCurrentContext()
		if err != nil {
			ctx = "default"
		}
		if err := c.SetDeselected(ctx, deselected); err != nil {
			log.Printf("ERROR [oci_resources] save the browser selection: %v", err)
		}
		return nil
	}
}

// loadRegistryGroupCache reads every cached discovery from disk.
func loadRegistryGroupCache() tea.Cmd {
	return func() tea.Msg {
		c, err := cache.NewRegistryGroupCache()
		if err != nil {
			log.Printf("ERROR [oci_resources] open the registry group cache: %v", err)
			return RegistryGroupCacheLoadedMsg{}
		}
		return RegistryGroupCacheLoadedMsg{Entries: c.GetAll(), Refusals: c.Refusals()}
	}
}

// discoveryCreds completes the credentials the group probe authenticates with.
// A username or password already stated outranks anything stored: it is the more
// recent statement of intent, and it is how a wrong stored credential is worked
// around.
//
// The probe goes to the management URL when there is one. When that host is not
// the registry's, only a login stored for the management host may go there: the
// registry host's login belongs to that host, and sending it to another one hands
// it a password it was never given (DEVDESK-629, M1).
func discoveryCreds(reg config.RegistryItem, username, password string) (string, string) {
	if reg.ManagementURL != "" && !sameHost(reg.URL, reg.ManagementURL) {
		if password != "" {
			return username, password
		}
		return completeFromStored(reg.ManagementURL, username, password)
	}

	username, password = completeFromStored(reg.URL, username, password)
	if reg.ManagementURL == "" || password != "" {
		return username, password
	}
	return completeFromStored(reg.ManagementURL, username, password)
}

// completeFromStored fills what is missing of username and password from the
// login the engine holds for registryURL. The management URL names a repository
// path and Docker stores logins by host, so GetStoredCreds reads it through its
// host key.
func completeFromStored(registryURL, username, password string) (string, string) {
	storedUser, storedPass, ok := docker.GetStoredCreds(registryURL)
	if !ok {
		return username, password
	}
	if username == "" {
		username = storedUser
	}
	if password == "" {
		password = storedPass
	}
	return username, password
}

// sameHost reports whether two registry or management URLs name the same
// host[:port], a scheme-less one being read as https like the rest of the
// application does.
func sameHost(a, b string) bool {
	ha, okA := hostOfURL(a)
	hb, okB := hostOfURL(b)
	return okA && okB && strings.EqualFold(ha, hb)
}

func hostOfURL(raw string) (string, bool) {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}
	return u.Host, true
}
