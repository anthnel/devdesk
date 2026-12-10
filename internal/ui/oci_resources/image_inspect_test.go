package ociresources

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// OC-42 (DEVDESK-853): `enter` on the Layers level of an image opens the JSON of the IMAGE
// (`image inspect`) in the document viewer, masked like the inspect of a container (OC-13);
// `enter` on the Images tab itself is still the scan details.
//
// What the tests drive: the keys, Update, Render, GetShortcuts and GetHelpContent of this view,
// and what it hands the router: a uiviewer.OpenRequestMsg whose Source is the viewer's own
// contract (Name, Kind, Load, and viewer.Maskable). The masking itself is reached through that
// Source, never through a function of this package: where the masker lives is the coder's
// choice (internal/ui/containers cannot be imported from here, it imports this package).
// What the viewer does with the Source (m, Y, the footer, the header) is in
// internal/ui/viewer/image_inspect_test.go; the way back (esc) in
// internal/app/image_inspect_routing_test.go; the canary in
// internal/ui/viewer/canary_image_inspect_test.go.
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED (see internal/docker/image_inspect_test.go):
// docker prints Config and, on the classic image store, ContainerConfig; podman prints Config,
// a top-level Labels and a History. Both are to be confirmed by the recording (the follow-up of
// DEVDESK-962).
//
// Seams are global (the engine, the runner PATH): no t.Parallel.

const inspectSecret = "hunter2" // the value of API_TOKEN in the documents below

// imageInspectJSON is what the fake engine prints for nginx:1.27, in the layout the engine
// uses (four-space indent, an array of one object). Labels carry nothing sensitive: whether
// they should be masked is an open question of the story, not pinned here.
func imageInspectJSON(shape engine.Shape) string {
	if shape.Name == engine.Podman {
		return `[
    {
        "Id": "` + fullImageID(imgNginx) + `",
        "RepoTags": ["docker.io/library/nginx:1.27"],
        "Config": {
            "User": "nginx",
            "Env": [
                "API_TOKEN=` + inspectSecret + `",
                "LOG_LEVEL=info",
                "PATH=/usr/local/bin:/usr/bin"
            ],
            "Cmd": ["nginx", "-g", "daemon off;"],
            "ExposedPorts": {"80/tcp": {}}
        },
        "Labels": {"maintainer": "NGINX Docker Maintainers"},
        "History": [
            {"created": "2023-03-14T09:26:53Z", "created_by": "/bin/sh -c #(nop) ADD file:abc123 in / "}
        ]
    }
]
`
	}
	return `[
    {
        "Id": "sha256:` + fullImageID(imgNginx) + `",
        "RepoTags": ["nginx:1.27"],
        "Config": {
            "User": "nginx",
            "Env": [
                "API_TOKEN=` + inspectSecret + `",
                "LOG_LEVEL=info",
                "PATH=/usr/local/bin:/usr/bin"
            ],
            "Cmd": ["nginx", "-g", "daemon off;"],
            "ExposedPorts": {"80/tcp": {}},
            "Labels": {"maintainer": "NGINX Docker Maintainers"}
        },
        "ContainerConfig": {
            "Env": [
                "API_TOKEN=` + inspectSecret + `",
                "LOG_LEVEL=info"
            ]
        }
    }
]
`
}

// maskedImageInspectJSON is the same document with only the values of the sensitive variables
// replaced, which is all the masking may change: the engine's layout, order and every other
// byte stay.
func maskedImageInspectJSON(shape engine.Shape) string {
	return strings.ReplaceAll(imageInspectJSON(shape), `"API_TOKEN=`+inspectSecret+`"`, `"API_TOKEN=********"`)
}

// maskedInImageInspect is how many values the masking hides in that document: Config.Env, and
// on docker ContainerConfig.Env too.
func maskedInImageInspect(shape engine.Shape) int {
	if shape.Name == engine.Docker {
		return 2
	}
	return 1
}

// imageInspectArgv is the one read of an image's document, for an image ID as the list holds it.
func imageInspectArgv(id string) []string { return []string{"image", "inspect", id} }

