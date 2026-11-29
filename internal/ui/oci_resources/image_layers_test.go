package ociresources

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-41 (DEVDESK-852): the Layers level of an image. `→` on an image of the Images tab opens
// « Images › nginx:1.27 (Layers) », a table of Size, Created and Created by read with ONE
// `image history` for the image opened; `←` and esc go back; `m` shows the values the footer
// says are masked.
//
// What the tests drive: the keys, Update, Render, RenderFooter, GetTitle, GetShortcuts,
// GetHeaderInfo and GetHelpContent, on both engines with a strict fakecli. The message the
// read answers with is not named here: a test runs the command `→` returns and feeds back
// what it produced.
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED (see internal/docker/image_history_test.go):
// four tab-separated fields per layer, newest first, the size in bytes. The argv is the one
// that file pins. Both are to be confirmed by the recording.
//
// Seams are global (the engine, the runner PATH): no t.Parallel.

// layerLine is one line of what the fake engine prints.
func layerLine(id, created string, size int64, command string) string {
	return fmt.Sprintf("%s\t%s\t%d\t%s\n", id, created, size, command)
}

const layersMask = "********"

// layersDate is the date of every layer of the machine: old enough that the age never
// changes the cell the tests compare (years).
var layersDate = time.Date(2023, 3, 14, 9, 26, 53, 0, time.UTC)

// nginxLayers is the history of nginx:1.27 on the machine of usageMachine(): seven layers
// (newest first) of 187 000 000 bytes in all, two of which assign a sensitive variable
// (hunter2 and hunter3 are the secrets).
func nginxLayers() string {
	const at = "2023-03-14T09:26:53Z"
	return layerLine("sha256:"+strings.Repeat("a", 64), at, 0, `CMD ["nginx" "-g" "daemon off;"]`) +
		layerLine("<missing>", at, 0, "ARG DB_PASSWORD=hunter3") +
		layerLine("<missing>", at, 0, "EXPOSE map[80/tcp:{}]") +
		layerLine("<missing>", at, 0, "ENV API_TOKEN=hunter2") +
		layerLine("<missing>", at, 0, "ENV LOG_LEVEL=info") +
		layerLine("<missing>", at, 62_000_000, "RUN /bin/sh -c apt-get install -y curl # buildkit") +
		layerLine("<missing>", at, 125_000_000, "ADD file:abc123 in / ")
}

const nginxLayersTotal = 187_000_000

// layersArgv is the one read of an image's history, for the engine of shape.
func layersArgv(shape engine.Shape, id string) []string {
	return []string{"image", "history", "--no-trunc", "--human=false", "--format", shape.Templates.ImageHistory, id}
}

// layersEngine puts the fake engine on PATH, answering the history of imgNginx with reply
// and nothing else (the lists the view refreshes with answer nothing, see engineWith).
func layersEngine(t *testing.T, shape engine.Shape, reply fakecli.Reply) *fakecli.Fake {
	t.Helper()
	return engineWith(t, shape, fakeUsers{}, exchange(reply, layersArgv(shape, imgNginx)...))
}

// historyCalls counts the `image history` the engine was asked.
func historyCalls(f *fakecli.Fake) int {
	n := 0
	for _, inv := range f.Invocations() {
		if len(inv.Args) >= 2 && inv.Args[0] == "image" && inv.Args[1] == "history" {
			n++
		}
	}
	return n
}

// imagesAtWidth is the Images tab of the machine of usageImages(), at width.
func imagesAtWidth(t *testing.T, width int) Model {
	t.Helper()
	return feed(t, New(testConfig()), tea.WindowSizeMsg{Width: width, Height: 30}, ImagesListMsg{Images: usageImages()})
}

// openLayers presses `→` on nginx:1.27 and returns the model as Update left it, before the
// engine answered, and the command that reads the layers.
func openLayers(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m = selectImageID(t, m, imgNginx)
	m, cmd := step(t, m, testutil.Key("right"))
	if !atLayers(m) {
		t.Fatalf("→ on nginx:1.27 did not open the Layers level: title = %q", ansi.Strip(m.GetTitle()))
	}
	return m, cmd
}

