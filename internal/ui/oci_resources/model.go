package ociresources

import (
	tea "charm.land/bubbletea/v2"

	"context"

	"time"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imagesearch"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/registrymgr"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/trust"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
)

// ociTab represents the active tab in the OCI resources view
type ociTab int

const (
	tabImages     ociTab = iota
	tabNetworks          // Networks tab
	tabVolumes           // Volumes tab
	tabRegistries        // Registries tab
)

// Model represents the OCI resources view state
type Model struct {
	config *config.Config
	// blurred is true while the terminal window has lost the focus
	// (DEVDESK-210): the periodic refresh skips its reads.
	blurred   bool
	activeTab ociTab
	// Images tab
	images []docker.Image
	// listed says the daemon has answered at least once — empty is then a real
	// answer rather than "not asked yet", which is what an agent's request has
	// to be able to tell apart (§3.61).
	listed bool
	// pendingRequests holds what an agent asked for before that answer came.
	pendingRequests []tea.Msg
	// deps is where the scanners resolve from on this machine, or nil while
	// nobody has looked yet. A pointer because "not yet known" and "Trivy is
	// not installed" are different answers, and a zero Report says
	// the second — same reasoning as the workspaces view, which holds one for
	// the same purpose.
	//
	// It is read by imageScan() alone, to decide whether S can reach a host
	// image at all: that needs the engine's socket mounted into Trivy, and
	// rootless podman may not have one (§3.67). Filled by a Cmd, since
	// scan.Detect runs exec.LookPath, a --version per tool and an
	// `images -q` — none of which may happen in New or View (Rule 110).
	deps *scan.Report
	// trustPolicyErr is ~/.devdesk/trust.yaml failing to load (§3.82): every
	// pull is refused while it holds, and the header says so.
	trustPolicyErr error
	// signatures is each local image's verdict (§3.82), by name; sigAsked what
	// was asked about it — the digest, and when — and sigVerifying the ones
	// still out.
	signatures   map[string]trust.Result
	sigAsked     map[string]sigAsk
	sigVerifying map[string]bool
	scanCache    map[string]cache.ImageScanEntry
	// jobs is the router snapshot of everything running anywhere. It replaced
	// a scanningImages map and the `scanning` bool derived from it, both of
	// which knew only what this view launched.
	// See jobs.go.
	jobs []jobs.Run
	// failures is a copy of the registry's remembered failures, replaced (never
	// merged) by handleJobsChanged, and contextName the context the snapshot
	// was taken in.
	failures    []jobs.Failure
	contextName string
	// updates is what the registries said about each image, for the Update
	// column (§3.88).
	updates    imageupdate.Tracker
	imageTable datatable.Model[imageRow]
	loading    bool
	// layers is the Layers level of the Images tab, open or not (OC-41); layersGen numbers
	// the openings, so the answer of a read for a level closed since is dropped. Both are
	// set in Update only (Rule 110).
	layers    layersLevel
	layersGen uint64
	// Networks tab

	networkTable datatable.Model[docker.Network]
	loadingNets  bool
	// Volumes tab

	// volumes is the last list the engine gave; the table shows it decorated with the
	// usage snapshot (volumeRow), rebuilt by updateVolumeTable.
	volumes     []docker.Volume
	volumeTable datatable.Model[volumeRow]
	loadingVols bool
	// Registries tab
	registries          []config.RegistryItem
	registryTable       datatable.Model[registryRow]
	registryForm        *RegistryForm
	registryBrowser     *RegistryBrowser
	registryLoginStatus map[string]docker.LoginState // URL → where its credentials are
	authFile            string                       // the engine's auth file, named when a secret sits in it
	// groupCache is what the Members column reads: slug → last discovery. It is
	// loaded from disk once and updated as discoveries come back.
	groupCache map[string]cache.RegistryGroupEntry
	// groupRefusals is what each group's manager last refused, slug → refusal.
	// Only the handler assigns it (Rule 110).
	groupRefusals map[string]cache.RegistryGroupRefusal
	// refreshingGroups holds the slugs a discovery is running for, so ctrl+r on
	// a row already refreshing does not fire a second one.
	refreshingGroups map[string]bool
	// browserDeselected holds the keys of the entries the user unchecked in the
	// registry browser, kept so the next open starts where the last one left
	// off. Keyed on the browser's entry key rather than a URL — see
	// browserRegistryEntry.key (D40).
	browserDeselected map[string]bool
	// registryGroupSlug is the group the Registries tab has drilled into, empty
	// at the top level.
	registryGroupSlug string
	// launch options pending save — set on submit, cleared after successful or failed launch
	lastLaunchImage string
	lastLaunchOpts  *cache.LaunchOptionsEntry
	// Forms (viewport-based, Rule 112)
	launchForm         *LaunchForm
	mountModal         *sharedcomponents.ChoiceModal // OC-20, OC-21: asks about the sensitive mounts and the host network of a submitted launch; the form stays under it
	mountPending       *mountCheck                   // the launch the modal holds back
	tag                *tagFlow                      // OC-49: the question N asks, then the Add tag prompt and its overwrite confirmation; the image is frozen in it
	resourceForm       *ResourceCreateForm
	networkInspectForm *NetworkInspectForm
	// pruning names what a prune is working on, empty when none is. A prune
	// acts on no row — marking every row would say something false — so it gets
	// a footer line of its own instead.
	pruning string
	// pruneTargets is the list `P` froze when it opened the confirmation: the IDs of
	// the images or the names of the volumes the user was shown. Confirming removes
	// these and nothing else (OC-22, DEVDESK-820).
	pruneTargets []string
	// pruneSizes is the content size, in bytes, of each of pruneTargets when the
	// confirmation opened (image prune only). The bilan sums the removed ones as an
	// upper bound (OC-27, DEVDESK-825).
	pruneSizes map[string]int64
	// usage is the last snapshot of who uses which image, volume and network, read with
	// the lists (OC-25, DEVDESK-823). The zero value is "never read": every question to
	// it answers known == false, and so does the one a failed read leaves. `D` reads it
	// and asks the engine for nothing.
	usage docker.ContainerUsage
	// usageReading is true from the Update that starts a usage read to its answer: one
	// read in flight at a time. usageStale says a removal ended while one was in flight,
	// so its answer may predate the removal and is followed by a new read. Both are set
	// in Update only (Rule 110). Init cannot set the first (value receiver): a tick that
	// arrives before the answer to Init's own read starts a second one, once.
	usageReading, usageStale bool
	// volumeSizes is the last answer of `system df -v` (OC-45, DEVDESK-856): bytes by volume
	// name, absent for a size nobody read. sizesReading is true from the Update that starts a
	// read to its answer (one in flight); both are set in Update only (Rule 110). Only Init
	// and ctrl+r of the Volumes tab read: the tick never does.
	volumeSizes  docker.VolumeSizes
	sizesReading bool
	// deleting is the item `D` froze when it opened its confirmation: Yes acts on it,
	// never on the row the cursor reached since (the lists reload and the cursor is an
	// index; OC-25).
	deleting *deleteTarget
	// imagesDown, networksDown and volumesDown are the derived states of an engine
	// that could not be asked for that tab's list (OC-24, DEVDESK-822). One per tab,
	// because the tabs read the engine on their own and a state is true of the read
	// that set it; status() shows the one of the active tab. No timer: the first
	// list of the tab that succeeds ends it.
	imagesDown, networksDown, volumesDown sharedcomponents.EngineDown
	// Shared state
	// footer is the one line of transient state below the tab bar (Rule 128).
	footer        sharedcomponents.FooterMessage
	confirmModal  *sharedcomponents.ConfirmModal
	pendingAction string
	// scanAllModal carries A's purge checkbox. Separate from confirmModal
	// because the two answer different messages, and one field holding either
	// would make the handler guess which question was asked.
	scanAllModal  *sharedcomponents.OptionConfirmModal
	width, height int
}

