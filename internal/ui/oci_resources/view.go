package ociresources

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// modalView renders whichever modal is open, or "" when none is.
func (m Model) modalView() string {
	switch {
	case m.confirmModal != nil:
		return m.confirmModal.View()
	case m.scanAllModal != nil:
		return m.scanAllModal.View()
	}
	return ""
}

// InEditMode returns true when a form, modal or filter is active
func (m Model) InEditMode() bool {
	return m.launchForm != nil || m.resourceForm != nil || m.registryForm != nil ||
		m.networkInspectForm != nil || m.mountModal != nil || m.tag != nil ||
		m.confirmModal != nil || m.scanAllModal != nil ||
		(m.activeTab == tabImages && m.imageTable.InEditMode()) ||
		m.registryBrowser != nil
}

// GetFooterHeight returns the footer height for this view (Rule 124).
func (m Model) GetFooterHeight() int {
	if m.registryBrowser != nil {
		filterExtra := 0
		if m.registryBrowser.FilterIsVisible() {
			filterExtra = 2
		}
		return 2 + filterExtra // empty line + info line + optional filter bar
	}
	filterExtra := 0
	if m.activeTab == tabImages && !m.layers.open {
		filterExtra = m.imageTable.FilterBar().ExtraHeight()
	}
	if m.launchForm == nil && m.resourceForm == nil && m.registryForm == nil &&
		m.networkInspectForm == nil {
		crumbExtra := 0
		if m.registryGroupSlug != "" {
			crumbExtra = 1 // the drill-down breadcrumb
		}
		return 3 + filterExtra + crumbExtra // tab bar + empty line + info line + filter/breadcrumb
	}
	return 2 // empty line + info line (no filter bar in form mode)
}

// formMode reports whether a form or the registry browser has the viewport.
func (m Model) formMode() bool {
	return m.registryBrowser != nil || m.launchForm != nil || m.resourceForm != nil || m.registryForm != nil ||
		m.networkInspectForm != nil
}

// RenderFooter returns the footer content rendered below the viewport (Rule 124).
func (m Model) RenderFooter(width int) string {
	if m.formMode() {
		// No tab bar or filter bar in form mode — empty line + info line
		infoLine := m.footer.View(width, m.formStatus())
		if m.registryBrowser != nil && m.registryBrowser.FilterIsVisible() {
			return m.registryBrowser.FilterBarView(width) + "\n" + theme.EmptyLineBg(width) + "\n" + infoLine
		}
		return theme.EmptyLineBg(width) + "\n" + infoLine
	}
	var parts []string
	if bar := m.imageTable.FilterBar(); m.activeTab == tabImages && !m.layers.open && bar.IsVisible() {
		parts = append(parts, bar.View())
	}
	if crumb := m.renderRegistryBreadcrumb(width); crumb != "" {
		parts = append(parts, crumb)
	}
	// An error or a notice the user has not read yet comes first: the progress
	// of what is still running is the least urgent of the three, and the
	// component is what enforces that order now.
	parts = append(parts, m.renderTabBar(width), theme.EmptyLineBg(width), m.footer.View(width, m.status()))
	return strings.Join(parts, "\n")
}

// engineDownOfActiveTab is the engine state of the tab on screen: only that one is
// said, the others are kept for when their tab comes back (OC-24).
func (m Model) engineDownOfActiveTab() sharedcomponents.EngineDown {
	switch m.activeTab {
	case tabImages:
		return m.imagesDown
	case tabNetworks:
		return m.networksDown
	case tabVolumes:
		return m.volumesDown
	}
	return sharedcomponents.EngineDown{}
}

// status is what the view derives on every frame: the active tab's load, which
// stays first and carries no row detail, then an engine that could not be asked
// for that tab's list (OC-24), then the selected image's own activity
// composed with the running action or the batch progress. None has a timer.
func (m Model) status() sharedcomponents.Status {
	// The Add tag prompt: the error of the reference, or the note that the image has it
	// already, ahead of everything the table behind it says.
	if st, ok := m.tagStatus(); ok {
		return st
	}
	// The Layers level is a screen of its own: its state is what the footer says.
	if m.layers.open {
		return m.layers.status()
	}
	// The load of an empty table stays first: a ctrl+r answers with the dot, then
	// the engine state comes back with the list that failed again (OC-24). The
	// table is empty while the engine is down, so the load is never hidden, and
	// WantsBlink (footerLoading) is false whenever the state is what is shown.
	if text, ok := m.loadingLabel(); ok {
		return sharedcomponents.Status{Text: text, Activity: true}
	}
	if down := m.engineDownOfActiveTab(); down.Active() {
		return down.Status()
	}
	st := sharedcomponents.Status{Text: m.actionLine()}
	if st.Text == "" {
		st.Text = sharedcomponents.JobsStatusLine(m.jobs, command.ViewOCIResources)
	}
	moving := false
	if m.activeTab == tabImages {
		if row, ok := m.imageTable.Selected(); ok {
			a := m.rowActivity(row)
			st.Detail = a.Detail
			moving = a.State == indicator.Running || a.State == indicator.Queued
		}
	}
	if st.Text == "" {
		st.Text = m.inlineSecretLine()
	}
	if st.Text == "" {
		st.Text, st.Level = m.groupMembersStatus()
	}
	if st.Text == "" {
		if sizes, ok := m.volumeSizeStatus(); ok {
			st.Text, st.Level = sizes.Text, sizes.Level
		}
	}
	// Only a detail whose dot moves replaces the dot; a failed row's is fixed.
	st.Activity = len(jobs.Unfinished(m.jobs)) > 0 && (!moving || st.Detail.IsZero())
	return st
}

// inlineSecretLine says why the selected registry's Logged cell is a warning:
// its password sits in the engine's auth file, base64 encoded, which is not
// encryption (§3.68). A state rather than a message — it holds for as long as
// the row is selected, not for three seconds.
func (m Model) inlineSecretLine() string {
	if m.activeTab != tabRegistries || m.authFile == "" {
		return ""
	}
	url := ""
	if reg := m.getSelectedRegistry(); reg != nil {
		url = reg.URL
	} else if group := m.drilledGroup(); group != nil {
		url = group.URL
	}
	if m.registryLoginStatus[url] != docker.LoginInline {
		return ""
	}
	return "Password stored unencrypted in " + m.authFile + " — configure a credential helper"
}