// answered runs the command and feeds what it produced back to the model.
func answered(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	return feed(t, m, testutil.Msgs(cmd)...)
}

// layersOf is nginx:1.27's Layers level, read from the fake engine of the current shape.
func layersOf(t *testing.T, shape engine.Shape, width int, reply fakecli.Reply) (Model, *fakecli.Fake) {
	t.Helper()
	fake := layersEngine(t, shape, reply)
	m, cmd := openLayers(t, imagesAtWidth(t, width))
	return answered(t, m, cmd), fake
}

// atLayers reports whether the view shows a Layers level.
func atLayers(m Model) bool { return strings.Contains(ansi.Strip(m.GetTitle()), "(Layers)") }

// footerLine is the info line of the footer, as text.
func footerLine(m Model) string { return strings.TrimSpace(plainOciInfoLine(m, 200)) }

// ── Criterion 1: the level ───────────────────────────────────────────────────

func TestRightOnAnImageOpensTheLayersLevelWithOneRead(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})

		m, cmd := openLayers(t, imagesAtWidth(t, 180))

		// The level is there at once, loading: Update asked the engine nothing (Rule 110).
		title := ansi.Strip(m.GetTitle())
		if want := "Images " + theme.IconChevronRight + " nginx:1.27 (Layers)"; !strings.Contains(title, want) {
			t.Errorf("title = %q, want it to hold %q", title, want)
		}
		if cmd == nil {
			t.Fatal("→ returned no command: nothing reads the layers")
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Fatalf("Update started the engine %d times, the read belongs to the command (Rule 110)", n)
		}

		m = answered(t, m, cmd)

		calls := fake.Invocations()
		if len(calls) != 1 || !calls[0].Matched || fmt.Sprint(calls[0].Args) != fmt.Sprint(layersArgv(shape, imgNginx)) {
			t.Fatalf("engine calls = %+v, want exactly one `image history` with %q", calls, layersArgv(shape, imgNginx))
		}
		body := ansi.Strip(m.Render())
		for _, want := range []string{"Size", "Created", "Created by",
			`CMD ["nginx" "-g" "daemon off;"]`, "EXPOSE map[80/tcp:{}]", "ENV LOG_LEVEL=info",
			"RUN /bin/sh -c apt-get install -y curl # buildkit", "ADD file:abc123 in /",
			formatBytes(62_000_000), formatBytes(125_000_000), "0 B", timeAgo(layersDate)} {
			if !strings.Contains(body, want) {
				t.Errorf("the Layers table lacks %q:\n%s", want, body)
			}
		}
		// The level replaces the image table; it is not drawn under it.
		if strings.Contains(body, "redis") {
			t.Errorf("the Layers level still shows the image list:\n%s", body)
		}
		if want := fmt.Sprintf("7 layers · %s", formatBytes(nginxLayersTotal)); !strings.Contains(footerLine(m), want) {
			t.Errorf("footer = %q, want it to say %q", footerLine(m), want)
		}
		if got := len(strings.Split(m.RenderFooter(180), "\n")); got != m.GetFooterHeight() {
			t.Errorf("RenderFooter is %d lines, GetFooterHeight says %d (Rule 124)", got, m.GetFooterHeight())
		}
	})
}

// A layer has one row, the engine's order is kept (newest first), and nothing asks the engine
// per row: the one call above is all the journal ever holds.
func TestTheLayersKeepTheEnginesOrder(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})

		lines := strings.Split(ansi.Strip(m.Render()), "\n")
		at := func(word string) int {
			for i, l := range lines {
				if strings.Contains(l, word) {
					return i
				}
			}
			t.Fatalf("no line holds %q:\n%s", word, strings.Join(lines, "\n"))
			return -1
		}
		if at(`CMD ["nginx"`) >= at("EXPOSE") || at("EXPOSE") >= at("apt-get install") || at("apt-get install") >= at("ADD file:abc123") {
			t.Error("the layers are not in the engine's order (newest first)")
		}
	})
}

