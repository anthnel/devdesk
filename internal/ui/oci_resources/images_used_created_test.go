package ociresources

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-39 (DEVDESK-850): the Images tab says which images serve containers and how old they are,
// and `J` leads from an image to its containers.
//
// Expected, written from the criteria and the plan, not read back from the code:
//
//   - `Used` and `Created` are two optional columns of the Images tab. `Used` is the number of
//     containers created from the image, stopped ones included, read from the ONE usage snapshot
//     the view already holds for `D` (OC-25: one `ps -a -q --no-trunc`, one grouped inspect):
//     never `Image.Containers` (podman always says 0 there), never a call per image. An image
//     nobody uses reads `0`; an unknown usage (never read, or the last read failed) reads `-`,
//     NEVER `0`;
//   - `Created` is `theme.TimeAgo` of `Image.CreatedAt` (Rule 127), `-` when the engine said none;
//   - a `<none>:<none>` row is plain text in every cell, dimmed through each column's Style
//     (Rule 122: no Render in a Cell);
//   - `J` (keymap.Jump) is the Images tab's key to the containers of the selected image. It
//     needs a row and nothing else (Rule 130: one computation for the header and the handler).
//     With the usage snapshot it sends ContainersOfImageRequestMsg{Image, Names} and asks the
//     engine for nothing; an image no container uses says `No container uses this image`
//     (Info) and sends nothing; an unknown usage never says that sentence (the usage is not
//     "nobody").
//
// The engine is the test binary answering as docker or podman (fakecli, strict).

// noContainerSentence is the footer line of `J` on an image nobody uses (criterion 2).
const noContainerSentence = "No container uses this image"

// usageNotAvailableSentence is the Warn of `J` when the usage is unknown (never read, or the
// last read failed): the users of the image are not known, which is not "nobody".
const usageNotAvailableSentence = "Container usage is not available yet"

// ago is a docker `CreatedAt` for an image created d ago, in the format `image ls` prints.
func ago(d time.Duration) string {
	return time.Now().UTC().Add(-d).Format("2006-01-02 15:04:05 -0700 MST")
}

// usedImages is usageImages() with a creation date each: nginx 3 hr, redis 2 days, postgres
// 5 days, the untagged one more than a year, and cache:v2 none at all.
func usedImages() []docker.Image {
	imgs := usageImages()
	created := map[string]string{
		imgNginx:    ago(3*time.Hour + 5*time.Minute),
		imgRedis:    ago(49 * time.Hour),
		imgPostgres: ago(5*24*time.Hour + time.Hour),
		imgNoTag:    ago(400 * 24 * time.Hour),
		imgFree:     "",
	}
	for i := range imgs {
		imgs[i].CreatedAt = created[imgs[i].ID]
	}
	return imgs
}

// wideModel is the Images tab at a width where no optional column is dropped, holding images.
func wideModel(t *testing.T, images []docker.Image) Model {
	t.Helper()
	return feed(t, New(testConfig()), tea.WindowSizeMsg{Width: 260, Height: 30}, ImagesListMsg{Images: images})
}

// usedModel is wideModel on the machine of usageMachine(), the usage read from the fake engine.
func usedModel(t *testing.T, shape engine.Shape) Model {
	t.Helper()
	engineWith(t, shape, usageReplies(shape, usageMachine()))
	return withUsage(t, wideModel(t, usedImages()))
}

// cellsOf is column title of every row, keyed by the Name cell.
func cellsOf(t *testing.T, m Model, title string) map[string]string {
	t.Helper()
	cols := m.imageTable.Table().Columns()
	name, col := columnIndex(t, cols, "Name"), columnIndex(t, cols, title)
	out := map[string]string{}
	for _, row := range m.imageTable.Table().Rows() {
		out[row[name]] = row[col]
	}
	return out
}

// requestsIn is the ContainersOfImageRequestMsg among msgs.
func requestsIn(msgs []tea.Msg) []ContainersOfImageRequestMsg {
	var out []ContainersOfImageRequestMsg
	for _, msg := range msgs {
		if r, ok := msg.(ContainersOfImageRequestMsg); ok {
			out = append(out, r)
		}
	}
	return out
}

// ── Criterion 1: Used ───────────────────────────────────────────────────────