// inspectEngine puts the fake engine on PATH, answering the history of imgNginx with history
// and its inspect with inspect, and nothing else.
func inspectEngine(t *testing.T, shape engine.Shape, history, inspect fakecli.Reply) *fakecli.Fake {
	t.Helper()
	return engineWith(t, shape, fakeUsers{},
		exchange(history, layersArgv(shape, imgNginx)...),
		exchange(inspect, imageInspectArgv(imgNginx)...),
	)
}

// inspectCalls are the `image inspect <id>` the engine was asked: the whole document, not the
// `--format` reads of the lists.
func inspectCalls(f *fakecli.Fake) [][]string {
	var calls [][]string
	for _, inv := range f.Invocations() {
		if len(inv.Args) == 3 && inv.Args[0] == "image" && inv.Args[1] == "inspect" {
			calls = append(calls, inv.Args)
		}
	}
	return calls
}

// pressInspect presses enter on the model and returns it as Update left it, the command, and
// the request for the viewer that command produced.
func pressInspect(t *testing.T, m Model) (Model, tea.Cmd, uiviewer.OpenRequestMsg) {
	t.Helper()
	next, cmd := step(t, m, testutil.Key("enter"))
	if cmd == nil {
		t.Fatal("enter on the Layers level returned no command: nothing opens the inspect")
	}
	open, ok := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd)
	if !ok || open.Source == nil {
		t.Fatalf("enter on the Layers level produced %T, want a uiviewer.OpenRequestMsg with a Source", testutil.Msg(cmd))
	}
	return next, cmd, open
}

// inspectOfLevel is nginx:1.27's Layers level on a fake engine that answers both reads.
func inspectOfLevel(t *testing.T, shape engine.Shape) (Model, *fakecli.Fake) {
	t.Helper()
	fake := inspectEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()}, fakecli.Reply{Stdout: imageInspectJSON(shape)})
	m, cmd := openLayers(t, imagesAtWidth(t, 180))
	return answered(t, m, cmd), fake
}

// ── Criterion 1: enter opens the image's JSON in the viewer ──────────────────

func TestEnterOnTheLayersLevelOpensTheImageInspectInTheViewer(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, fake := inspectOfLevel(t, shape)
		journal := len(fake.Invocations())
		cursor := m.layers.table.Cursor()

		next, _, open := pressInspect(t, m)

		// Rule 110: Update asks the engine nothing; the read belongs to a command.
		if n := len(fake.Invocations()); n != journal {
			t.Fatalf("Update started the engine %d times, the read belongs to a command (Rule 110): %+v", n-journal, fake.Invocations()[journal:])
		}
		if kind := open.Source.Kind(); kind != viewer.KindJSON {
			t.Errorf("Source.Kind() = %q, want %q: the document is the engine's JSON", kind, viewer.KindJSON)
		}
		if name := open.Source.Name(); !strings.Contains(name, "inspect") || !strings.Contains(name, "nginx:1.27") {
			t.Errorf("Source.Name() = %q, want it to say `inspect` and name the image", name)
		}

		data, err := open.Source.Load()

		if err != nil {
			t.Fatalf("Source.Load() = %v, want the image's JSON", err)
		}
		if string(data) != imageInspectJSON(shape) {
			t.Errorf("Source.Load() is not the engine's document byte for byte:\n got: %q\nwant: %q", data, imageInspectJSON(shape))
		}
		calls := inspectCalls(fake)
		if len(calls) != 1 || fmt.Sprint(calls[0]) != fmt.Sprint(imageInspectArgv(imgNginx)) {
			t.Errorf("`image inspect` calls = %v, want exactly one, %v: the image, by its ID", calls, imageInspectArgv(imgNginx))
		}
		if n := historyCalls(fake); n != 1 {
			t.Errorf("the history was read %d times, want the one of the opening", n)
		}
		// The view opens on the document without changing tab or level: esc comes back here.
		if !atLayers(next) || next.activeTab != tabImages || next.layers.table.Cursor() != cursor {
			t.Errorf("enter moved the view: Layers open %v, tab %d, cursor %d (was %d)", atLayers(next), next.activeTab, next.layers.table.Cursor(), cursor)
		}
		if next.footer.Text() != "" {
			t.Errorf("enter left a footer message on the level: %q", next.footer.Text())
		}
	})
}

