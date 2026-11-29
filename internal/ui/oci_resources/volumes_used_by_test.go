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
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-43 (DEVDESK-854): the Volumes tab says which containers mount a volume, and `J` leads
// from a volume to them. It is OC-39 (Images: `Used`, `J`) for volumes.
//
// Expected, written from the criteria, not read back from the code:
//
//   - `Used by` is an optional column of the Volumes tab. It is read from the ONE usage
//     snapshot the view already holds for `D` (OC-22/OC-25: one `ps -a -q --no-trunc`, one
//     grouped inspect; docker.ContainerUsage.VolumeUsers): never an `inspect` per volume,
//     never a call of its own. A volume one container mounts, stopped or not, shows that
//     container's exact name; a volume nobody mounts shows `-`; several users show something
//     that is not `-` (a count or a truncated list: the rendering is left open, see the
//     report). An unknown usage (never read, last read failed) shows `-` as well, and J then
//     says the usage is unknown instead of "nobody";
//   - `J` (keymap.Jump) on the Volumes tab sends ContainersOfVolumeRequestMsg{Volume, Names}
//     (the expected new type, the volume sibling of ContainersOfImageRequestMsg). A volume no
//     container mounts says `No container uses this volume` (Info) and sends nothing; an
//     unknown usage says `Container usage is not available yet` (Warn) and sends nothing;
//   - `J` needs a row and nothing else (Rule 130: one computation for the header and the
//     handler, the key set does not change from one state to the other);
//   - the cells are plain text (Rule 122);
//   - criterion 4 (non-regression): `D` on a volume a container mounts stays greyed with the
//     OC-25 sentence, from the same snapshot.
//
// The engine is the test binary answering as docker or podman (fakecli, strict).

// noContainerUsesVolume is the footer line of `J` on a volume nobody mounts (criterion 2).
const noContainerUsesVolume = "No container uses this volume"

// reasonNoVolumeSentence is the greyed reason of `J` with no volume listed. The wording is
// proposed (the sibling of "No image selected"); see the report.
const reasonNoVolumeSentence = "No volume selected"

// The machine of the volume tests of OC-43: db (stopped) mounts pgdata alone; api, web and
// worker mount shared; api and web mount pair; nobody mounts spare.
func volumeUsedByMachine() []usageCtr {
	return []usageCtr{
		{id: ociID(31), name: "web", image: imgNginx, networks: []string{"bridge"}, mounts: []map[string]any{volMount("shared"), volMount("pair")}},
		{id: ociID(32), name: "api", image: imgNginx, networks: []string{"bridge"}, mounts: []map[string]any{volMount("pair"), volMount("shared")}},
		{id: ociID(33), name: "worker", image: imgRedis, networks: []string{"bridge"}, mounts: []map[string]any{volMount("shared"), bindMount("/srv/bind", "/b")}},
		{id: ociID(34), name: "db", image: imgPostgres, networks: []string{"bridge"}, mounts: []map[string]any{volMount("pgdata")}},
	}
}

func volumeUsedByList() []docker.Volume {
	return []docker.Volume{
		{Name: "pgdata", Driver: "local"},
		{Name: "shared", Driver: "local"},
		{Name: "pair", Driver: "local"},
		{Name: "spare", Driver: "local"},
	}
}

// volumeUsedByModel is the Volumes tab on that machine, the usage read from the fake engine.
func volumeUsedByModel(t *testing.T, shape engine.Shape) Model {
	t.Helper()
	engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()))
	return withUsage(t, volumesModel(t, volumeUsedByList()...))
}

// volumeCells is column title of every row of the Volumes table, keyed by the Name cell.
func volumeCells(t *testing.T, m Model, title string) map[string]string {
	t.Helper()
	cols := m.volumeTable.Table().Columns()
	name, col := columnIndex(t, cols, "Name"), columnIndex(t, cols, title)
	out := map[string]string{}
	for _, row := range m.volumeTable.Table().Rows() {
		out[row[name]] = row[col]
	}
	return out
}

