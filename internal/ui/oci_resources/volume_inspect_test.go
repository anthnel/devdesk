package ociresources

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/secretenv"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// OC-44 (DEVDESK-855): `enter` on a volume of the Volumes tab opens `volume inspect` in the
// document viewer, `esc` comes back (the router's half is internal/app/volume_inspect_routing_test.go).
// The creation date of the Created column is volumes_created_test.go, the canary of the
// surface is internal/ui/viewer/canary_volume_inspect_test.go (the clipboard seam of the
// viewer is unexported there).
//
// Expected, written from the story and the orchestrator's decision:
//
//   - `enter` on a volume emits ONE uiviewer.OpenRequestMsg whose Source is a JSON document
//     (viewer.KindJSON) named after the volume and whose Load runs exactly one
//     `<engine> volume inspect <name>`, the FULL name (an anonymous volume's 64 digits included);
//     the tab, the cursor and the table are untouched (no modal, no form, no tab change);
//   - the Source is viewer.Maskable, like the container inspect, and DIFFERENT from it: the
//     story's hypothesis that a volume's inspect holds no secret is false for a `local` volume
//     mounted over the network. `Options` carries what `docker volume create --opt` was given:
//     `o: "username=u,password=hunter2"` (CIFS), so the values of the sensitive sub-options of
//     `o`, and of the sensitive keys of `Options`, are replaced by ******** (the matcher of
//     containers.sensitive_env / secretenv, defaults TOKEN, SECRET, PASSWORD, KEY, CREDENTIAL,
//     case-insensitive, by NAME). Labels, Name, Mountpoint, Driver, Scope: as the engine printed
//     them. `m` reveals, `m` again masks, Y copies what is shown;
//   - Rule 130: `enter` is advertised on the Volumes tab (label "enter", description
//     "Inspect…"), greyed with reasonNoVolume when there is no row, with the same keys advertised
//     in both states, and the handler refuses with the same reason (Warn) and starts nothing;
//   - the help lists `enter (Volumes)` (Rule 114).
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED (see internal/docker/volume_inspect_test.go).
// Seams are global (the engine, the runner PATH): no t.Parallel.

// ── The documents ────────────────────────────────────────────────────────────

// smbDoc is a CIFS volume as docker prints it: two secrets, hunter2 in `o` and hunter3 under
// the key `password`, and a username that stays.
const smbDoc = `[
    {
        "CreatedAt": "2026-11-28T10:00:00Z",
        "Driver": "local",
        "Labels": {"app": "files"},
        "Mountpoint": "/var/lib/docker/volumes/smb/_data",
        "Name": "smb",
        "Options": {
            "device": "//srv/share",
            "o": "username=u,password=hunter2,vers=3.0",
            "password": "hunter3",
            "type": "cifs"
        },
        "Scope": "local"
    }
]
`

// smbMasked is the same document with the two values hidden, one mask whatever the secret.
const smbMasked = `[
    {
        "CreatedAt": "2026-11-28T10:00:00Z",
        "Driver": "local",
        "Labels": {"app": "files"},
        "Mountpoint": "/var/lib/docker/volumes/smb/_data",
        "Name": "smb",
        "Options": {
            "device": "//srv/share",
            "o": "username=u,password=********,vers=3.0",
            "password": "********",
            "type": "cifs"
        },
        "Scope": "local"
    }
]
`

// volPlainDoc is a volume with nothing to hide, as docker prints a plain `local` volume
// (Options null).
const volPlainDoc = `[
    {
        "CreatedAt": "2026-11-28T10:00:00Z",
        "Driver": "local",
        "Labels": null,
        "Mountpoint": "/var/lib/docker/volumes/pgdata/_data",
        "Name": "pgdata",
        "Options": null,
        "Scope": "local"
    }
]
`

const volMask = "********"

func inspectVolumes() []docker.Volume {
	return []docker.Volume{
		{Name: "pgdata", Driver: "local", Mountpoint: "/var/lib/docker/volumes/pgdata/_data"},
		{Name: "smb", Driver: "local", Mountpoint: "/var/lib/docker/volumes/smb/_data"},
		{Name: anonVolume, Driver: "local"},
	}
}