// The inspect is the IMAGE's, whatever the level is doing and whichever row the cursor is on:
// while the layers load, and on every layer row (the first has a layer ID of its own, the
// others are <missing>). The argv holds the image's ID and never a layer's.
func TestEnterInspectsTheImageWhileTheLayersLoadAndOnEveryLayerRow(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := inspectEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()}, fakecli.Reply{Stdout: imageInspectJSON(shape)})
		loading, cmd := openLayers(t, imagesAtWidth(t, 180))

		_, _, open := pressInspect(t, loading)
		if _, err := open.Source.Load(); err != nil {
			t.Fatalf("while the layers load: Load() = %v", err)
		}
		if name := open.Source.Name(); !strings.Contains(name, "nginx:1.27") {
			t.Errorf("while the layers load: Name() = %q, want the image's", name)
		}

		m := answered(t, loading, cmd)
		rows := len(m.layers.table.Items())
		if rows != 7 {
			t.Fatalf("setup: %d layer rows, want 7", rows)
		}
		for row := 0; row < rows; row++ {
			_, _, open := pressInspect(t, m)
			if _, err := open.Source.Load(); err != nil {
				t.Fatalf("row %d: Load() = %v", row, err)
			}
			if name := open.Source.Name(); !strings.Contains(name, "nginx:1.27") {
				t.Errorf("row %d: Name() = %q, want the image's, not the layer's", row, name)
			}
			m = feed(t, m, testutil.Key("down"))
		}

		want := fmt.Sprint(imageInspectArgv(imgNginx))
		calls := inspectCalls(fake)
		if len(calls) != 1+rows {
			t.Fatalf("`image inspect` calls = %d, want one per opening (%d): %v", len(calls), 1+rows, calls)
		}
		for i, call := range calls {
			if fmt.Sprint(call) != want {
				t.Errorf("opening %d asked %v, want %v: the inspect of a layer is not what the story asks", i, call, want)
			}
		}
	})
}

// A refresh moves the images table under the level; the level stays the image it was opened
// on (OC-41), and so does its inspect.
func TestTheInspectIsOfTheLevelsImageAfterARefresh(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, fake := inspectOfLevel(t, shape)
		reordered := append([]docker.Image{}, usageImages()...)
		reordered[0], reordered[len(reordered)-1] = reordered[len(reordered)-1], reordered[0]
		m = feed(t, m, ImagesListMsg{Images: reordered}, testutil.Key("down"))

		_, _, open := pressInspect(t, m)
		if _, err := open.Source.Load(); err != nil {
			t.Fatalf("Load() = %v", err)
		}

		if calls := inspectCalls(fake); len(calls) != 1 || fmt.Sprint(calls[0]) != fmt.Sprint(imageInspectArgv(imgNginx)) {
			t.Errorf("`image inspect` calls = %v, want only %v: the level's image", calls, imageInspectArgv(imgNginx))
		}
	})
}

// An image with no tag is titled by its short ID on the level, and so is its inspect.
func TestTheInspectOfAnImageWithNoTagIsNamedByItsShortID(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{Stdout: nginxLayers()}, layersArgv(shape, imgNoTag)...),
			exchange(fakecli.Reply{Stdout: imageInspectJSON(shape)}, imageInspectArgv(imgNoTag)...))
		m := selectImageID(t, imagesAtWidth(t, 180), imgNoTag)
		m, cmd := step(t, m, testutil.Key("right"))
		m = answered(t, m, cmd)

		_, _, open := pressInspect(t, m)

		name := open.Source.Name()
		if !strings.Contains(name, imgNoTag) || strings.Contains(name, "<none>") {
			t.Errorf("Source.Name() = %q, want the short ID %s and no <none>", name, imgNoTag)
		}
	})
}