// volumeRequestsIn is the ContainersOfVolumeRequestMsg among msgs.
func volumeRequestsIn(msgs []tea.Msg) []ContainersOfVolumeRequestMsg {
	var out []ContainersOfVolumeRequestMsg
	for _, msg := range msgs {
		if r, ok := msg.(ContainersOfVolumeRequestMsg); ok {
			out = append(out, r)
		}
	}
	return out
}

// ── Criterion 1: Used by ────────────────────────────────────────────────────

// A volume one container mounts, a stopped one included, names it exactly; a volume nobody
// mounts reads `-`; several users read something that is not `-`.
func TestUsedByNamesTheContainersThatMountTheVolume(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		got := volumeCells(t, volumeUsedByModel(t, shape), "Used by")

		if got["pgdata"] != "db" {
			t.Errorf("Used by of pgdata = %q, want \"db\" (a stopped container counts)", got["pgdata"])
		}
		if got["spare"] != "-" {
			t.Errorf("Used by of spare = %q, want \"-\"", got["spare"])
		}
		// Several users: a count or a truncated list (open question). Never `-`, never empty,
		// and it says something about the users: the count, or the first name (api, sorted).
		for volume, users := range map[string]struct {
			count string
			first string
		}{"shared": {"3", "api"}, "pair": {"2", "api"}} {
			cell := got[volume]
			if cell == "" || cell == "-" {
				t.Errorf("Used by of %s = %q, want the users (a count or a truncated list)", volume, cell)
				continue
			}
			if !strings.Contains(cell, users.count) && !strings.HasPrefix(cell, users.first) {
				t.Errorf("Used by of %s = %q, want the count %s or a list that starts with %s", volume, cell, users.count, users.first)
			}
		}
	})
}

// Used by reads the snapshot of the view: Mounts of type volume only (a bind mount of
// worker is not a user of any volume), the join being on the name of the volume.
func TestUsedByIgnoresBindMounts(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	machine := []usageCtr{{id: ociID(41), name: "only-bind", image: imgNginx, networks: []string{"bridge"}, mounts: []map[string]any{bindMount("/srv/pgdata", "/b")}}}
	engineWith(t, shape, usageReplies(shape, machine))
	m := withUsage(t, volumesModel(t, volumeUsedByList()...))

	for volume, cell := range volumeCells(t, m, "Used by") {
		if cell != "-" {
			t.Errorf("Used by of %s = %q, want \"-\": a bind mount is not a volume user", volume, cell)
		}
	}
}

// An unknown usage is `-`, the same cell as an unused volume: the cell cannot say more, J does.
func TestUsedByIsADashWhenTheUsageIsUnknown(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()))
		cases := []struct {
			name  string
			build func(t *testing.T) Model
		}{
			{"the usage was never read", func(t *testing.T) Model { return volumesModel(t, volumeUsedByList()...) }},
			{"the read failed", func(t *testing.T) Model {
				return feed(t, volumesModel(t, volumeUsedByList()...), ContainerUsageMsg{Err: errors.New("engine away")})
			}},
			{"the read failed after a good one", func(t *testing.T) Model {
				m := withUsage(t, volumesModel(t, volumeUsedByList()...))
				return feed(t, m, ContainerUsageMsg{Err: errors.New("engine away")})
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := volumeCells(t, tc.build(t), "Used by")
				if len(got) != len(volumeUsedByList()) {
					t.Fatalf("Used by has %d cells for %d volumes: %v", len(got), len(volumeUsedByList()), got)
				}
				for volume, cell := range got {
					if cell != "-" {
						t.Errorf("Used by of %s = %q, want \"-\" (an unknown usage names nobody)", volume, cell)
					}
				}
			})
		}
	})
}