// volumeInspectEngine answers `volume inspect <name>` with doc, and nothing else (the lists
// the view may refresh with answer nothing, see engineWith).
func volumeInspectEngine(t *testing.T, shape engine.Shape, name, doc string) *fakecli.Fake {
	t.Helper()
	return engineWith(t, shape, fakeUsers{}, exchange(fakecli.Reply{Stdout: doc}, "volume", "inspect", name))
}

// volumeInspectCalls counts the `volume inspect` the engine was asked, and returns every argv.
func volumeInspectCalls(f *fakecli.Fake) (n int, all [][]string) {
	for _, inv := range f.Invocations() {
		all = append(all, inv.Args)
		if len(inv.Args) >= 2 && inv.Args[0] == "volume" && inv.Args[1] == "inspect" {
			n++
		}
	}
	return n, all
}

// volPressEnterOn presses enter on the volume called name and returns the model as Update left it
// and what the command produced.
func volPressEnterOn(t *testing.T, m Model, name string) (Model, []tea.Msg) {
	t.Helper()
	m = selectVolumeName(t, m, name)
	m, cmd := step(t, m, testutil.Key("enter"))
	return m, testutil.Msgs(cmd)
}

// volOpenRequests are the requests to open a document among msgs.
func volOpenRequests(msgs []tea.Msg) []uiviewer.OpenRequestMsg {
	var out []uiviewer.OpenRequestMsg
	for _, msg := range msgs {
		if r, ok := msg.(uiviewer.OpenRequestMsg); ok {
			out = append(out, r)
		}
	}
	return out
}

// volumeSourceOf presses enter on name and returns the one Source it asked to open.
func volumeSourceOf(t *testing.T, m Model, name string) viewer.Source {
	t.Helper()
	_, msgs := volPressEnterOn(t, m, name)
	reqs := volOpenRequests(msgs)
	if len(reqs) != 1 || reqs[0].Source == nil {
		t.Fatalf("enter on %q produced %d open requests (%v), want exactly one with a source", name, len(reqs), msgs)
	}
	return reqs[0].Source
}

// openedVolumeViewer is the document viewer on the source enter asked for, loaded.
func openedVolumeViewer(t *testing.T, src viewer.Source) uiviewer.Model {
	t.Helper()
	v := uiviewer.NewWithSource(testConfig(), src)
	v = volFeedViewer(t, v, tea.WindowSizeMsg{Width: 100, Height: 40})
	init := v.Init()
	if init == nil {
		t.Fatal("the viewer's Init loads nothing")
	}
	return volFeedViewer(t, v, testutil.Msgs(init)...)
}

func volFeedViewer(t *testing.T, v uiviewer.Model, msgs ...tea.Msg) uiviewer.Model {
	t.Helper()
	for _, msg := range msgs {
		next, _ := v.Update(msg)
		var ok bool
		if v, ok = next.(uiviewer.Model); !ok {
			t.Fatalf("the viewer's Update returned %T", next)
		}
	}
	return v
}

// volTextOf is the viewer's body in the text display (the tree is the default, f leaves it).
func volTextOf(t *testing.T, v uiviewer.Model) (uiviewer.Model, string) {
	t.Helper()
	v = volFeedViewer(t, v, testutil.Key("f"))
	return v, ansi.Strip(v.Render())
}

// ── Criterion 1: enter opens the inspect in the viewer ───────────────────────

