package ociresources

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The two toggle tokens of the Images tab (OC-40, DEVDESK-851). They are cumulative (OR) and
// none on means every image shows, unlike Containers, which has a default state.
const (
	// filterTokenUnused picks the images the usage snapshot says no container uses.
	filterTokenUnused = "unused"
	// filterTokenDangling picks the images with neither a repository nor a tag, whatever
	// the usage says.
	filterTokenDangling = "dangling"
)

// imageFilterTokens is the declaration order, which is the order the bar shows them in and
// the order `z` walks to turn them off.
var imageFilterTokens = []string{filterTokenUnused, filterTokenDangling}

// imageTokens is the bar's declaration of the two tokens, none of them on.
func imageTokens() []components.FilterToken {
	tokens := make([]components.FilterToken, 0, len(imageFilterTokens))
	for _, label := range imageFilterTokens {
		tokens = append(tokens, components.FilterToken{Label: label})
	}
	return tokens
}

// isUnused reports whether the usage snapshot says no container, stopped ones included,
// was created from the row's image. An unknown usage, and the placeholder row of a pull
// (no ID yet), are never unused: "could not tell" is not "nobody".
func (r imageRow) isUnused() bool {
	return r.Image.ID != "" && r.UsedKnown && r.Used == 0
}

// matchImageTokens applies the filter: OR between the tokens that are on, every row when
// none is. A pull placeholder is neither unused nor dangling, so any token hides it.
func matchImageTokens(r imageRow, active map[string]bool) bool {
	anyOn := false
	if active[filterTokenUnused] {
		anyOn = true
		if r.isUnused() {
			return true
		}
	}
	if active[filterTokenDangling] {
		anyOn = true
		if r.Image.ID != "" && isDangling(r.Image) {
			return true
		}
	}
	return !anyOn
}

// toggleImageToken flips one filter and returns to the top, since the list under the cursor
// is not the one the user was looking at. Turning `unused` on while the usage is unknown
// shows no row (nothing is known to be unused), and says why at level Warn.
func (m *Model) toggleImageToken(label string) tea.Cmd {
	on := !m.imageTable.IsTokenActive(label)
	m.imageTable.SetTokenActive(label, on)
	m.imageTable.GotoTop()
	if listed, known := m.imageUsage(); on && label == filterTokenUnused && listed && !known {
		return m.footer.Warn(usageNotAvailable)
	}
	return nil
}

// clearImageFilters turns both tokens off and drops the search, which puts the tab back
// where it opens.
func (m *Model) clearImageFilters() {
	for _, label := range imageFilterTokens {
		m.imageTable.SetTokenActive(label, false)
	}
	m.imageTable.FilterBar().ClearSearch()
	m.imageTable.SetItems(m.imageTable.Items()) // re-apply with the query gone
	m.imageTable.GotoTop()
}

// imageUsage reports whether an image is listed, and whether the usage snapshot answers for
// the images listed: at least one of them has a known count.
func (m Model) imageUsage() (listed, known bool) {
	for _, r := range m.imageTable.Items() {
		if r.Image.ID == "" {
			continue
		}
		listed = true
		if r.UsedKnown {
			return true, true
		}
	}
	return listed, false
}

// reclaimableHeader is the `Reclaimable` field of the header: what the unused images shown
// hold, as the sum of their content size (Image.Size, once per image ID). It is an upper
// bound, since layers are shared with images that stay. It is only there while a filter is
// on and the usage is known, and only when every counted size is above zero: a sum with a
// missing term would say too little (the rule of prunedUpTo, OC-27).
func (m Model) reclaimableHeader() (shortcut.HeaderInfo, bool) {
	// Nothing listed (before the first listing, or a list that failed) is nothing read.
	if listed, known := m.imageUsage(); !m.imageFilterOn() || !listed || !known {
		return shortcut.HeaderInfo{}, false
	}
	var sum int64
	counted := map[string]bool{}
	for _, r := range m.imageTable.Visible() {
		if !r.isUnused() || counted[r.Image.ID] {
			continue
		}
		if r.Image.Size <= 0 {
			return shortcut.HeaderInfo{}, false
		}
		counted[r.Image.ID] = true
		sum += r.Image.Size
	}
	return shortcut.HeaderInfo{Key: "Reclaimable", Value: formatBytes(sum), Style: theme.HeaderValueStyle}, true
}

// imageFilterOn reports whether a token of the Images tab is on.
func (m Model) imageFilterOn() bool {
	for _, label := range imageFilterTokens {
		if m.imageTable.IsTokenActive(label) {
			return true
		}
	}
	return false
}

// imageFilterShortcuts are the three keys of the filters. They are never greyed: a toggle
// needs no row and no usage, and the key set does not change with the state (Rule 130).
func imageFilterShortcuts() []shortcut.Shortcut {
	return []shortcut.Shortcut{
		{Key: "u", Description: "Toggle unused"},
		{Key: "d", Description: "Toggle dangling"},
		{Key: "z", Description: "Reset filters"},
	}
}
