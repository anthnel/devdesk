package containers

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/ui/updatecol"
)

// The logs pane used to live here — a viewState, a viewport, soft wrap, ANSI
// stripping, scroll keys, reload, follow, a timestamps toggle and an external
// pager. None of it was specific to containers except the last three, and those
// are properties of where the text came from rather than of the pane, so the
// whole thing moved into the document viewer and the three became a Source's
// optional capabilities (see sources.go). `l` and `i` now emit one message and
// this view goes back to being a table.

// Model represents the containers view state
type Model struct {
	config *config.Config
	// updates is what is known about each container's image and its registry
	// (§3.88). A pointer because the table's Update column reads it through a
	// closure built once in New; it is written from Update only (Rule 110).
	updates        *containerUpdates
	containerTable datatable.Model[docker.Container]
	loading        bool
	// unfocused is true while the terminal is blurred: the tick skips its read.
	unfocused bool
	// footer is the one line of transient state below the viewport (Rule 128).
	footer sharedcomponents.FooterMessage
	// markTipShown is true once Space has said that the pause is in K (OC-56): once per life of
	// the model, so a context switch, which builds the views again, may show it again.
	markTipShown bool
	// engineDown is the derived state of an engine that could not be asked at all
	// (binary absent, daemon down, socket refused; OC-24). It has no timer: status()
	// reads it on every frame, and the first list that succeeds ends it.
	engineDown sharedcomponents.EngineDown
	// scope is the image or volume whose containers the list is restricted to, set by a J
	// from the OCI Images or Volumes tab (OC-39, OC-43) and nil otherwise. The restriction
	// itself lives in the table (SetScope); this is what the footer names. Only Update
	// writes it (Rule 110).
	scope *resourceScope
	// scans is what the C, H and Scanned columns and `S` know of the images the containers run
	// (OC-46). A pointer for the reason `updates` is one: the columns read it through a closure
	// built once in New. Only Update writes it (Rule 110).
	scans *containerScans
	// nodes tells which containers are nodes of a local cluster, from the value of one label the
	// engine prints as a field of the list (OC-86). The zero value, which New gives, recognizes
	// nothing and asks the engine for nothing more. Set by WithClusterNodes before the view runs.
	nodes cluster.NodeRecognizer
	// labelsLost is true while the last list could not read the node label (the engine refused the
	// field and the list was read without it): it makes the journal say so once per change, not at
	// every refresh. Only Update writes it (Rule 110).
	labelsLost bool
	// scanTools is the router's detection of the scanners, which decides whether `S` is offered
	// (nil until it has answered: not knowing is not a no, Rule 130). jobs is the registry's
	// snapshot, which says whether the image of the row is being scanned already.
	scanTools    *scan.Report
	jobs         []jobs.Run
	confirmModal *sharedcomponents.ConfirmModal
	// choiceModal is K's actions for the state of the row, then Cancel. Separate from confirmModal
	// because the two answer different messages, and one field holding either
	// would make the handler guess which question was asked.
	choiceModal *sharedcomponents.ChoiceModal
	// pendingAction is the confirm modal's routing key, and only that.
	//
	// It used to be two fields in one: the routing key ("confirm-delete",
	// "confirm-prune") that handleConfirmYes reads, and a sentence for the user
	// ("Stopping web") that nothing ever rendered. Carrying both is why nobody
	// noticed the second had no reader — the field was plainly in use. What the
	// user is told now comes from the table's busy set.
	pendingAction string
	// pruning is the one action that belongs to no row: it acts on the whole
	// list, so marking every row would say something false. It gets a footer
	// line of its own instead.
	pruning bool
	// pruneTargets is the list `P` froze when it opened the confirmation: what the
	// user was shown is what is removed, whatever the table holds by the time they
	// answer (OC-22, DEVDESK-820).
	pruneTargets []docker.Container
	// deleteTarget is the container `D` froze when it opened its modal: the choice or the
	// confirmation acts on it, never on the row the cursor reached since (the list
	// reloads every 2 s and the cursor is an index; OC-25, DEVDESK-823). Nil when no
	// delete modal is open.
	deleteTarget *docker.Container
	// lifecycleTarget is the container `K` froze when it opened its modal, with the actions
	// the modal offered: the pick acts on that ID, never on the row the cursor reached since
	// (the list reloads every 2 s and the cursor is an index; DEVDESK-952). Nil when no `K`
	// modal is open.
	lifecycleTarget *frozenLifecycle
	// projectScope is what `K` froze when it opened the scope modal of a Compose project, or
	// the verb modal that follows it (OC-53). Nil when neither is open.
	projectScope *frozenProject
	// selection is what `K` or `D` froze when it opened its modal over the marked containers
	// (OC-55), or the confirmation that follows. Nil when neither is open.
	selection *frozenSelection
	// reading is the read of the full IDs of a project's members that the verb pick started, nil
	// when none runs (OC-53). Only Update writes it (Rule 110).
	reading *projectReading
	// shellDetecting is true from `T` until the container has said which shell
	// it has: the daemon is asked off the Update loop, and the footer shows the
	// wait (status). One detection at a time.
	shellDetecting bool
	// batch is the action on several containers that runs, nil when none does (OC-52). Only
	// Update writes it (Rule 110).
	batch *runningBatch
	// grouped is true while `g` has the list ordered by Compose project (OC-57). The order lives in
	// the table (SetOrder), the column sort under it is untouched. Only Update writes it (Rule 110).
	grouped       bool
	width, height int
}