func TestEnterOnAVolumeOpensItsInspectInTheViewerWithOneRead(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := volumeInspectEngine(t, shape, "smb", smbDoc)
		m := withUsage(t, volumesModel(t, inspectVolumes()...))
		before := len(fake.Invocations())

		src := volumeSourceOf(t, m, "smb")

		if src.Kind() != viewer.KindJSON {
			t.Errorf("Kind() = %v, want viewer.KindJSON", src.Kind())
		}
		if !strings.Contains(src.Name(), "smb") {
			t.Errorf("Name() = %q, want it to name the volume", src.Name())
		}
		v := openedVolumeViewer(t, src)

		// ONE `volume inspect` for the whole opening, whichever side (the Cmd of enter or the
		// viewer's load) reads it, and nothing else asked of the engine after the usage read.
		n, all := volumeInspectCalls(fake)
		if n != 1 {
			t.Fatalf("the engine was asked %d `volume inspect`, want exactly 1: %v", n, all)
		}
		if last := all[len(all)-1]; !slices.Equal(last, []string{"volume", "inspect", "smb"}) {
			t.Errorf("argv = %q, want [volume inspect smb] (no --format: the viewer shows the engine's JSON)", last)
		}
		if extra := len(all) - before; extra != 1 {
			t.Errorf("enter and the load started %d processes, want 1: %v", extra, all[before:])
		}

		_, text := volTextOf(t, v)
		for _, want := range []string{`"Driver": "local"`, `"Name": "smb"`, `"Scope": "local"`, `"app": "files"`} {
			if !strings.Contains(text, want) {
				t.Errorf("the document does not show %s:\n%s", want, text)
			}
		}
	})
}

// enter changes nothing of the view: same tab, same row, no form, no modal, no tab change
// (the viewer is the router's screen, esc returns here).
func TestEnterOnAVolumeLeavesTheTabTheCursorAndTheTableAsTheyWere(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		volumeInspectEngine(t, shape, "smb", smbDoc)
		m := selectVolumeName(t, volumesModel(t, inspectVolumes()...), "smb")
		rowsBefore := fmt.Sprint(m.volumeTable.Table().Rows())

		after, msgs := volPressEnterOn(t, m, "smb")

		if len(volOpenRequests(msgs)) != 1 {
			t.Fatalf("enter produced %v, want one open request", msgs)
		}
		if after.activeTab != tabVolumes {
			t.Errorf("active tab = %d, want the Volumes tab", after.activeTab)
		}
		if v := after.getSelectedVolume(); v == nil || v.Name != "smb" {
			t.Errorf("selected volume = %+v, want smb", v)
		}
		if after.resourceForm != nil || after.confirmModal != nil || after.networkInspectForm != nil {
			t.Error("enter opened a form or a modal over the Volumes tab")
		}
		if got := fmt.Sprint(after.volumeTable.Table().Rows()); got != rowsBefore {
			t.Errorf("the volume table changed:\n%s\nwas\n%s", got, rowsBefore)
		}
	})
}

// An anonymous volume (64 hexadecimal digits) goes to the engine with its full name, never the
// shortened form the table and the confirmations may draw.
func TestEnterOnAnAnonymousVolumeGivesTheEngineItsFullName(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := volumeInspectEngine(t, shape, anonVolume, volPlainDoc)
		m := volumesModel(t, inspectVolumes()...)

		openedVolumeViewer(t, volumeSourceOf(t, m, anonVolume))

		n, all := volumeInspectCalls(fake)
		if n != 1 || !slices.Equal(all[len(all)-1], []string{"volume", "inspect", anonVolume}) {
			t.Errorf("argv = %v (%d inspects), want exactly [volume inspect %s]", all, n, anonVolume)
		}
	})
}

// A volume being removed still opens: reading it removes nothing and the engine answers for
// itself (a volume that is gone says so). ASSUMPTION of this test, see the report: the story
// does not say.
func TestEnterOnAVolumeBeingRemovedStillOpensItWithItsFullName(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := volumeInspectEngine(t, shape, "pgdata", volPlainDoc)
		m := volumesModel(t, inspectVolumes()...)
		m.volumeTable.MarkBusy("pgdata", "Removing pgdata")

		openedVolumeViewer(t, volumeSourceOf(t, m, "pgdata"))

		if n, all := volumeInspectCalls(fake); n != 1 {
			t.Errorf("the engine was asked %d `volume inspect`, want 1: %v", n, all)
		}
		for _, inv := range fake.Invocations() {
			if isDestructive(inv.Args) {
				t.Errorf("enter on a volume being removed ran %q", inv.Args)
			}
		}
	})
}

