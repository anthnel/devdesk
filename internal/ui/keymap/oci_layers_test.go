package keymap

import (
	"slices"
	"testing"
)

// OC-41 (DEVDESK-852): `m` reveals the masked values of the Layers level of an image in the
// OCI view. It is a display toggle, local to the surface, so the declaration comes with the
// binding (TestEveryLowercaseBindingIsDeclared). `m` already means "masked values" in the
// viewer and "medium severity" in security: each surface declares its own, and the letters the
// Images tab already declares stay.
func TestOCIImagesDeclaresTheLayersMaskKey(t *testing.T) {
	for _, path := range []string{
		"internal/ui/oci_resources/keys.go",
		"internal/ui/oci_resources/view.go",
		"internal/ui/oci_resources/image_layers.go",
	} {
		surface, ok := SurfaceFor(path)
		if !ok || surface.Name != "oci/images" {
			t.Fatalf("%s is covered by %q (found %v), want oci/images", path, surface.Name, ok)
		}
		for _, key := range []string{"m", "u", "d", "z"} {
			if !slices.Contains(surface.Keys, key) {
				t.Errorf("oci/images does not declare %q; declares %v", key, surface.Keys)
			}
		}
	}
	if IsAction("m") {
		t.Error("`m` is an action: it would stop being a local toggle")
	}
}

// The registry browser's files keep their one letter: the mask toggle is the Layers level's.
func TestTheLayersMaskKeyDoesNotSpreadToTheRegistryBrowser(t *testing.T) {
	surface, ok := SurfaceFor("internal/ui/oci_resources/browser_keys.go")
	if !ok || surface.Name != "oci/browser" {
		t.Fatalf("browser_keys.go is covered by %q (found %v), want oci/browser", surface.Name, ok)
	}
	if slices.Contains(surface.Keys, "m") {
		t.Errorf("oci/browser declares m: %v", surface.Keys)
	}
}
