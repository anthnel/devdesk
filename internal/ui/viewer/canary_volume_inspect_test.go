package viewer_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/viewer"
)

// OC-23 / OC-44 (DEVDESK-821, DEVDESK-855, S8), the volume half of the inspect canary: a volume
// whose creation options hold SECRET=canary (a `local` volume mounted over CIFS or NFS:
// `o: "username=u,SECRET=canary"`, and an option keyed SECRET) is opened the way a user opens
// it (the OCI view, the Volumes tab, enter, the document viewer, the real
// docker.InspectVolume against the fake CLI), and the test follows the value through the
// display, Y, `m`, a reload and the close.
//
// The decision of the orchestrator: the story's hypothesis that a volume's inspect holds no
// secret is false, so the values of the sensitive options are masked like a container's
// Config.Env. Labels are NOT masked (the same decision): the label half of the canary below
// asserts only the persistent surfaces (a file under HOME, the log, the process environment, the
// engine's argv), never the screen. Whether a label whose NAME is sensitive should be hidden on
// screen is an open question (see the report); no test here says either way.
//
// What is persistent: every file under HOME (and the XDG directories, which canary.Home points
// inside it), the log, the environment of this process. The clipboard belongs to the operating
// system and is asserted on its own (masked by default, readable after `m`). The screen is
// asserted per state. The document is HAND-WRITTEN, NOT RECORDED.

// canaryVolumeDoc is what the engine prints: docker's shape; podman's adds its own fields.
func canaryVolumeDoc(engineName string) string {
	podman := ""
	if engineName == engine.Podman {
		podman = `,
        "Anonymous": false,
        "MountCount": 0,
        "NeedsCopyUp": true,
        "NeedsChown": true,
        "LockNumber": 2`
	}
	return `[
    {
        "CreatedAt": "2026-11-28T10:00:00Z",
        "Driver": "local",
        "Labels": {"app": "files"},
        "Mountpoint": "/var/lib/docker/volumes/smb/_data",
        "Name": "smb",
        "Options": {
            "device": "//srv/share",
            "o": "username=u,` + canary.Entry + `,vers=3.0",
            "` + canary.Name + `": "` + canary.Value + `",
            "type": "cifs"
        },
        "Scope": "local"` + podman + `
    }
]
`
}

// canaryLabelDoc keeps the canary in a label alone (and in no option).
func canaryLabelDoc() string {
	return `[{"CreatedAt":"2026-11-28T10:00:00Z","Driver":"local","Labels":{"` + canary.Name + `":"` + canary.Value + `"},"Mountpoint":"/var/lib/docker/volumes/smb/_data","Name":"smb","Options":null,"Scope":"local"}]` + "\n"
}

