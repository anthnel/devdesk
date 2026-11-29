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

// OC-39 (DEVDESK-850), criterion 2, the receiving half: `J` on an image of the OCI view opens
// this view filtered on the image's containers.
//
// The request is ociresources.ContainersOfImageRequestMsg{Image, Names}: the label of the image
// and the names of the containers created from it, stopped ones included, as the usage snapshot
// of the OCI view says them (the join is the ID of the image, never the reference a container
// prints: a container whose tag moved on shows the old ID, a podman one another spelling).
// Expected here:
//
//   - the table shows exactly those containers, whatever their state: the count of the `Used`
//     column counts stopped containers, and a view that opened on the running ones only would
//     show one row for a `2`;
//   - the filter outlives the 2 s refresh and a request that arrives before the first listing
//     (the router has just built the view);
//   - the footer names the image, so the user knows why the list is short;
//   - `z` ends it (it is the reset of every filter of this view: the running containers, no
//     bar), and a second request replaces the first, never adds to it;
//   - what the user had typed or toggled before does not hide the target, as the OCI view drops
//     a search that hides the image it was asked to show (focus.go);
//   - the key vocabulary of the view does not change (Rule 130).

// imageFixtures: three containers of nginx (one stopped), one of redis, one stopped postgres.
func imageFixtures() []docker.Container {
	return []docker.Container{
		{ID: "aaaa111122223333", Name: "web-ngx", Image: "nginx:1.27", State: "running"},
		{ID: "bbbb111122223333", Name: "api-ngx", Image: "nginx:1.27", State: "running"},
		{ID: "cccc111122223333", Name: "old-ngx", Image: "nginx:1.27", State: "exited", Facts: facts(0)},
		{ID: "dddd111122223333", Name: "cache-rd", Image: "redis:7", State: "running"},
		{ID: "eeee111122223333", Name: "db-pg", Image: "postgres:16", State: "exited", Facts: facts(0)},
	}
}

func nginxRequest() ociresources.ContainersOfImageRequestMsg {
	return ociresources.ContainersOfImageRequestMsg{Image: "nginx:1.27", Names: []string{"api-ngx", "old-ngx", "web-ngx"}}
}