// Messages — Images

// ImageScanStartingMsg signals that scanning is starting for a single image
type ImageScanStartingMsg struct {
	ImageName string

	// Cancel stops the scan, and is what makes `K` on this row mean anything
	// (D7). It rides on the starting message because the context is created
	// inside the Cmd: the registry stores it in the same Update that marks the
	// item running, so there is no window where the row is running and cannot
	// be stopped.
	Cancel context.CancelFunc
}

// ImageScanFinishedMsg signals that scanning has completed for a single image
type ImageScanFinishedMsg struct {
	ImageName string
	Entry     cache.ImageScanEntry
	Err       error
}

// RefreshTickMsg triggers periodic refresh
type RefreshTickMsg time.Time

// ImagesListMsg contains fetched images
type ImagesListMsg struct {
	Images []docker.Image
	Err    error
}

// ImageUpdatesCheckedMsg carries what the registries said about the listed
// images (§3.88).
type ImageUpdatesCheckedMsg struct {
	Facts map[string]imageupdate.Facts
}

// ImageActionMsg signals result of an image action (remove).
//
// ID used to hold the image *reference*, not its ID: removeImageCmd filled it
// from its `name` argument. Nothing caught it because the only reader was a log
// line. It matters now — the busy marker is keyed on the ID, so a message
// carrying a name would never lift it and the row would spin for good.
type ImageActionMsg struct {
	Action string
	ID     string
	Name   string
	Err    error
}

