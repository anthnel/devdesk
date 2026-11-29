package ociresources

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-40 (DEVDESK-851): the Images tab filters the unused and the dangling images, and says
// how much the unused ones hold.
//
// Expected, written from the criteria and the plan, not read back from the code:
//
//   - `u` and `d` are two toggle tokens of the Images table (labels `unused` and `dangling`,
//     lowercase like the `r p s t u` of Containers), cumulative (OR) and reset by `z`. With no
//     token on, every image shows (unlike Containers there is no default state). They are
//     local toggles: they change nothing on the engine, and the engine is asked for nothing;
//   - UNUSED comes from the usage snapshot the view already holds for `D` and the Used
//     column (OC-25, OC-39): `UsedKnown && Used == 0`. An unknown usage (never read, last read
//     failed) never classifies an image unused (fail closed). `Image.Containers` is not read;
//   - DANGLING is `<none>:<none>` (isDangling), whatever the usage says: `d` does not depend
//     on the snapshot;
//   - pressing `u` with no usage read says so at level Warn (usageNotAvailableSentence, the
//     sentence `J` already uses for the same state: PROPOSED, to be confirmed). The token is
//     still turned on, the table shows no row (nothing is known to be unused) and stays a
//     table (Rule 139);
//   - the header shows `Reclaimable <size>` while a token is on: the sum of Image.Size (the
//     content size, an upper bound since layers are shared, the figure OC-27 already adds up
//     for `P`) of the unused images shown, through formatBytes, and only when every counted
//     image has a size above zero;
//   - `z` turns both tokens off and drops the search, like `z` of Containers; the cursor goes
//     to the top on every toggle;
//   - `u`, `d` and `z` are keys of the Images tab only, and typed into the search field they
//     are text (Rule 111).
//
// The engine is the test binary answering as docker or podman (fakecli, strict).

const (
	imgGhost = "e6e6e6e6e6e6" // <none>:<none>, used by nobody, 700 MB
	imgOld   = "e7e7e7e7e7e7" // old:1, used by nobody, 1 GB
)

// oc40Images is usedImages() with a content size each and two more images nobody uses:
// the unused ones are cache:v2 (1.5 GB), old:1 (1 GB) and the untagged ghost (700 MB), which
// add up to 3.2 GB; the untagged `tmp` image is dangling and used (by tmp).
func oc40Images() []docker.Image {
	imgs := usedImages()
	sizes := map[string]int64{
		imgNginx: 190e6, imgRedis: 120e6, imgPostgres: 420e6, imgNoTag: 50e6, imgFree: 1500e6,
	}
	for i := range imgs {
		imgs[i].Size = sizes[imgs[i].ID]
	}
	return append(imgs,
		docker.Image{ID: imgGhost, Repository: "<none>", Tag: "<none>", Size: 700e6},
		docker.Image{ID: imgOld, Repository: "old", Tag: "1", Size: 1000e6},
	)
}

// oc40Model is the Images tab on the machine of usageMachine(), the usage read from the fake
// engine, wide enough for every column.
func oc40Model(t *testing.T, shape engine.Shape, images []docker.Image) Model {
	t.Helper()
	engineWith(t, shape, usageReplies(shape, usageMachine()))
	return withUsage(t, wideModel(t, images))
}

// oc40NoUsageModel never read the usage.
func oc40NoUsageModel(t *testing.T, images []docker.Image) Model {
	t.Helper()
	engineWith(t, pinEngine(t, engine.Docker), usageReplies(pinEngine(t, engine.Docker), usageMachine()))
	return wideModel(t, images)
}

// shownIDs is the IDs of the rows the Images table shows, sorted.
func shownIDs(m Model) []string {
	var ids []string
	for _, r := range m.imageTable.Visible() {
		ids = append(ids, r.Image.ID)
	}
	slices.Sort(ids)
	return ids
}