func TestTheLayersCountGoesInTheHeader(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})

		found := false
		for _, info := range m.GetHeaderInfo("") {
			if info.Key == "Layers" {
				found = true
				if info.Value != "7" {
					t.Errorf("header Layers = %q, want 7", info.Value)
				}
			}
			if info.Key == "Images" {
				t.Errorf("the header still counts the Images (%q) on the Layers level", info.Value)
			}
		}
		if !found {
			t.Errorf("the header has no Layers entry: %+v", m.GetHeaderInfo(""))
		}
	})
}

func TestOneLayerIsNotPlural(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		one := layerLine("<missing>", "2023-03-14T09:26:53Z", 5_000_000, "ADD file:abc in /")
		m, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: one})

		if want := "1 layer · " + formatBytes(5_000_000); !strings.Contains(footerLine(m), want) {
			t.Errorf("footer = %q, want %q", footerLine(m), want)
		}
		if strings.Contains(footerLine(m), "1 layers") {
			t.Errorf("footer = %q: a plural for one layer", footerLine(m))
		}
	})
}

// The count is a state of the level, not a message that expires: it is still there once the
// footer message the answer may have set is gone (Rule 128).
func TestTheLayersFooterIsAStateNotAMessage(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})

		m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})

		want := fmt.Sprintf("7 layers · %s", formatBytes(nginxLayersTotal))
		if got := footerLine(m); !strings.Contains(got, want) {
			t.Errorf("footer after the message expired = %q, want it to hold %q", got, want)
		}
		if !strings.Contains(strings.ToLower(footerLine(m)), "miss secrets") {
			t.Errorf("footer after the message expired = %q, want the warning that masking can miss secrets", footerLine(m))
		}
	})
}

// ── Back ─────────────────────────────────────────────────────────────────────

func TestLeftAndEscGoBackToTheImages(t *testing.T) {
	for _, key := range []string{"left", "esc"} {
		t.Run(key, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				m, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})

				m = feed(t, m, testutil.Key(key))

				if atLayers(m) {
					t.Fatalf("%s left the title at %q", key, ansi.Strip(m.GetTitle()))
				}
				body := ansi.Strip(m.Render())
				for _, want := range []string{"nginx", "redis", "postgres"} {
					if !strings.Contains(body, want) {
						t.Errorf("after %s the image table lacks %q:\n%s", key, want, body)
					}
				}
				if img := m.getSelectedImage(); img == nil || img.ID != imgNginx {
					t.Errorf("after %s the cursor is on %+v, want nginx:1.27 where it was", key, img)
				}
				if m.activeTab != tabImages {
					t.Errorf("after %s the active tab is %d, want the Images tab", key, m.activeTab)
				}
			})
		})
	}
}

// ← and esc mean nothing on the Images tab itself, and `m` is the Layers level's: neither
// moves anything there.
func TestLeftEscAndMDoNothingOnTheImagesTab(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})
		m := selectImageID(t, imagesAtWidth(t, 180), imgNginx)
		before := screenOf(m)

		for _, key := range []string{"left", "esc", "m"} {
			next, cmd := step(t, m, testutil.Key(key))
			if cmd != nil {
				t.Errorf("%s on the Images tab returned a command", key)
			}
			if got := screenOf(next); got != before {
				t.Errorf("%s on the Images tab changed the screen", key)
			}
		}
	})
}

// ── Rule 139 and the load ────────────────────────────────────────────────────