// formStatus is the status while a form or the browser has the viewport. The
// tables behind them are not on screen, so their loads say nothing here; the
// browser's own search does.
func (m Model) formStatus() sharedcomponents.Status {
	if st, ok := m.mountStatus(); ok {
		return st
	}
	if m.registryBrowser != nil {
		if text, ok := m.registryBrowser.LoadingLabel(); ok {
			return sharedcomponents.Status{Text: text, Activity: true}
		}
		// Past the search, the footer says what the tag under the cursor is doing.
		if row, ok := m.registryBrowser.tagTable.Selected(); ok && m.registryBrowser.state == browserStateTags {
			return sharedcomponents.Status{Detail: row.Activity.Detail}
		}
		// Level 1, search done: the footer describes the selected row.
		if row, ok := m.registryBrowser.searchTable.Selected(); ok && m.registryBrowser.state == browserStateImages {
			detail := sharedcomponents.RowDetail{Lead: "Image ", Target: row.ref}
			// A registry the list no longer knows leaves no label: no dangling " on".
			if row.label != "" {
				detail.Tail = " on " + row.label
			}
			return sharedcomponents.Status{Detail: detail}
		}
	}
	if m.networkInspectForm != nil && m.networkInspectForm.loading {
		return sharedcomponents.Status{Text: "Loading containers...", Activity: true}
	}
	if m.launchForm != nil {
		if st := m.launchForm.ValidationStatus(); st.Text != "" {
			return st
		}
	}
	return sharedcomponents.Status{}
}

// loadingLabel names what the active tab is fetching, or reports that it is
// settled. Only the tab on screen answers: a volumes load says nothing while
// the Images tab is showing.
func (m Model) loadingLabel() (string, bool) {
	switch m.activeTab {
	case tabImages:
		return "Loading images...", m.loading && len(m.images) == 0
	case tabNetworks:
		return "Loading networks...", m.loadingNets && len(m.networkTable.Items()) == 0
	case tabVolumes:
		return "Loading volumes...", m.loadingVols && len(m.volumeTable.Items()) == 0
	}
	return "", false
}

// footerLoading reports whether the footer shows a load of this view's own,
// whichever face it renders: the active tab's (table empty only), the
// browser's search, or the network inspection. WantsBlink reads it, in the
// same priority order as formStatus.
func (m Model) footerLoading() bool {
	if m.layers.open {
		return m.layers.loading
	}
	if !m.formMode() {
		_, ok := m.loadingLabel()
		return ok
	}
	if m.registryBrowser != nil {
		if _, ok := m.registryBrowser.LoadingLabel(); ok {
			return true
		}
	}
	return m.networkInspectForm != nil && m.networkInspectForm.loading
}

// renderRegistryBreadcrumb renders the drill-down trail below the table when
// the Registries tab has entered a group (Rules 111, 123). Breadcrumb mode: it
// is not navigable, the level you are on is highlighted and the one above is
// dimmed. Empty at the top level, where there is no trail to show.
func (m Model) renderRegistryBreadcrumb(width int) string {
	group := m.drilledGroup()
	if group == nil {
		return ""
	}
	tabs := []theme.TabItem{
		{Label: "Registries"},
		{Label: browserAlias(*group)},
	}
	return theme.RenderTrail(tabs, width)
}

// renderTabBar renders the tab bar below the viewport (Rule 123)
func (m Model) renderTabBar(width int) string {
	tabs := []theme.TabItem{
		{Label: theme.ContainerEngineIcon(engine.Current().Name) + " Images"},
		{Label: theme.IconNetwork + " Networks"},
		{Label: theme.IconVolume + " Volumes"},
		{Label: theme.IconServer + " Registries"},
	}
	return theme.PadWithBg(theme.Bg(" ")+theme.RenderTabs(tabs, int(m.activeTab)), width)
}

// GetTitle returns the view title
func (m Model) GetTitle() string {
	base := theme.ContainerEngineIcon(engine.Current().Name) + " OCI Resources"
	if m.registryBrowser != nil {
		title := base + " " + theme.IconChevronRight + " Registry Browser"
		if name := m.registryBrowser.tagsImage; name != "" && m.registryBrowser.state == browserStateTags {
			title += " " + theme.IconChevronRight + " " + name
		} else if m.registryBrowser.state != browserStateInput && m.registryBrowser.repoInput.Value() != "" {
			title += " " + theme.IconChevronRight + " " + m.registryBrowser.repoInput.Value()
		}
		if !m.registryBrowser.registryFilter.isEmpty() {
			title += " [" + m.registryBrowser.registryFilterLabel() + "]"
		}
		return title
	}
	if m.launchForm != nil {
		return base + " " + theme.IconChevronRight + " Launch Container"
	}
	if m.resourceForm != nil {
		return base + " " + theme.IconChevronRight + " " + m.resourceForm.GetTitle()
	}
	if m.registryForm != nil {
		return base + " " + theme.IconChevronRight + " " + m.registryForm.GetTitle()
	}
	if m.networkInspectForm != nil {
		return base + " " + theme.IconChevronRight + " Network Inspect"
	}
	if m.layers.open {
		return base + " " + theme.IconChevronRight + " " + m.layerTitle()
	}
	return base
}

// GetIcon returns the view icon
func (m Model) GetIcon() string {
	return ""
}