func sortedIDs(ids ...string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func wantShown(t *testing.T, m Model, want ...string) {
	t.Helper()
	if got := shownIDs(m); !slices.Equal(got, sortedIDs(want...)) {
		t.Errorf("rows shown = %v, want %v", got, sortedIDs(want...))
	}
}

// headerValue is the value of a header field of the Images tab, and whether it is there.
func oc40Header(m Model, key string) (string, bool) {
	for _, info := range m.GetHeaderInfo("") {
		if info.Key == key {
			return info.Value, true
		}
	}
	return "", false
}

func allOc40IDs() []string {
	return []string{imgNginx, imgRedis, imgPostgres, imgNoTag, imgFree, imgGhost, imgOld}
}

// ── Criterion 1: u, d, cumulative, z ────────────────────────────────────────

// With no token on, every image shows: a toggle filter is something the user turns on.
func TestNoTokenShowsEveryImage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		wantShown(t, oc40Model(t, shape, oc40Images()), allOc40IDs()...)
	})
}

// `u` shows the images the usage says nobody uses, stopped containers counted: postgres is
// used by `db`, which is stopped, so it is not unused. The one image `tmp` runs is used even
// though it is untagged.
func TestUShowsTheUnusedImages(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key("u"))

		wantShown(t, m, imgFree, imgOld, imgGhost)
	})
}

// `d` shows the dangling images, used or not: the reference says it, not the usage.
func TestDShowsTheDanglingImages(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key("d"))

		wantShown(t, m, imgNoTag, imgGhost)
	})
}

// `d` does not depend on the usage: it works the same when the usage was never read and when
// the last read failed.
func TestDDoesNotNeedTheUsage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		cases := map[string]Model{
			"never read":  wideModel(t, oc40Images()),
			"read failed": feed(t, wideModel(t, oc40Images()), ContainerUsageMsg{Err: errors.New("engine away")}),
		}
		for name, m := range cases {
			t.Run(name, func(t *testing.T) {
				m = feed(t, m, testutil.Key("d"))

				wantShown(t, m, imgNoTag, imgGhost)
				if text := m.footer.Text(); text != "" {
					t.Errorf("footer = %q after `d`, want nothing: it does not read the usage", text)
				}
			})
		}
	})
}

// u and d are cumulative, OR like `r p s t u` of Containers: `u` then `d` shows the images
// that are unused or dangling, the used dangling one included.
func TestUAndDAreCumulative(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key("u"), testutil.Key("d"))

		wantShown(t, m, imgFree, imgOld, imgGhost, imgNoTag)
	})
}

// Pressing a token again turns it off; with both off the list is whole again.
func TestATokenIsATogglePressedAgain(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key("u"), testutil.Key("d"), testutil.Key("u"))
		wantShown(t, m, imgNoTag, imgGhost) // d alone

		m = feed(t, m, testutil.Key("d"))
		wantShown(t, m, allOc40IDs()...)
	})
}

// z turns every token off, from any combination.
func TestZTurnsTheTokensOff(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, keys := range [][]string{{"u"}, {"d"}, {"u", "d"}} {
			m := oc40Model(t, shape, oc40Images())
			for _, k := range keys {
				m = feed(t, m, testutil.Key(k))
			}
			if len(shownIDs(m)) == len(allOc40IDs()) {
				t.Fatalf("setup: %v filtered nothing, the reset proves nothing", keys)
			}

			m = feed(t, m, testutil.Key("z"))

			wantShown(t, m, allOc40IDs()...)
			if _, ok := oc40Header(m, "Reclaimable"); ok {
				t.Errorf("after %v then z the header still says Reclaimable: no filter is on", keys)
			}
		}
	})
}