// A name that is not a volume name (a list the engine never gave, a bug) reaches no argv: the
// engine is never started, whichever way the view refuses (a footer error, or an open that
// fails to load).
func TestEnterOnAMalformedVolumeNameStartsNoEngine(t *testing.T) {
	for _, name := range []string{"-v", "--all", "a b", "a;b", "$(x)", "../x"} {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, fakeUsers{})
				m := volumesModel(t, docker.Volume{Name: name, Driver: "local"})

				_, msgs := volPressEnterOn(t, m, name)
				for _, req := range volOpenRequests(msgs) {
					openedVolumeViewer(t, req.Source) // a source whose Load must fail without the engine
				}

				for _, inv := range fake.Invocations() {
					if len(inv.Args) > 0 && inv.Args[0] == "volume" {
						t.Errorf("the engine was asked %q for the malformed name %q", inv.Args, name)
					}
				}
			})
		})
	}
}

// ── Non-regression: the other enters ─────────────────────────────────────────

func TestEnterOnAnImageStillAsksForItsScanDetails(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, fakeUsers{})
		m := selectImageID(t, usageImagesModel(t), imgNginx)
		// enter is the scan details of a row that IS scanned: an unscanned row scans (DEVDESK-975).
		m = feed(t, m, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
			m.getSelectedImage().Name(): {Critical: 1},
		}})

		_, cmd := step(t, m, testutil.Key("enter"))

		var details int
		for _, msg := range testutil.Msgs(cmd) {
			if _, ok := msg.(ScanDetailsRequestMsg); ok {
				details++
			}
			if _, ok := msg.(uiviewer.OpenRequestMsg); ok {
				t.Error("enter on an image opened a document")
			}
		}
		if details != 1 {
			t.Errorf("enter on an image produced %d scan-details requests, want 1", details)
		}
		for _, inv := range fake.Invocations() {
			if len(inv.Args) > 0 && inv.Args[0] == "volume" {
				t.Errorf("enter on an image asked the engine for %q", inv.Args)
			}
		}
	})
}

// ── Rule 130: one availability, the same keys in every state ─────────────────

func TestEnterOnTheVolumesTabIsAdvertisedAndGreyedWhenThereIsNoRow(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := volumeInspectEngine(t, shape, "smb", smbDoc)
		withRow := selectVolumeName(t, volumesModel(t, inspectVolumes()...), "smb")
		noRow := volumesModel(t)

		if !testutil.HasShortcut(withRow.GetShortcuts(), "enter") {
			t.Fatalf("enter is not advertised on the Volumes tab: %v", testutil.ShortcutKeys(withRow.GetShortcuts()))
		}
		if !testutil.ShortcutEnabled(withRow.GetShortcuts(), "enter") {
			t.Error("enter is greyed on a volume")
		}
		var description string
		for _, sc := range withRow.GetShortcuts() {
			if sc.Key == "enter" {
				description = sc.Description
			}
		}
		if !strings.Contains(strings.ToLower(description), "inspect") {
			t.Errorf("enter is described as %q, want it to say it inspects", description)
		}

		if !testutil.ShortcutDisabled(noRow.GetShortcuts(), "enter") {
			t.Error("enter is not greyed with no volume listed")
		}
		if got, want := testutil.ShortcutKeys(noRow.GetShortcuts()), testutil.ShortcutKeys(withRow.GetShortcuts()); !slices.Equal(got, want) {
			t.Errorf("the advertised keys changed with the state\n got: %v\nwant: %v", got, want)
		}

		next, cmd := step(t, noRow, testutil.Key("enter"))
		footerIs(t, next, sharedcomponents.LevelWarning, reasonNoVolume)
		for _, msg := range testutil.Msgs(cmd) {
			if _, timer := msg.(sharedcomponents.ClearFooterMsg); timer {
				continue
			}
			t.Errorf("enter with no volume produced %T", msg)
		}
		if n, all := volumeInspectCalls(fake); n != 0 {
			t.Errorf("enter with no volume asked the engine: %v", all)
		}
	})
}