// An image used by two containers reads 2; a stopped container counts (db is created from
// postgres and is not running), and an image nobody uses reads 0, which is a known zero.
func TestTheUsedColumnCountsTheContainersOfEachImage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := usedModel(t, shape)

		want := map[string]string{
			"nginx:1.27":  "2", // api and web
			"redis:7":     "5", // r1..r5
			"postgres:16": "1", // db, a stopped container
			"<none>":      "1", // tmp, an untagged image is used like any other
			"cache:v2":    "0", // nobody: a known zero, not an unknown
		}
		got := cellsOf(t, m, "Used")
		for image, cell := range want {
			if got[image] != cell {
				t.Errorf("Used of %s = %q, want %q (all: %v)", image, got[image], cell, got)
			}
		}
	})
}

// An unknown usage is `-`, never `0`: a `0` would say "nobody uses it" about an image whose
// users could not be read. Image.Containers (the engine's own count, always 0 on podman) is not
// a source: the fixtures carry a count that contradicts the snapshot on purpose.
func TestTheUsedColumnIsADashWhenTheUsageIsUnknown(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		images := usedImages()
		for i := range images {
			images[i].Containers = 7
		}

		cases := []struct {
			name  string
			build func(t *testing.T) Model
		}{
			{"the usage was never read", func(t *testing.T) Model { return wideModel(t, images) }},
			{"the read failed", func(t *testing.T) Model {
				return feed(t, wideModel(t, images), ContainerUsageMsg{Err: errors.New("engine away")})
			}},
			{"the read failed after a good one", func(t *testing.T) Model {
				m := withUsage(t, wideModel(t, images))
				return feed(t, m, ContainerUsageMsg{Err: errors.New("engine away")})
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := cellsOf(t, tc.build(t), "Used")
				if len(got) != len(images) {
					t.Fatalf("Used has %d cells for %d images: %v", len(got), len(images), got)
				}
				for image, cell := range got {
					if cell != "-" {
						t.Errorf("Used of %s = %q, want \"-\" (an unknown usage is not 0, and Image.Containers is not read)", image, cell)
					}
				}
			})
		}
	})
}

// The count follows the snapshot: a new answer rebuilds the cells.
func TestTheUsedColumnFollowsTheNewestUsage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := usedModel(t, shape)
		if got := cellsOf(t, m, "Used")["nginx:1.27"]; got != "2" {
			t.Fatalf("setup: Used of nginx:1.27 = %q, want 2", got)
		}

		// api is gone: the next read says one container is left on nginx.
		engineWith(t, shape, usageReplies(shape, usageMachine()[:1]))
		m = withUsage(t, m)

		if got := cellsOf(t, m, "Used")["nginx:1.27"]; got != "1" {
			t.Errorf("Used of nginx:1.27 = %q after a read that lists one container, want 1", got)
		}
	})
}

// The count is computed from what the view already holds: no `inspect` per image, no
// `ps --filter ancestor=` (podman answers another question there), nothing beyond the one
// `ps -a -q --no-trunc` and the one grouped inspect of the usage read. Building the rows, a
// new image list and `J` do not touch the engine.
func TestUsedAndJAskTheEngineForNothingMore(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
		m := withUsage(t, wideModel(t, usedImages()))
		m = feed(t, m, ImagesListMsg{Images: usedImages()}) // a refresh of the list rebuilds the rows
		m = selectImageID(t, m, imgNginx)

		_, cmd := step(t, m, testutil.Key(keymap.Jump))
		if got := requestsIn(testutil.Msgs(cmd)); len(got) != 1 {
			t.Fatalf("J sent %d requests, want one (without it this test proves nothing)", len(got))
		}

		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("the engine saw %d `ps -a -q --no-trunc` and %d grouped inspect, want exactly the one read of the usage", ps, inspect)
		}
		if n := len(fake.Invocations()); n != 2 {
			t.Errorf("the engine was started %d times, want 2 (the usage read): the column and J must not ask it anything", n)
		}
	})
}

// ── Criterion 1: Created, and both columns are optional ─────────────────────