// GetHeaderInfo returns the key-value info for the header
func (m Model) GetHeaderInfo(_ string) []shortcut.HeaderInfo {
	if m.registryBrowser != nil && m.registryBrowser.state == browserStateTags {
		return []shortcut.HeaderInfo{
			{Key: "Tags", Value: fmt.Sprintf("%d", len(m.registryBrowser.tagTable.Items())), Style: theme.HeaderValueStyle},
		}
	}
	if m.registryBrowser != nil && m.registryBrowser.state == browserStateImages {
		b := m.registryBrowser
		termWidth := 0
		if m.width > 0 {
			termWidth = m.width // the terminal width: resize records it before handing the browser width-2
		}
		return searchHeaderInfo(len(b.searchTable.Visible()), b.searchSummary(), termWidth)
	}
	if m.networkInspectForm != nil {
		return []shortcut.HeaderInfo{
			{Key: "Containers", Value: fmt.Sprintf("%d", len(m.networkInspectForm.containers)), Style: theme.HeaderValueStyle},
		}
	}
	if m.layers.open {
		return []shortcut.HeaderInfo{
			{Key: "Layers", Value: fmt.Sprintf("%d", len(m.layers.layers)), Style: theme.HeaderValueStyle},
		}
	}
	switch m.activeTab {
	case tabNetworks:
		return []shortcut.HeaderInfo{
			{Key: "Networks", Value: fmt.Sprintf("%d", len(m.networkTable.Items())), Style: theme.HeaderValueStyle},
		}
	case tabVolumes:
		return []shortcut.HeaderInfo{
			{Key: "Volumes", Value: fmt.Sprintf("%d", len(m.volumeTable.Items())), Style: theme.HeaderValueStyle},
		}
	case tabRegistries:
		return []shortcut.HeaderInfo{
			{Key: "Registries", Value: fmt.Sprintf("%d", len(m.registries)), Style: theme.HeaderValueStyle},
		}
	default:
		visible := m.imageTable.Visible()
		total := len(visible)
		var totalDisk int64
		for _, row := range visible {
			totalDisk += row.Image.UniqueSize
		}
		infos := []shortcut.HeaderInfo{
			{Key: "Images", Value: fmt.Sprintf("%d", total), Style: theme.HeaderValueStyle},
			{Key: "Disk Usage", Value: formatBytes(totalDisk), Style: theme.HeaderValueStyle},
		}
		unscanned := m.unscannedCount()
		if unscanned > 0 {
			infos = append(infos, shortcut.HeaderInfo{
				Key:   "Unscanned",
				Value: fmt.Sprintf("%d", unscanned),
				Style: lipgloss.NewStyle().Foreground(theme.ColorHighlight).Background(theme.ColorBackground),
			})
		}
		if sig, ok := m.signatureHeader(); ok {
			infos = append(infos, sig)
		}
		if rec, ok := m.reclaimableHeader(); ok {
			infos = append(infos, rec)
		}
		return infos
	}
}