// z also drops a confirmed search, as it does in Containers: it puts the tab back where it
// opens.
func TestZAlsoDropsTheSearch(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("u"), testutil.Key("/"))
	m = feed(t, m, testutil.Type("cache")...)
	m = feed(t, m, testutil.Key("enter"))
	wantShown(t, m, imgFree)

	m = feed(t, m, testutil.Key("z"))

	if q := m.imageTable.FilterBar().SearchQuery(); q != "" {
		t.Errorf("search query = %q after z, want it dropped", q)
	}
	wantShown(t, m, allOc40IDs()...)
}

// A toggle takes the cursor to the top, as in Containers: the list under it is not the one the
// user was looking at.
func TestATokenGoesToTheTop(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("end"))
	if sel, _ := m.imageTable.Selected(); sel.Image.ID == m.imageTable.Visible()[0].Image.ID {
		t.Fatal("setup: the cursor is already on the first row")
	}

	m = feed(t, m, testutil.Key("u"))

	sel, ok := m.imageTable.Selected()
	if !ok || sel.Image.ID != m.imageTable.Visible()[0].Image.ID {
		t.Errorf("selected = %q, want the first visible row %q", sel.Image.ID, m.imageTable.Visible()[0].Image.ID)
	}
}

// ── The tokens are shown, and nothing asks the engine ───────────────────────

// The filter bar names the token that is on (Rule 136): the state of a toggle is on screen,
// not in a word of the header.
func TestTheBarNamesTheActiveTokens(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	if strings.Contains(strings.ToLower(ansi.Strip(screenOf(m))), "unused") {
		t.Fatal("setup: the screen names `unused` before the token is on")
	}

	for key, label := range map[string]string{"u": "unused", "d": "dangling"} {
		on := feed(t, m, testutil.Key(key))
		if !strings.Contains(strings.ToLower(ansi.Strip(screenOf(on))), label) {
			t.Errorf("after %s the screen does not name %q:\n%s", key, label, ansi.Strip(on.RenderFooter(180)))
		}
		if !on.imageTable.IsTokenActive(label) {
			t.Errorf("after %s the token %q is not active", key, label)
		}
	}
}

// Nothing is asked of the engine: no `ps --filter ancestor=`, no inspect per image, no read of
// `Image.Containers`. The journal holds the two reads of the usage, taken before the keys.
func TestTheTokensAskTheEngineForNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
		m := withUsage(t, wideModel(t, oc40Images()))
		before := len(fake.Invocations())
		if before != 2 {
			t.Fatalf("setup: the usage read made %d invocations, want 2", before)
		}

		for _, key := range []string{"u", "d", "u", "z", "d", "z"} {
			m = feed(t, m, testutil.Key(key))
		}
		_ = feed(t, m, ImagesListMsg{Images: oc40Images()}) // a refresh of the list re-applies the tokens

		if n := len(fake.Invocations()); n != before {
			t.Errorf("the engine was started %d times by the tokens, want none", n-before)
		}
	})
}

// A refresh of the list keeps the filter on and re-applies it.
func TestARefreshKeepsTheTokens(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("u"))

	m = feed(t, m, ImagesListMsg{Images: oc40Images()})
	wantShown(t, m, imgFree, imgOld, imgGhost)

	// An image that gets used is not unused any more at the next usage read.
	used := append(usageMachine(), usageCtr{id: ociID(40), name: "late", image: imgOld, networks: []string{"bridge"}})
	engineWith(t, pinEngine(t, engine.Docker), usageReplies(pinEngine(t, engine.Docker), used))
	m = withUsage(t, m)
	wantShown(t, m, imgFree, imgGhost)
}

// ── Fail closed: an unknown usage never makes an image unused ───────────────