// The inspect is of the image: how the layers fared says nothing about it, so enter works on
// a level that failed to read, is empty, or has nothing to mask. (The story is silent on these
// states; this is the Rule 130 reading, a key that is advertised on every state of a level.)
func TestEnterWorksOnAFailedAnEmptyAndAPlainLevel(t *testing.T) {
	cases := map[string]fakecli.Reply{
		"failed": {Stderr: "Error: no such image\n", Exit: 1},
		"empty":  {Stdout: "\n"},
		"plain":  {Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 1, "RUN true")},
	}
	for name, history := range cases {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := inspectEngine(t, shape, history, fakecli.Reply{Stdout: imageInspectJSON(shape)})
				m, cmd := openLayers(t, imagesAtWidth(t, 180))
				m = answered(t, m, cmd)

				_, _, open := pressInspect(t, m)
				if _, err := open.Source.Load(); err != nil {
					t.Fatalf("Load() = %v", err)
				}

				if calls := inspectCalls(fake); len(calls) != 1 {
					t.Errorf("`image inspect` calls = %v, want one", calls)
				}
			})
		})
	}
}

// S1: an ID that is not an image ID never reaches the engine as an inspect, whatever the list
// holds. Either enter refuses (no request) or the Source refuses at Load, with the sentinel.
func TestAMalformedImageIDIsNeverInspected(t *testing.T) {
	for _, id := range []string{"aaa1111", "-f", imgNginx + " --all", "../" + imgNginx, "--format={{json .}}"} {
		t.Run(id, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, fakeUsers{}, anyOf(fakecli.Reply{Stdout: nginxLayers()}, "image", "history"))
				m := feed(t, newTestModel(t), ImagesListMsg{Images: []docker.Image{{ID: id, Repository: "evil", Tag: "1"}}})
				m, cmd := step(t, m, testutil.Key("right"))
				m = answered(t, m, cmd)

				_, enterCmd := step(t, m, testutil.Key("enter"))
				for _, msg := range testutil.Msgs(enterCmd) {
					if open, ok := msg.(uiviewer.OpenRequestMsg); ok && open.Source != nil {
						if _, err := open.Source.Load(); !errors.Is(err, docker.ErrInvalidImageID) {
							t.Errorf("Load() of %q = %v, want an error wrapping ErrInvalidImageID", id, err)
						}
					}
				}

				if calls := inspectCalls(fake); len(calls) != 0 {
					t.Errorf("the engine was asked to inspect %q: %v", id, calls)
				}
				for _, inv := range fake.Invocations() {
					if len(inv.Args) >= 2 && inv.Args[1] == "inspect" && len(inv.Args) > 2 && strings.Contains(strings.Join(inv.Args, " "), id) {
						t.Errorf("the malformed ID %q reached the engine: %v", id, inv.Args)
					}
				}
			})
		})
	}
}

// ── Criterion 2: the masking of OC-13, reached through the Source ────────────

// inspectSource is the Source the level hands the viewer, as a viewer.Maskable.
func inspectSource(t *testing.T, shape engine.Shape) viewer.Maskable {
	t.Helper()
	m, _ := inspectOfLevel(t, shape)
	_, _, open := pressInspect(t, m)
	maskable, ok := open.Source.(viewer.Maskable)
	if !ok {
		t.Fatalf("the Source is a %T: not viewer.Maskable, so the viewer offers no `m` and shows Config.Env in the clear (OC-13, S9)", open.Source)
	}
	return maskable
}

// Config.Env, and ContainerConfig.Env on docker, are masked with the rules of OC-13; nothing
// else of the document changes by a byte; the result is still JSON.
func TestTheImageInspectMasksTheEnvAndOnlyThat(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		src := inspectSource(t, shape)

		out, n, err := src.Mask([]byte(imageInspectJSON(shape)), nil)

		if err != nil {
			t.Fatalf("Mask = %v", err)
		}
		if string(out) != maskedImageInspectJSON(shape) {
			t.Errorf("the masked document differs from the engine's beyond the masked values.\n got: %s\nwant: %s", out, maskedImageInspectJSON(shape))
		}
		if want := maskedInImageInspect(shape); n != want {
			t.Errorf("Mask counted %d values, want %d (the header says `masked (N)`)", n, want)
		}
		var doc []struct{ Config struct{ Env []string } }
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("the masked inspect is not JSON: %v\n%s", err, out)
		}
		if got, want := strings.Join(doc[0].Config.Env, "|"), "API_TOKEN=********|LOG_LEVEL=info|PATH=/usr/local/bin:/usr/bin"; got != want {
			t.Errorf("Config.Env = %q, want %q", got, want)
		}
	})
}