// J, D and P keep their own availability on the tab (one more key did not move them).
func TestTheOtherKeysOfTheVolumesTabAreUnchanged(t *testing.T) {
	m := selectVolumeName(t, volumesModel(t, inspectVolumes()...), "smb")
	for _, key := range []string{"N", "D", "J", "P"} {
		if !testutil.HasShortcut(m.GetShortcuts(), key) {
			t.Errorf("%s is no longer advertised on the Volumes tab: %v", key, testutil.ShortcutKeys(m.GetShortcuts()))
		}
	}
}

// ── Criterion 3: the help (Rule 114) ─────────────────────────────────────────

func TestTheHelpOfTheVolumesTabListsEnter(t *testing.T) {
	c := loadedModel(t).GetHelpContent()

	enter := bindingByLabel(t, c, "enter (Volumes)")
	if len(enter) != 1 {
		t.Fatalf("%d bindings for enter (Volumes), want exactly 1 (labels: %q)", len(enter), bindingLabels(c))
	}
	lower := strings.ToLower(enter[0].Description)
	for _, want := range []string{"inspect", "json", "mask"} {
		if !strings.Contains(lower, want) {
			t.Errorf("enter (Volumes) = %q, want it to mention %q (what opens, and that secret options are hidden)", enter[0].Description, want)
		}
	}

	var body string
	for _, s := range c.Sections {
		if s.Title == "Volumes Tab" {
			body = s.Body
		}
	}
	if !strings.Contains(strings.ToLower(body), "enter") || !strings.Contains(strings.ToLower(body), "inspect") {
		t.Errorf("the Volumes Tab section = %q, want it to say that Enter inspects the volume", body)
	}
}

// ── The masking of the inspect (decision of the orchestrator) ────────────────

// volMaskCase is one document and what masking it must give. Both are decoded before they are
// compared: the layout of the output is not the test's concern, the values are.
type volMaskCase struct {
	name    string
	doc     string
	want    string
	count   int
	secrets []string // none of these may remain in the masked text
}