// Messages

// RefreshTickMsg triggers periodic refresh
type RefreshTickMsg time.Time

// ContainersListMsg contains fetched containers
type ContainersListMsg struct {
	Containers []docker.Container
	// LabelsRead is false when the engine refused the label fields and the list was read without
	// them (docker.ContainerList): the containers then carry neither a project nor a node label.
	LabelsRead bool
	Err        error
}

// ContainerUpdatesCheckedMsg carries, for the listed containers, the digests of
// the images they run and what the registries said about those images (§3.88).
type ContainerUpdatesCheckedMsg struct {
	Digests map[string][]string
	Facts   map[string]imageupdate.Facts
}

// ContainerMetricsMsg contains fetched metrics
type ContainerMetricsMsg struct {
	Metrics map[string]docker.Container
	Err     error
}

// ContainerActionMsg signals result of a container action (stop, restart, remove).
//
// ID used to be the container's *name*: every command filled it from its `name`
// argument. Nothing caught it because the only reader was a log line, where a
// name reads perfectly well. It matters now — the busy marker is keyed on the
// ID, so a message carrying a name would never lift it and the row would spin
// for the life of the view.
type ContainerActionMsg struct {
	Action string
	ID     string
	Name   string
	Err    error
}

// ContainerPruneMsg carries the outcome of removing the frozen list: one result
// per container, in the order of the list.
type ContainerPruneMsg struct {
	Report docker.RemovalReport
}

// ContainerStopRemoveMsg carries the outcome of `Stop and delete` on one container: a
// one-item report (OC-25, DEVDESK-823). ID is the ID the modal froze when it opened: the short one (12 hex) the list (`ps`, without `--no-trunc`) holds, the same limit as OC-22's frozen lists (DEVDESK-949).
type ContainerStopRemoveMsg struct {
	ID     string
	Name   string
	Report docker.RemovalReport
}

// PagerExitMsg signals return from a pager (less) or shell process
type PagerExitMsg struct {
	Err error
}

// ShellDetectedMsg is the answer to the shell detection `T` starts: the shell
// the container has, "/bin/bash" or "/bin/sh".
//
// Err is set when the detection refused the container ID; no shell is started.
//
// Abandoned is set by the router when the user left the view while the daemon was
// answering: the pending state ends and no shell is started.
type ShellDetectedMsg struct {
	ID        string
	Shell     string
	Err       error
	Abandoned bool
}

// ShellWindowOpenedMsg signals the result of launching a shell in a new terminal window
type ShellWindowOpenedMsg struct {
	Err error
}

// markTip is what the first Space says: a user who pressed it to pause learns where the pause
// went (OC-56). Proposed wording.
const markTip = "Space marks rows — pause is in K"

// columnIndicator indexes containerColumns. Only the ones something else refers
// to are named; the sort cycle walks them by position.
const (
	columnIndicator = iota
	// columnMark is the Space mark (OC-56), right after the activity column, which stays the
	// first one (Rule 125).
	columnMark
	columnName
	columnImage
)