// With no usage read, `u` shows no image (none is known to be unused), says why at level
// Warn, and the table stays a table (Rule 139). The same when the last read failed.
func TestUWithAnUnknownUsageClassifiesNothingAndSaysSo(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		cases := map[string]Model{
			"never read":  wideModel(t, oc40Images()),
			"read failed": feed(t, wideModel(t, oc40Images()), ContainerUsageMsg{Err: errors.New("engine away")}),
			"read failed after a good one": feed(t, withUsage(t, wideModel(t, oc40Images())),
				ContainerUsageMsg{Err: errors.New("engine away")}),
		}
		for name, m := range cases {
			t.Run(name, func(t *testing.T) {
				m = feed(t, m, testutil.Key("u"))

				wantShown(t, m) // not one row: nothing is known to be unused
				footerIs(t, m, components.LevelWarning, usageNotAvailableSentence)
				out := ansi.Strip(m.Render())
				if !strings.Contains(out, "Name") {
					t.Errorf("the table lost its header with no row (Rule 139):\n%s", out)
				}
			})
		}
	})
}

// With a usage read, `u` says nothing: there is nothing to warn about.
func TestUWithAKnownUsageSaysNothing(t *testing.T) {
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), oc40Images()), testutil.Key("u"))
	if text := m.footer.Text(); text != "" {
		t.Errorf("footer = %q after `u` with a usage read, want nothing", text)
	}
}

// `u` and `d` together on an unknown usage: only the dangling images show (that one is the
// reference's), and the Warn is still said, since `u` shows nothing of its own.
func TestUAndDOnAnUnknownUsageShowTheDanglingOnes(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	m := oc40NoUsageModel(t, oc40Images())

	m = feed(t, m, testutil.Key("d"), testutil.Key("u"))

	wantShown(t, m, imgNoTag, imgGhost)
	footerIs(t, m, components.LevelWarning, usageNotAvailableSentence)
}

// The usage arriving later fills the filter in: the token was on, the rows appear.
func TestTheUsageArrivingFillsAnActiveUnusedFilter(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	m := oc40NoUsageModel(t, oc40Images())
	m = feed(t, m, testutil.Key("u"))
	wantShown(t, m)

	m = withUsage(t, m)

	wantShown(t, m, imgFree, imgOld, imgGhost)
}

// A usage that goes away (the next read failed) takes the unused images with it: they are
// unknown again, not unused.
func TestAFailedReadEmptiesTheUnusedFilter(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("u"))
	wantShown(t, m, imgFree, imgOld, imgGhost)

	m = feed(t, m, ContainerUsageMsg{Err: errors.New("engine away")})

	wantShown(t, m)
}

// A pull in progress has a placeholder row with no ID: its usage is not known, so it is not
// unused, and it is not dangling either.
func TestAPullPlaceholderIsNeitherUnusedNorDangling(t *testing.T) {
	m := pulling(t, oc40Model(t, pinEngine(t, engine.Docker), oc40Images()), "registry.example.com/new:v1")
	for _, key := range []string{"u", "d"} {
		on := feed(t, m, testutil.Key(key))
		for _, r := range on.imageTable.Visible() {
			if r.Image.ID == "" {
				t.Errorf("%s shows the placeholder row of a pull", key)
			}
		}
	}
}

// ── Criterion 2: Reclaimable ────────────────────────────────────────────────

// While `u` is on, the header says what the unused images hold: 1.5 GB + 1 GB + 700 MB.
func TestTheHeaderSaysWhatTheUnusedImagesHold(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key("u"))

		got, ok := oc40Header(m, "Reclaimable")
		if !ok {
			t.Fatalf("no Reclaimable in the header: %v", m.GetHeaderInfo(""))
		}
		if got != "3.2 GB" {
			t.Errorf("Reclaimable = %q, want %q", got, "3.2 GB")
		}
	})
}

// `u` and `d` together: the dangling image a container uses is shown, and is not reclaimable.
func TestReclaimableCountsOnlyTheUnusedOnesOfThoseShown(t *testing.T) {
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), oc40Images()), testutil.Key("u"), testutil.Key("d"))

	wantShown(t, m, imgFree, imgOld, imgGhost, imgNoTag)
	if got, _ := oc40Header(m, "Reclaimable"); got != "3.2 GB" {
		t.Errorf("Reclaimable = %q, want %q: the used dangling image (50 MB) must not count", got, "3.2 GB")
	}
}