func volMaskCases() []volMaskCase {
	return []volMaskCase{
		{"a CIFS volume: a password in o and under the key password", smbDoc, smbMasked, 2, []string{"hunter2", "hunter3"}},
		{
			name:  "every sensitive sub-option of o, any case, the value cut at the first equals sign",
			doc:   `[{"Name":"v","Driver":"local","Options":{"o":"uid=1000,TOKEN=t1,Password=a=b,api_key=k2,credentials=/etc/smb.creds,ro","type":"cifs"}}]`,
			want:  `[{"Name":"v","Driver":"local","Options":{"o":"uid=1000,TOKEN=` + volMask + `,Password=` + volMask + `,api_key=` + volMask + `,credentials=` + volMask + `,ro","type":"cifs"}}]`,
			count: 4, secrets: []string{"t1", "a=b", "k2", "smb.creds"},
		},
		{
			name:  "the canary, in o and under an option key",
			doc:   `[{"Name":"v","Options":{"o":"SECRET=canary,rw","SECRET":"canary"}}]`,
			want:  `[{"Name":"v","Options":{"o":"SECRET=` + volMask + `,rw","SECRET":"` + volMask + `"}}]`,
			count: 2, secrets: []string{"canary"},
		},
		{
			name:  "a value with an escaped quote is hidden whole",
			doc:   `[{"Name":"v","Options":{"o":"password=h\"unter2,rw"}}]`,
			want:  `[{"Name":"v","Options":{"o":"password=` + volMask + `,rw"}}]`,
			count: 1, secrets: []string{"unter2"},
		},
		{
			name:  "nothing sensitive (NFS): the document is as the engine printed it",
			doc:   `[{"Name":"nfs","Options":{"device":":/exports","o":"addr=10.0.0.5,rw,noatime","type":"nfs"}}]`,
			want:  `[{"Name":"nfs","Options":{"device":":/exports","o":"addr=10.0.0.5,rw,noatime","type":"nfs"}}]`,
			count: 0,
		},
		{"Options null, as docker prints a plain local volume", volPlainDoc, volPlainDoc, 0, nil},
		{
			name:  "podman: Options empty and the podman fields",
			doc:   `[{"Name":"pg","Driver":"local","Mountpoint":"/home/u/.local/share/containers/storage/volumes/pg/_data","CreatedAt":"2026-11-28T10:00:00.123456789+01:00","Labels":{},"Scope":"local","Options":{},"Anonymous":false,"MountCount":0,"NeedsCopyUp":true,"NeedsChown":true,"LockNumber":3}]`,
			want:  `[{"Name":"pg","Driver":"local","Mountpoint":"/home/u/.local/share/containers/storage/volumes/pg/_data","CreatedAt":"2026-11-28T10:00:00.123456789+01:00","Labels":{},"Scope":"local","Options":{},"Anonymous":false,"MountCount":0,"NeedsCopyUp":true,"NeedsChown":true,"LockNumber":3}]`,
			count: 0,
		},
		{
			name:  "only the values of Options are touched: a name, a mountpoint and a label value that contain key stay",
			doc:   `[{"Name":"api-key-store","Driver":"local","Mountpoint":"/data/keys/_data","Labels":{"app":"web","com.example.owner":"team-key-vault"},"Options":{"o":"rw"},"Scope":"local"}]`,
			want:  `[{"Name":"api-key-store","Driver":"local","Mountpoint":"/data/keys/_data","Labels":{"app":"web","com.example.owner":"team-key-vault"},"Options":{"o":"rw"},"Scope":"local"}]`,
			count: 0,
		},
		{
			name:  "two volumes in one answer",
			doc:   `[{"Name":"a","Options":{"o":"password=p1"}},{"Name":"b","Options":{"o":"token=p2"}}]`,
			want:  `[{"Name":"a","Options":{"o":"password=` + volMask + `"}},{"Name":"b","Options":{"o":"token=` + volMask + `"}}]`,
			count: 2, secrets: []string{"p1", "p2"},
		},
	}
}

func volDecodeJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON (%v):\n%s", err, s)
	}
	return v
}

func maskableVolume(t *testing.T) viewer.Maskable {
	t.Helper()
	pinEngine(t, engine.Docker)
	volumeInspectEngine(t, engine.Current(), "smb", smbDoc)
	src := volumeSourceOf(t, volumesModel(t, inspectVolumes()...), "smb")
	maskable, ok := src.(viewer.Maskable)
	if !ok {
		t.Fatalf("the inspect of a volume is a %T, which cannot mask (viewer.Maskable): its Options may hold a password", src)
	}
	return maskable
}

func TestTheInspectOfAVolumeHidesTheValuesOfItsSensitiveOptions(t *testing.T) {
	maskable := maskableVolume(t)
	for _, tc := range volMaskCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, count, err := maskable.Mask([]byte(tc.doc), nil)

			if err != nil {
				t.Fatalf("Mask() error = %v", err)
			}
			if count != tc.count {
				t.Errorf("Mask() hid %d values, want %d", count, tc.count)
			}
			if !reflect.DeepEqual(volDecodeJSON(t, string(got)), volDecodeJSON(t, tc.want)) {
				t.Errorf("Mask() =\n%s\nwant\n%s", got, tc.want)
			}
			for _, secret := range tc.secrets {
				if strings.Contains(string(got), secret) {
					t.Errorf("the masked document still holds %q:\n%s", secret, got)
				}
			}
		})
	}
}