func TestTheLayersLevelIsATableWhileItLoadsAndWhenItIsEmpty(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: "\n"})
		m, cmd := openLayers(t, imagesAtWidth(t, 180))

		// Loading: the header of the table, no body message, the dot in the footer (Rule 128).
		for _, phase := range []struct {
			blink      bool
			want, deny string
		}{{true, "●", "○"}, {false, "○", "●"}} {
			loading := feed(t, m, jobs.FrameMsg{Blink: phase.blink})
			body := ansi.Strip(loading.Render())
			for _, want := range []string{"Size", "Created", "Created by"} {
				if !strings.Contains(body, want) {
					t.Errorf("loading: the table lacks its %q header:\n%s", want, body)
				}
			}
			if strings.Contains(strings.ToLower(body), "loading") || strings.Contains(strings.ToLower(body), "no layer") {
				t.Errorf("loading: the body is replaced by a message (Rule 139):\n%s", body)
			}
			if !loading.WantsBlink() {
				t.Error("loading: the view does not ask for the blink, so the dot stays fixed")
			}
			line := footerLine(loading)
			if strings.Count(line, phase.want) != 1 || strings.Contains(line, phase.deny) {
				t.Errorf("loading, blink=%v: footer = %q, want exactly one %s and no %s", phase.blink, line, phase.want, phase.deny)
			}
			if !strings.Contains(strings.ToLower(line), "loading") {
				t.Errorf("loading: footer = %q, want it to say what is loading", line)
			}
		}

		// Answered with nothing: still a table, no dot, the count says so.
		m = answered(t, m, cmd)
		body := ansi.Strip(m.Render())
		for _, want := range []string{"Size", "Created", "Created by"} {
			if !strings.Contains(body, want) {
				t.Errorf("empty: the table lacks its %q header:\n%s", want, body)
			}
		}
		if strings.Contains(strings.ToLower(body), "no layer") {
			t.Errorf("empty: the body is replaced by a message (Rule 139):\n%s", body)
		}
		if m.WantsBlink() {
			t.Error("empty: the view still asks for the blink after the answer")
		}
		if line := footerLine(m); !strings.Contains(line, "0 layers") || strings.ContainsAny(line, "●○") {
			t.Errorf("empty: footer = %q, want `0 layers` and no dot", line)
		}
		if !atLayers(m) {
			t.Error("empty: an image with no layer closed the level")
		}
	})
}

// A failed read says so at level Error, without a word of the engine, logs, and leaves the
// user a way back. Whether the level stays open is not pinned.
func TestAFailedReadSaysSoWithoutTheEnginesText(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		const engineText = "Error response from daemon: No such image: " + imgNginx + " token=hunter2"
		layersEngine(t, shape, fakecli.Reply{Stderr: engineText + "\n", Exit: 1})
		m, cmd := openLayers(t, imagesAtWidth(t, 180))

		m = answered(t, m, cmd)

		if m.footer.Level() != sharedcomponents.LevelError && m.status().Level != sharedcomponents.LevelError {
			t.Errorf("footer = %q (level %v), want the failure at level Error", m.footer.Text(), m.footer.Level())
		}
		shown := screenOf(m)
		for _, leak := range []string{"hunter2", "No such image", "daemon"} {
			if strings.Contains(shown, leak) {
				t.Errorf("the screen shows %q of the engine's text:\n%s", leak, shown)
			}
		}
		if m.footer.Text() == "" && footerLine(m) == "" {
			t.Error("a failed read said nothing")
		}
	})
}

// ── One read per opening ─────────────────────────────────────────────────────

// The layers of an ID never change, so the periodic refresh and a new list do not read them
// again, and they do not move the level to another image.
func TestARefreshDoesNotReadTheLayersAgain(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		testutil.FastTimers(t, &refreshInterval)
		m, fake := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})
		if historyCalls(fake) != 1 {
			t.Fatalf("setup: %d history reads, want 1", historyCalls(fake))
		}

		reordered := append([]docker.Image{}, usageImages()...)
		reordered[0], reordered[len(reordered)-1] = reordered[len(reordered)-1], reordered[0]
		for _, msg := range []tea.Msg{RefreshTickMsg(time.Now()), ImagesListMsg{Images: reordered}, ContainerUsageMsg{}} {
			var cmd tea.Cmd
			m, cmd = step(t, m, msg)
			for _, produced := range testutil.Msgs(cmd) {
				if _, again := produced.(RefreshTickMsg); !again {
					m = feed(t, m, produced)
				}
			}
		}

		if n := historyCalls(fake); n != 1 {
			t.Errorf("the engine was asked for the history %d times, want exactly one per opening", n)
		}
		if !atLayers(m) || !strings.Contains(ansi.Strip(m.GetTitle()), "nginx:1.27") {
			t.Errorf("a refresh moved the level: title = %q", ansi.Strip(m.GetTitle()))
		}
		if !strings.Contains(ansi.Strip(m.Render()), "ENV LOG_LEVEL=info") {
			t.Error("a refresh emptied the Layers table")
		}
	})
}

