package containers

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-43 (DEVDESK-854), criterion 2, the receiving half: `J` on a volume of the OCI view opens
// this view filtered on the containers that mount it. It is OC-39's image filter for volumes,
// and the two are one mechanism: a scope "of a resource" over the table (datatable.SetScope),
// not a second copy of the logic.
//
// The request is the expected new type ociresources.ContainersOfVolumeRequestMsg{Volume, Names}:
// the name of the volume and the names of the containers that mount it, stopped ones included,
// as the usage snapshot of the OCI view says them. Expected here, all of it what image_filter_test.go
// asks of the image request:
//
//   - the table shows exactly those containers, whatever their state;
//   - the filter outlives the refresh and a request that arrives before the first listing;
//   - the footer names the volume (and says it is a volume, so the user knows why the list is short);
//   - `z` ends it; a request (of a volume or of an image) replaces the previous one, whichever
//     kind it was: the list is about one resource at a time, so the footer never names two;
//   - what the user typed or toggled before does not hide the target, and picking another
//     state filter afterwards ends the scope (as for an image);
//   - the key vocabulary does not change (Rule 130).

// volumeRequest: the volume "shared-data" is mounted by api-ngx and old-ngx (a stopped one).
func volumeRequest() ociresources.ContainersOfVolumeRequestMsg {
	return ociresources.ContainersOfVolumeRequestMsg{Volume: "shared-data", Names: []string{"api-ngx", "old-ngx"}}
}

func TestAVolumeRequestShowsExactlyTheContainersThatMountTheVolume(t *testing.T) {
	m := withImageFixtures(t)
	wantNames(t, m, "web-ngx", "api-ngx", "cache-rd") // setup: the default hides the stopped ones

	m = feed(t, m, volumeRequest())

	wantNames(t, m, "api-ngx", "old-ngx") // the stopped one included, no other
}

func TestAVolumeRequestBeforeTheFirstListingFiltersTheListing(t *testing.T) {
	m := feed(t, newTestModel(t), volumeRequest())
	m = feed(t, m, ContainersListMsg{Containers: imageFixtures()})

	wantNames(t, m, "api-ngx", "old-ngx")
}

func TestTheVolumeFilterSurvivesTheRefresh(t *testing.T) {
	m := feed(t, withImageFixtures(t), volumeRequest())

	refreshed := imageFixtures()[1:] // web-ngx was removed
	refreshed = append(refreshed, docker.Container{ID: "ffff111122223333", Name: "new-rd", Image: "redis:7", State: "running"})
	m = feed(t, m, ContainersListMsg{Containers: refreshed})

	wantNames(t, m, "api-ngx", "old-ngx")
}

func TestTheFooterNamesTheVolume(t *testing.T) {
	m := withImageFixtures(t)
	if strings.Contains(footerText(m, 160), "shared-data") {
		t.Fatal("setup: the footer names the volume before any request")
	}

	m = feed(t, m, volumeRequest())

	got := footerText(m, 160)
	if !strings.Contains(got, "shared-data") {
		t.Errorf("footer = %q, want it to name the volume the list is filtered on", got)
	}
	if !strings.Contains(strings.ToLower(got), "volume") {
		t.Errorf("footer = %q, want it to say the list is about a volume (the kind of resource is not guessable from a bare name)", got)
	}
}

func TestZEndsTheVolumeFilter(t *testing.T) {
	m := feed(t, withImageFixtures(t), volumeRequest())
	wantNames(t, m, "api-ngx", "old-ngx") // setup

	m = feed(t, m, testutil.Key("z"))

	wantNames(t, m, "web-ngx", "api-ngx", "cache-rd")
	if got := footerText(m, 160); strings.Contains(got, "shared-data") {
		t.Errorf("footer = %q still names the volume after z", got)
	}
}