// ImagePruneUsersMsg is the engine's answer to "which containers were created from
// these images", read when `P` is pressed on the Images tab. Candidates are the
// dangling images the list showed at that moment; Users maps an ID to the containers
// that use it. A non-nil Err means the engine could not say, which is never read as
// "unused".
//
// Abandoned is set by the router when the user is in another view: the view still
// hears the answer, so its pending state ends, but no confirmation opens.
type ImagePruneUsersMsg struct {
	Candidates []string
	Users      map[string][]string
	Err        error
	Abandoned  bool
}

// PruneCompleteMsg carries the outcome of removing the frozen list of images: one
// result per image, in the order of the list.
type PruneCompleteMsg struct {
	Report docker.RemovalReport
}

// ScanRequestMsg is sent when user requests a security scan on a single image
type ScanRequestMsg struct {
	ImageName string
}

// ScanAllRequestMsg is sent when user wants to scan all unscanned images
type ScanAllRequestMsg struct {
	ImageNames []string
}

// ScanCacheLoadedMsg contains the loaded scan cache
type ScanCacheLoadedMsg struct {
	Entries map[string]cache.ImageScanEntry
}

// ScanDetailsRequestMsg is sent when the user wants to view cached scan details for a specific image
type ScanDetailsRequestMsg struct {
	ImageName string
}

// Messages — Network Diagnostics

// NetworkInspectLoadedMsg contains the result of inspecting a network
type NetworkInspectLoadedMsg struct {
	NetworkID   string
	NetworkName string
	Containers  []docker.NetworkContainer
	Err         error
}

// Messages — Networks

// NetworksListMsg contains fetched networks
type NetworksListMsg struct {
	Networks []docker.Network
	Err      error
}

// ContainerUsageMsg carries who uses what, read in one pass over every container
// (OC-25, DEVDESK-823). A failed read is Err, and the usage is then unknown.
type ContainerUsageMsg struct {
	Usage docker.ContainerUsage
	Err   error
}

// NetworkActionMsg signals result of a network action.
//
// ID names which network it was. The message carried no identity at all, which
// was survivable while the only thing it did was refetch the list — a busy
// marker has to be lifted from the row it was put on.
type NetworkActionMsg struct {
	Action string
	ID     string
	// Name is the network's name as the confirmation showed it, for the line a successful
	// removal ends with (OC-34); empty for a creation.
	Name string
	Err  error
}

// NetworkPruneCompleteMsg signals result of network prune
type NetworkPruneCompleteMsg struct {
	Output string
	Err    error
}

// Messages — Volumes

// VolumesListMsg contains fetched volumes
type VolumesListMsg struct {
	Volumes []docker.Volume
	Err     error
}

// VolumeActionMsg signals result of a volume action.
//
// Name is a volume's identity — it has no ID of its own. Same reason as
// NetworkActionMsg: the message carried nothing to lift a marker from.
type VolumeActionMsg struct {
	Action string
	Name   string
	Err    error
}

// VolumePruneUsersMsg is the engine's answer to "which containers use which volumes",
// read when `P` is pressed on the Volumes tab. Volumes is the table's list at that
// moment; the preview is computed from it and from Users, and from nothing else.
// A non-nil Err means the engine could not say, which is never read as "unused".
//
// Abandoned is set by the router when the user is in another view: the view still
// hears the answer, so its pending state ends, but no confirmation opens.
type VolumePruneUsersMsg struct {
	Volumes   []docker.Volume
	Users     map[string][]string
	Err       error
	Abandoned bool
}

// VolumePruneCompleteMsg carries the outcome of removing the frozen list of volumes:
// one result per volume, in the order of the list.
type VolumePruneCompleteMsg struct {
	Report docker.RemovalReport
}