// The cells follow the newest snapshot, and a new volume list rebuilds them from the snapshot
// the view holds (the list refresh must not blank the column).
func TestUsedByFollowsTheNewestUsageAndSurvivesAListRefresh(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := volumeUsedByModel(t, shape)
		if got := volumeCells(t, m, "Used by")["pgdata"]; got != "db" {
			t.Fatalf("setup: Used by of pgdata = %q, want db", got)
		}

		m = feed(t, m, VolumesListMsg{Volumes: volumeUsedByList()})
		if got := volumeCells(t, m, "Used by")["pgdata"]; got != "db" {
			t.Errorf("Used by of pgdata = %q after a list refresh, want db: the rows are rebuilt from the snapshot", got)
		}

		// db is gone: the next read says nobody mounts pgdata any more.
		engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()[:3]))
		m = withUsage(t, m)
		if got := volumeCells(t, m, "Used by")["pgdata"]; got != "-" {
			t.Errorf("Used by of pgdata = %q after a read without db, want \"-\"", got)
		}
	})
}

// Criterion 3: no engine call of its own. The column, a list refresh and J ask the engine
// nothing beyond the one `ps -a -q --no-trunc` and the one grouped inspect of the usage read
// (never `volume inspect <name>`, never an `inspect` per volume).
func TestUsedByAndJAskTheEngineForNothingMore(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()))
		m := withUsage(t, volumesModel(t, volumeUsedByList()...))
		m = feed(t, m, VolumesListMsg{Volumes: volumeUsedByList()})
		m = selectVolumeName(t, m, "shared")

		_, cmd := step(t, m, testutil.Key(keymap.Jump))
		if got := volumeRequestsIn(testutil.Msgs(cmd)); len(got) != 1 {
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

// The column is optional (Rule 116): on a narrow terminal it gives way whole before Name and
// Driver are cut, and at every width the line spans the viewport (D61). At a wide width it is
// there, with a header and the cells on screen.
func TestUsedByIsAnOptionalColumnOfTheVolumesTable(t *testing.T) {
	m := volumeUsedByModel(t, pinEngine(t, engine.Docker))

	wide := ansi.Strip(m.Render())
	if !strings.Contains(wide, "Used by") {
		t.Fatalf("the Volumes table shows no `Used by` header at width 180:\n%s", wide)
	}
	var pgdataLine string
	for _, line := range strings.Split(wide, "\n") {
		if strings.Contains(line, "pgdata") {
			pgdataLine = line
		}
	}
	if !strings.Contains(pgdataLine, "db") {
		t.Errorf("the pgdata line = %q, want it to show db", pgdataLine)
	}

	for _, width := range []int{46, 60, 80, 100, 140, 200, 260} {
		narrow := feed(t, m, testutil.Resize(width, 30))
		if got, want := narrow.volumeTable.RenderedWidth(), width-2; got != want {
			t.Errorf("at width %d the volume line spans %d, want %d", width, got, want)
		}
		screen := ansi.Strip(narrow.Render())
		for _, required := range []string{"Name", "Driver", "pgdata"} {
			if !strings.Contains(screen, required) {
				t.Errorf("at width %d the table lost %q: an optional column must go before a required one is cut:\n%s", width, required, screen)
			}
		}
	}
	// 46 holds Name and Driver and nothing else: the optional columns are gone whole, not cut.
	if screen := ansi.Strip(feed(t, m, testutil.Resize(46, 30)).Render()); strings.Contains(screen, "Used by") || strings.Contains(screen, "Used b") {
		t.Errorf("at width 46 a (cut) `Used by` header is still drawn:\n%s", screen)
	}
}

// Rule 122: what a cell returns is measured, so it carries no escape sequence, whatever the
// number of users; the new cells are plain text, dimming goes through Style.
func TestUsedByCellsAreMeasurableText(t *testing.T) {
	m := volumeUsedByModel(t, pinEngine(t, engine.Docker))
	cells := volumeCells(t, m, "Used by")
	if len(cells) == 0 {
		t.Fatal("no Used by cell")
	}
	for volume, cell := range cells {
		if strings.ContainsRune(cell, 0x1b) {
			t.Errorf("Used by of %s = %q carries an escape sequence", volume, cell)
		}
	}
}

// ── Criterion 2: J ──────────────────────────────────────────────────────────

// J is advertised on the Volumes tab. With no volume listed it is greyed with the reason (Rule
// 130), the key set does not change, and the handler refuses with the same reason.
func TestJIsGreyedOnTheVolumesTabWithoutARow(t *testing.T) {
	empty := volumesModel(t)
	withRow := volumesModel(t, volumeUsedByList()...)

	if !testutil.HasShortcut(withRow.GetShortcuts(), keymap.Jump) {
		t.Fatalf("J is not advertised on the Volumes tab; keys = %v", testutil.ShortcutKeys(withRow.GetShortcuts()))
	}
	if !testutil.ShortcutEnabled(withRow.GetShortcuts(), keymap.Jump) {
		t.Error("J is greyed on a volume row")
	}
	if !testutil.ShortcutDisabled(empty.GetShortcuts(), keymap.Jump) {
		t.Error("J is not greyed with no volume listed")
	}
	if a, b := testutil.ShortcutKeys(withRow.GetShortcuts()), testutil.ShortcutKeys(empty.GetShortcuts()); !slices.Equal(a, b) {
		t.Errorf("the keys changed with the state: %v then %v (Rule 130: grey, never remove)", a, b)
	}

	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	next, cmd := step(t, empty, testutil.Key(keymap.Jump))
	footerIs(t, next, sharedcomponents.LevelWarning, reasonNoVolumeSentence)
	if got := volumeRequestsIn(testutil.Msgs(cmd)); len(got) != 0 {
		t.Errorf("J with no volume sent %v", got)
	}
}

// J is a read of a row: it needs a row, not a known usage (the key then says why in the
// footer), and it stays lit whatever the usage says.
func TestJNeedsOnlyARowOnTheVolumesTab(t *testing.T) {
	unknown := volumesModel(t, volumeUsedByList()...)                      // usage never read
	failed := feed(t, unknown, ContainerUsageMsg{Err: errors.New("away")}) // read failed
	for name, m := range map[string]Model{"never read": unknown, "read failed": failed} {
		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Jump) {
			t.Errorf("J is greyed when the usage was %s: it only reads the row", name)
		}
	}
}

