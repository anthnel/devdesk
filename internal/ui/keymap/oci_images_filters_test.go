package keymap

import (
	"slices"
	"testing"
)

// OC-40 (DEVDESK-851), criterion 1: `u` (unused), `d` (dangling) and `z` (reset) are the
// filters of the Images tab of the OCI view. A lowercase letter is a filter local to its
// surface, and only a letter declared in localToggles may be bound
// (TestEveryLowercaseBindingIsDeclared): the declaration has to name them before the view
// binds them. The surface is named "oci/images"; it covers the files of the OCI view that
// are not the registry browser's (which keeps its own, longer prefix and its one letter, `r`).
func TestOCIImagesDeclaresItsFilterKeys(t *testing.T) {
	for _, path := range []string{
		"internal/ui/oci_resources/keys.go",
		"internal/ui/oci_resources/view.go",
		"internal/ui/oci_resources/update.go",
		"internal/ui/oci_resources/images.go",
	} {
		surface, ok := SurfaceFor(path)
		if !ok {
			t.Fatalf("no surface covers %s", path)
		}
		if surface.Name != "oci/images" {
			t.Fatalf("%s is covered by %q, want oci/images", path, surface.Name)
		}
		for _, key := range []string{"u", "d", "z"} {
			if !slices.Contains(surface.Keys, key) {
				t.Errorf("%s does not declare %q; declares %v", surface.Name, key, surface.Keys)
			}
		}
	}
}

// The registry browser keeps its own surface and its one letter: the Images filters do not
// spread to it, and declaring them for the tab must not take `r` from the browser.
func TestTheRegistryBrowserKeepsItsSurface(t *testing.T) {
	for _, path := range []string{
		"internal/ui/oci_resources/browser_keys.go",
		"internal/ui/oci_resources/browser_images.go",
	} {
		surface, ok := SurfaceFor(path)
		if !ok || surface.Name != "oci/browser" {
			t.Fatalf("%s is covered by %q (found %v), want oci/browser", path, surface.Name, ok)
		}
		if !slices.Contains(surface.Keys, "r") {
			t.Errorf("oci/browser lost `r`: %v", surface.Keys)
		}
		for _, key := range []string{"u", "d", "z"} {
			if slices.Contains(surface.Keys, key) {
				t.Errorf("oci/browser declares %q, a filter of the Images tab", key)
			}
		}
	}
}

// `d` is declared by the Images tab and, since GG-40, by the viewer (the layout of a diff: a surface
// declares its own, and the Images tab's dangling filter is not that); `u` by the three that use it
// (a toggle changes nothing, so one letter serves several surfaces); none of the three is an
// action.
func TestTheImagesFilterKeysAreDeclaredWhereTheyAreUsedAndNowhereElse(t *testing.T) {
	declaring := func(key string) []string {
		var out []string
		for _, surface := range LocalToggles() {
			if slices.Contains(surface.Keys, key) {
				out = append(out, surface.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	if got, want := declaring("d"), []string{"oci/images", "viewer"}; !slices.Equal(got, want) {
		t.Errorf("`d` is declared by %v, want exactly %v", got, want)
	}
	if got, want := declaring("u"), []string{"containers", "netdiag/ports", "oci/images"}; !slices.Equal(got, want) {
		t.Errorf("`u` is declared by %v, want exactly %v", got, want)
	}
	for _, key := range []string{"u", "d", "z"} {
		if IsAction(key) {
			t.Errorf("`%s` is an action: it would stop being a local toggle", key)
		}
	}
}