// Messages — Registry Browser

// MultiRegistryTag represents a single tag result from one registry.
//
// EntryKey is what the result is attributed by. RegistryURL no longer
// identifies anything on its own: several entries share one host once a
// registry is an address — a host plus a repo prefix — rather than a URL
// (§3.18). It is kept because it is what the pull reference is built from.
// Repo already carries the prefix, applied once in startTagLookup.
type MultiRegistryTag struct {
	EntryKey    string
	RegistryURL string
	Alias       string
	Repo        string
	Tag         string
	UpdatedAt   time.Time
}

// MultiRegistryTagsLoadedMsg carries the tag list from one registry search.
type MultiRegistryTagsLoadedMsg struct {
	EntryKey    string
	RegistryURL string
	Alias       string
	Repo        string
	Tags        []string
	Err         error
	// Gen is the browser's request generation the answer belongs to.
	Gen uint64
}

// ImageSearchResultMsg carries what one registry answered to a level 1 image
// search. Gen is the browser's request generation the answer belongs to.
type ImageSearchResultMsg struct {
	Gen      uint64
	EntryKey string
	Images   []imagesearch.Image
	Partial  bool
	Err      error
}

// RegistryBrowserWarnMsg asks the router to show Text in the footer at the
// warning level: the browser has no footer of its own.
type RegistryBrowserWarnMsg struct{ Text string }

// MultiRegistryTagsMetaMsg carries last-updated times for tags from one registry (background enrichment).
type MultiRegistryTagsMetaMsg struct {
	EntryKey    string
	RegistryURL string
	Repo        string
	Meta        map[string]time.Time
	Err         error
	// Gen is the browser's request generation the answer belongs to.
	Gen uint64
}

// RegistryPullCompleteMsg signals the result of a docker pull initiated from the browser.
type RegistryPullCompleteMsg struct {
	ImageName string
	Err       error
	// Check is what the signature check found (§3.82): a Warn to show after a
	// pull that went ahead. A pull it blocked carries an imagepull.BlockedError
	// in Err.
	Check trust.Result

	// The fields below belong to an update (G, §3.88) and are zero for a plain
	// pull. Replaces is the image the pull replaces; InUse the containers that
	// kept it from starting; Unchanged a pull that brought the same image;
	// RemoveErr why the replaced image could not be removed; Stamped the ID the
	// update wrote (as listed) into the scan entry cached under the replaced name,
	// which recorded none, "" when nothing was written (DEVDESK-975).
	Replaces  string
	InUse     []string
	Unchanged bool
	RemoveErr error
	Stamped   string
	// StampFailed says the mark could not be written (an error, or an entry that needed it and was
	// refused): the update went through, the footer says the old scan may still show.
	StampFailed bool
}

// RegistryPullRequestedMsg asks the parent model to launch a pull as a job.
// The browser emits this instead of calling docker.PullImage itself, so the
// pull is admitted through jobs.Start like the direct scan already is.
type RegistryPullRequestedMsg struct{ ImageName string }

// RegistryPullStartingMsg signals that a pull has been admitted and is running.
type RegistryPullStartingMsg struct {
	ImageName string

	// Cancel stops the pull, and is what makes `K` on this row mean anything
	// (D7) — cutting one leaves nothing behind, Docker resuming a pull by
	// layer. It rides on the starting message for the same reason the scan's
	// does: the context is created inside the Cmd, and the registry stores it
	// in the same Update that marks the item running.
	Cancel context.CancelFunc
}

// RegistryTagDirectScanMsg requests a direct remote scan of a registry image tag (no pull).
type RegistryTagDirectScanMsg struct {
	ImageName string
}

// RegistryGroupDetectedMsg carries the result of a group detection for one registry.
// Members is nil when the registry is not a group or detection failed.
//
// Slug is what the cache and the table are keyed on; RegistryURL is what the
// browser still matches on. Two registries configured with the same URL collide
// there — the slug is the natural key, and step 6 is where the browser moves to
// it (D13's second half).
type RegistryGroupDetectedMsg struct {
	RegistryURL string
	Slug        string
	Members     []registrymgr.GroupMember
	Err         error
	// At is the instant the discovery ended: the disk and the model hold the same one.
	At time.Time
}