// Created is the age of the image through theme.TimeAgo (Rule 127), in the format
// `image ls --format {{.CreatedAt}}` prints; an image the engine gave no date reads `-`.
func TestTheCreatedColumnShowsTheAgeOfTheImage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := usedModel(t, shape)

		want := map[string]string{
			"nginx:1.27":  "3 hr ago",
			"redis:7":     "2 days ago",
			"postgres:16": "5 days ago",
			"<none>":      "1 yr ago",
			"cache:v2":    "-",
		}
		got := cellsOf(t, m, "Created")
		for image, cell := range want {
			if got[image] != cell {
				t.Errorf("Created of %s = %q, want %q (all: %v)", image, got[image], cell, got)
			}
		}
	})
}

// The two columns are optional: on a narrow terminal an entire column gives way before a
// required one is cut (Rule 116), and `Used`, a count, is never truncated to `1…`.
func TestUsedAndCreatedAreOptionalColumns(t *testing.T) {
	for _, title := range []string{"Used", "Created"} {
		found := false
		for _, col := range imageColumns(false) {
			if col.Title != title {
				continue
			}
			found = true
			if !col.Optional {
				t.Errorf("the %s column is not Optional: it would be cut instead of dropped on a narrow terminal", title)
			}
		}
		if !found {
			t.Errorf("the Images tab has no %s column", title)
		}
	}
}

// Rule 122: what Cell returns is measured, so it carries no escape sequence, for the new
// columns as for the old ones, with a usage loaded.
func TestTheNewCellsAreMeasurableText(t *testing.T) {
	m := usedModel(t, pinEngine(t, engine.Docker))
	for _, title := range []string{"Used", "Created"} {
		for image, cell := range cellsOf(t, m, title) {
			if strings.ContainsRune(cell, 0x1b) {
				t.Errorf("%s of %s = %q carries an escape sequence", title, image, cell)
			}
		}
	}
}

// ── Criterion 3: the <none> row ─────────────────────────────────────────────

// A `<none>:<none>` row is dimmed by the Style of its text columns, never by a styled Cell
// (Rule 122). A tagged row is not: the control keeps the test from passing on a view that dims
// everything.
func TestTheUntaggedRowIsDimmedThroughStyle(t *testing.T) {
	m := usedModel(t, pinEngine(t, engine.Docker))
	dim := theme.Hex(theme.DimStyle.GetForeground())
	if dim == "none" {
		t.Fatal("setup: DimStyle has no foreground")
	}

	var dangling, tagged *imageRow
	for _, r := range m.imageTable.Items() {
		switch r.Image.ID {
		case imgNoTag:
			dangling = &r
		case imgNginx:
			tagged = &r
		}
	}
	if dangling == nil || tagged == nil {
		t.Fatal("setup: the rows of the untagged and of the tagged image are missing")
	}

	for _, title := range []string{"ID", "Name", "Used", "Created", "Disk Usage", "Content Size"} {
		var col string
		for _, c := range imageColumns(false) {
			if c.Title != title {
				continue
			}
			col = c.Title
			if c.Style == nil {
				t.Errorf("the %s column declares no Style: the untagged row cannot be dimmed", title)
				break
			}
			if got := theme.Hex(c.Style(*dangling).GetForeground()); got != dim {
				t.Errorf("%s of the untagged row has foreground %s, want the dim %s", title, got, dim)
			}
			if title == "ID" || title == "Name" || title == "Created" {
				if got := theme.Hex(c.Style(*tagged).GetForeground()); got == dim {
					t.Errorf("%s of a tagged row is dimmed too: only the untagged row is attenuated", title)
				}
			}
		}
		if col == "" {
			t.Errorf("the Images tab has no %s column", title)
		}
	}
}

// ── Criterion 2: J ──────────────────────────────────────────────────────────

// J is advertised on the Images tab. Without a row it is greyed with the reason (Rule 130), and
// the set of keys does not change from one state to the other.
func TestJIsGreyedOnTheImagesTabWithoutARow(t *testing.T) {
	empty := wideModel(t, nil)
	withRow := wideModel(t, usedImages())

	if !testutil.HasShortcut(withRow.GetShortcuts(), keymap.Jump) {
		t.Fatalf("J is not advertised on the Images tab; keys = %v", testutil.ShortcutKeys(withRow.GetShortcuts()))
	}
	if !testutil.ShortcutEnabled(withRow.GetShortcuts(), keymap.Jump) {
		t.Error("J is greyed on an image row")
	}
	if !testutil.ShortcutDisabled(empty.GetShortcuts(), keymap.Jump) {
		t.Error("J is not greyed with no image listed")
	}
	if a, b := testutil.ShortcutKeys(withRow.GetShortcuts()), testutil.ShortcutKeys(empty.GetShortcuts()); !slices.Equal(a, b) {
		t.Errorf("the keys changed with the state: %v then %v (Rule 130: grey, never remove)", a, b)
	}

	// The handler refuses with the reason the header greys on, and sends nothing.
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	next, cmd := step(t, empty, testutil.Key(keymap.Jump))
	footerIs(t, next, sharedcomponents.LevelWarning, reasonNoImage)
	if got := requestsIn(testutil.Msgs(cmd)); len(got) != 0 {
		t.Errorf("J with no image sent %v", got)
	}
}