// ── What `→` does not open ───────────────────────────────────────────────────

// S1: an ID that is not an image ID never reaches the engine, whatever the list holds.
func TestAMalformedImageIDIsNeverGivenToTheEngine(t *testing.T) {
	for _, id := range []string{"aaa1111", "-f", imgNginx + " --all", "../" + imgNginx} {
		t.Run(id, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, fakeUsers{}, anyOf(fakecli.Reply{Stdout: nginxLayers()}, "image", "history"))
				m := feed(t, newTestModel(t), ImagesListMsg{Images: []docker.Image{{ID: id, Repository: "evil", Tag: "1"}}})

				m, cmd := step(t, m, testutil.Key("right"))
				m = answered(t, m, cmd)

				if n := historyCalls(fake); n != 0 {
					t.Errorf("the engine was asked for the history of %q (%d times): %+v", id, n, fake.Invocations())
				}
				_ = m
			})
		})
	}
}

// Rule 130: the key is advertised on every state of the Images tab, greyed with its reason
// when there is nothing to open, and the set of keys does not change.
func TestRightIsGreyedWithItsReasonWhenThereIsNothingToOpen(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})
		withRow := selectImageID(t, imagesAtWidth(t, 180), imgNginx)
		noRow := feed(t, newTestModel(t), ImagesListMsg{})
		placeholder := pulling(t, withRow, "registry.example.com/new:v1")
		placeholder = feed(t, placeholder, testutil.Key("home"))
		for range len(placeholder.imageTable.Items()) {
			if row, ok := placeholder.imageTable.Selected(); ok && row.RawName == "registry.example.com/new:v1" {
				break
			}
			placeholder = feed(t, placeholder, testutil.Key("down"))
		}
		if row, ok := placeholder.imageTable.Selected(); !ok || row.Image.ID != "" {
			t.Fatal("setup: the placeholder row of a pull is not selected")
		}

		if !testutil.ShortcutEnabled(withRow.GetShortcuts(), "→") {
			t.Error("→ is not advertised, or is greyed, on an image")
		}
		for name, tc := range map[string]struct {
			m      Model
			reason string
		}{"no row": {noRow, reasonNoImage}, "the placeholder row of a pull": {placeholder, reasonImagePulling}} {
			if !testutil.ShortcutDisabled(tc.m.GetShortcuts(), "→") {
				t.Errorf("%s: → is not greyed", name)
			}
			if got, want := testutil.ShortcutKeys(tc.m.GetShortcuts()), testutil.ShortcutKeys(withRow.GetShortcuts()); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s: the advertised keys changed\n got: %v\nwant: %v", name, got, want)
			}
			next, cmd := step(t, tc.m, testutil.Key("right"))
			if atLayers(next) {
				t.Errorf("%s: → opened the Layers level", name)
			}
			footerIs(t, next, sharedcomponents.LevelWarning, tc.reason)
			// The footer's own timer (Rule 128) is the one message a refusal may produce;
			// anything else (a request, a read) is a side effect.
			for _, msg := range testutil.Msgs(cmd) {
				if _, timer := msg.(sharedcomponents.ClearFooterMsg); timer {
					continue
				}
				t.Errorf("%s: → produced %T", name, msg)
			}
		}
	})
}

// ── Keys of the Images tab that the level does not have ──────────────────────

