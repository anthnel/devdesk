package containers

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// OC-39 (DEVDESK-850): `J` on an image of the OCI view opens this view on that image's
// containers. The list is restricted through the table's scope, which replaces the state
// toggles: the containers an image has are shown stopped or not, since the `Used` count
// that led here counts them all.

// imageScope is what the footer says the list is about.
type imageScope struct {
	image string
}

// handleContainersOfImage restricts the list to the containers the request names.
//
// What the user typed or toggled before is dropped: it is not a reason to land on a list
// that hides what was asked for (the OCI view does the same for a search that hides an
// image it is asked to show). A second request replaces the first. The request may arrive
// before the first listing, the router builds this view in the same breath: the scope is
// then what that listing is shown through. Names the engine no longer lists show no row,
// and the table stays a table (Rule 139).
func (m Model) handleContainersOfImage(msg ociresources.ContainersOfImageRequestMsg) (tea.Model, tea.Cmd) {
	m.dropFilters()
	names := make(map[string]bool, len(msg.Names))
	for _, name := range msg.Names {
		names[name] = true
	}
	m.imageScope = &imageScope{image: msg.Image}
	m.containerTable.SetScope(func(c docker.Container) bool { return names[c.Name] })
	m.containerTable.GotoTop()
	return m, nil
}

// dropFilters turns every state token off, drops the search and ends the image scope,
// without touching the cursor.
func (m *Model) dropFilters() {
	for _, label := range filterTokens {
		m.containerTable.SetTokenActive(label, false)
	}
	m.containerTable.FilterBar().ClearSearch()
	m.endImageScope()
}

// endImageScope lifts the image restriction, if there is one.
func (m *Model) endImageScope() {
	if m.imageScope == nil {
		return
	}
	m.imageScope = nil
	m.containerTable.SetScope(nil)
}

// imageScopeLine is the derived footer text while the list is about one image, empty
// otherwise. It is not a message: it has to stay as long as the scope does (Rule 128).
func (m Model) imageScopeLine() string {
	if m.imageScope == nil {
		return ""
	}
	return "Containers of " + sharedcomponents.Printable(m.imageScope.image) + " — z shows the running ones"
}