// columnHealth is the Health column, right after Image and before Update (OC-35), and
// columnProject the Project column right after it (OC-51).
const (
	columnHealth  = columnImage + 1
	columnProject = columnImage + 2
)

// The last two, named for the same reason as the first three: something else
// refers to them. Counting from columnImage at each site is what broke the day
// Ports and Created traded places — the six metric columns sit between, so the
// offsets are right up until the order changes and then wrong in silence.
// TestTheNamedColumnsAreWhereTheirNamesSay is what keeps these honest.
//
// The three scan columns (C, H, Scanned; OC-46) sit between the I/O counters and Ports.
const (
	columnPorts   = columnImage + 15
	columnCreated = columnImage + 16
)

// The state glyph column carries no title — the icons say what they are — and
// it must not sort: `datatable` reserves two cells beyond MinWidth for any
// column with a comparator, to hold its arrow, which is expensive for a glyph.
//
// Its width is datatable.IconColumnWidth, like the workspaces and inventory
// glyph columns. It declared 3 of its own, which put one more cell between the
// glyph and the name here than in the other two tables — a gap nothing chose,
// visible only when the three screens are compared.

// containerColumns describes the containers table.
//
// The state has a column of its own (§3.22). It used to be an icon prefixed to
// the Image cell, which is why that column had to search `Image + State` to
// compensate for the icon not being where it belonged; the search still matches
// both, because a container is looked for by either.
//
// That column is also where a running action shows its blinking dot. The two
// share the activity column deliberately: a row answers "what is this" and
// "what is happening to it" in the same place, and `datatable` owns the
// precedence — busy wins.
//
// status says whether a newer image exists for a container (§3.88); nil says
// nothing, for the tests that only look at the layout. scanOf is the cached scan of the
// image a container runs (OC-46); nil says the image was never scanned.
func containerColumns(status func(docker.Container) imageupdate.Status, scanOf scanLookup) []datatable.Column[docker.Container] {
	if status == nil {
		status = func(docker.Container) imageupdate.Status { return imageupdate.Status{} }
	}
	// Metrics only mean anything while the container runs: docker reports the
	// last values it saw for the rest, which is why they read "-" rather than a
	// number that stopped being true when the container did.
	running := func(c docker.Container) bool { return c.State == "running" }
	transfer := func(io func(docker.Container) string, bytes func(docker.Container) int64) func(docker.Container) string {
		return func(c docker.Container) string {
			if !running(c) || io(c) == "" {
				return "-"
			}
			return formatNetBytes(bytes(c))
		}
	}
	netIO := func(c docker.Container) string { return c.NetIO }
	blockIO := func(c docker.Container) string { return c.BlockIO }
	byInt64 := func(get func(docker.Container) int64) func(a, b docker.Container) bool {
		return func(a, b docker.Container) bool { return get(a) < get(b) }
	}

	head := []datatable.Column[docker.Container]{
		datatable.IndicatorColumn(observedState, restIcon, restStyle),
		datatable.MarkColumn[docker.Container](),
		{
			Title: "Name", Sizing: datatable.SizingContent, MinWidth: 14, Flex: 2,
			Cell:   func(c docker.Container) string { return c.Name },
			Less:   func(a, b docker.Container) bool { return strings.ToLower(a.Name) < strings.ToLower(b.Name) },
			Search: func(c docker.Container) string { return c.Name },
		},
		{
			// No Flex, like Ports: the column is as wide as its longest image
			// (capped at MaxWidth), and a short "registry:2" no longer sits in
			// sixty cells of surplus. The floor is what a truncated reference
			// keeps on a narrow terminal — the tail, since TruncateHead cuts
			// the registry and keeps the name and tag.
			Title: "Image", Sizing: datatable.SizingContent,
			MinWidth: 16, MaxWidth: 44, TruncateHead: true,
			Cell:   func(c docker.Container) string { return c.Image },
			Less:   func(a, b docker.Container) bool { return strings.ToLower(a.Image) < strings.ToLower(b.Image) },
			Search: func(c docker.Container) string { return c.Image + " " + c.State },
		},
		{
			// Optional and last of the optional columns to go, since what a
			// container is doing now matters more than the age of its image, and
			// the footer of the selected row says the same thing in words (OC-35).
			// No Less: a sortable column costs two cells for the arrow, and the
			// `u` filter is how a user brings the unhealthy ones together.
			Title: "Health", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 11,
			Cell:  healthCell,
			Style: healthStyle,
		},
		composeProjectColumn(),
		// Optional: on a narrow terminal, what a container is doing now matters
		// more than whether its image has aged.
		updatecol.Column(true, status),
		{
			Title: "CPU", Sizing: datatable.SizingFixed, MinWidth: 8,
			Cell: func(c docker.Container) string {
				if !running(c) {
					return "-"
				}
				return fmt.Sprintf("%.1f%%", c.CPUPercent)
			},
			Less: func(a, b docker.Container) bool { return a.CPUPercent < b.CPUPercent },
		},
		gaugeColumn("1 core", func(c docker.Container) float64 { return c.CPUPercent }),
		{
			Title: "Mem", Sizing: datatable.SizingFixed, MinWidth: 12,
			Cell: func(c docker.Container) string {
				if !running(c) {
					return "-"
				}
				return formatMemUsage(c.MemUsage)
			},
			Less: func(a, b docker.Container) bool { return a.MemPercent < b.MemPercent },
		},
		gaugeColumn("Limit", func(c docker.Container) float64 { return c.MemPercent }),
		{
			Title: "Net RX", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 9,
			Cell: transfer(netIO, func(c docker.Container) int64 { return c.NetRX }),
			Less: byInt64(func(c docker.Container) int64 { return c.NetRX }),
		},
		{
			Title: "Net TX", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 9,
			Cell: transfer(netIO, func(c docker.Container) int64 { return c.NetTX }),
			Less: byInt64(func(c docker.Container) int64 { return c.NetTX }),
		},
		{
			Title: "Block RX", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 10,
			Cell: transfer(blockIO, func(c docker.Container) int64 { return c.BlockRX }),
			Less: byInt64(func(c docker.Container) int64 { return c.BlockRX }),
		},
		{
			Title: "Block TX", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 10,
			Cell: transfer(blockIO, func(c docker.Container) int64 { return c.BlockTX }),
			Less: byInt64(func(c docker.Container) int64 { return c.BlockTX }),
		},
	}
	// C, H and Scanned (OC-46) sit after Health and before Ports: the table drops the rightmost
	// optional column first, so they go before Health does.
	tail := []datatable.Column[docker.Container]{
		{
			// No Flex, and a floor of one entry: the column is as wide as its
			// widest cell and no wider. A Flex share gave a lone "󰛳 5000" forty
			// empty cells on a wide terminal, which read as a column that did
			// not follow its content — the surplus belongs to Name and Image,
			// whose values actually run long.
			Title: "Ports", Sizing: datatable.SizingContent, MinWidth: portsMinWidth,
			Cell: portsCell,
			// Search matches what is on screen, icons and all. Keeping the raw
			// docker string here instead is the tempting version and the wrong
			// one: a filter would then find a row the user cannot see matching,
			// which is Rule 122's hazard one layer up.
			Search: portsCell,
		},
		{
			Title: "Created", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 12,
			Cell: func(c docker.Container) string { return relativeTime(c.CreatedAt) },
			// CreatedAt is compared as the string docker printed, so a value
			// that will not parse sorts after every timestamp rather than
			// silently becoming the zero time and leading the list.
			Less: func(a, b docker.Container) bool { return a.CreatedAt < b.CreatedAt },
		},
	}
	return slices.Concat(head, scanColumns(scanOf), tail)
}