// ContainerConfig is the second place of a docker image where the variables of the build are
// (the container the legacy builder made the last layer in): masking only Config would leave
// the same secret one key further.
func TestTheImageInspectMasksContainerConfigEnvToo(t *testing.T) {
	src := inspectSource(t, pinEngine(t, engine.Docker))
	raw := `[{"Id":"sha256:x","Config":{"Env":["LOG_LEVEL=info"]},"ContainerConfig":{"Env":["DB_PASSWORD=` + inspectSecret + `","LOG_LEVEL=info"]}}]`

	out, n, err := src.Mask([]byte(raw), nil)

	if err != nil {
		t.Fatalf("Mask = %v", err)
	}
	if strings.Contains(string(out), inspectSecret) || n != 1 {
		t.Errorf("ContainerConfig.Env was not masked (counted %d): %s", n, out)
	}
	if want := strings.Replace(raw, inspectSecret, "********", 1); string(out) != want {
		t.Errorf("the document differs beyond the value.\n got: %s\nwant: %s", out, want)
	}
}

// A document that cannot be read to its end is refused, with no output: handing it back
// unchanged would show the values this exists to hide (OC-13).
func TestAnUnreadableImageInspectIsRefusedNotShown(t *testing.T) {
	src := inspectSource(t, pinEngine(t, engine.Docker))
	for name, raw := range map[string]string{
		"cut short": `[{"Config":{"Env":["API_TOKEN=` + inspectSecret + `"`,
		"empty":     ``,
		"not JSON":  `Error: ` + inspectSecret,
	} {
		t.Run(name, func(t *testing.T) {
			out, _, err := src.Mask([]byte(raw), nil)
			if err == nil {
				t.Errorf("Mask accepted %q and returned %q", raw, out)
			}
			if strings.Contains(string(out), inspectSecret) {
				t.Errorf("Mask returned the value with its error: %q", out)
			}
		})
	}
}

// ── The way the inspect and the layers share the screen ──────────────────────

// Nothing the level holds leaves with the request: it carries a Source and nothing of the
// layers (a command that was revealed, the history).
func TestTheRequestCarriesNoValueOfTheLayers(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := inspectOfLevel(t, shape)
		m = feed(t, m, testutil.Key("m")) // the commands of the layers are revealed
		if !strings.Contains(m.Render(), "hunter2") {
			t.Fatal("setup: m did not reveal the layers")
		}

		_, _, open := pressInspect(t, m)

		if text := fmt.Sprintf("%+v", open); strings.Contains(text, "hunter2") || strings.Contains(text, "hunter3") {
			t.Errorf("the request carries a value of the layers: %s", text)
		}
	})
}

// ── Rule 130, Rule 114: the key is advertised and cited ──────────────────────

// enter is lit on every state of the level, like the other keys of the level, and the set of
// keys does not change from one state to the next.
func TestTheLayersLevelAdvertisesEnterWhateverTheState(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		inspectEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()}, fakecli.Reply{Stdout: imageInspectJSON(shape)})
		loading, cmd := openLayers(t, imagesAtWidth(t, 180))
		loaded := answered(t, loading, cmd)
		revealed := feed(t, loaded, testutil.Key("m"))
		empty, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: "\n"})
		plain, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 1, "RUN true")})
		failed, _ := layersOf(t, shape, 180, fakecli.Reply{Stderr: "Error: no such image\n", Exit: 1})

		states := map[string]Model{"loading": loading, "loaded": loaded, "revealed": revealed, "empty": empty, "nothing to mask": plain, "failed": failed}
		want := testutil.ShortcutKeys(loaded.GetShortcuts())
		for name, m := range states {
			sc := m.GetShortcuts()
			if got := testutil.ShortcutKeys(sc); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s: the advertised keys changed\n got: %v\nwant: %v", name, got, want)
			}
			if !testutil.HasShortcut(sc, "enter") || !testutil.ShortcutEnabled(sc, "enter") {
				t.Errorf("%s: enter is absent or greyed on the Layers level: %v", name, testutil.ShortcutKeys(sc))
			}
		}
		for _, s := range loaded.GetShortcuts() {
			if s.Key == "enter" && !strings.Contains(strings.ToLower(s.Description), "inspect") {
				t.Errorf("enter is described as %q, want it to say it inspects the image", s.Description)
			}
		}
	})
}