// J on a volume the usage says containers mount sends the request, with the name of the
// volume and the names of its containers, stopped ones included, and leaves the footer alone.
func TestJSendsTheContainersOfTheSelectedVolume(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		cases := []struct {
			volume    string
			wantNames []string
		}{
			{"pgdata", []string{"db"}},
			{"shared", []string{"api", "web", "worker"}},
			{"pair", []string{"api", "web"}},
		}
		for _, tc := range cases {
			t.Run(tc.volume, func(t *testing.T) {
				m := selectVolumeName(t, volumeUsedByModel(t, shape), tc.volume)
				before := m.footer.Text()

				next, cmd := step(t, m, testutil.Key(keymap.Jump))
				got := volumeRequestsIn(testutil.Msgs(cmd))

				if len(got) != 1 {
					t.Fatalf("J sent %d requests (%v), want one", len(got), got)
				}
				if got[0].Volume != tc.volume {
					t.Errorf("request.Volume = %q, want %q", got[0].Volume, tc.volume)
				}
				names := slices.Clone(got[0].Names)
				slices.Sort(names)
				if !slices.Equal(names, tc.wantNames) {
					t.Errorf("request.Names = %v, want %v", names, tc.wantNames)
				}
				if next.footer.Text() != before {
					t.Errorf("footer = %q, want it untouched: the jump is the answer", next.footer.Text())
				}
				if got := requestsIn(testutil.Msgs(cmd)); len(got) != 0 {
					t.Errorf("J on a volume also sent an image request %v", got)
				}
			})
		}
	})
}

// A volume no container mounts: the footer says so at level Info, nothing is sent.
func TestJOnAVolumeNobodyMountsSaysSo(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := selectVolumeName(t, volumeUsedByModel(t, shape), "spare")

		next, cmd := step(t, m, testutil.Key(keymap.Jump))

		footerIs(t, next, sharedcomponents.LevelInfo, noContainerUsesVolume)
		if got := volumeRequestsIn(testutil.Msgs(cmd)); len(got) != 0 {
			t.Errorf("J on an unused volume sent %v, want nothing", got)
		}
	})
}