// The matcher is the context's: a pattern of containers.sensitive_env hides a sub-option the
// defaults would show, and a nil matcher is the defaults.
func TestTheMaskOfAVolumeInspectFollowsTheConfiguredPatterns(t *testing.T) {
	maskable := maskableVolume(t)
	const doc = `[{"Name":"v","Options":{"o":"pw=abc,rw"}}]`
	matcher, err := secretenv.New([]string{"^pw$"})
	if err != nil {
		t.Fatal(err)
	}

	shown, _, err := maskable.Mask([]byte(doc), nil)
	if err != nil || !strings.Contains(string(shown), "pw=abc") {
		t.Errorf("the default patterns hid pw=abc (or failed: %v):\n%s", err, shown)
	}
	hidden, count, err := maskable.Mask([]byte(doc), matcher)
	if err != nil || count != 1 || strings.Contains(string(hidden), "abc") || !strings.Contains(string(hidden), "pw="+volMask) {
		t.Errorf("a configured pattern ^pw$ did not hide the value (count %d, err %v):\n%s", count, err, hidden)
	}
}

// A document that cannot be read to its end shows nothing: handing it back would show the very
// values this exists to hide.
func TestAnUnreadableVolumeInspectIsRefusedNotShown(t *testing.T) {
	maskable := maskableVolume(t)
	for name, doc := range map[string]string{
		"truncated":       `[{"Name":"smb","Options":{"o":"username=u,password=hunter2`,
		"truncated later": `[{"Name":"smb","Options":{"o":"username=u,password=hunter2"}`,
		"empty":           ``,
		"not JSON":        `Error: No such volume: smb`,
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := maskable.Mask([]byte(doc), nil)

			if err == nil {
				t.Fatalf("Mask() accepted an unreadable document and returned %q", got)
			}
			if strings.Contains(string(got), "hunter2") || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("the refusal carries the secret: out %q, error %q", got, err)
			}
		})
	}
}

// ── m, on the viewer the source opens ───────────────────────────────────────

func TestTheVolumeInspectOpensMaskedAndMRevealsThenMasksAgain(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		volumeInspectEngine(t, shape, "smb", smbDoc)
		v := openedVolumeViewer(t, volumeSourceOf(t, volumesModel(t, inspectVolumes()...), "smb"))

		// The tree is the opening display: nothing is revealed there either.
		if tree := ansi.Strip(v.Render()); strings.Contains(tree, "hunter") {
			t.Fatalf("the tree shows a secret:\n%s", tree)
		}
		v, text := volTextOf(t, v)
		for _, want := range []string{"password=" + volMask, `"password": "` + volMask + `"`, "username=u", "//srv/share"} {
			if !strings.Contains(text, want) {
				t.Errorf("the masked inspect does not show %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "hunter") {
			t.Errorf("the masked inspect shows a secret:\n%s", text)
		}

		v = volFeedViewer(t, v, testutil.Key("m"))
		if revealed := ansi.Strip(v.Render()); !strings.Contains(revealed, "password=hunter2") || !strings.Contains(revealed, `"password": "hunter3"`) {
			t.Errorf("m did not reveal the values:\n%s", revealed)
		}

		v = volFeedViewer(t, v, testutil.Key("m"))
		if again := ansi.Strip(v.Render()); strings.Contains(again, "hunter") || !strings.Contains(again, "password="+volMask) {
			t.Errorf("m again did not hide the values:\n%s", again)
		}
	})
}

// `m` is offered on every volume inspect, whether or not something is hidden in it, as it is on
// a container's: the same keys in both states (Rule 130).
func TestMIsAdvertisedOnAVolumeInspectWhateverItHolds(t *testing.T) {
	pinEngine(t, engine.Docker)
	var keys [][]string
	for name, doc := range map[string]string{"smb": smbDoc, "pgdata": volPlainDoc} {
		volumeInspectEngine(t, engine.Current(), name, doc)
		v := openedVolumeViewer(t, volumeSourceOf(t, volumesModel(t, inspectVolumes()...), name))

		if !testutil.ShortcutEnabled(v.GetShortcuts(), "m") {
			t.Errorf("m is missing or greyed on the inspect of %s: %v", name, testutil.ShortcutKeys(v.GetShortcuts()))
		}
		keys = append(keys, testutil.ShortcutKeys(v.GetShortcuts()))
	}
	if len(keys) == 2 && !slices.Equal(keys[0], keys[1]) {
		t.Errorf("the advertised keys depend on the document: %v and %v", keys[0], keys[1])
	}
}