// The help cites enter on the level (Rule 114) and says what it opens; every key it cites is
// bound in the state it names (the generic check, with the Layers level among the states).
func TestTheHelpCitesEnterOnTheLayersLevel(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})
		content := loadedModel(t).GetHelpContent()

		var found bool
		for _, b := range content.KeyBindings {
			if strings.HasPrefix(b.Key, "enter") && strings.Contains(b.Key, "Layers") {
				found = true
				d := strings.ToLower(b.Description)
				for _, want := range []string{"inspect", "image", "viewer"} {
					if !strings.Contains(d, want) {
						t.Errorf("the help of `%s` = %q, want it to say %q", b.Key, b.Description, want)
					}
				}
			}
		}
		if !found {
			t.Error("no key binding of the help is `enter (Layers)`")
		}

		ociHelpCheck().AssertHelpKeysAreBound(t, content)
	})
}

// ── Criterion 3: the Images tab keeps enter ──────────────────────────────────

// Before a level is opened, and after one was closed (← and esc), enter on the Images tab is
// the scan details of the selected row, asks the engine nothing, and the key is still
// advertised as such. The level's enter did not leak out of it.
func TestEnterOnTheImagesTabIsStillTheScanDetails(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, fake := inspectOfLevel(t, shape)
		for _, back := range []string{"left", "esc"} {
			t.Run(back, func(t *testing.T) {
				closed := feed(t, m, testutil.Key(back))
				if atLayers(closed) {
					t.Fatalf("setup: %s did not close the level", back)
				}
				// enter is the scan details of a row that IS scanned: an unscanned row scans (DEVDESK-975).
				closed = feed(t, closed, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
					closed.getSelectedImage().Name(): {Critical: 1},
				}})
				journal := len(fake.Invocations())

				_, cmd := step(t, closed, testutil.Key("enter"))

				details, ok := testutil.MsgOf[ScanDetailsRequestMsg](cmd)
				if !ok {
					t.Fatalf("enter on the Images tab produced %T, want the scan details request", testutil.Msg(cmd))
				}
				if want := scanKeyFor(closed.scanCache, *closed.getSelectedImage()); details.ImageName != want {
					t.Errorf("enter asked for the details of %q, want the selected row's %q", details.ImageName, want)
				}
				if _, opened := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd); opened {
					t.Error("enter on the Images tab opened the inspect viewer")
				}
				if n := len(fake.Invocations()); n != journal {
					t.Errorf("enter on the Images tab asked the engine: %+v", fake.Invocations()[journal:])
				}
				sc := closed.GetShortcuts()
				if !testutil.ShortcutEnabled(sc, "enter") {
					t.Error("enter is greyed on the Images tab")
				}
				for _, s := range sc {
					if s.Key == "enter" && !strings.Contains(strings.ToLower(s.Description), "scan") {
						t.Errorf("enter on the Images tab is described as %q, want the scan details", s.Description)
					}
				}
			})
		}
	})
}

// The other tabs have their own enter (networks open the inspect form); the level adds none
// to them: leaving the Images tab with a level open drops it.
func TestEnterOnTheOtherTabsIsNotTheImageInspect(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, fake := inspectOfLevel(t, shape)
		journal := len(fake.Invocations())
		m = onTab(t, m, tabNetworks)
		if atLayers(m) {
			t.Fatal("setup: tab did not drop the level")
		}

		_, cmd := step(t, m, testutil.Key("enter"))

		if _, opened := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd); opened {
			t.Error("enter on the Networks tab opened an image inspect")
		}
		for _, inv := range fake.Invocations()[journal:] {
			if len(inv.Args) >= 2 && inv.Args[0] == "image" {
				t.Errorf("enter on the Networks tab asked %v", inv.Args)
			}
		}
	})
}