// Rule 130: on the level, every key that acts on an image row is greyed with a reason or
// absent, and none of them does anything. `enter` is not in the list: on the level
// it is the inspect of the image (OC-42, image_inspect_test.go), never the scan details.
func TestTheImageKeysDoNothingOnTheLayersLevel(t *testing.T) {
	keys := []string{keymap.New, keymap.Scan, keymap.Delete, keymap.Jump, keymap.Get, keymap.ScanAll, keymap.Prune, keymap.Browser, "u", "d", "z"}
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, key := range keys {
			t.Run(key, func(t *testing.T) {
				m, fake := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})
				journal := len(fake.Invocations())
				advertised := testutil.HasShortcut(m.GetShortcuts(), key)
				if advertised && !testutil.ShortcutDisabled(m.GetShortcuts(), key) {
					t.Errorf("%s is advertised and lit on the Layers level, where it acts on nothing", key)
				}

				next, cmd := step(t, m, testutil.Key(key))
				produced := testutil.Msgs(cmd)

				if advertised {
					footerIs(t, next, sharedcomponents.LevelWarning) // a greyed key says why
					if next.footer.Text() == "" {
						t.Errorf("%s is greyed and said nothing", key)
					}
				}
				if !atLayers(next) {
					t.Errorf("%s left the Layers level", key)
				}
				if next.confirmModal != nil || next.scanAllModal != nil || next.launchForm != nil || next.registryBrowser != nil {
					t.Errorf("%s opened a form or a modal over the Layers level", key)
				}
				if next.pruning != "" || next.deleting != nil {
					t.Errorf("%s started a prune or a delete", key)
				}
				for _, msg := range produced {
					switch msg.(type) {
					case ScanDetailsRequestMsg, ContainersOfImageRequestMsg, jobs.StartMsg, ImageExposedPortsMsg:
						t.Errorf("%s produced %T", key, msg)
					}
				}
				if got := len(fake.Invocations()); got != journal {
					t.Errorf("%s asked the engine: %+v", key, fake.Invocations()[journal:])
				}
			})
		}
	})
}

// ── Shortcuts of the level (Rule 130) ────────────────────────────────────────

func TestTheLayersLevelAdvertisesItsKeysWhateverTheState(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})
		loading, cmd := openLayers(t, imagesAtWidth(t, 180))
		loaded := answered(t, loading, cmd)
		revealed := feed(t, loaded, testutil.Key("m"))
		empty, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: "\n"})
		plain, _ := layersOf(t, shape, 180, fakecli.Reply{Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 1, "RUN true")})

		states := map[string]Model{"loading": loading, "loaded": loaded, "revealed": revealed, "empty": empty, "nothing to mask": plain}
		want := testutil.ShortcutKeys(loaded.GetShortcuts())
		for name, m := range states {
			if got := testutil.ShortcutKeys(m.GetShortcuts()); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s: the advertised keys changed\n got: %v\nwant: %v", name, got, want)
			}
		}
		sc := loaded.GetShortcuts()
		if !testutil.ShortcutEnabled(sc, "m") {
			t.Error("m is greyed, or absent, on a level that masks two values")
		}
		if !hasEnabledAny(sc, "←", "esc", "←/esc", "esc/←") {
			t.Errorf("no lit key goes back: %v", testutil.ShortcutKeys(sc))
		}
	})
}

func hasEnabledAny(sc shortcut.Shortcuts, keys ...string) bool {
	for _, key := range keys {
		if testutil.ShortcutEnabled(sc, key) {
			return true
		}
	}
	return false
}

// ── Criterion 2: masking ─────────────────────────────────────────────────────