// composeProjectColumn is the Project column (OC-51): the Compose project of a container, the value of
// its label com.docker.compose.project, empty (not "-") for a container without one. It sits right
// after Health, so the table drops it after Update and before Health. The value is the container's
// own text, so it goes through Printable, in the cell and in the search text alike, and no filter
// finds a row by text the user cannot see.
func composeProjectColumn() datatable.Column[docker.Container] {
	cell := func(c docker.Container) string { return sharedcomponents.Printable(c.Project) }
	return datatable.Column[docker.Container]{
		Title: "Project", Sizing: datatable.SizingContent, Optional: true,
		MinWidth: 10, MaxWidth: 24,
		Cell: cell,
		Less: func(a, b docker.Container) bool {
			return strings.ToLower(cell(a)) < strings.ToLower(cell(b))
		},
		Search: cell,
	}
}

// healthCell is the text of the Health column: the status icon (Rule 121) and
// the word, so the state never depends on the colour. A container whose Facts
// state no healthcheck reads "-". Only Facts are read, never the engine's text.
func healthCell(c docker.Container) string {
	switch c.Facts.Health {
	case docker.HealthHealthy:
		return theme.IconOK + " " + c.Facts.Health.String()
	case docker.HealthStarting:
		return theme.IconWarning + " " + c.Facts.Health.String()
	case docker.HealthUnhealthy:
		return theme.IconError + " " + c.Facts.Health.String()
	}
	return "-"
}