// An unknown usage is not "nobody": J says the usage is not available (Warn) and sends
// nothing, never the sentence of an unused volume (the same rule as the `-` of Used by).
func TestJNeverConcludesNobodyFromAnUnknownUsageOfAVolume(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()))
		cases := map[string]Model{
			"never read":  volumesModel(t, volumeUsedByList()...),
			"read failed": feed(t, volumesModel(t, volumeUsedByList()...), ContainerUsageMsg{Err: errors.New("engine away")}),
		}
		for name, m := range cases {
			t.Run(name, func(t *testing.T) {
				next, cmd := step(t, selectVolumeName(t, m, "spare"), testutil.Key(keymap.Jump))
				if strings.Contains(next.footer.Text(), noContainerUsesVolume) {
					t.Errorf("footer = %q: an unknown usage was read as an unused volume", next.footer.Text())
				}
				footerIs(t, next, sharedcomponents.LevelWarning, usageNotAvailableSentence)
				if got := volumeRequestsIn(testutil.Msgs(cmd)); len(got) != 0 {
					t.Errorf("J sent %v from an unknown usage, want no request", got)
				}
			})
		}
	})
}

// J on the Networks tab still sends neither request (this story adds Volumes only).
func TestJOnTheNetworksTabSendsNoVolumeRequest(t *testing.T) {
	m := onTab(t, loadedModel(t), tabNetworks)
	_, cmd := step(t, m, testutil.Key(keymap.Jump))
	msgs := testutil.Msgs(cmd)
	if got := volumeRequestsIn(msgs); len(got) != 0 {
		t.Errorf("J on Networks sent %v", got)
	}
	if got := requestsIn(msgs); len(got) != 0 {
		t.Errorf("J on Networks sent %v", got)
	}
}

// ── Rule 114: the help ──────────────────────────────────────────────────────

// The help cites J for volumes too (the Images binding becomes Images and Volumes, or a second
// one appears), and the Volumes Tab section names the Used by column and J. That every key the
// help cites is bound is the generic check of help_keys_test.go (ociHelpCheck).
func TestTheHelpCitesUsedByAndJForVolumes(t *testing.T) {
	content := volumesModel(t, volumeUsedByList()...).GetHelpContent()

	cited := false
	for _, b := range content.KeyBindings {
		if strings.HasPrefix(b.Key, keymap.Jump) && strings.Contains(strings.ToLower(b.Key+" "+b.Description), "volume") {
			cited = true
		}
	}
	if !cited {
		t.Error("no key binding of the help cites J for volumes")
	}

	var body string
	for _, s := range content.Sections {
		if s.Title == "Volumes Tab" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("the help has no Volumes Tab section")
	}
	for _, want := range []string{"Used by", "J"} {
		if !strings.Contains(body, want) {
			t.Errorf("the Volumes Tab section does not mention %q: %s", want, body)
		}
	}
}

// ── Criterion 4: non-regression of D (OC-25), same data ─────────────────────

// D on a volume a container mounts stays greyed with the OC-25 sentence, which names the
// containers `Used by` shows (it does not read that column: it must keep passing as is); D on an unused volume stays lit. One snapshot says both.
func TestDOnAUsedVolumeStaysGreyedFromTheSameSnapshot(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := volumeUsedByModel(t, shape)
		if users, known := m.usage.VolumeUsers("pgdata"); !known || !slices.Equal(users, []string{"db"}) {
			t.Fatalf("setup: the snapshot says %v (known %v) for pgdata, want [db]", users, known)
		}

		used := selectVolumeName(t, m, "pgdata")
		if !testutil.ShortcutDisabled(used.GetShortcuts(), keymap.Delete) {
			t.Error("D is lit on pgdata, which db mounts")
		}
		next, _ := step(t, used, testutil.Key(keymap.Delete))
		footerIs(t, next, sharedcomponents.LevelWarning, "pgdata", "db")
		if next.confirmModal != nil {
			t.Error("D on a used volume opened a confirmation")
		}

		free := selectVolumeName(t, m, "spare")
		if !testutil.ShortcutEnabled(free.GetShortcuts(), keymap.Delete) {
			t.Error("D is greyed on spare, which nobody mounts")
		}
	})
}

