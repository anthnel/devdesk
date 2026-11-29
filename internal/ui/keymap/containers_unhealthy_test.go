package keymap

import (
	"slices"
	"testing"
)

// OC-35 (DEVDESK-833), criterion 2: `u` is the unhealthy filter of Containers, cumulative with
// r p s t, reset by z. A lowercase letter is a filter local to its view, and only a letter
// declared in localToggles may be bound (TestEveryLowercaseBindingIsDeclared): the declaration
// has to name it before the view binds it.
func TestContainersDeclaresTheUnhealthyFilterKey(t *testing.T) {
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
		for _, key := range []string{"r", "p", "s", "t", "u", "z"} {
			if !slices.Contains(surface.Keys, key) {
				t.Errorf("%s does not declare %q; declares %v", surface.Name, key, surface.Keys)
			}
		}
	}
}

// `u` is the UDP filter of the ports tab and the unhealthy filter of Containers: a toggle changes
// nothing, so one letter serves both surfaces without contradiction (the same argument as `l`).
// Declaring it for Containers must not take it from netdiag, and must not spread it to a surface
// that does not use it: the Images tab of the OCI view uses it for unused images (OC-40).
func TestTheUnhealthyKeyIsDeclaredWhereItIsUsedAndNowhereElse(t *testing.T) {
	var declaring []string
	for _, surface := range LocalToggles() {
		if slices.Contains(surface.Keys, "u") {
			declaring = append(declaring, surface.Name)
		}
	}
	slices.Sort(declaring)
	if want := []string{"containers", "netdiag/ports", "oci/images"}; !slices.Equal(declaring, want) {
		t.Errorf("`u` is declared by %v, want exactly %v", declaring, want)
	}
	if IsAction("u") {
		t.Error("`u` is an action: it would stop being a local toggle")
	}
}