// No filter, no Reclaimable: the field belongs to the filtered list. Not on the other tabs.
func TestReclaimableIsAbsentWithoutAFilter(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	if got, ok := oc40Header(m, "Reclaimable"); ok {
		t.Errorf("Reclaimable = %q with no filter on", got)
	}

	m = feed(t, m, testutil.Key("u"))
	for _, tab := range []ociTab{tabNetworks, tabVolumes, tabRegistries} {
		other := onTab(t, m, tab)
		for _, info := range other.GetHeaderInfo("") {
			if info.Key == "Reclaimable" {
				t.Errorf("tab %d shows Reclaimable", tab)
			}
		}
	}
}

// A sum with a missing term is not an upper bound: when the size of one counted image is not
// readable (not above zero, the OC-27 rule) the header says nothing rather than a figure that
// is too low. What it says instead is the coder's, see the report.
func TestReclaimableIsNotShownWhenASizeIsUnreadable(t *testing.T) {
	images := oc40Images()
	for i := range images {
		if images[i].ID == imgOld {
			images[i].Size = 0
		}
	}
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), images), testutil.Key("u"))

	if got, ok := oc40Header(m, "Reclaimable"); ok {
		t.Errorf("Reclaimable = %q although the size of old:1 is unknown", got)
	}
}

// An unknown size outside what is counted does not hide the figure: the 0 of the used
// dangling image is not in the sum.
func TestReclaimableIgnoresTheSizeOfAnImageItDoesNotCount(t *testing.T) {
	images := oc40Images()
	for i := range images {
		if images[i].ID == imgNoTag {
			images[i].Size = 0
		}
	}
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), images), testutil.Key("u"), testutil.Key("d"))

	if got, _ := oc40Header(m, "Reclaimable"); got != "3.2 GB" {
		t.Errorf("Reclaimable = %q, want %q: tmp's image is used, its size is not counted", got, "3.2 GB")
	}
}

// With an unknown usage no image is counted unused: no Reclaimable figure either (never a
// 0 B that would say there is nothing to free).
func TestReclaimableIsNotShownOnAnUnknownUsage(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	m := feed(t, oc40NoUsageModel(t, oc40Images()), testutil.Key("u"))

	if got, ok := oc40Header(m, "Reclaimable"); ok {
		t.Errorf("Reclaimable = %q although no image is known to be unused", got)
	}
}

// ── Criterion 3: no result, the table stays a table ─────────────────────────

// Every image is used: `u` shows no row, the header still counts, and the body is the table
// with its header (Rule 139).
func TestAFilterWithNoResultIsStillATable(t *testing.T) {
	var used []docker.Image
	for _, img := range oc40Images() {
		if img.ID == imgNginx || img.ID == imgRedis || img.ID == imgPostgres {
			used = append(used, img)
		}
	}
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), used), testutil.Key("u"))

	wantShown(t, m)
	out := ansi.Strip(m.Render())
	for _, title := range []string{"Name", "Used", "Created"} {
		if !strings.Contains(out, title) {
			t.Errorf("the empty table has no %q header:\n%s", title, out)
		}
	}
	for _, name := range []string{"nginx", "redis", "postgres"} {
		if strings.Contains(out, name) {
			t.Errorf("the body shows %q, which the filter hides", name)
		}
	}
	if v, _ := oc40Header(m, "Images"); v != "0" {
		t.Errorf("Images = %q, want 0", v)
	}
}

// ── Interactions: the search, J, the other tabs ─────────────────────────────