// openedVolumeInspect drives the OCI view to the inspect source and the viewer to the loaded
// document. It returns the model and whether the viewer was opened at all.
func openedVolumeInspect(t *testing.T) viewer.Model {
	t.Helper()
	om := ociresources.New(config.Default())
	next, _ := om.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	om = next.(ociresources.Model)
	next, _ = om.Update(ociresources.VolumesListMsg{Volumes: []docker.Volume{{Name: "smb", Driver: "local"}}})
	om = next.(ociresources.Model)
	for range 2 {
		next, _ = om.Update(testutil.Key("tab"))
		om = next.(ociresources.Model)
	}
	_, cmd := om.Update(testutil.Key("enter"))
	var open viewer.OpenRequestMsg
	var found bool
	for _, msg := range testutil.Msgs(cmd) {
		if r, ok := msg.(viewer.OpenRequestMsg); ok {
			open, found = r, true
		}
	}
	if !found || open.Source == nil {
		t.Fatal("enter on a volume asked the router to open nothing")
	}

	m := viewer.NewWithSource(config.Default(), open.Source)
	m = feedViewer(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	init := m.Init()
	if init == nil {
		t.Fatal("the viewer's Init loads nothing")
	}
	return feedViewer(t, m, resolveCmd(t, init)...)
}

func TestCanaryInAVolumeInspectIsMaskedUntilMIsPressed(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			previous := engine.Current()
			engine.SetCurrent(engine.ShapeFor(name))
			t.Cleanup(func() { engine.SetCurrent(previous) })

			home, homeFiles := canary.Home(t)
			canary.AssertWired(t, home, homeFiles)
			logs := canary.CaptureLog(t, "DevDesk log")
			var clipboard, revealedClipboard canary.Recorder
			target := &clipboard
			restore := viewer.SwapClipboard(func(text string) error { target.Record(text); return nil })
			t.Cleanup(restore)
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"volume", "inspect", "smb"}, Reply: fakecli.Reply{Stdout: canaryVolumeDoc(name)}},
			}, name)

			// The document as the engine gives it holds the value: the test can see it.
			canary.AssertPresent(t, canary.Static("the engine's volume inspect", canaryVolumeDoc(name)))

			m := openedVolumeInspect(t)
			current := func() viewer.Model { return m }
			// It opens on the tree: masked there too, before `f`.
			canary.AssertAbsent(t, screenSurfaces("masked volume inspect (tree)", current)...)
			m = feedViewer(t, m, testutil.Key("f"))

			// 1. Masked: every surface, screen and persistent, is clean, and the masked
			// document keeps what is not secret.
			var surfaces canary.Surfaces
			environ := canary.Environ("DevDesk process environment")
			surfaces.Add(homeFiles, logs, clipboard.Surface("clipboard"), environ)
			surfaces.Add(screenSurfaces("masked volume inspect", current)...)
			surfaces.AssertAbsent(t)
			body := ansi.Strip(m.Render())
			for _, want := range []string{canary.Name + "=********", `"` + canary.Name + `": "********"`, "username=u", "//srv/share"} {
				if !strings.Contains(body, want) {
					t.Fatalf("the masked volume inspect does not show %q:\n%s", want, body)
				}
			}

			// 2. Y copies exactly what is shown: masked.
			m = pressY(t, m)
			if got := clipboard.Items(); len(got) != 1 || !strings.Contains(got[0], canary.Name+"=********") || !strings.Contains(got[0], "username=u") {
				t.Fatalf("Y copied %q, want the masked document", got)
			}
			surfaces.AssertAbsent(t)

			// 3. Negative control: m reveals, and the surfaces CAN see the value.
			m = feedViewer(t, m, testutil.Key("m"))
			canary.AssertPresent(t, canary.Text("revealed volume inspect: body", func() string { return ansi.Strip(m.Render()) }))
			target = &revealedClipboard
			m = pressY(t, m)
			canary.AssertPresent(t, revealedClipboard.Surface("clipboard after m"))

			// 4. A refresh while revealed, then the close: the reveal is state of the model only.
			next, reload := m.Update(testutil.Key("ctrl+r"))
			m = next.(viewer.Model)
			m = feedViewer(t, m, resolveCmd(t, reload)...)
			canary.AssertPresent(t, canary.Text("revealed volume inspect after ctrl+r", func() string { return ansi.Strip(m.Render()) }))
			next, _ = m.Update(testutil.Key("esc"))
			m = next.(viewer.Model)
			var persistent canary.Surfaces
			persistent.Add(homeFiles, logs)
			persistent.AssertAbsent(t)
			canary.AssertAbsent(t, environ)

			// 5. The next inspect of the same volume opens masked again.
			reopened := openedVolumeInspect(t)
			reopened = feedViewer(t, reopened, testutil.Key("f"))
			canary.AssertAbsent(t, screenSurfaces("reopened volume inspect", func() viewer.Model { return reopened })...)
			canary.AssertAbsent(t, clipboard.Surface("clipboard before m"))

			// The fake engine saw one `volume inspect smb` per load (three loads: open, ctrl+r,
			// reopen) and nothing else, and no argv names the value.
			calls := fake.Invocations()
			if len(calls) != 3 {
				t.Errorf("the engine was started %d times, want 3 (open, reload, reopen): %v", len(calls), calls)
			}
			for _, call := range calls {
				if len(call.Args) != 3 || call.Args[0] != "volume" || call.Args[1] != "inspect" || call.Args[2] != "smb" {
					t.Errorf("the engine was asked %q, want [volume inspect smb] only", call.Args)
				}
				canary.AssertAbsent(t, canary.Lines("engine argv", func() []string { return call.Args }))
			}
		})
	}
}

