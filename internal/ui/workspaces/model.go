package workspaces

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/credentials"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/fuzzy"
)

// ViewMode represents the current mode of the view
type ViewMode int

const (
	ModeNormal ViewMode = iota
	ModeAdding
	ModeConfirmingDelete
	ModeRenaming
	ModeSelecting         // Selecting a directory for another view (e.g., security)
	ModeConfirmingScanAll // A asked to scan everything; the modal carries the purge option
	ModeFuzzyFinding      // g asked to jump to a directory anywhere under the workspaces root
)

// Model represents the Workspaces view's model
type Model struct {
	config *config.Config
	width  int
	height int

	table datatable.Model[workspaceRow]
	error string

	// Navigation state (drill-down like explorer)
	currentPath string // Empty = root (workspaces list), otherwise = current directory path
	// listingPath is the directory the rows currently in the table were read
	// from. It equals currentPath exactly when the table shows where the view
	// says it is; between a navigation and the load landing, it does not — and
	// that difference is the one thing that says "these rows are not this
	// directory's".
	listingPath     string
	navigationStack []string // Stack of parent paths for breadcrumb tabs
	cursorStack     []int    // Cursor positions per level for restoration on navigate-up
	pendingCursor   int      // Cursor to restore after async loadEntries (-1 = none)
	// pendingSelectPath is jumpToPath's counterpart to pendingCursor: a
	// fuzzy-find jump knows the target's absolute path but not its index in
	// the not-yet-loaded listing, so EntriesLoadedMsg resolves it by path
	// instead of by position once the load lands.
	pendingSelectPath string

	// Tab navigation
	activeTabIndex int

	// Mode and components
	mode         ViewMode
	input        *WorkspaceInput
	confirmModal *sharedcomponents.ConfirmModal
	// scanAllModal carries A's purge checkbox. Separate from confirmModal
	// because the two answer different messages, and one field holding either
	// would make the handler guess which question was asked.
	scanAllModal *sharedcomponents.OptionConfirmModal
	// pendingEntry is what the open modal or rename form is about. It holds the
	// entry rather than its row index: the index meant nothing once the list it
	// indexed stopped being the list on screen (D24).
	pendingEntry *Entry
	// fuzzyFinder is the "g" prompt while ModeFuzzyFinding is active.
	fuzzyFinder *fuzzy.Finder

	// Scan cache: keyed by absolute repo path
	scanCache map[string]cache.WorkspaceScanEntry

	// listings keeps the rows already read, by absolute directory, for the life
	// of the view (listings.go): going back to a directory shows them at once
	// instead of reading every repository in it again. nil until the first read.
	listings map[string][]Entry

	// pendingRequests holds what an agent asked for before this view had read
	// the directory (§3.61). Building a view is not filling it, and a request
	// served against an empty model would refuse with a sentence about the disk
	// that is not true of it.
	pendingRequests []tea.Msg

	// jobs is the router's snapshot of everything running anywhere. It replaced
	// three maps of paths, a spinner.Model, a hand-stamped frame index and the
	// syncRun that counted a batch alongside them.
	//
	// The three maps knew only what this view had started, which is why a scan
	// launched on the same repository from `:sec` slipped past busy(). See
	// jobs.go.
	jobs []jobs.Run

	// failures is a copy of the registry's remembered failures, replaced (never
	// merged) by handleJobsChanged, and contextName the context this view was
	// built for: together they let a row read its own activity (activity.go).
	failures    []jobs.Failure
	contextName string

	// syncUnreadable counts the directories the walk behind the current sync
	// could not read. It is not a sync outcome — a repository under one of them
	// was never a target — so it has no item in the run, and it is remembered
	// here until the summary is written.
	syncUnreadable int

	// syncMovedTags counts the tags the current sync moved to follow a remote
	// that rewrote them, and syncFirstMovedTag names one as "repo: tag". Like
	// syncUnreadable, it is not an outcome — a repository that moved a tag can
	// be up to date, updated or skipped — so it waits here for the summary.
	syncMovedTags     int
	syncFirstMovedTag string

	// syncTokenWithheld counts the repositories of the current sync that were fetched without
	// the forge token although one was given. Not an outcome either: the summary says it.
	syncTokenWithheld int
	// syncGitRefusal is the sentence of the first repository of the current sync that the
	// executor refused because of the git itself (older than the minimum, or its version
	// unreadable), set in Update and reset when the sync is summarized or started: every
	// repository would say the same thing, so the summary says it once.
	syncGitRefusal string

	// secrets is the context's secret store, the one the router resolved. A
	// sync fetches, and a fetch against the configured GitLab needs the token —
	// with the credential helper shut out, it is the only way in (§3.16).
	secrets credentials.Storage

	// footer is the one line of transient state below the viewport (Rule 128).
	footer sharedcomponents.FooterMessage

	// selectionMessage is displayed in the footer when in ModeSelecting
	selectionMessage string

	// deps is where the scanners resolve from on this machine, or nil while
	// nobody has looked yet. A pointer because "not yet known" and "neither
	// scanner is installed" are different answers, and a zero Report
	// says the second — the *bool of Result.SecretVerdict, one screen over.
	//
	// It is read by actions() to decide whether S and A apply at all, and it is
	// filled by a Cmd: scan.Detect runs exec.LookPath, a --version
	// and a docker images -q, none of which may happen in New or View
	// (Rule 110).
	deps *scan.Report
}