// RegistryGroupCacheLoadedMsg carries every cached group discovery, keyed by
// group slug.
type RegistryGroupCacheLoadedMsg struct {
	Entries map[string]cache.RegistryGroupEntry
	// Refusals is what each group's manager last refused, keyed by group slug.
	Refusals map[string]cache.RegistryGroupRefusal
}

// BrowserSelectionLoadedMsg carries the registries this context had left
// unchecked in the browser.
type BrowserSelectionLoadedMsg struct {
	Deselected map[string]bool
}

// Messages — Registries

// RegistryLoginCompleteMsg signals result of a docker login operation
type RegistryLoginCompleteMsg struct {
	RegistryURL string
	Err         error
}

// RegistryLogoutCompleteMsg signals result of a docker logout operation
type RegistryLogoutCompleteMsg struct {
	RegistryURL string
	Err         error
}

// RegistryLoginStatusMsg carries the login status for all configured registries
type RegistryLoginStatusMsg struct {
	Status   map[string]docker.LoginState // URL → where its credentials are
	AuthFile string                       // the engine's auth file
}

// Messages — Container launch

// LaunchOptionsCacheLoadedMsg contains cached launch options for an image.
// Entry is nil when no cached options exist for the image.
type LaunchOptionsCacheLoadedMsg struct {
	ImageName string
	Entry     *cache.LaunchOptionsEntry
}

// ClipboardCopyMsg signals the result of a clipboard copy operation
type ClipboardCopyMsg struct {
	Err error
}

// ImageExposedPortsMsg contains exposed ports fetched from an image
type ImageExposedPortsMsg struct {
	ImageName string
	Ports     []string
	Err       error
}

// ContainerLaunchCompleteMsg signals result of launching a container
type ContainerLaunchCompleteMsg struct {
	ContainerID string
	Err         error
}

// New creates a new OCI resources view
func New(cfg *config.Config) Model {
	it := datatable.New(datatable.Config[imageRow]{
		Columns:    imageColumns(cfg.Scan.Categories.Misconfig.Enabled),
		SortColumn: imageColumnName,
		// A pulling placeholder row carries no Image yet, so its ID is empty —
		// falling back to the name keeps two concurrent pulls from colliding
		// on the same key.
		Key: func(r imageRow) string {
			if r.Image.ID == "" {
				return "pull:" + r.RawName
			}
			return r.Image.ID
		},
		// The activity column shows a removal in flight; no other cell animates it.
		// None of the tokens starts on: no token means every image (OC-40).
		Tokens:     imageTokens(),
		TokenMatch: matchImageTokens,
	})

	nt := datatable.New(datatable.Config[docker.Network]{
		Columns:    networkColumns(),
		SortColumn: -1,
		Key:        func(n docker.Network) string { return n.ID },
	})
	nt.Blur()

	vt := datatable.New(datatable.Config[volumeRow]{
		Columns:    volumeColumns(),
		SortColumn: -1,
		// A volume has no ID: its name is its identity.
		Key: func(v volumeRow) string { return v.Name },
	})
	vt.Blur()

	rt := datatable.New(datatable.Config[registryRow]{
		Columns:    registryColumns(),
		SortColumn: -1,
		// The URL, because that is what docker keys a login on and what
		// RegistryLoginCompleteMsg carries back. Two entries declared on one
		// host therefore spin together — which is right: one `docker login`
		// really does change the answer for both. This is the one place D40's
		// rule does not apply, and it does not apply because the *operation* is
		// host-scoped, not because the identity is convenient.
		Key: func(r registryRow) string { return r.url },
	})
	rt.Blur()

	return Model{
		config:              cfg,
		activeTab:           tabImages,
		scanCache:           make(map[string]cache.ImageScanEntry),
		signatures:          make(map[string]trust.Result),
		sigAsked:            make(map[string]sigAsk),
		sigVerifying:        make(map[string]bool),
		imageTable:          it,
		networkTable:        nt,
		volumeTable:         vt,
		registryTable:       rt,
		registries:          cfg.Registry.Registries,
		registryLoginStatus: make(map[string]docker.LoginState),
		groupCache:          make(map[string]cache.RegistryGroupEntry),
		groupRefusals:       make(map[string]cache.RegistryGroupRefusal),
		refreshingGroups:    make(map[string]bool),
		browserDeselected:   make(map[string]bool),
		loading:             true,
		loadingNets:         true,
		loadingVols:         true,
	}
}