// healthStyle colours healthCell. The nominal state keeps the text colour, so
// that colour is left for what deserves to be spotted (Rule 122).
func healthStyle(c docker.Container) lipgloss.Style {
	switch c.Facts.Health {
	case docker.HealthStarting:
		return theme.StatusWarningStyle
	case docker.HealthUnhealthy:
		return theme.StatusErrorStyle
	case docker.HealthHealthy:
		return lipgloss.NewStyle()
	}
	return theme.DimStyle
}

// gauge is what the two bar columns share: everything except which percentage
// they read and what its full scale is called.
//
// Both are Optional *and* DropFirst. Optional because a bar is never the only
// carrier of what it shows — the number it sits beside survives it, and
// survives the selected row too, where neither Style nor TailStyle is
// consulted at all (Rule 122). DropFirst because a gauge sits where the number
// it illustrates is, in the middle of the table: left to position alone it
// would outlive the I/O counters to its right, which is the opposite of what a
// decoration deserves (§3.71).
//
// Cut and TailStyle split the cell into its two tones — the fill by load,
// the track fixed — which is what lets the empty portion of an idle
// container's bar stay the same colour as a busy one's, rather than
// inheriting whatever the fill's own colour happens to be that row.
//
// Every cell is the same glyph (theme.Gauge), so on the selected row — where
// neither colour is consulted, see above — the bar renders as one uniform
// block and says nothing on its own. The number beside it is what survives
// there; that trade is why the number is never dropped even at the narrowest
// width the table allows.
//
// It carries no Less and no Search. A comparator would duplicate the sort the
// number column already offers, and cost two more cells to fit its arrow; a
// bar is not text anyone can type.
func gaugeColumn(scale string, pct func(docker.Container) float64) datatable.Column[docker.Container] {
	return datatable.Column[docker.Container]{
		Title: scale, Sizing: datatable.SizingFixed, MinWidth: theme.GaugeWidth,
		Optional: true, DropFirst: true,
		Cell: func(c docker.Container) string {
			if c.State != "running" {
				return "-"
			}
			return theme.Gauge(pct(c), theme.GaugeWidth)
		},
		Style: func(c docker.Container) lipgloss.Style {
			if c.State != "running" {
				// A placeholder is dim, like every other "-" in this table.
				return theme.DimStyle
			}
			return theme.LoadTextStyle(pct(c))
		},
		Cut: func(c docker.Container) int {
			if c.State != "running" {
				// The whole "-" belongs to TailStyle: 0 fill cells.
				return 0
			}
			return theme.GaugeFillWidth(pct(c), theme.GaugeWidth)
		},
		TailStyle: func(c docker.Container) lipgloss.Style {
			if c.State != "running" {
				return theme.DimStyle
			}
			return theme.GaugeTrackStyle()
		},
	}
}

// containerSelectedStyles paints the selected row as an error when the
// container failed: exited with a non-zero (or unknown) code, or dead. A clean
// exit keeps the normal selection.
func containerSelectedStyles(c docker.Container) table.Styles {
	if observedState(c) == indicator.Failed {
		return theme.TableStylesForState("error")
	}
	return theme.TableStylesForState("normal")
}

// The state filter tokens (Rule 136). They replace `a`, a two-position switch
// — running only, or everything — whose one piece of feedback was a word in the
// header, which is precisely where Rule 136 says a filter does not go. The
// ports tab already had the mechanism; this is the same one.
//
// There are four rather than one per docker state because the mapping has to be
// total: a state named by no token would be a container hidden with nothing on
// screen saying which filter hid it. They are exactly the four groups
// observedState already separates, so the bar and the activity column say the
// same thing.
const (
	filterTokenRunning   = "running"
	filterTokenPaused    = "paused"
	filterTokenStopped   = "stopped"
	filterTokenTransient = "transient"
	// filterTokenUnhealthy is not a state: it picks the running containers whose
	// healthcheck says unhealthy (OC-35). It is cumulative with the four above like
	// them (OR), which is why it is a token and not a second filter.
	filterTokenUnhealthy = "unhealthy"
)