// GetShortcuts returns the keyboard shortcuts for the header (Rule 130: dynamic shortcuts)
func (m Model) GetShortcuts() shortcut.Shortcuts {
	if m.registryBrowser != nil {
		switch m.registryBrowser.state {
		case browserStateTags:
			if m.registryBrowser.filterActive {
				return []shortcut.Shortcut{
					{Key: "enter/esc", Description: "Close filter"},
				}
			}
			// enter is greyed on a tag nothing has scanned yet, rather than
			// appearing and disappearing as the cursor runs down the list
			// (Rule 130).
			return []shortcut.Shortcut{
				{Key: "enter", Description: "View CVE details",
					Disabled: !m.registryBrowser.HasSelectedTagScanResults()},
				{Key: keymap.Scan, Description: "Scan image"},
				{Key: keymap.Get, Description: "Pull image"},
				{Key: "r", Description: "Filter registry"},
				{Key: "/", Description: "Filter"},
				{Key: ".", Description: "Sort"},
				{Key: "esc", Description: "Go back"},
			}
		case browserStateImages:
			// No enter (a row has no action yet): the set of keys never
			// depends on the rows, → is greyed without one (Rule 130).
			if m.registryBrowser.searchTable.InEditMode() {
				return []shortcut.Shortcut{
					{Key: "enter/esc", Description: "Close filter"},
				}
			}
			// esc clears a confirmed query before it goes back: same key,
			// the label follows what it will do.
			escLabel := "Go back"
			if m.registryBrowser.searchTable.FilterBar().SearchQuery() != "" {
				escLabel = "Clear filter"
			}
			return []shortcut.Shortcut{
				{Key: "→", Description: "Open tags", Disabled: !m.registryBrowser.imageDrillIn().Enabled()},
				{Key: "r", Description: "Filter registry", Disabled: len(m.registryBrowser.searchFilterStops()) == 0 && m.registryBrowser.searchFilter.isEmpty()},
				{Key: "/", Description: "Filter"},
				{Key: ".", Description: "Sort"},
				{Key: "esc", Description: escLabel},
			}
		default: // browserStateInput
			// One enter entry whose label follows the focus; it is greyed on a
			// checkbox, where enter only advances. A control, not an action:
			// greying is the whole of it, and a footer line on every stray enter
			// in a form would be noise.
			enterLabel, enterLit := m.registryBrowser.FormEnter()
			return []shortcut.Shortcut{
				{Key: "enter", Description: enterLabel, Disabled: !enterLit},
				{Key: "esc", Description: "Close browser"},
			}
		}
	}
	if m.tag != nil {
		if m.tag.stage == tagStagePrompt {
			return []shortcut.Shortcut{
				{Key: "enter", Description: "Add tag"},
				{Key: "esc", Description: "Cancel"},
			}
		}
		return []shortcut.Shortcut{
			{Key: "←→", Description: "Choose"},
			{Key: "enter", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	if m.mountModal != nil {
		// The modal answers to these keys only: no letter, y included, stands for a choice.
		return []shortcut.Shortcut{
			{Key: "←→", Description: "Choose"},
			{Key: "enter", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	if m.launchForm != nil {
		lf := m.launchForm
		if lf.Checking() {
			// The form waits for the check of the name and the ports: esc is the one key that works.
			return []shortcut.Shortcut{{Key: "esc", Description: "Cancel"}}
		}
		isCheckbox := lf.isPortField(lf.focusedField) || lf.isOptionField(lf.focusedField)
		// The three controls a field can take, greyed rather than swapped: the
		// column changed shape on every ↑↓, in a form where the cursor moves
		// constantly (Rule 130).
		return []shortcut.Shortcut{
			{Key: "space", Description: "Toggle", Disabled: !isCheckbox},
			{Key: "←→", Description: "Cycle value", Disabled: lf.focusedField != lf.fieldNetwork() && lf.focusedField != lf.fieldRestart()},
			{Key: "enter", Description: "Launch", Disabled: lf.focusedField != lf.fieldSubmit()},
			{Key: "ctrl+y", Description: "Copy command"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	if m.resourceForm != nil {
		// Only a network has a driver to cycle, and only on its second field.
		onDriver := m.resourceForm.kind == resourceFormNetwork && m.resourceForm.focusedField == 1
		return []shortcut.Shortcut{
			{Key: "←→", Description: "Cycle driver", Disabled: !onDriver},
			{Key: "enter", Description: "Submit"},
			{Key: "esc", Description: "Cancel"},
		}
	}
	if m.networkInspectForm != nil {
		return []shortcut.Shortcut{
			{Key: "esc", Description: "Close"},
		}
	}
	if m.confirmModal != nil || m.scanAllModal != nil {
		return []shortcut.Shortcut{
			{Key: "y/n", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}

	if m.layers.open {
		return m.layerShortcuts()
	}

	base := []shortcut.Shortcut{
		{Key: "tab", Description: "Switch tab"},
	}

	switch m.activeTab {
	case tabImages:
		// The three row actions are greyed while the selected image is being
		// scanned, where they used to be replaced by a fake entry — a spinner
		// and the word "scanning...", in the column that lists keys. The row's
		// own Scanned cell already carries that spinner (Rule 139).
		base = append(base,
			shortcut.Shortcut{Key: "enter", Description: m.imageEnterLabel(), Disabled: !m.imageEnter().Enabled()},
			shortcut.Shortcut{Key: keymap.New, Description: "Launch or tag", Disabled: !m.imageNew().Enabled()},
			shortcut.Shortcut{Key: keymap.Scan, Description: "Scan", Disabled: !m.imageScan().Enabled()},
			shortcut.Shortcut{Key: keymap.Delete, Description: "Delete", Disabled: !m.imageDelete().Enabled()},
			shortcut.Shortcut{Key: keymap.Jump, Description: "Go to containers", Disabled: !m.imageJump().Enabled()},
			shortcut.Shortcut{Key: "→", Description: "Show layers", Disabled: !m.layersOpen().Enabled()},
			shortcut.Shortcut{Key: keymap.Get, Description: "Update image", Disabled: !m.imageUpdateAction().Enabled()},
			shortcut.Shortcut{Key: keymap.Browser, Description: "Browse registries"},
			shortcut.Shortcut{Key: keymap.ScanAll, Description: "Scan all"},
			shortcut.Shortcut{Key: keymap.Prune, Description: "Prune"},
			shortcut.Shortcut{Key: ".", Description: "Sort"},
			shortcut.Shortcut{Key: "/", Description: "Filter"},
		)
		base = append(base, imageFilterShortcuts()...)
	case tabNetworks:
		base = append(base,
			shortcut.Shortcut{Key: "enter", Description: "Inspect"},
			shortcut.Shortcut{Key: keymap.New, Description: "New network"},
			shortcut.Shortcut{Key: keymap.Delete, Description: "Remove", Disabled: !m.networkDelete().Enabled()},
			shortcut.Shortcut{Key: keymap.Prune, Description: "Prune"},
		)
	case tabVolumes:
		base = append(base,
			shortcut.Shortcut{Key: "enter", Description: "Inspect", Disabled: !m.volumeInspect().Enabled()},
			shortcut.Shortcut{Key: keymap.New, Description: "New volume"},
			shortcut.Shortcut{Key: keymap.Delete, Description: "Remove", Disabled: !m.volumeDelete().Enabled()},
			shortcut.Shortcut{Key: keymap.Jump, Description: "Go to containers", Disabled: !m.volumeJump().Enabled()},
			shortcut.Shortcut{Key: keymap.Prune, Description: "Prune"},
		)
	case tabRegistries:
		// Inside a group the rows are cached members, not config entries: there
		// is nothing to edit, log into or remove. That is a level of the same
		// table, not a different screen, so the four are greyed rather than
		// replaced by a two-line column (Rule 130).
		entry := m.registryEntryActions()
		refresh := "Refresh"
		if m.registryDrillIn().Enabled() {
			refresh = "Refresh group members"
		}
		return append(base,
			shortcut.Shortcut{Key: keymap.New, Description: "New registry", Disabled: !m.registryCreate().Enabled()},
			shortcut.Shortcut{Key: keymap.Edit, Description: "Edit registry", Disabled: !entry.Enabled()},
			shortcut.Shortcut{Key: keymap.Auth, Description: "Log in or out", Disabled: !entry.Enabled()},
			shortcut.Shortcut{Key: keymap.Delete, Description: "Remove", Disabled: !entry.Enabled()},
			shortcut.Shortcut{Key: "→", Description: "Show members", Disabled: !m.registryDrillIn().Enabled()},
			shortcut.Shortcut{Key: "←", Description: "Back to registries", Disabled: !m.registryDrillOut().Enabled()},
			shortcut.Shortcut{Key: "ctrl+r", Description: refresh},
			shortcut.Shortcut{Key: "?", Description: "Help"},
		)
	}

	base = append(base,
		shortcut.Shortcut{Key: "ctrl+r", Description: "Refresh"},
		shortcut.Shortcut{Key: "?", Description: "Help"},
	)
	return base
}

// View is the Bubble Tea v2 face of Render: the content only. The terminal
// state (alternate screen, colours) belongs to whoever owns the program.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders the view (Rule 112: forms in viewport, modals centered)
func (m Model) Render() string {
	// Priority -2: the question N asks on an image, its prompt and its confirmation (OC-49)
	if m.tag != nil {
		return m.renderTag()
	}
	// Priority -1: the sensitive-mount modal, drawn instead of the form it sits over
	if m.mountModal != nil {
		return m.placeModal(m.mountModal.View())
	}
	// Priority 0: registry browser (viewport)
	if m.registryBrowser != nil {
		return m.registryBrowser.View()
	}
	// Priority 1: launch form (viewport)
	if m.launchForm != nil {
		return m.launchForm.View()
	}
	// Priority 2: resource creation form (viewport)
	if m.resourceForm != nil {
		return m.resourceForm.View()
	}
	// Priority 3: registry form (viewport)
	if m.registryForm != nil {
		return m.registryForm.View()
	}
	// Priority 4: whichever modal is open (centered)
	if modal := m.modalView(); modal != "" {
		return m.placeModal(modal)
	}
	// Priority 5: network inspect form (viewport)
	if m.networkInspectForm != nil {
		return m.networkInspectForm.View()
	}
	// Priority 6: normal view by active tab
	return m.renderNormalView()
}

// placeModal centers a modal in the viewport, on the application background.
func (m Model) placeModal(modal string) string {
	return lipgloss.Place(
		m.width, m.height,
		lipgloss.Center, lipgloss.Center,
		modal,
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)),
	)
}

// renderNormalView renders the active tab's content
func (m Model) renderNormalView() string {
	switch m.activeTab {
	case tabNetworks:
		return m.renderNetworksView()
	case tabVolumes:
		return m.renderVolumesView()
	case tabRegistries:
		return m.renderRegistriesView()
	default:
		return m.renderImagesView()
	}
}

// renderRegistriesView renders the registries table. An empty table stays a
// table (Rule 139) — the count lives in GetHeaderInfo's "Registries" field.
func (m Model) renderRegistriesView() string {
	return m.registryTable.View()
}

// renderImagesView renders the images table.
//
// The load says so in the footer, with the shared dot, and the table stays on
// screen: a body that swapped itself for a spinner lost its header and its
// columns for the length of every refresh. An empty table — loaded and
// genuinely empty, or filtered down to nothing — stays a table too (Rule 139):
// its header and no rows, with the count in GetHeaderInfo's "Images" field.
func (m Model) renderImagesView() string {
	if m.layers.open {
		return m.layers.table.View()
	}
	return m.imageTable.View()
}

// renderNetworksView renders the networks table (Rule 139: no body message).
func (m Model) renderNetworksView() string {
	return m.networkTable.View()
}

// renderVolumesView renders the volumes table (Rule 139: no body message).
func (m Model) renderVolumesView() string {
	return m.volumeTable.View()
}

// GetHelpContent returns help content for the OCI resources view (Rule 114)
func (m Model) GetHelpContent() help.Content {
	// Interpolated rather than written out: this view lists what the engine
	// app.container_engine resolved to is holding (§3.67).
	engTitle := theme.ContainerEngineLabel(engine.Current().Name)

	return help.Content{
		Title:       "OCI Resources",
		Description: "This view manages the local OCI resources " + engTitle + " holds: Images (with CVE scanning), Networks, Volumes, and Registries. Use Tab to switch between tabs.",
		KeyBindings: []help.KeyBinding{
			{Key: "tab", Description: "Switch between Images, Networks, Volumes, and Registries tabs"},
			{Key: "enter (Images)", Description: "View scan details for the selected image (loads from cache). On a row that shows no scan it scans the image, as S does, and is greyed for the same reasons as S"},
			{Key: "N (Images)", Description: "Ask what to do with the selected image. Run container opens the launch form — a launch that mounts a sensitive part of the host (the root, /etc, your home, ~/.ssh, ~/.devdesk, the engine socket) or that uses the host network asks first, Cancel by default. Add tag gives the image another name (a reference such as web:dev), as many as you like; a name another image already carries asks first, Cancel by default, and the image keeps its other names. Cancel or esc leaves everything as it was. Greyed on the placeholder row of a pull"},
			{Key: "S (Images)", Description: "Launch a scan for the selected image"},
			{Key: "G (Images)", Description: "Update the selected image to what its Update column shows — the newer patch tag, or the same tag's new build — then remove the image it replaces. Refused while any container, running or stopped, was created from it; the footer names them"},
			{Key: "A (Images)", Description: "Scan every image. The confirmation carries a checkbox to purge the cached results first — unchecked, only what has never been scanned is scanned"},
			{Key: keymap.Delete + " (Images, Networks, Volumes)", Description: "Delete the selected image, network or volume, with a confirmation that names it and removes exactly it, never forced. When a container uses it, stopped ones included, the key is greyed and the footer names the containers (Cannot delete nginx:1.27: used by api, web — delete them first); that is known from a snapshot read with the lists, so pressing it asks the engine nothing. When the removal worked the footer says Deleted 'name'. If the snapshot could not be read the key stays active and the engine's own refusal is reported. A network is checked again just before it is removed, because the engine does not refuse a network a stopped container is attached to"},
			{Key: keymap.Jump + " (Images)", Description: "Open the Containers view on the containers created from the selected image, stopped ones included (the Used column counts them). It is read from the snapshot taken with the lists, so pressing it asks the engine nothing: when no container uses the image the footer says so and the view stays; when the snapshot could not be read the footer says so, never that nobody uses the image. z in the Containers view ends the filter"},
			{Key: "→ (Images)", Description: "Open the layers of the selected image: one row per layer of its history, newest first, with its size, its age and the instruction that made it. The history is read once, when the level opens, and not again until you leave and come back. A row with no tag opens too, titled with its short ID. The key is greyed, with its reason in the footer, when there is no image to open (no row, or the placeholder of a pull still under way)"},
			{Key: "← / esc (Layers)", Description: "Go back to the Images list, with the cursor where it was"},
			{Key: "enter (Layers)", Description: "Open the inspect of the image, the JSON the engine reports for it, in the document viewer; esc brings you back to the layers, on the same row. It is the image's, not the selected layer's, and works in every state of the level. Environment values are masked there (see Image Layers), and m in the viewer reveals them"},
			{Key: "m (Layers)", Description: "Reveal the masked values of the instructions, or mask them again. The reveal ends when you leave the level. Greyed while the layers load and when nothing is masked"},
			{Key: "u (Images)", Description: "Toggle the unused images: those no container, stopped ones included, was created from, read from the snapshot taken with the lists, so it asks the engine nothing. Cumulative with d (either one shows). With no snapshot (not read yet, or the read failed) it shows no image and the footer says so, since nothing is known to be unused"},
			{Key: "d (Images)", Description: "Toggle the dangling images: those with no repository and no tag, used or not. Cumulative with u"},
			{Key: "z (Images)", Description: "Reset the filters: turns u and d off and drops the search"},
			{Key: keymap.Jump + " (Volumes)", Description: "Open the Containers view on the containers that mount the selected volume, stopped ones included (the Used by column names them). It is read from the snapshot taken with the lists, so pressing it asks the engine nothing: when no container uses the volume the footer says so and the view stays; when the snapshot could not be read the footer says so, never that nobody uses the volume. An anonymous volume is named in the Containers footer by its first 12 digits and `(anonymous)`. z in the Containers view ends the filter"},
			{Key: keymap.Prune + " (Images)", Description: "Remove the dangling images (no tag). The engine is asked which containers were created from each (if it cannot say, nothing is removed) and those are left out; the confirmation lists the rest and removes exactly those, one by one, never forced, so an image that gets used meanwhile is reported as not removed; the footer then says what went (`Removed 2 images (up to 150.3 MB)`, the size being an upper bound of the space the removed images held); nothing to remove says `Nothing to prune` and opens no confirmation"},
			{Key: keymap.Prune + " (Networks)", Description: "Prune all unused networks (with confirmation)"},
			{Key: keymap.Prune + " (Volumes)", Description: "Remove the volumes no container uses, stopped containers included. The engine is asked which containers use which volume first (if it cannot say, nothing is removed); the confirmation lists the volumes with their size when it is known, marks an anonymous one (64 hexadecimal digits) by its first 12 digits and `(anonymous)`, says `Their data cannot be recovered.` and, when every listed size is known, `About <size> in total (sizes as last read).`, and removes exactly those by their full names, one by one, never forced; the footer says what went (`Removed 3 volumes`, with ` (about 7.5 MB)` when the size of every removed volume was known, an estimate from the sizes as last read and never what is freed), or `Nothing to prune`"},
			{Key: "enter (Volumes)", Description: "Inspect the selected volume: its `volume inspect` JSON opens in the document viewer (the viewer's esc comes back to the Volumes tab). The values of its sensitive options are masked — the entries of Options whose name looks like a secret, and the same kind of name=value pieces of the o option, as a CIFS volume's password — and the viewer's m reveals them"},
			{Key: "enter (Networks)", Description: "Inspect the selected network — shows connected containers with IP and MAC addresses"},
			{Key: "N (Networks)", Description: "Create a new network"},
			{Key: "N (Volumes)", Description: "Create a new volume"},
			{Key: "N (Registries)", Description: "Add a registry"},
			{Key: "E (Registries)", Description: "Edit the selected registry"},
			{Key: "U (Registries)", Description: "Log in or out of the selected registry — the direction follows the Logged column, so there is nothing to get wrong"},
			{Key: ".", Description: "Cycle sort column (Images tab only)"},
			{Key: "B (Images)", Description: "Open the multi-registry browser — search tags across all configured registries"},
			{Key: "r (Browser tags)", Description: "Cycle the active registry filter (shows tags from one registry at a time)"},
			{Key: "G (Browser)", Description: "Pull the selected image tag to the local " + engTitle + " store"},
			{Key: "S (Browser)", Description: "Scan the selected image tag directly via Trivy (no pull required)"},
			{Key: "enter (Browser tags)", Description: "View CVE details for the selected tag (only when scan results are cached)"},
			{Key: "esc (Browser)", Description: "Go back to the previous screen in the registry browser"},
			{Key: "ctrl+r", Description: "Refresh the current tab's data — on a group row, re-run member discovery"},
			{Key: "→ (Registries)", Description: "Show a group's discovered members, plus the ones declared by hand with a parent"},
			{Key: "Members (Registries)", Description: "Last discovery of a group: never (not asked yet), N · age (members listed), 0 · age (the group answered with no member), denied · age or denied · N known · age (the manager refused to list the members to this account; \"N known\" is the list from before the refusal, still used; on a narrow terminal the end is cut, so denied stays). A refused group's members can be declared by hand with repo_prefix and a parent"},
			{Key: "← (Registries)", Description: "Go back to the registry list"},
			{Key: "/", Description: "Filter images by repository or tag (Images tab only)"},
			{Key: "→ (Browser images)", Description: "Open the tags of the selected image, on its registry only"},
			{Key: "r (Browser images)", Description: "Filter the results by registry or group, cycling through them, then off"},
			{Key: "/ (Browser images)", Description: "Filter the images a registry search found, by name or description"},
			{Key: "Header (Browser images)", Description: "Below the image count, one line per kind of registry that has something to report: Pending (still searching), Interrupted (search stopped before it answered), Failed (error), Refused (does not support image search), Partial (answer cut at a cap), May omit images (a Nexus proxy or group may not list images it cannot reach right now; \"(no result)\" does not mean the image is absent), No result (answered with nothing), Skipped (catalog not browsed for a one-character query). A long list ends with +N"},
			{Key: ". (Browser images)", Description: "Cycle the sort: Name, Registry, Stars (most first), each way, then the default order"},
			{Key: "esc (Browser images)", Description: "Close the filter bar, then clear the confirmed filter, then go back to the search form"},
			{Key: "↑", Description: "Move selection up"},
			{Key: "↓", Description: "Move selection down"},
			{Key: "ctrl+p", Description: "Open command mode"},
			{Key: "?", Description: "Show this help"},
		},
		Sections: []help.Section{
			indicator.Legend(),
			{
				Title: "Images Tab",
				Body: "Shows all local " + engTitle + " images with disk usage, content size, and CVE scan results.\n" +
					"Press → to open the layers of the selected image (see Image Layers).\n" +
					"Used: how many containers, stopped ones included, were created from the image; a dash means the engine could not say yet, which is not a zero. Created: how long ago the image was built; a dash when the engine gave no date. Both are the first columns dropped on a narrow terminal. A row with no name or tag (<none>) is dimmed. Press J to see the containers of the selected image.\n" +
					"While u or d is on, the header adds Reclaimable: the content size of the unused images shown, each counted once. It is an upper bound, since layers are shared with images that stay, so removing them may free less; it is absent when the usage is unknown or when the size of a counted image could not be read, and 0 B when nothing shown is unused.\n" +
					"Update: an arrow when the image's registry has something newer — a later patch tag on the same line (node:20.11.1 → 20.11.4), or new content behind the same tag (the arrow alone — a new build: latest, a codename, or a tag rebuilt in place). Only pulled images are asked; the registries are asked in the background when the list loads, and each answer is kept 6 hours. G updates it: it pulls the newer image and removes the one it replaces, and refuses while any container — running or stopped — uses that image, naming them in the footer. A pull done any other way clears the arrow too. Otherwise the cell says why there is none, with an icon: a check mark (up to date), an hourglass (the registry has not answered yet), a question mark in a circle (it did not answer — see the logs), a hammer (built or loaded here, never sent to a registry).\n" +
					"Sig: the signature of the content you have — the digest the image was pulled under — checked against your rules (~/.devdesk/trust.yaml) and the built-in ones, in the background when the list loads. A check mark is a proven signature; a dash, no rule covers the image (nothing is asked then); a hammer, built or loaded here, with no published signature to check; an hourglass, a check still running. A red cross is an unexpected identity, or no signature where a rule asks for one; an orange sign, a check that could not run. The column only informs: G is verified when it runs, whatever the cell says.\n" +
					"With the Misconfiguration category on, a CFG column counts what Trivy found in the Dockerfile instructions baked into the layers, coloured by the worst severity among them; a dash means no misconfiguration stage read the image, which is not a zero.\n" +
					"Press Enter to view the last scan details (loads from cache); on a row that shows no scan it scans the image, as S does.\n" +
					"Press N to launch a container from the selected image (opens a form with pre-filled port mappings from EXPOSE metadata, published on 127.0.0.1).\n" +
					"Press S to scan the selected image.",
			},
			{
				Title: "Networks Tab",
				Body: "Lists " + engTitle + " networks (ID, Name, Driver, Scope). Press Enter to inspect the selected network and see connected containers. " +
					"Press N to create a new network, D to remove the selected one, P to prune all unused networks.",
			},
			{
				Title: "Volumes Tab",
				Body:  "Lists " + engTitle + " volumes (Name, Driver, Size, Used by, Created, Mountpoint). Size is how much room the volume takes, read from the engine disk-usage report (`system df -v`) once when the view opens and again on ctrl+r, never by the periodic refresh: the report can be slow, so the cells stay a dash until it answers, and a dash stays for a volume the engine could not measure (a size of zero bytes is a volume that is really empty, not a missing size). If the report takes more than 5 seconds or fails, the footer says so and the list is not affected; sizes already read are kept. Under Podman there is no size and the footer says so. Used by names the containers, stopped ones included, that mount the volume: the name of the only one, or the first name in alphabetical order and how many more (`api +2`); a dash means no container does or the engine could not say yet, and J tells which. Created is how long ago the volume was created; a dash when the engine gave no date, which is always the case under Docker, whose volume list has none (Podman gives it). Mountpoint, Created, Used by and Size give way on a narrow terminal, in that order. Press Enter to inspect the selected volume: the engine's JSON opens in the viewer with the values of its sensitive options masked. Press J to see the containers that mount the selected volume, N to create a new volume, D to remove the selected one, P to remove the volumes no container uses (the list is shown first, an anonymous volume is marked as such, their data cannot be recovered, and only the listed volumes are removed).",
			},
			{
				Title: "Registries Tab",
				Body: "Lists configured OCI registries. Press N to add a new registry, E to edit, U to log in or out, D to remove. Aliases shorten long registry URLs in the Images tab display. " +
					"The Logged column shows a warning instead of a check when the password sits in the engine's auth file (~/.docker/config.json, or podman's auth.json) rather than in a credential helper: " +
					"it is only base64 encoded there, readable by anything that can read the file. DevDesk did not put it there and cannot move it — configure credsStore or credHelpers, then log in again.",
			},
			{
				Title: "Registry Browser",
				Body:  registryBrowserHelpBody(m.browserSearchEnabled()),
			},
			{
				Title: "Image Layers",
				Body: "Opened with → on an image of the Images tab: the history of the image, one row per layer, newest first, as " + engTitle + " reports it. Size is the layer's own (a dash when the engine did not say, which is not a zero), Created is its age, Created by is the instruction that made it. The history is read once for each opening, and the table keeps the engine's order; esc or ← goes back.\n" +
					"The values of the sensitive variables an ENV, an ARG or the |N prefix of a RUN assigns are hidden behind ********, with the same rules as the container inspect: the built-in name patterns plus containers.sensitive_env of the context. The mask has one length whatever the secret's. A value with spaces that is not quoted is hidden up to the next assignment, so a harmless word after it may be hidden too, and a harmless variable whose name looks sensitive (KEYBOARD_LAYOUT) is hidden as well.\n" +
					"Masking can miss secrets: only those assignments are read. A secret written inside the text of a RUN, such as a curl header or an export, is shown as it is, so the footer says so for as long as the level is open. Press m to reveal the values, and again to hide them; leaving the level hides them again.\n" +
					"Press enter to open the inspect of the image itself in the document viewer: the engine's JSON for the image, read once when it opens. The values of Config.Env and ContainerConfig.Env are hidden behind ********, and so are the values the instructions of the build repeat there (History created_by, ContainerConfig.Cmd, Config.OnBuild), with the same rules as the layers. Labels, Config.Cmd and Config.Entrypoint are shown as they are, and a secret there stays visible. m in the viewer reveals the values and hides them again. The layers are hidden again when you come back.",
			},
			{
				Title: "Image Signatures",
				Body: "Every pull DevDesk makes — G, the registry browser, an agent over MCP — checks the image's signature first, with cosign (Tools tab). " +
					"The tag is resolved to a digest, that digest is verified, and that same digest is pulled then tagged, so the tag cannot move in between. " +
					"Rules come from ~/.devdesk/trust.yaml (yours, checked first), then a built-in list (distroless, Chainguard, Docker Hardened Images); with no rule, a new image must be signed by whoever signed the one you have. " +
					"A signature by an unexpected identity is always refused. An unsigned image is refused under a rule and only warned about otherwise; a check that could not run is refused under your own rules only. The footer names the rule behind a refusal. " +
					"Launching a container never pulls: an image arrives through a verified pull or not at all. " +
					"A pull typed in another terminal is not checked — DevDesk is not an admission controller. " +
					"Turn the check off per context by unticking Verify image signatures (scan tab of the configuration view); the header then says Signatures: off.",
			},
			{
				Title: "Launch Form",
				Body:  "When launching a container, ports are pre-filled from the image's EXPOSE metadata. Fill in environment variables and volume mounts as comma-separated lists. Each environment variable is NAME=VALUE, with a valid name and a value, and a value cannot hold a comma: the value goes to the engine through its environment, never in its command line, so it does not show in the process list. The preview on the right and the command Ctrl+Y copies show each variable as -e NAME, the same words the launch puts in the command line: values are not copied, whatever the variable is, and an entry that is not a valid NAME=VALUE shows as -e <invalid>. The options of a launch are remembered for the next one of the same image, but only the names of the environment variables: a value is never saved, so the form comes back with NAME= and asks you to type each value again. Ports are published on 127.0.0.1 only: a port without an address (8080:80, or 80 alone) is reachable from this machine and not from the network, and the preview and the copied command (Ctrl+Y) show the 127.0.0.1 form. To expose one on the network, type the address yourself in Additional ports (0.0.0.0:8080:80): the launch is allowed and the footer warns that the port is published on all interfaces. Only 0.0.0.0: or [::]: exposes a port on all interfaces; an empty host address (:8080:80) gives 127.0.0.1. Another address (192.168.1.10:8080:80) is kept as typed. The Volumes field takes -v entries (myvolume:/data, ./src:/src:ro) and --mount values: a value starts with type= and runs on over its key=value pieces and the bare flags readonly and ro (type=bind,source=./src,target=/src,readonly), so the commas inside it do not split it. A launch that mounts a sensitive part of this host (the root, /etc, your home directory, ~/.ssh, ~/.devdesk, or the socket of the container engine) asks first: a modal names each resolved path and why it matters, Cancel is the default (enter and esc cancel), and left then enter chooses Mount anyway. The engine socket gives the container control of the engine and so of this host: its action reads Mount the engine socket and the footer warns at level Error. A folder that holds one of them (/run, /var/run, the parent of your home) asks the same, and so does a path DevDesk cannot read. A path elsewhere under HOME, a named volume, a tmpfs and the container side of a mount are not checked. The modal wraps to the width of the terminal. The Network field cycles with left and right: host shares the network of this host, loopback included, so the footer warns while it is selected, the preview shows the --network host line in the warning colour, and the launch asks first in the same modal (title Host network, action Use the host network, Cancel by default); with sensitive mounts it is one modal that names both, and its action says both (Mount and use the host network). The Resources section sets a Restart policy (--restart: left and right cycle no, on-failure, unless-stopped and always, and no asks the engine for nothing; a policy that restarts the container does not suit a launch that removes it on exit, and the engine decides), a Memory limit (--memory: a number with an optional lower case unit suffix for bytes, kilobytes, megabytes or gigabytes, such as 512m, 64k or 2g; 0 is refused), a CPUs limit (--cpus: a number above 0, such as 1.5) and a Working dir (--workdir: an absolute path inside the container). The Hardening section holds three checkboxes, all off by default, that Space toggles: Read-only root (--read-only), Drop all capabilities (--cap-drop ALL) and No new privileges (--security-opt no-new-privileges). A launch that leaves them all untouched is exactly the launch of before. The preview and the copied command show each flag that is set. The options are remembered with the others, the Working dir included, which is a plain path and no secret. A form taller than the screen shows the part around the focused field. A value that starts with a dash is refused in Name, Entrypoint, User, every Volumes entry, every Additional ports entry, Memory, CPUs and Working dir, and in the Network and the image: it would read as an option of the engine, and no field of this form can produce --privileged, --pid=host or --cap-add (the only --cap-drop and --security-opt it builds are the two above). A Memory, CPUs or Working dir that is not in its format is underlined and the footer names the field. The field is underlined and the footer says which one; a dash anywhere else in a value, and an environment value that starts with one, are fine. The Entrypoint is one program path, not a command line. The container runs detached (-d) by default. An image that is not present locally is not pulled. When the engine refuses a launch because the name is already used by another container, or because a published host port is already in use on this machine, the footer says which one; any other refusal says Failed to launch container — check logs. Before it asks the engine to create anything, the form checks that the name is not already used by another container (stopped ones count) and that no host port you publish is already in use on this machine: it says Checking name and ports... while it reads, then underlines the field and the footer says Name 'web' is already used by another container or Port 8080 is already in use on this machine. Change the field and the mark follows what was read; the next launch reads again. A host port is checked only when you give one (a port left to the engine, an sctp port and a range of more than 256 ports are not), and not at all when DOCKER_HOST, CONTAINER_HOST (other than unix://), DOCKER_CONTEXT or CONTAINER_CONNECTION points the engine elsewhere. A check that fails or takes more than 5 seconds lets the engine decide.",
			},
		},
	}
}

// browserSearchEnabled reports whether the registry browser has, or will open
// with, a Searcher: the open browser's own, else the default newRegistryBrowser
// reads.
func (m Model) browserSearchEnabled() bool {
	if m.registryBrowser != nil {
		return m.registryBrowser.searcher != nil
	}
	return defaultImageSearcher != nil
}

// registryBrowserHelpBody is the Registry Browser help text. It follows the
// form's mode (Rule 114): without a Searcher the form has one Browse Tags
// button; with one it has Search and Open Tags.
func registryBrowserHelpBody(searchEnabled bool) string {
	var b strings.Builder
	b.WriteString("Opened from the Images tab with 'B'. Type a repository name (e.g. nginx or library/nginx), " +
		"select which registries to search using Space, then ")
	if searchEnabled {
		b.WriteString("press Enter in the Repository field, which runs Search. Press down to reach the buttons. " +
			"Search looks an image up by its short name (level 1) and lists one row per registry and image; " +
			"Open Tags opens the tags of the name exactly as typed, without searching. " +
			"The selected registries apply to both. When a Docker Hub entry is selected, the text you type is sent to Docker Hub. ")
	} else {
		b.WriteString("press Browse Tags. ")
	}
	b.WriteString("Results show tags from all selected registries concurrently. " +
		"Press 'r' to cycle the registry filter (one registry at a time), '/' to filter by tag name, '.' to sort. " +
		"Press G to pull the selected tag, S to scan it directly via Trivy (no pull), or Enter to view cached CVE details. " +
		"The first column is the activity dot: a scan or a pull of the tag running, queued or failed; the Critical, High, Medium and Low counts show an ellipsis while its scan runs. The footer says what the selected tag is doing. " +
		"Press Esc or the left arrow to go back: from tags opened from an image list to that list, otherwise to the search form.")
	if searchEnabled {
		b.WriteString(" An image search (level 1) lists one row per registry and image: the first column is the image icon, '/' filters by name, → opens the tags of the selected image on its registry only (same table, scans and pull); Esc or the left arrow on those tags goes back to the image list, and from the image list back to the form (Esc first closes the filter); Enter does nothing yet. " +
			"'nx (group)': images found through the group; Nexus does not say which member holds each one.")
	}
	return b.String()
}