// The search narrows what the tokens show (AND): `u` then `/cache` leaves cache:v2.
func TestTheSearchNarrowsTheTokens(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("u"), testutil.Key("/"))
	m = feed(t, m, testutil.Type("cache")...)
	m = feed(t, m, testutil.Key("enter"))

	wantShown(t, m, imgFree)

	// A used image that matches the query is not let in by it.
	m = oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("u"), testutil.Key("/"))
	m = feed(t, m, testutil.Type("nginx")...)
	m = feed(t, m, testutil.Key("enter"))
	wantShown(t, m)
}

// In the search field `u`, `d` and `z` are text, not toggles (Rule 111).
func TestTheTokenKeysAreTextInTheSearchField(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("udz")...)
	m = feed(t, m, testutil.Key("enter"))

	if q := m.imageTable.FilterBar().SearchQuery(); q != "udz" {
		t.Errorf("search query = %q, want %q: the letters were typed", q, "udz")
	}
	for _, label := range []string{"unused", "dangling"} {
		if m.imageTable.IsTokenActive(label) {
			t.Errorf("typing in the search field turned %q on", label)
		}
	}
}

// J reads the selected row of the filtered list: with `d` on, the used untagged image sends
// its containers, and the filter stays on the Images tab.
func TestJWorksOnAFilteredList(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := feed(t, oc40Model(t, shape, oc40Images()), testutil.Key("d"))
		m = selectImageID(t, m, imgNoTag)

		next, cmd := step(t, m, testutil.Key(keymap.Jump))

		got := requestsIn(testutil.Msgs(cmd))
		if len(got) != 1 || got[0].Image != shortID(imgNoTag) || !slices.Equal(got[0].Names, []string{"tmp"}) {
			t.Fatalf("J sent %v, want one request for %s with [tmp]", got, shortID(imgNoTag))
		}
		wantShown(t, next, imgNoTag, imgGhost) // the jump left the tab as it was
	})
}

// J on an unused image shown by `u` says so (Info), as it does without the filter.
func TestJOnAnImageShownByUSaysNobodyUsesIt(t *testing.T) {
	m := feed(t, oc40Model(t, pinEngine(t, engine.Docker), oc40Images()), testutil.Key("u"))
	m = selectImageID(t, m, imgOld)

	next, cmd := step(t, m, testutil.Key(keymap.Jump))

	footerIs(t, next, components.LevelInfo, noContainerSentence)
	if got := requestsIn(testutil.Msgs(cmd)); len(got) != 0 {
		t.Errorf("J on an unused image sent %v", got)
	}
}

// `u`, `d` and `z` belong to the Images tab: on the others they do not touch its filter, and
// on Registries `U` (uppercase) stays the login key.
func TestTheTokenKeysDoNothingOnTheOtherTabs(t *testing.T) {
	m := oc40Model(t, pinEngine(t, engine.Docker), oc40Images())
	for _, tab := range []ociTab{tabNetworks, tabVolumes, tabRegistries} {
		on := onTab(t, m, tab)
		for _, key := range []string{"u", "d"} {
			on = feed(t, on, testutil.Key(key))
		}
		for _, label := range []string{"unused", "dangling"} {
			if on.imageTable.IsTokenActive(label) {
				t.Errorf("tab %d: a key turned %q on", tab, label)
			}
		}
	}
}

// ── Rule 130 and Rule 114: the header, the help ─────────────────────────────