// The canary in a label alone: nothing persistent holds it, whatever the screen shows.
func TestCanaryInAVolumeLabelIsNotPersisted(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			previous := engine.Current()
			engine.SetCurrent(engine.ShapeFor(name))
			t.Cleanup(func() { engine.SetCurrent(previous) })

			home, homeFiles := canary.Home(t)
			canary.AssertWired(t, home, homeFiles)
			logs := canary.CaptureLog(t, "DevDesk log")
			// Y writes to the clipboard: never the developer's own.
			var clipboard canary.Recorder
			t.Cleanup(viewer.SwapClipboard(func(text string) error { clipboard.Record(text); return nil }))
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"volume", "inspect", "smb"}, Reply: fakecli.Reply{Stdout: canaryLabelDoc()}},
			}, name)
			canary.AssertPresent(t, canary.Static("the engine's volume inspect", canaryLabelDoc()))

			m := openedVolumeInspect(t)
			m = feedViewer(t, m, testutil.Key("f"), testutil.Key("m"), testutil.Key("m"))
			pressY(t, m)

			var persistent canary.Surfaces
			persistent.Add(homeFiles, logs, canary.Environ("DevDesk process environment"))
			if len(clipboard.Items()) != 1 {
				t.Errorf("Y copied %d times, want 1", len(clipboard.Items()))
			}
			for _, call := range fake.Invocations() {
				persistent.Add(canary.Lines("engine argv", func() []string { return call.Args }))
			}
			persistent.AssertAbsent(t)
		})
	}
}

// A load that fails after the engine printed (part of) the document: the viewer says it failed,
// and neither the screen, the log nor a file holds the document.
func TestCanaryInAFailedVolumeInspectIsNowhereItMustNotBe(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			previous := engine.Current()
			engine.SetCurrent(engine.ShapeFor(name))
			t.Cleanup(func() { engine.SetCurrent(previous) })

			home, homeFiles := canary.Home(t)
			canary.AssertWired(t, home, homeFiles)
			logs := canary.CaptureLog(t, "DevDesk log")
			fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"volume", "inspect", "smb"}, Reply: fakecli.Reply{
					Stdout: canaryVolumeDoc(name), Stderr: "Error: No such volume: smb\n", Exit: 1,
				}},
			}, name)

			m := openedVolumeInspect(t)
			current := func() viewer.Model { return m }
			var surfaces canary.Surfaces
			surfaces.Add(homeFiles, logs, canary.Environ("DevDesk process environment"))
			surfaces.Add(screenSurfaces("failed volume inspect", current)...)
			surfaces.AssertAbsent(t)
		})
	}
}

// Rule 114: the viewer's help says that a volume inspect hides the values of its sensitive
// options, and `m` is described for it too (it used to name containers only).
func TestTheViewerHelpSaysAVolumeInspectIsMaskedToo(t *testing.T) {
	c := viewer.New(config.Default()).GetHelpContent()
	var text []string
	for _, kb := range c.KeyBindings {
		if kb.Key == keymap.Copy || kb.Key == "m" {
			text = append(text, kb.Key+": "+kb.Description)
		}
	}
	for _, s := range c.Sections {
		if s.Title == "Masked values" {
			text = append(text, s.Body)
		}
	}
	all := strings.ToLower(strings.Join(text, "\n"))
	for _, want := range []string{"volume", "options"} {
		if !strings.Contains(all, want) {
			t.Errorf("the help of the viewer (m binding and Masked values section) does not mention %q:\n%s", want, strings.Join(text, "\n"))
		}
	}
}
