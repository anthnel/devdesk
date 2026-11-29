package containers

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// OC-39 (DEVDESK-850) and OC-43 (DEVDESK-854): `J` on an image or a volume of the OCI view
// opens this view on that resource's containers. The list is restricted through the table's
// scope, which replaces the state toggles: the containers a resource has are shown stopped or
// not, since the `Used` / `Used by` cell that led here counts them all. The list is about one
// resource at a time, whatever its kind: a request replaces the one before it.

// scopeKind is the kind of resource a scope is about.
type scopeKind int

const (
	scopeImage scopeKind = iota
	scopeVolume
)

// resourceScope is what the footer says the list is about.
type resourceScope struct {
	kind  scopeKind
	label string
}

// handleContainersOfImage restricts the list to the containers the request names.
func (m Model) handleContainersOfImage(msg ociresources.ContainersOfImageRequestMsg) (tea.Model, tea.Cmd) {
	return m.scopeTo(resourceScope{kind: scopeImage, label: msg.Image}, msg.Names)
}

// handleContainersOfVolume restricts the list to the containers that mount the volume. The
// footer draws an anonymous volume as the confirmation of `P` does; the request keeps the
// full name.
func (m Model) handleContainersOfVolume(msg ociresources.ContainersOfVolumeRequestMsg) (tea.Model, tea.Cmd) {
	return m.scopeTo(resourceScope{kind: scopeVolume, label: ociresources.VolumeLabel(msg.Volume)}, msg.Names)
}

// scopeTo restricts the list to the containers named, whatever their state.
//
// What the user typed or toggled before is dropped: it is not a reason to land on a list
// that hides what was asked for (the OCI view does the same for a search that hides an
// image it is asked to show). A second request replaces the first. The request may arrive
// before the first listing, the router builds this view in the same breath: the scope is
// then what that listing is shown through. Names the engine no longer lists show no row,
// and the table stays a table (Rule 139).
func (m Model) scopeTo(scope resourceScope, containerNames []string) (tea.Model, tea.Cmd) {
	m.dropFilters()
	names := make(map[string]bool, len(containerNames))
	for _, name := range containerNames {
		names[name] = true
	}
	m.scope = &scope
	m.containerTable.SetScope(func(c docker.Container) bool { return names[c.Name] })
	m.containerTable.GotoTop()
	return m, nil
}

// dropFilters turns every state token off, drops the search and ends the resource scope,
// without touching the cursor.
func (m *Model) dropFilters() {
	for _, label := range filterTokens {
		m.containerTable.SetTokenActive(label, false)
	}
	m.containerTable.FilterBar().ClearSearch()
	m.endScope()
}

// endScope lifts the resource restriction, if there is one.
func (m *Model) endScope() {
	if m.scope == nil {
		return
	}
	m.scope = nil
	m.containerTable.SetScope(nil)
}

// scopeLine is the derived footer text while the list is about one resource, empty
// otherwise. It is not a message: it has to stay as long as the scope does (Rule 128).
func (m Model) scopeLine() string {
	if m.scope == nil {
		return ""
	}
	label := sharedcomponents.Printable(m.scope.label)
	if m.scope.kind == scopeVolume {
		label = "volume " + label
	}
	return "Containers of " + label + " — z shows the running ones"
}