// The three keys are advertised on the Images tab, never greyed, with or without a row, with
// or without a usage: the set of keys does not change from one state to another. They are not
// advertised on the other tabs.
func TestTheTokenKeysAreAdvertisedOnTheImagesTab(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	engineWith(t, pinEngine(t, engine.Docker), usageReplies(pinEngine(t, engine.Docker), usageMachine()))
	states := map[string]Model{
		"no image":      wideModel(t, nil),
		"images":        wideModel(t, oc40Images()),
		"usage read":    withUsage(t, wideModel(t, oc40Images())),
		"u on":          feed(t, wideModel(t, oc40Images()), testutil.Key("u")),
		"d on":          feed(t, wideModel(t, oc40Images()), testutil.Key("d")),
		"u and d on":    feed(t, withUsage(t, wideModel(t, oc40Images())), testutil.Key("u"), testutil.Key("d")),
		"image scanned": scanning(t, selectImageID(t, wideModel(t, oc40Images()), imgNginx), "nginx:1.27"),
	}
	var reference []string
	for name, m := range states {
		shortcuts := m.GetShortcuts()
		for key, word := range map[string]string{"u": "unused", "d": "dangling", "z": "reset"} {
			s, ok := shortcutOf(shortcuts, key)
			switch {
			case !ok:
				t.Errorf("%s: %q is not advertised; keys = %v", name, key, testutil.ShortcutKeys(shortcuts))
			case s.Disabled:
				t.Errorf("%s: %q is greyed: a toggle needs no row and no usage", name, key)
			case !strings.Contains(strings.ToLower(s.Description), word):
				t.Errorf("%s: %q says %q, want it to mention %q", name, key, s.Description, word)
			}
		}
		keys := testutil.ShortcutKeys(shortcuts)
		if reference == nil {
			reference = keys
		} else if !slices.Equal(reference, keys) {
			t.Errorf("%s: the keys changed with the state: %v then %v (Rule 130)", name, reference, keys)
		}
	}

	for _, tab := range []ociTab{tabNetworks, tabVolumes} {
		for _, key := range []string{"u", "d", "z"} {
			if testutil.HasShortcut(onTab(t, states["images"], tab).GetShortcuts(), key) {
				t.Errorf("tab %d advertises %q, a key of the Images tab", tab, key)
			}
		}
	}
}

func shortcutOf(shortcuts shortcut.Shortcuts, key string) (shortcut.Shortcut, bool) {
	for _, s := range shortcuts {
		if s.Key == key {
			return s, true
		}
	}
	return shortcut.Shortcut{}, false
}

// Rule 114: the help cites u, d and z, says what each does, and explains Reclaimable and why
// it is an upper bound. That each key is bound is the generic check of help_keys_test.go
// (ociHelpCheck); this is the other half, that they are cited.
func TestTheHelpCitesTheTokenKeysAndReclaimable(t *testing.T) {
	help := wideModel(t, oc40Images()).GetHelpContent()
	for key, word := range map[string]string{"u": "unused", "d": "dangling", "z": "reset"} {
		found := false
		for _, b := range help.KeyBindings {
			fields := strings.Fields(b.Key)
			if len(fields) > 0 && fields[0] == key && strings.Contains(strings.ToLower(b.Description), word) {
				found = true
			}
		}
		if !found {
			t.Errorf("GetHelpContent has no binding for %q that mentions %q", key, word)
		}
	}

	var all strings.Builder
	for _, b := range help.KeyBindings {
		all.WriteString(b.Description + "\n")
	}
	for _, s := range help.Sections {
		all.WriteString(s.Body + "\n")
	}
	text := strings.ToLower(all.String())
	for _, want := range []string{"reclaimable", "upper bound"} {
		if !strings.Contains(text, want) {
			t.Errorf("the help never says %q", want)
		}
	}
}

// Criterion 4: where the help explains P on Images, it says dangling (OC-27's word). Already
// true today: this guards it against the rewrite of that line.
func TestTheHelpOfPSaysDangling(t *testing.T) {
	for _, b := range wideModel(t, oc40Images()).GetHelpContent().KeyBindings {
		if strings.HasPrefix(b.Key, keymap.Prune+" (Images)") {
			if !strings.Contains(strings.ToLower(b.Description), "dangling") {
				t.Errorf("the help of P on Images does not say dangling: %q", b.Description)
			}
			return
		}
	}
	t.Error("GetHelpContent has no binding for P on the Images tab")
}

var _ tea.Msg // keep the import honest if a case above is removed
