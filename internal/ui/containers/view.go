package containers

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"

	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// InEditMode returns true when a modal or the filter is active
func (m Model) InEditMode() bool {
	return m.anyModal() != nil || m.containerTable.InEditMode()
}

// anyModal is the one place that answers "is a modal open, and which".
//
// It exists because the alternative failed: K's choice modal was added to the
// key chain and to Update, and left out of View, InEditMode and GetShortcuts.
// Nothing said so — the modal opened, took the keyboard from priority 1, and
// rendered nothing, so the whole view went dead on one keystroke. Resolving it
// once means a new modal cannot be half-wired.
func (m Model) anyModal() interface{ View() string } {
	switch {
	case m.confirmModal != nil:
		return m.confirmModal
	case m.choiceModal != nil:
		return m.choiceModal
	}
	return nil
}

// GetFooterHeight returns the footer height for this view (Rule 124).
func (m Model) GetFooterHeight() int {
	// filter bar (when visible) + empty line + info line
	return 2 + m.containerTable.FilterBar().ExtraHeight()
}

// RenderFooter returns the footer content rendered below the viewport (Rule 124).
func (m Model) RenderFooter(width int) string {
	var parts []string
	if bar := m.containerTable.FilterBar(); bar.IsVisible() {
		parts = append(parts, bar.View())
	}
	parts = append(parts, theme.EmptyLineBg(width), m.footer.View(width, m.status()))
	return strings.Join(parts, "\n")
}

// status is what the view derives on every frame: the load, else an engine that
// cannot be asked (OC-24), else the selected
// row's state in words followed by the progress of what is running. Neither has
// a timer, and both are displaced by a message.
func (m Model) status() sharedcomponents.Status {
	// The load of an empty table stays first: a ctrl+r answers with the dot, then
	// the engine state comes back with the list that failed again (OC-24). The
	// table is empty while the engine is down, so the load is never hidden.
	if m.loading && len(m.containerTable.Items()) == 0 {
		return sharedcomponents.Status{Text: "Loading containers...", Activity: true}
	}
	if st, running := m.batchProgress(); running {
		return st
	}
	if st, reading := m.readingStatus(); reading {
		return st
	}
	if m.engineDown.Active() {
		return m.engineDown.Status()
	}
	text := m.progressLine()
	if text == "" {
		text = m.hiddenSelectionLine() // a marked row a filter hides (OC-55)
	}
	if text == "" {
		text = m.scopeLine()
	}
	if text == "" {
		text = m.nodeLine()
	}
	if text == "" {
		text = m.projectLine()
	}
	return sharedcomponents.Status{Detail: m.selectedDetail(), Text: text, Activity: m.shellDetecting}
}

// progressLine names what is running, in words. It is rendered from the current
// state rather than assigned to a footer message, because a footer message
// expires after three seconds (Rule 128) and a `docker stop` outlives that by
// seven.
//
// A single action on the selected row is already the footer's detail, so it is
// not repeated here.
func (m Model) progressLine() string {
	if m.pruning {
		return "Pruning containers…"
	}
	if m.shellDetecting {
		return "Opening shell…"
	}
	labels := m.containerTable.BusyLabels()
	switch len(labels) {
	case 0:
		return ""
	case 1:
		if c := m.getSelectedContainer(); c != nil && m.containerTable.IsBusy(c.ID) {
			return ""
		}
		return labels[0] + "…"
	default:
		// Naming them all would run past the line on a wide selection; the count
		// is what the user is waiting on anyway.
		return fmt.Sprintf("%d actions running…", len(labels))
	}
}

// GetTitle returns the view title
func (m Model) GetTitle() string {
	return theme.IconContainer + " Containers"
}

// GetIcon returns the view icon
func (m Model) GetIcon() string {
	return ""
}