// J is a read of a row: it needs a row and nothing else. A scan in flight (which greys N, S and
// D because they act on the image) does not grey it.
func TestJNeedsOnlyARow(t *testing.T) {
	m := usedModel(t, pinEngine(t, engine.Docker))
	m = selectImageID(t, m, imgNginx)
	m = scanning(t, m, "nginx:1.27")

	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Jump) {
		t.Error("J is greyed while the image is being scanned: it only reads the row")
	}
}

// J on an image the usage says several containers use sends the request, with the label of the
// image and the names of its containers, stopped ones included, and says nothing in the footer.
func TestJSendsTheContainersOfTheSelectedImage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		cases := []struct {
			id        string
			wantImage string
			wantNames []string
		}{
			{imgNginx, "nginx:1.27", []string{"api", "web"}},
			{imgPostgres, "postgres:16", []string{"db"}},
			{imgNoTag, shortID(imgNoTag), []string{"tmp"}}, // no name to show: the short ID
		}
		for _, tc := range cases {
			t.Run(tc.wantImage, func(t *testing.T) {
				m := selectImageID(t, usedModel(t, shape), tc.id)
				before := m.footer.Text()

				next, cmd := step(t, m, testutil.Key(keymap.Jump))
				got := requestsIn(testutil.Msgs(cmd))

				if len(got) != 1 {
					t.Fatalf("J sent %d requests (%v), want one", len(got), got)
				}
				if got[0].Image != tc.wantImage {
					t.Errorf("request.Image = %q, want %q", got[0].Image, tc.wantImage)
				}
				names := slices.Clone(got[0].Names)
				slices.Sort(names)
				if !slices.Equal(names, tc.wantNames) {
					t.Errorf("request.Names = %v, want %v", names, tc.wantNames)
				}
				if next.footer.Text() != before {
					t.Errorf("footer = %q, want it untouched: the jump is the answer", next.footer.Text())
				}
			})
		}
	})
}

// An image no container uses: the footer says so at level Info, nothing is sent, the view stays.
func TestJOnAnImageNobodyUsesSaysSo(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := selectImageID(t, usedModel(t, shape), imgFree)

		next, cmd := step(t, m, testutil.Key(keymap.Jump))

		footerIs(t, next, sharedcomponents.LevelInfo, noContainerSentence)
		if got := requestsIn(testutil.Msgs(cmd)); len(got) != 0 {
			t.Errorf("J on an unused image sent %v, want nothing", got)
		}
	})
}

// An unknown usage is not "nobody": J never says `No container uses this image` about an
// image whose users could not be read (the same rule as the `-` of Used). What it does instead
// (a Warn, a request keyed on the image) is the coder's, see the report.
func TestJNeverConcludesNobodyFromAnUnknownUsage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		cases := map[string]Model{
			"never read":  wideModel(t, usedImages()),
			"read failed": feed(t, wideModel(t, usedImages()), ContainerUsageMsg{Err: errors.New("engine away")}),
		}
		for name, m := range cases {
			t.Run(name, func(t *testing.T) {
				next, cmd := step(t, selectImageID(t, m, imgFree), testutil.Key(keymap.Jump))
				sent := requestsIn(testutil.Msgs(cmd))
				if strings.Contains(next.footer.Text(), noContainerSentence) {
					t.Errorf("footer = %q: an unknown usage was read as an unused image", next.footer.Text())
				}
				footerIs(t, next, sharedcomponents.LevelWarning, usageNotAvailableSentence)
				if len(sent) != 0 {
					t.Errorf("J sent %v from an unknown usage, want no request", sent)
				}
			})
		}
	})
}