func TestSensitiveValuesAreMaskedAndMRevealsThem(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 200, fakecli.Reply{Stdout: nginxLayers()})

		body := ansi.Strip(m.Render())
		for _, want := range []string{"API_TOKEN=" + layersMask, "DB_PASSWORD=" + layersMask, "LOG_LEVEL=info"} {
			if !strings.Contains(body, want) {
				t.Errorf("masked: the table lacks %q:\n%s", want, body)
			}
		}
		for _, leak := range []string{"hunter2", "hunter3"} {
			if strings.Contains(screenOf(m), leak) {
				t.Errorf("masked: %q is on screen", leak)
			}
		}
		if line := strings.ToLower(footerLine(m)); !strings.Contains(line, "miss secrets") || !strings.Contains(line, "m ") {
			t.Errorf("masked: footer = %q, want it to say masking can miss secrets and that m reveals", footerLine(m))
		}

		m = feed(t, m, testutil.Key("m"))
		revealed := ansi.Strip(m.Render())
		for _, want := range []string{"ENV API_TOKEN=hunter2", "ARG DB_PASSWORD=hunter3", "ENV LOG_LEVEL=info"} {
			if !strings.Contains(revealed, want) {
				t.Errorf("revealed: the table lacks %q:\n%s", want, revealed)
			}
		}
		if line := strings.ToLower(footerLine(m)); !strings.Contains(line, "revealed") || !strings.Contains(line, "7 layers") {
			t.Errorf("revealed: footer = %q, want the state (revealed) and the count", footerLine(m))
		}

		m = feed(t, m, testutil.Key("m"))
		if strings.Contains(screenOf(m), "hunter2") {
			t.Error("a second m did not mask the values again")
		}
	})
}

// The reveal belongs to one opening of the level: leaving and coming back masks again, and
// nothing about it is written (OC-13 criterion 3, the files are the canary test's).
func TestTheRevealEndsWithTheLevel(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 200, fakecli.Reply{Stdout: nginxLayers()})
		m = feed(t, m, testutil.Key("m"))
		if !strings.Contains(ansi.Strip(m.Render()), "hunter2") {
			t.Fatal("setup: m did not reveal")
		}

		m = feed(t, m, testutil.Key("left"))
		m, cmd := step(t, m, testutil.Key("right"))
		m = answered(t, m, cmd)

		if !atLayers(m) {
			t.Fatal("the level did not open again")
		}
		if strings.Contains(screenOf(m), "hunter2") {
			t.Error("the level came back revealed")
		}
	})
}

// `m` pressed before the layers arrived must not make them arrive in the clear.
func TestMBeforeTheAnswerDoesNotRevealWhatArrivesLater(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})
		m, cmd := openLayers(t, imagesAtWidth(t, 200))

		m = feed(t, m, testutil.Key("m"))
		m = answered(t, m, cmd)

		if strings.Contains(screenOf(m), "hunter2") || strings.Contains(screenOf(m), "hunter3") {
			t.Errorf("a secret arrived revealed:\n%s", screenOf(m))
		}
	})
}

// OC-12 criterion 3: the context's list applies here as everywhere.
func TestAConfiguredPatternMasksTheLayersToo(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		cfg := testConfig()
		cfg.Containers.SensitiveEnv = []string{"INTERNAL_URL"}
		layersEngine(t, shape, fakecli.Reply{Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 0, "ENV INTERNAL_URL=http://corp.example")})
		m := feed(t, New(cfg), tea.WindowSizeMsg{Width: 200, Height: 30}, ImagesListMsg{Images: usageImages()})
		m, cmd := openLayers(t, m)

		m = answered(t, m, cmd)

		body := ansi.Strip(m.Render())
		if !strings.Contains(body, "INTERNAL_URL="+layersMask) || strings.Contains(body, "corp.example") {
			t.Errorf("the configured pattern did not mask:\n%s", body)
		}
	})
}

// ── Criterion 3 and the engine's text ────────────────────────────────────────

func TestALongCommandIsCutAtTheColumnNotWrapped(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		long := "RUN /bin/sh -c " + strings.Repeat("echo 日本語 emoji-😀 ; ", 40)
		for _, width := range []int{100, 140} {
			t.Run(fmt.Sprint(width), func(t *testing.T) {
				short, _ := layersOf(t, shape, width, fakecli.Reply{Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 1, "RUN true")})
				m, _ := layersOf(t, shape, width, fakecli.Reply{Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 1, long)})

				render := m.Render()
				for i, line := range strings.Split(render, "\n") {
					if w := ansi.StringWidth(line); w > width {
						t.Errorf("line %d is %d cells wide in %d: %q", i, w, width, ansi.Strip(line))
					}
				}
				if got, want := strings.Count(render, "\n"), strings.Count(short.Render(), "\n"); got != want {
					t.Errorf("a long command changed the height of the body: %d lines, want %d (it wrapped)", got, want)
				}
				row := ""
				for _, line := range strings.Split(ansi.Strip(render), "\n") {
					if strings.Contains(line, "RUN /bin/sh -c echo") {
						row = line
					}
				}
				if row == "" {
					t.Fatalf("the beginning of the command is not on screen:\n%s", ansi.Strip(render))
				}
				if !strings.Contains(row, "…") {
					t.Errorf("the cut row %q does not say it was cut (…)", row)
				}
			})
		}
	})
}