// GetHeaderInfo returns the key-value info for the header.
//
// The count, and nothing about the filter. It used to read "4 (Active)", which
// put the scope in the one place Rule 136 keeps clear of filters — and said it
// twice over once the search bar existed, in two different vocabularies. The
// filter bar carries it now, tokens and all.
func (m Model) GetHeaderInfo(_ string) []shortcut.HeaderInfo {
	total := len(m.containerTable.Visible())
	info := []shortcut.HeaderInfo{
		{Key: "Containers", Value: fmt.Sprintf("%d", total), Style: theme.HeaderValueStyle},
	}
	// The selection counts the marked containers a filter hides: a mark follows the ID (OC-56).
	if n := m.containerTable.MarkCount(); n > 0 {
		info = append(info, shortcut.HeaderInfo{Key: "Selection", Value: fmt.Sprintf("%d selected", n), Style: theme.HeaderValueStyle})
	}
	// The grouping shows even when the selected row has no project line to carry it (OC-57).
	if m.grouped {
		info = append(info, shortcut.HeaderInfo{Key: "Group", Value: "project", Style: theme.HeaderValueStyle})
	}
	return info
}

// GetShortcuts returns the keyboard shortcuts for the header
func (m Model) GetShortcuts() shortcut.Shortcuts {
	if m.choiceModal != nil {
		return []shortcut.Shortcut{
			{Key: "←→", Description: "Choose"},
			{Key: "enter", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	if m.confirmModal != nil && m.pendingAction == pendingKill {
		// y does not answer Yes to a kill: the only way to Yes is to move to it, then enter.
		return []shortcut.Shortcut{
			{Key: "←→", Description: "Choose"},
			{Key: "enter", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	if m.confirmModal != nil {
		return []shortcut.Shortcut{
			{Key: "y/n", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	shortcuts := []shortcut.Shortcut{
		{Key: keymap.Kill, Description: "Start or stop", Disabled: !m.lifecycle().Enabled()},
		{Key: keymap.Space, Description: "Mark", Disabled: !m.needsRow().Enabled()},
		{Key: keymap.Prune, Description: "Prune"},
		{Key: keymap.Delete, Description: "Delete", Disabled: !m.deletion().Enabled()},
		{Key: keymap.Terminal, Description: "Shell", Disabled: !m.shell().Enabled()},
		{Key: keymap.Logs, Description: "Logs", Disabled: !m.needsRow().Enabled()},
		{Key: keymap.Jump, Description: "Go to image", Disabled: !m.needsRow().Enabled()},
		{Key: keymap.Scan, Description: "Scan image", Disabled: !m.imageScan().Enabled()},
		{Key: "enter", Description: "Inspect", Disabled: !m.needsRow().Enabled()},
		{Key: "r", Description: "Toggle running"},
		{Key: "p", Description: "Toggle paused"},
		{Key: "s", Description: "Toggle stopped"},
		{Key: "t", Description: "Toggle transient"},
		{Key: "u", Description: "Toggle unhealthy"},
		{Key: "z", Description: "Reset filters"},
		{Key: "g", Description: "Group by project"},
		{Key: ".", Description: "Sort"},
		{Key: "ctrl+r", Description: "Refresh"},
		{Key: "/", Description: "Filter"},
		{Key: "?", Description: "Help"},
	}
	// esc has one entry: it cancels an action on several containers while one runs or is being
	// read, and otherwise clears the selection when there is one (Rule 130).
	if esc, ok := m.escShortcut(); ok {
		shortcuts = slices.Insert(shortcuts, 2, esc)
	}
	return shortcuts
}

// View is the Bubble Tea v2 face of Render: the content only. The terminal
// state (alternate screen, colours) belongs to whoever owns the program.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders the view
func (m Model) Render() string {
	// Priority 1: whichever modal is open (centered)
	if modal := m.anyModal(); modal != nil {
		return lipgloss.Place(
			m.width, m.height,
			lipgloss.Center, lipgloss.Center,
			modal.View(),
			lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)),
		)
	}

	// Priority 2: normal view
	return m.renderNormalView()
}

// renderNormalView renders the main container list view.
//
// The load says so in the footer, with the shared activity dot (only when no
// row is on screen), and the table stays on screen: a body that swapped itself for a loader lost its header and its
// columns for the length of every ctrl+r, then got them back — a jump in the
// layout on every refresh. An empty table — the engine has none, or the state
// tokens hide them all — stays a table too (Rule 139): its header and no rows,
// with the count in GetHeaderInfo's "Containers" field.
func (m Model) renderNormalView() string {
	return m.containerTable.View()
}

// GetHelpContent returns help content for the containers view (Rule 114)
func (m Model) GetHelpContent() help.Content {
	// The engine's name is interpolated rather than written out: this view
	// drives whichever one app.container_engine resolved to, and help naming
	// the other is help about a machine the user is not looking at (§3.67).
	eng := engine.Current().Name
	engTitle := theme.ContainerEngineLabel(eng)

	return help.Content{
		Title:       engTitle + " Containers",
		Description: "This view lists and manages " + engTitle + " containers. It displays real-time metrics (CPU, Memory, Network RX/TX) and supports filtering, sorting, lifecycle actions, and interactive shell access.",
		KeyBindings: []help.KeyBinding{
			{Key: keymap.Kill, Description: "Ask what to do with the selected container: Stop, Restart, Pause or Kill (SIGKILL) when it runs (Kill asks for a second confirmation, No by default, because the process gets no time to stop cleanly); Start (and Restart once exited) when it is exited or created; Resume (and Stop on Docker) when it is paused. A dead, restarting or removing container has no action: the footer says why. When the engine has answered, the footer says what was done (Stopped 'name', Started, Restarted, Resumed, Paused, Killed). On a container of a Compose project that shares its project with at least one other container, a first modal asks `This container` (the actions above) or `All N containers of 'project'` (every container of the project in the list, in every state, whatever the filters hide), and All then asks Stop, Restart or Start for the whole project, Cancel by default; Pause, Resume and Kill stay per container. With a selection (containers marked with Space) K acts on the marked containers instead, whatever the row under the cursor and the filters: a modal offers the verbs that apply to at least one of them (never Kill), then a confirmation lists the containers the verb applies to, counts the others (`2 skipped (not running)`, `busy` when an action already runs on one) and says how many selected rows a filter hides. The selection is cleared when the action starts; Cancel and esc keep it. Greyed, with the reason in the footer, when no verb applies to the selection or when the selection cannot be read (the engine is away). K still acts on a node of a local cluster: its confirmations say that the container is a node and of which cluster"},
			{Key: "Space", Description: "Mark or unmark the selected container, in any state: a ✓ shows in the column after the activity dot and the header says how many are selected. A mark follows the container through a refresh, a sort and the filters, and it starts nothing: what can be done to a container is in K, and the first Space says so. Greyed, with `" + reasonNoContainer + "`, when no container is selected"},
			{Key: "esc", Description: "Clear the selection (every mark, the ones a filter hides included) when there is one; first it closes the search that holds the keyboard. While an action on several containers is being read or runs it cancels that action instead and the selection stays. With no selection it does what it did before"},
			{Key: keymap.Prune, Description: "Prune: remove the stopped containers shown in the confirmation, one by one, never forced; the footer says what went (`Removed 3 containers`), or `Nothing to prune`. It always acts on the stopped containers of the whole list: the selection has no effect on it. The stopped nodes of a local cluster are kept, and the confirmation and the footer say how many"},
			{Key: keymap.Delete, Description: "Delete the selected container (with confirmation); a running container is offered 'Stop and delete', which stops it then removes it, never forced; the footer then says Deleted 'name'. On a container of a Compose project that shares its project with at least one other container, a first modal asks `This container` (what is described above) or `All N containers of 'project'`, and All then asks for one confirmation, Delete, Cancel by default: the containers are handled one after the other, each running one being stopped just before it is removed, never forced. Volumes are not deleted. With a selection (containers marked with Space) D deletes the marked containers instead, after one confirmation that names them, says each running one is stopped just before it is deleted and that volumes are not deleted, and counts the ones skipped because an action already runs on them (`1 skipped (busy)`); the footer then says Deleted 3 of 3. The selection is cleared when the action starts. A node of a local cluster is never deleted from here: D is greyed on it and says to delete its cluster from :clusters, and a selection or a project is deleted without its nodes (`1 skipped (cluster node)`)"},
			{Key: keymap.Terminal, Description: "Open an interactive shell (bash if available, sh otherwise) in the selected container. In place or in a new window, per app.terminal_new_window. Greyed unless the container is running, and pressing it says `" + reasonShellNeedsRunning + "`"},
			{Key: keymap.Logs, Description: "Open the container's logs in the viewer (Esc returns here)"},
			{Key: keymap.Jump, Description: "Jump to the container's image in the OCI view (Images tab, cursor on it)"},
			{Key: keymap.Scan, Description: "Scan the image the selected container runs (the image it was created from, not what its tag names today). The scan runs in the OCI view's scanner, its progress is in :jobs and the counts reach the C and H columns when it ends. Greyed, with the reason in the footer, when nothing can scan an image, when the " + eng + " socket Trivy needs is missing, when that image is already being scanned, or until the image ID has been read"},
			{Key: "enter", Description: "Open '" + eng + " inspect' in the viewer, as a navigable JSON tree (Esc returns here)"},
			{Key: "r", Description: "Filter: running containers"},
			{Key: "p", Description: "Filter: paused containers"},
			{Key: "s", Description: "Filter: stopped containers (exited, dead)"},
			{Key: "t", Description: "Filter: containers in transition (created, restarting, removing)"},
			{Key: "u", Description: "Filter: unhealthy containers, the running ones whose healthcheck says unhealthy. It is cumulative with r, p, s and t: 'u' alone shows only them, 's'+'u' the stopped ones and them"},
			{Key: "z", Description: "Reset — drops every state filter, the search and the image or volume filter a J from the Images or Volumes tab set, back to running only"},
			{Key: "g", Description: "Group the containers by Compose project: the containers of a project sit together, ordered by project then by name, and the ones with no project come last. While a container of a project is selected the footer says how many of the project run (for example `shop — 3 of 4 running`). The header says Group: project while it is on. Press g again to give back the order from before; '.' also ends the grouping, then sorts"},
			{Key: ".", Description: "Cycle sort column (Name → Image → Project → CPU → Mem → Net RX → Net TX → Block RX → Block TX → Created). Each press toggles asc/desc then moves to next column."},
			{Key: "ctrl+r", Description: "Refresh containers and metrics"},
			{Key: "/", Description: "Activate filter input to search by name, image, state, or Compose project"},
			{Key: "↑", Description: "Move selection up"},
			{Key: "↓", Description: "Move selection down"},
			{Key: "ctrl+p", Description: "Open command mode"},
			{Key: "?", Description: "Show this help"},
		},
		Sections: []help.Section{
			{
				Title: "Columns",
				Body: "Activity (first, untitled): the container's usual icon at rest; a glyph when it is not running normally or an action is running on it. See Activity indicator below. The footer states the selected container's state in words.\n" +
					"Name: Container name.\n" +
					"Image: the container's image.\n" +
					"Health: the container's healthcheck, from its status: " + theme.IconOK + " healthy, " + theme.IconWarning + " starting, " + theme.IconError + " unhealthy, and '-' when it has no healthcheck, is not running, or its status is worded in a way this build does not know. The word says it, the color only adds to it. The footer of the selected container says it too, so it survives a terminal too narrow for the column.\n" +
					"Project: the Compose project of the container, the value of its label com.docker.compose.project, read from the same list as the other columns. Empty when the container has none. It is text from the container, shown as it is and without control characters; DevDesk starts no compose command and reads no compose file to find it.\n" +
					"Update: an arrow when the image the container runs is behind its registry — a later patch tag, or new content behind the same tag (the arrow alone — a new build). It compares the image the container was created from, so pulling the new one does not clear it: recreating the container does. Otherwise an icon: a check mark (up to date), an hourglass (checking), a question mark in a circle (the registry did not answer), a hammer (an image built or loaded here).\n" +
					"CPU: CPU usage percentage, as '" + eng + " stats' counts it — relative to one core, so a container busy on two cores reads 200%.\n" +
					"1 core: the CPU percentage as a bar, full at one core. It saturates above that, which is why the number stays beside it. The filled part is green below 75%, orange from there, red from 90%; the empty part stays a fixed muted color at every level.\n" +
					"Mem: Memory usage as compact label (e.g. '150M/8G').\n" +
					"Limit: how full that label is — the share of the limit " + eng + " reports for the container, which is the daemon's total when the container declares none. Same coloring as 1 core.\n" +
					"Net RX: Cumulative network bytes received since container start (e.g. '1.2kB', '3.4MB').\n" +
					"Net TX: Cumulative network bytes transmitted since container start.\n" +
					"Block RX: Cumulative block device bytes read since container start.\n" +
					"Block TX: Cumulative block device bytes written since container start.\n" +
					"C/H/Scanned: the vulnerabilities of the last scan of the image the container runs, in three columns: the number of critical ones, the number of high ones, and how long ago that scan ended. '-' when that image was never scanned, or its scan predates the image ID being recorded; a zero and a dash are dim, a non-zero count is colored like its severity. The scan is found by the image's ID, never by a tag, so a tag that moved to another image shows nothing here. 'S' scans it.\n" +
					"Ports: One entry per publication — the host port, and an icon saying who can reach it: " +
					theme.IconNetwork + " every interface, " + theme.IconHome + " this machine only, " +
					theme.IconServer + " one named address, " + theme.IconLock + " declared by the image but published by nobody. " +
					"A protocol is named only when it is not tcp. The two lines " + eng + " prints for a dual-stack publication are one entry here, and the container-side port is left out — press enter for the full mapping.\n" +
					"Created: Relative timestamp when the container was created.\n" +
					"On a narrow terminal the two gauges are the first columns to go, then Created, the three scan columns, the I/O counters and Update, then Project, and Health last of the optional columns: they draw a number that stays on screen without them. They also lose their color on the selected row, like every colored column.",
			},
			indicator.Legend(indicator.ContainersLegend...),
			{
				Title: "Running Actions",
				Body: "Start, stop, restart, pause/resume, kill and delete run in the background. While one is running the container's first column shows " + indicator.Glyph(indicator.Running, true) + " (blinking), the row is dimmed, and the footer names what is happening — '" + eng + " stop' waits ten seconds for the container to exit on its own.\n" +
					"A second action on the same container is refused until the first one finishes; the cursor is free to move in the meantime, and the glyph stays with the container rather than following it. When the action ends the list is read again; the row shows its new state at the next refresh.",
			},
			{
				Title: "Actions on several containers",
				Body: "'K' on a container of a Compose project offers the whole project: the members are the containers of the list whose project is exactly the same text, frozen when the first modal opens, and the first modal names eight of them at most, the second up to twenty (the running ones, which Stop changes, and the others, which Start changes), then a line with how many more there are; Restart changes all of them. A project whose name is as long as DevDesk reads (256 bytes) is not offered, since two such names could be one cut in two. They are asked one at a time, in the order of the list, with their full IDs; DevDesk starts no compose command and reads no compose file.\n" +
					"The order in which the containers start is not guaranteed: nothing but a Compose file says how they depend on each other, and DevDesk reads none. A project's containers can therefore come up before what they need. Start on a container that already runs, and Stop on one already stopped, change nothing; Restart restarts every member, running or not.\n" +
					"'D' on a container of a Compose project offers the same scope, then one confirmation, Delete: every container of the project is removed one at a time, in the order of the list, each running one being stopped just before its removal, never forced. A member that cannot be removed (it runs again, or the engine refuses) is named in the footer and the others go on. Volumes are not deleted, and a paused container may be refused by Podman.\n" +
					"Esc cancels an action on several containers: while the IDs are still being read (the footer says so) nothing runs, and once it runs the one being handled finishes, the others are not processed, and the footer says how many were. A project of more than 500 containers is refused, and a container that left the engine meanwhile is counted as already gone.",
			},
			{
				Title: "Cluster nodes",
				Body: "A container that carries the label a local cluster puts on its nodes is a node of that cluster, and the footer of the selected node says which one. The list reads that label with the rest of each container, in the same request, and only the label counts: a name or an image that looks like a node does not make one, and a container whose image sets the label is protected like a node.\n\n" +
					"A node is deleted with its cluster, from :clusters. 'D' is greyed on a node and says so, a selection made only of nodes greys it too, and a selection or a Compose project that holds nodes is deleted without them, the confirmation counting them as skipped. 'P' (prune) keeps the stopped nodes and says how many. 'K' still stops or restarts a node, and its confirmations name the cluster.\n\n" +
					"When the engine did not answer the label, nodes cannot be recognized: nothing is greyed, and the confirmations of 'D', 'P' and of an action on several containers say so.",
			},
			{
				Title: "Metrics Refresh",
				Body:  "All metrics (CPU, Memory, Net RX/TX) are fetched every 2 seconds using '" + eng + " stats --no-stream'. Only running containers display metrics; stopped or paused containers show '-' in metric columns.",
			},
			{
				Title: "Filter",
				Body: "The view opens on the running containers, with no filter bar. Every container is loaded either way, so a state is turned on and off instantly — nothing is refetched.\n\n" +
					"'r', 'p', 's' and 't' toggle the four state groups, and they are cumulative: 'r'+'s' asks for running or stopped, and all four together show every container. 'u' adds the unhealthy running containers to whatever is on, and shows only them when nothing else is. As soon as one is on, the bar appears and names exactly what is being shown.\n\n" +
					"'z' turns them all off and returns to the opening state — running only, bar hidden. It also drops the search, which is the half a state key cannot reach.\n\n" +
					"Press '/' to search by container name, image, state, or Compose project. Enter confirms, Esc clears. The search narrows whatever the state filters left.",
			},
			{
				Title: "Shell Access",
				Body:  "'T' opens an interactive shell inside the container — bash if it has one, sh otherwise. In place (type 'exit' to return to the TUI) or in a new terminal window, per app.terminal_new_window. Greyed unless the container is running: pressing it then says '" + reasonShellNeedsRunning + "' and starts nothing.",
			},
			{
				Title: "Greyed Keys",
				Body: "A key with nothing to act on is greyed in the header, never removed, and pressing it says why in the footer, in orange, and does nothing else. It is recomputed at every render, so it follows the row when its state changes. " +
					"'K' is greyed on a dead, restarting, removing or unknown-state container, 'T' unless the container is running, 'S' when nothing can scan an image, while that image is being scanned or until its ID is read. " +
					"With no container selected (an empty list, or every row hidden by the filters) 'K', Space, 'D', 'T', 'L', 'J', 'S' and enter are greyed and say '" + reasonNoContainer + "'. " +
					"'L' and enter are never greyed on a container that is stopped: its logs and its inspect stay readable.",
			},
			{
				Title: "Logs & Inspect",
				Body: "Both open in the document viewer, and Esc there returns to this list.\n\n" +
					"'L' opens the last 500 lines of the container's logs. The viewer reads their levels: 'v' filters " +
					"by verbosity, '/' searches, 'w' wraps long lines, 't' toggles timestamps, ctrl+r reloads, " +
					"'F' follows live output and 'V' opens the system pager. A line with no level of its own " +
					"belongs to the entry above it, so filtering never breaks a stack trace apart.\n\n" +
					"'enter' opens '" + eng + " inspect' as a navigable JSON tree: → expands a node, ← collapses it, and 'f' " +
					"shows the raw JSON instead. Neither suspends the TUI.",
			},
			{
				Title: "Prerequisites",
				Body:  "The " + engTitle + " CLI must be installed and accessible in your PATH. The current user must have permission to run " + eng + " commands.",
			},
		},
	}
}
