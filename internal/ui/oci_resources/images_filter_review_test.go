package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// A jump from Containers to an image the active token hides lifts the token and lands on
// the row, without saying the image is gone (the same rule as a search that hides it).
func TestFocusImageDropsATokenThatHidesTheTarget(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, key := range []string{"u", "d"} {
			m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key(key))

			// nginx is used and tagged: neither `u` nor `d` shows it.
			m = feed(t, m, FocusImageRequestMsg{Image: "nginx:1.27"})

			if img := m.getSelectedImage(); img == nil || img.ID != imgNginx {
				t.Errorf("%s: selected = %v, want nginx:1.27", key, img)
			}
			if text := m.footer.Text(); text != "" {
				t.Errorf("%s: footer = %q, want nothing: the image is listed", key, text)
			}
			for _, label := range imageFilterTokens {
				if m.imageTable.IsTokenActive(label) {
					t.Errorf("%s: token %q is still on", key, label)
				}
			}
		}
	})
}

// A token that does not hide the target stays on.
func TestFocusImageKeepsATokenThatShowsTheTarget(t *testing.T) {
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), oc40Images()), testutil.Key("u"))

	m = feed(t, m, FocusImageRequestMsg{Image: "cache:v2"})

	if img := m.getSelectedImage(); img == nil || img.ID != imgFree {
		t.Errorf("selected = %v, want cache:v2", img)
	}
	if !m.imageTable.IsTokenActive(filterTokenUnused) {
		t.Error("the unused token was dropped although it shows the target")
	}
}

// An image that is not listed still says so, tokens or not.
func TestFocusImageStillWarnsForAMissingImageWithATokenOn(t *testing.T) {
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), oc40Images()), testutil.Key("u"))

	m = feed(t, m, FocusImageRequestMsg{Image: "gone:v9"})

	if m.footer.Text() == "" {
		t.Error("no footer message for an image that is not listed")
	}
}

// Nothing listed is nothing read: with a token on and no image, the header does not say
// `Reclaimable 0 B`, and `u` does not warn about a usage there is nothing to read for.
func TestReclaimableIsNotShownWithNoImageListed(t *testing.T) {
	engineWith(t, pinEngine(t, engine.Docker), usageReplies(pinEngine(t, engine.Docker), usageMachine()))
	for name, m := range map[string]Model{
		"no usage":   wideModel(t, nil),
		"usage read": withUsage(t, wideModel(t, nil)),
	} {
		for _, key := range []string{"u", "d"} {
			on := feed(t, m, testutil.Key(key))
			if got, ok := oc40Header(on, "Reclaimable"); ok {
				t.Errorf("%s, %s: Reclaimable = %q with no image listed", name, key, got)
			}
		}
	}
}