// stateTokens is the declaration order, which is the order the bar shows them
// in and the order `z` walks to clear them.
var stateTokens = []string{
	filterTokenRunning, filterTokenPaused, filterTokenStopped, filterTokenTransient,
}

// filterTokens is every token the bar shows, in its order: the four states, then
// unhealthy. `z` walks it to turn them all off.
var filterTokens = append(slices.Clone(stateTokens), filterTokenUnhealthy)

// defaultStateToken is what an empty selection shows.
//
// It is the view's resting state rather than a token that starts lit: a lit
// token keeps the filter bar on screen from the first frame, and the bar is not
// the point — the running containers are. So the view opens with no token, the
// bar hidden, and this is the set. `z` returns here, which is why arriving and
// pressing `z` now land on the same screen instead of two different ones.
//
// The cost, stated rather than discovered: the opening scope is not written
// anywhere on screen. It is the one thing the old `a` got wrong, and it is kept
// on purpose — the difference is that the moment the user has an opinion, the
// bar appears and names every state it is showing, which `a` never did.
const defaultStateToken = filterTokenRunning

// stateToken names the token a docker state belongs to.
//
// The default branch is what makes it total: `exited` and `dead` land there
// today, and so does anything docker starts reporting tomorrow — a state the
// application does not recognise still belongs to a container that is not
// running, which is a row the user can reach rather than one that has vanished.
func stateToken(state string) string {
	switch state {
	case "running":
		return filterTokenRunning
	case "paused":
		return filterTokenPaused
	case "created", "restarting", "removing":
		return filterTokenTransient
	default: // exited, dead, and whatever comes next
		return filterTokenStopped
	}
}

// matchContainerTokens applies the state filter: OR between the tokens that are
// on, and defaultStateToken when none of them is.
//
// The empty selection is the view's default rather than "everything", which is
// where this parts company with the ports tab: there, nothing on means no
// opinion and shows every socket. Here the resting state is an opinion — the
// running containers — and it has to be, because it is what keeps the bar
// hidden on arrival. "Everything" is therefore the four tokens together, which
// is what it literally is; there is no `all` token, because that would be a
// fifth state to select alongside four real ones.
func matchContainerTokens(c docker.Container, active map[string]bool) bool {
	// A container is unhealthy only while it runs: the engine's leftover text on
	// a stopped one is not read, and ParseHealth already drops it.
	if active[filterTokenUnhealthy] && c.State == "running" && c.Facts.Health == docker.HealthUnhealthy {
		return true
	}
	token := stateToken(c.State)
	anyOn := active[filterTokenUnhealthy]
	for _, label := range stateTokens {
		if !active[label] {
			continue
		}
		anyOn = true
		if token == label {
			return true
		}
	}
	if anyOn {
		return false
	}
	return token == defaultStateToken
}

// New creates a new containers view
func New(cfg *config.Config) Model {
	updates := &containerUpdates{}
	scans := &containerScans{}
	return Model{
		config:  cfg,
		updates: updates,
		scans:   scans,
		containerTable: datatable.New(datatable.Config[docker.Container]{
			Columns: containerColumns(updates.status, scans.of),
			// Explicit rather than left at the zero value, which would open the
			// list Z→A and disagree with the status view (D9).
			SortColumn:     columnName,
			SelectedStyles: containerSelectedStyles,
			// None of them starts on: the bar is hidden on arrival, and
			// matchContainerTokens reads the empty selection as
			// defaultStateToken. See the note there.
			Tokens: []sharedcomponents.FilterToken{
				{Label: filterTokenRunning},
				{Label: filterTokenPaused},
				{Label: filterTokenStopped},
				{Label: filterTokenTransient},
				{Label: filterTokenUnhealthy},
			},
			TokenMatch: matchContainerTokens,
			// The ID rather than the name: an action is issued against the ID,
			// and two containers can carry the same name across a recreate.
			Key: func(c docker.Container) string { return c.ID },
			// Space marks the row (OC-56); the pause is a button of K.
			Marking: true,
		}),
		loading: true,
	}
}