// withImageFixtures is the view with the fixtures loaded, on the default filter (running only).
func withImageFixtures(t *testing.T) Model {
	t.Helper()
	return feed(t, newTestModel(t), ContainersListMsg{Containers: imageFixtures()})
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantNames(t *testing.T, m Model, want ...string) {
	t.Helper()
	if got := sorted(names(m)); !slices.Equal(got, sorted(want)) {
		t.Errorf("visible = %v, want %v", got, sorted(want))
	}
}

// The three containers of the image, the stopped one included, and no other: not the running
// redis, not the stopped postgres.
func TestAnImageRequestShowsExactlyThatImagesContainers(t *testing.T) {
	m := withImageFixtures(t)
	wantNames(t, m, "web-ngx", "api-ngx", "cache-rd") // setup: the default hides the stopped ones

	m = feed(t, m, nginxRequest())

	wantNames(t, m, "web-ngx", "api-ngx", "old-ngx")
}

// The router builds the view when `J` is pressed from the OCI view and sends the request in
// the same breath: the listing arrives after it, and the filter is what it is applied to.
func TestAnImageRequestBeforeTheFirstListingFiltersTheListing(t *testing.T) {
	m := feed(t, newTestModel(t), nginxRequest())
	m = feed(t, m, ContainersListMsg{Containers: imageFixtures()})

	wantNames(t, m, "web-ngx", "api-ngx", "old-ngx")
}

// The list is read again every 2 s: the filter is not a one-shot over the first listing.
func TestTheImageFilterSurvivesTheRefresh(t *testing.T) {
	m := feed(t, withImageFixtures(t), nginxRequest())

	refreshed := imageFixtures()
	refreshed = refreshed[1:] // web-ngx was removed
	refreshed = append(refreshed, docker.Container{ID: "ffff111122223333", Name: "new-rd", Image: "redis:7", State: "running"})
	m = feed(t, m, ContainersListMsg{Containers: refreshed})

	wantNames(t, m, "api-ngx", "old-ngx")
}

// The footer says which image the list is about, and nothing says it before.
func TestTheFooterNamesTheImage(t *testing.T) {
	m := withImageFixtures(t)
	if strings.Contains(footerText(m, 160), "nginx:1.27") {
		t.Fatal("setup: the footer names the image before any request")
	}

	m = feed(t, m, nginxRequest())

	if got := footerText(m, 160); !strings.Contains(got, "nginx:1.27") {
		t.Errorf("footer = %q, want it to name the image the list is filtered on", got)
	}
}

// `z` is the one reset of this view: it ends the image filter too and brings the view back to
// the running containers.
func TestZEndsTheImageFilter(t *testing.T) {
	m := feed(t, withImageFixtures(t), nginxRequest())
	wantNames(t, m, "web-ngx", "api-ngx", "old-ngx") // setup

	m = feed(t, m, testutil.Key("z"))

	wantNames(t, m, "web-ngx", "api-ngx", "cache-rd")
	if got := footerText(m, 160); strings.Contains(got, "nginx:1.27") {
		t.Errorf("footer = %q still names the image after z", got)
	}
}

// A second request replaces the first: the list is about one image at a time.
func TestASecondImageRequestReplacesTheFirst(t *testing.T) {
	m := feed(t, withImageFixtures(t), nginxRequest())

	m = feed(t, m, ociresources.ContainersOfImageRequestMsg{Image: "redis:7", Names: []string{"cache-rd"}})

	wantNames(t, m, "cache-rd")
	got := footerText(m, 160)
	if !strings.Contains(got, "redis:7") || strings.Contains(got, "nginx:1.27") {
		t.Errorf("footer = %q, want it to name redis:7 and no longer nginx:1.27", got)
	}
}

// What the user toggled or typed before does not hide the containers they asked for: here a
// state token that shows nothing (paused) and a confirmed search for another container.
func TestAnImageRequestIsNotHiddenByAnEarlierFilter(t *testing.T) {
	m := withImageFixtures(t)
	m = feed(t, m, testutil.Key("p"))         // paused only: nothing is paused
	m = feed(t, m, testutil.Key("/"))         // search...
	m = feed(t, m, testutil.Type("cache")...) // ...for a name the request does not name
	m = feed(t, m, testutil.Key("enter"))     // confirmed
	if len(names(m)) != 0 {
		t.Fatalf("setup: visible = %v, want nothing under paused + search", names(m))
	}

	m = feed(t, m, nginxRequest())

	wantNames(t, m, "web-ngx", "api-ngx", "old-ngx")
}

// Containers named by the request that the engine no longer lists are ignored; when none is
// listed the table stays a table, with a header and no row (Rule 139).
func TestAnImageRequestForContainersThatAreGoneShowsNoRow(t *testing.T) {
	m := feed(t, withImageFixtures(t), ociresources.ContainersOfImageRequestMsg{Image: "ghost:1", Names: []string{"gone-1", "gone-2"}})

	wantNames(t, m)
	if m.Render() == "" {
		t.Error("the view renders nothing: the table must stay, header and no row")
	}
}

// The cursor starts on the first row of the new list, not wherever the old list had it: an
// action pressed right after `J` must not land on a container of another image.
func TestTheCursorStartsOnTheFirstContainerOfTheImage(t *testing.T) {
	m := feed(t, withImageFixtures(t), testutil.Key("down"), testutil.Key("down"))

	m = feed(t, m, nginxRequest())

	c := m.getSelectedContainer()
	if c == nil || c.Name != "api-ngx" { // name ascending: api-ngx, old-ngx, web-ngx
		t.Errorf("selected = %v, want api-ngx, the first row of the filtered list", c)
	}
}

// Rule 130: the set of keys does not change because a filter is on, and `J` (go to the image
// of the row) keeps working on a filtered row.
func TestTheKeysDoNotChangeUnderAnImageFilter(t *testing.T) {
	before := withImageFixtures(t)
	after := feed(t, before, nginxRequest())

	a, b := testutil.ShortcutKeys(before.GetShortcuts()), testutil.ShortcutKeys(after.GetShortcuts())
	if !slices.Equal(a, b) {
		t.Errorf("the keys changed under the image filter: %v then %v", a, b)
	}
	if !testutil.ShortcutEnabled(after.GetShortcuts(), keymap.Jump) {
		t.Error("J is greyed on a row of the filtered list")
	}
}