// ── Rule 122, the dash, and the anonymous volume ────────────────────────────

// A dash says nothing: it is dim through the Style of the column, and a name is not (the cell
// stays plain text).
func TestUsedByIsDimWhenItHoldsNothing(t *testing.T) {
	m := volumeUsedByModel(t, pinEngine(t, engine.Docker))
	dim := theme.Hex(theme.DimStyle.GetForeground())
	rows := map[string]volumeRow{}
	for _, r := range m.volumeTable.Items() {
		rows[r.Name] = r
	}
	for _, c := range volumeColumns() {
		if c.Title != "Used by" {
			continue
		}
		if c.Style == nil {
			t.Fatal("the Used by column declares no Style: its dash cannot be dimmed")
		}
		for volume, wantDim := range map[string]bool{"pgdata": false, "shared": false, "spare": true} {
			if got := theme.Hex(c.Style(rows[volume]).GetForeground()) == dim; got != wantDim {
				t.Errorf("Used by of %s: dim = %v, want %v (cell %q)", volume, got, wantDim, c.Cell(rows[volume]))
			}
		}
	}
}

// The cell of several users is the first name in order and how many more.
func TestUsedByOfSeveralUsersIsTheFirstNameAndTheRest(t *testing.T) {
	got := volumeCells(t, volumeUsedByModel(t, pinEngine(t, engine.Docker)), "Used by")
	if got["shared"] != "api +2" || got["pair"] != "api +1" {
		t.Errorf("Used by of shared and pair = %q and %q, want \"api +2\" and \"api +1\"", got["shared"], got["pair"])
	}
}

// An anonymous volume keeps its full name in the request and in the cell logic: only the
// Containers footer draws it shortened (VolumeLabel).
func TestJOnAnAnonymousVolumeSendsItsFullName(t *testing.T) {
	anon := strings.Repeat("ab12", 16)
	shape := pinEngine(t, engine.Docker)
	engineWith(t, shape, usageReplies(shape, []usageCtr{
		{id: ociID(51), name: "scratch", image: imgNginx, networks: []string{"bridge"}, mounts: []map[string]any{volMount(anon)}},
	}))
	m := selectVolumeName(t, withUsage(t, volumesModel(t, docker.Volume{Name: anon, Driver: "local"})), anon)

	_, cmd := step(t, m, testutil.Key(keymap.Jump))

	got := volumeRequestsIn(testutil.Msgs(cmd))
	if len(got) != 1 || got[0].Volume != anon || !slices.Equal(got[0].Names, []string{"scratch"}) {
		t.Fatalf("J sent %v, want one request with the full name %q and [scratch]", got, anon)
	}
	if label := VolumeLabel(anon); label != anon[:12]+"… (anonymous)" {
		t.Errorf("VolumeLabel = %q, want the first 12 digits, an ellipsis and (anonymous)", label)
	}
	if VolumeLabel("pgdata") != "pgdata" {
		t.Error("VolumeLabel changed a named volume")
	}
}

// A long name never pushes the `+N` out of the column: the name is shortened, the suffix stays.
func TestUsedByKeepsItsSuffixWithALongName(t *testing.T) {
	long := strings.Repeat("n", 40)
	cell := usedByCell(volumeRow{Users: []string{"zz", long, "zy"}})

	if !strings.HasSuffix(cell, " +2") {
		t.Errorf("cell = %q, want it to end with \" +2\"", cell)
	}
	if w := theme.StringWidth(cell); w > usedByColumnWidth {
		t.Errorf("cell = %q is %d columns wide, want at most %d", cell, w, usedByColumnWidth)
	}
	if !strings.Contains(cell, theme.Ellipsis) {
		t.Errorf("cell = %q, want the name cut with an ellipsis", cell)
	}
	if got := usedByCell(volumeRow{Users: []string{long}}); got != long {
		t.Errorf("a lone name = %q, want it whole (the table truncates it)", got)
	}
}