// What the engine prints is drawn through components.Printable: no escape sequence reaches
// the terminal, no bidi mark, no bell, and an OSC (a window title) is dropped whole.
func TestACommandWithControlSequencesIsDrawnSafely(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		hostile := "RUN echo \x1b[31mred\x1b[0m \u202edcba \x07bell \x1b]0;pwned\x07 end"
		m, _ := layersOf(t, shape, 200, fakecli.Reply{Stdout: layerLine("<missing>", "2023-03-14T09:26:53Z", 1, hostile)})

		raw := m.Render()
		plain := ansi.Strip(raw)

		if strings.Contains(raw, "\x1b[31m") || strings.Contains(raw, "\x1b]") {
			t.Errorf("a sequence of the engine's text reached the output: %q", raw)
		}
		for _, bad := range []string{"\u202e", "\x07", "\x1b", "pwned", "31m"} {
			if strings.Contains(plain, bad) {
				t.Errorf("the drawn text holds %q:\n%q", bad, plain)
			}
		}
		for _, want := range []string{"RUN echo", "red", "bell", "end"} {
			if !strings.Contains(plain, want) {
				t.Errorf("the drawn text lost %q:\n%q", want, plain)
			}
		}
	})
}

// A date or a size the engine did not give is a dash, not 1970 and not 0 B.
func TestAnUnreadableDateOrSizeIsADash(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 200, fakecli.Reply{Stdout: "<missing>\tlast Tuesday\tN/A\tRUN true\n"})

		var row string
		for _, line := range strings.Split(ansi.Strip(m.Render()), "\n") {
			if strings.Contains(line, "RUN true") {
				row = line
			}
		}
		if row == "" {
			t.Fatal("the layer is not on screen")
		}
		if strings.Contains(row, "0 B") || strings.Contains(row, "yr ago") || strings.Contains(row, "now") {
			t.Errorf("row %q shows a value for what the engine did not give", row)
		}
		if strings.Count(row, "-") < 2 {
			t.Errorf("row %q: want a dash for the size and one for the date", row)
		}
	})
}

// ── Criterion 5 (help) and Rule 114 ──────────────────────────────────────────

// The help cites → and m and says masking can miss secrets, and every key it cites is bound
// in the state it says (the generic check, with the Layers level added to the states).
func TestTheHelpCitesTheLayersLevelAndItsKeysAreBound(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		layersEngine(t, shape, fakecli.Reply{Stdout: nginxLayers()})
		content := loadedModel(t).GetHelpContent()

		var right, mask bool
		var prose strings.Builder
		for _, b := range content.KeyBindings {
			d := strings.ToLower(b.Description)
			if strings.HasPrefix(b.Key, "→") && strings.Contains(strings.ToLower(b.Key+d), "layer") {
				right = true
			}
			if strings.HasPrefix(b.Key, "m ") && strings.Contains(d, "reveal") {
				mask = true
			}
			prose.WriteString(d + "\n")
		}
		for _, s := range content.Sections {
			prose.WriteString(strings.ToLower(s.Body) + "\n")
		}
		if !right {
			t.Error("no key binding of the help is `→ (Images)` for the layers")
		}
		if !mask {
			t.Error("no key binding of the help is `m (Layers)` revealing the masked values")
		}
		if !strings.Contains(prose.String(), "miss") || !strings.Contains(prose.String(), "layer") {
			t.Error("the help does not say that masking the layers can miss secrets")
		}

		// ociHelpCheck carries the Image layers state and its section (help_keys_test.go).
		check := ociHelpCheck()
		check.AssertHelpKeysAreBound(t, content)
	})
}