// J belongs to the Images tab: on the others it sends nothing.
func TestJDoesNothingOutsideTheImagesTab(t *testing.T) {
	m := loadedModel(t)
	for _, tab := range []ociTab{tabNetworks, tabVolumes} {
		on := onTab(t, m, tab)
		_, cmd := step(t, on, testutil.Key(keymap.Jump))
		if got := requestsIn(testutil.Msgs(cmd)); len(got) != 0 {
			t.Errorf("J on tab %d sent %v", tab, got)
		}
	}
}

// Rule 114: the help of the view cites J. That the key is bound is the generic check of
// help_keys_test.go (ociHelpCheck); this is the other half, that it is cited.
func TestTheHelpCitesJ(t *testing.T) {
	for _, b := range wideModel(t, usedImages()).GetHelpContent().KeyBindings {
		if strings.HasPrefix(b.Key, keymap.Jump) && strings.TrimSpace(b.Description) != "" {
			return
		}
	}
	t.Error("GetHelpContent has no key binding for J")
}

// The placeholder row of a pull whose image is not local yet has no ID: nothing to look the
// users up by. J is greyed with a reason, by the same computation in the header and the
// handler (Rule 130), and sends nothing.
func TestJIsGreyedOnThePlaceholderRowOfAPull(t *testing.T) {
	m := pulling(t, usedModel(t, pinEngine(t, engine.Docker)), "registry.example.com/new:v1")
	m = feed(t, m, testutil.Key("home"))
	for range len(m.imageTable.Items()) {
		if row, ok := m.imageTable.Selected(); ok && row.RawName == "registry.example.com/new:v1" {
			break
		}
		m = feed(t, m, testutil.Key("down"))
	}
	if row, ok := m.imageTable.Selected(); !ok || row.Image.ID != "" {
		t.Fatal("setup: the placeholder row is not selected")
	}

	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Jump) {
		t.Error("J is not greyed on the placeholder row of a pull")
	}
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	next, cmd := step(t, m, testutil.Key(keymap.Jump))
	footerIs(t, next, sharedcomponents.LevelWarning, reasonImagePulling)
	if got := requestsIn(testutil.Msgs(cmd)); len(got) != 0 {
		t.Errorf("J on the placeholder row sent %v", got)
	}
}

// Rule 122: a Used or Created cell that says nothing (a dash, the 0 of an unused image) is
// dim through Style, and a cell that says something is not, on a tagged row.
func TestUsedAndCreatedAreDimWhenTheyHoldNothing(t *testing.T) {
	m := usedModel(t, pinEngine(t, engine.Docker))
	dim := theme.Hex(theme.DimStyle.GetForeground())
	rows := map[string]imageRow{}
	for _, r := range m.imageTable.Items() {
		rows[r.Image.ID] = r
	}
	for _, c := range imageColumns(false) {
		if c.Title != "Used" && c.Title != "Created" {
			continue
		}
		cases := []struct {
			id      string
			wantDim bool
		}{
			{imgNginx, false}, // used by two, created 3 hr ago
			{imgFree, true},   // 0 containers, no date
		}
		for _, tc := range cases {
			got := theme.Hex(c.Style(rows[tc.id]).GetForeground()) == dim
			if got != tc.wantDim {
				t.Errorf("%s of %s: dim = %v, want %v (cell %q)", c.Title, tc.id, got, tc.wantDim, c.Cell(rows[tc.id]))
			}
		}
	}
}

// Criterion 3, "the row is dimmed": every column that has a Style reads dim on an untagged
// image that was never scanned, the ones this story added and the ones that were there.
func TestEveryStyledCellOfAnUntaggedRowIsDim(t *testing.T) {
	m := usedModel(t, pinEngine(t, engine.Docker))
	dim := theme.Hex(theme.DimStyle.GetForeground())
	var dangling imageRow
	for _, r := range m.imageTable.Items() {
		if r.Image.ID == imgNoTag {
			dangling = r
		}
	}
	for _, c := range imageColumns(true) {
		if c.Style == nil || c.Title == "" {
			continue
		}
		if got := theme.Hex(c.Style(dangling).GetForeground()); got != dim {
			t.Errorf("%s of the untagged row has foreground %s, want the dim %s", c.Title, got, dim)
		}
	}
}