// Entry represents a file system entry with enriched metadata
type Entry struct {
	Name    string
	Path    string
	ModTime time.Time
	IsDir   bool

	// Git metadata (populated only for git repos)
	IsGitRepo    bool
	SubRepoPaths []string // git repos nested within this directory (if !IsGitRepo)
	// SubRepoSkipped counts the directories the walk could not read or resolve.
	// Without it the footer could say how many repositories were about to be
	// scanned and nothing at all about how many it had failed to look for,
	// which is what made D59 silent rather than merely annoying.
	SubRepoSkipped int
	GitBranch      string
	GitRemote      string // remote path without server URL (e.g. "group/project")
	GitRemoteURL   string // full remote URL normalized for browser opening
	GitModified    int
	GitUntracked   int
	GitUnpushed    int
	GitUnpulled    int
	// GitNoUpstream is set when the branch tracks nothing, so the two counts
	// above are zero because there is nothing to count against. Negative on
	// purpose: an Entry that was never asked reads as "no opinion".
	GitNoUpstream bool
	GitLastTags   []string // every tag on the nearest tagged commit; the column shows one; nil if none
}

// New creates a new instance of the workspaces model.
//
// secrets may be nil for a view that will never sync — the borrowed selection
// mode is the one such case — and a nil store simply means no token is offered.
func New(cfg *config.Config, secrets credentials.Storage, contextName string) Model {
	return Model{
		config:      cfg,
		secrets:     secrets,
		contextName: contextName,
		table: datatable.New(datatable.Config[workspaceRow]{
			Columns:    workspaceColumns(cfg.Scan.Categories.CI.Enabled, cfg.Scan.Categories.Misconfig.Enabled),
			SortColumn: -1, // the order the directory listing gave
		}),
		mode:          ModeNormal,
		pendingCursor: -1,
		scanCache:     make(map[string]cache.WorkspaceScanEntry),
	}
}

// NewForSelection creates a workspaces view in selection mode for picking a
// directory. It is lent to another view to answer one question and never syncs,
// so it carries no secret store.
func NewForSelection(cfg *config.Config, contextName, message string) Model {
	m := New(cfg, nil, contextName)
	m.mode = ModeSelecting
	m.selectionMessage = message
	return m
}

// ActivityTables returns the read-only face of the view's table, keyed by the
// name the activity-column guard (internal/app) knows it by. Tests only.
func (m Model) ActivityTables() map[string]datatable.ActivityTable {
	return map[string]datatable.ActivityTable{"ws": &m.table}
}