// The list is about one resource at a time, whichever kind: a volume request replaces an image
// one and the other way round, and the footer never names both.
func TestARequestReplacesTheOneBeforeItWhateverItsKind(t *testing.T) {
	afterImage := feed(t, feed(t, withImageFixtures(t), nginxRequest()), volumeRequest())
	wantNames(t, afterImage, "api-ngx", "old-ngx")
	if got := footerText(afterImage, 160); !strings.Contains(got, "shared-data") || strings.Contains(got, "nginx:1.27") {
		t.Errorf("footer after image then volume = %q, want the volume only", got)
	}

	afterVolume := feed(t, feed(t, withImageFixtures(t), volumeRequest()), nginxRequest())
	wantNames(t, afterVolume, "web-ngx", "api-ngx", "old-ngx")
	if got := footerText(afterVolume, 160); !strings.Contains(got, "nginx:1.27") || strings.Contains(got, "shared-data") {
		t.Errorf("footer after volume then image = %q, want the image only", got)
	}

	twice := feed(t, feed(t, withImageFixtures(t), volumeRequest()),
		ociresources.ContainersOfVolumeRequestMsg{Volume: "other", Names: []string{"cache-rd"}})
	wantNames(t, twice, "cache-rd")
	if got := footerText(twice, 160); !strings.Contains(got, "other") || strings.Contains(got, "shared-data") {
		t.Errorf("footer after two volumes = %q, want the second only", got)
	}

	// z after a replacement ends the scope entirely (nothing of the first one comes back).
	wantNames(t, feed(t, afterImage, testutil.Key("z")), "web-ngx", "api-ngx", "cache-rd")
}

func TestAVolumeRequestIsNotHiddenByAnEarlierFilter(t *testing.T) {
	m := withImageFixtures(t)
	m = feed(t, m, testutil.Key("p"))
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("cache")...)
	m = feed(t, m, testutil.Key("enter"))
	if len(names(m)) != 0 {
		t.Fatalf("setup: visible = %v, want nothing under paused + search", names(m))
	}

	m = feed(t, m, volumeRequest())

	wantNames(t, m, "api-ngx", "old-ngx")
}

// Picking another state filter afterwards ends the scope, as for an image: it would hide it.
func TestAStateFilterEndsTheVolumeScope(t *testing.T) {
	m := feed(t, withImageFixtures(t), volumeRequest())
	if !strings.Contains(footerText(m, 160), "shared-data") {
		t.Fatal("setup: the footer does not name the volume the list is scoped on")
	}

	m = feed(t, m, testutil.Key("s")) // stopped

	if got := footerText(m, 160); strings.Contains(got, "shared-data") {
		t.Errorf("footer = %q still names the volume after another filter was picked", got)
	}
	wantNames(t, m, "old-ngx", "db-pg") // the stopped ones, whichever resource they belong to
}

func TestAVolumeRequestForContainersThatAreGoneShowsNoRow(t *testing.T) {
	m := feed(t, withImageFixtures(t), ociresources.ContainersOfVolumeRequestMsg{Volume: "ghost", Names: []string{"gone-1"}})

	wantNames(t, m)
	if m.Render() == "" {
		t.Error("the view renders nothing: the table must stay, header and no row (Rule 139)")
	}
}

func TestTheCursorStartsOnTheFirstContainerOfTheVolume(t *testing.T) {
	m := feed(t, withImageFixtures(t), testutil.Key("down"), testutil.Key("down"))

	m = feed(t, m, volumeRequest())

	c := m.getSelectedContainer()
	if c == nil || c.Name != "api-ngx" { // name ascending: api-ngx, old-ngx
		t.Errorf("selected = %v, want api-ngx, the first row of the filtered list", c)
	}
}

func TestTheKeysDoNotChangeUnderAVolumeFilter(t *testing.T) {
	before := withImageFixtures(t)
	after := feed(t, before, volumeRequest())

	a, b := testutil.ShortcutKeys(before.GetShortcuts()), testutil.ShortcutKeys(after.GetShortcuts())
	if !slices.Equal(a, b) {
		t.Errorf("the keys changed under the volume filter: %v then %v", a, b)
	}
	if !testutil.ShortcutEnabled(after.GetShortcuts(), keymap.Jump) {
		t.Error("J is greyed on a row of the filtered list")
	}
}

// An anonymous volume (64 lowercase hex digits) is named in the footer as the confirmation of
// `P` names it, its first 12 digits and `(anonymous)`, never by the whole name.
func TestTheFooterDrawsAnAnonymousVolumeShortened(t *testing.T) {
	anon := strings.Repeat("0f9e", 16)
	m := feed(t, withImageFixtures(t), ociresources.ContainersOfVolumeRequestMsg{Volume: anon, Names: []string{"api-ngx"}})

	got := footerText(m, 160)
	if !strings.Contains(got, anon[:12]+"… (anonymous)") {
		t.Errorf("footer = %q, want %q", got, anon[:12]+"… (anonymous)")
	}
	if strings.Contains(got, anon) {
		t.Errorf("footer = %q carries the whole anonymous name", got)
	}
	wantNames(t, m, "api-ngx")
}
