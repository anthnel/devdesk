package keymap

import (
	"slices"
	"testing"
)

// OC-57 (DEVDESK-872), criterion 1: `g` groups the containers of Containers by Compose project.
// A lowercase letter is a display toggle local to its view, and only a letter declared in
// localToggles may be bound (TestEveryLowercaseBindingIsDeclared): the declaration has to name
// it before the view binds it. `g` means something else on four other surfaces (go to in the
// viewer, find in workspaces and the forge explorer, group by fix in the :sec results), and a
// toggle changes nothing, so each surface declares its own without contradiction.
func TestContainersDeclaresTheGroupByProjectKey(t *testing.T) {
	for _, path := range []string{
		"internal/ui/containers/update.go",
		"internal/ui/containers/model.go",
		"internal/ui/containers/view.go",
	} {
		surface, ok := SurfaceFor(path)
		if !ok {
			t.Fatalf("no surface covers %s", path)
		}
		if surface.Name != "containers" {
			t.Fatalf("%s is covered by %q, want containers", path, surface.Name)
		}
		if !slices.Contains(surface.Keys, "g") {
			t.Errorf("%s does not declare \"g\"; declares %v", surface.Name, surface.Keys)
		}
		// The six it already had are still there.
		for _, key := range []string{"r", "p", "s", "t", "u", "z"} {
			if !slices.Contains(surface.Keys, key) {
				t.Errorf("%s lost %q; declares %v", surface.Name, key, surface.Keys)
			}
		}
	}
}

// `g` is declared by Containers and by the four surfaces that already had their own, and by no
// other: declaring it for Containers must not spread it to the OCI view, the ports tab or the
// registry browser, and must not take it from the others. It stays a toggle, not an action.
func TestTheGroupKeyIsDeclaredWhereItIsUsedAndNowhereElse(t *testing.T) {
	var declaring []string
	for _, surface := range LocalToggles() {
		if slices.Contains(surface.Keys, "g") {
			declaring = append(declaring, surface.Name)
		}
	}
	slices.Sort(declaring)
	want := []string{"containers", "forge/explorer", "security/findings", "viewer", "workspaces"}
	if !slices.Equal(declaring, want) {
		t.Errorf("`g` is declared by %v, want exactly %v", declaring, want)
	}
	if IsAction("g") {
		t.Error("`g` is an action: it would stop being a local toggle")
	}
	for _, path := range []string{"internal/ui/netdiag/ports_model.go", "internal/ui/oci_resources/model.go", "internal/ui/oci_resources/browser_model.go"} {
		if surface, ok := SurfaceFor(path); ok && slices.Contains(surface.Keys, "g") {
			t.Errorf("%s declares g for %s", surface.Name, path)
		}
	}
}
