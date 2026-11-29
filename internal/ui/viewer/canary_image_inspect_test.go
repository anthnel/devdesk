package viewer_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/viewer"
)

// OC-23 (DEVDESK-821, S8) and OC-42 criterion 2 (DEVDESK-853), the image inspect: the image has
// SECRET=canary in its Config.Env (and, on docker, in its ContainerConfig.Env) and in an ENV
// instruction of its history. The inspect is opened the way a user opens it (the OCI view, →,
// enter, the document viewer, the real docker.InspectImageContext against the fake CLI), and the
// test follows the value through the OCI view, the display, Y, `m`, the close and the way back.
//
// What is persistent here: every file under HOME (canary.Home points the XDG directories inside
// it), the log and the process environment. The clipboard is not: the user asked for the copy,
// and what it receives is asserted on its own (masked by default, readable after `m`). The
// screen is not persistent either, and is asserted per state. NOT surfaces, on purpose: the
// engine's own stdout and stderr (that is where the value comes from), the revealed viewer.
// The engine's argv and environment are surfaces (the value never travels in them).
//
// HAND-WRITTEN OUTPUT, NOT RECORDED (see internal/docker/image_inspect_test.go).

// ociSurfaces are the places the OCI view shows text, read from the model as it is when the
// surface is asserted. The level shows the history of the image, masked.
func ociSurfaces(prefix string, current func() ociresources.Model) canary.Surfaces {
	var s canary.Surfaces
	s.Add(
		canary.Text(prefix+": title", func() string { return ansi.Strip(current().GetTitle()) }),
		canary.Text(prefix+": rendered view", func() string { return ansi.Strip(current().Render()) }),
		canary.Text(prefix+": raw rendered view", func() string { return current().Render() }),
		canary.Text(prefix+": rendered footer", func() string { return ansi.Strip(current().RenderFooter(200)) }),
		canary.Text(prefix+": shortcuts", func() string {
			var b strings.Builder
			for _, sc := range current().GetShortcuts() {
				b.WriteString(sc.Key + " " + sc.Description + "\n")
			}
			return b.String()
		}),
	)
	return s
}

func TestCanaryInTheImageInspectIsMaskedUntilMIsPressed(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			home, homeFiles := canary.Home(t)
			canary.AssertWired(t, home, homeFiles)
			logs := canary.CaptureLog(t, "DevDesk log")
			var clipboard, revealedClipboard canary.Recorder
			target := &clipboard
			t.Cleanup(viewer.SwapClipboard(func(text string) error { target.Record(text); return nil }))
			doc := imageInspectDocument(name, canary.Entry, "LOG_LEVEL=info")
			fake := installImageEngine(t, name, fakecli.Reply{Stdout: doc})

			// The documents as the engine gives them hold the value: the test can see it.
			canary.AssertPresent(t, canary.Static("the engine's image inspect", doc))
			canary.AssertPresent(t, canary.Static("the engine's history", imageHistoryText()))

			level := openedImageLevel(t, config.Default())
			cfg := config.Default()
			next, m := pressEnterOnTheLevel(t, level, cfg)
			level = next
			current := func() viewer.Model { return m }
			currentLevel := func() ociresources.Model { return level }

			// 1. Masked, on the tree and then on the text display: every surface is clean.
			var surfaces canary.Surfaces
			environ := canary.Environ("DevDesk process environment")
			surfaces.Add(homeFiles, logs, clipboard.Surface("clipboard"), environ)
			surfaces.Add(screenSurfaces("masked image inspect (tree)", current)...)
			surfaces.Add(ociSurfaces("the Layers level after enter", currentLevel)...)
			surfaces.AssertAbsent(t)
			m = feedViewer(t, m, testutil.Key("f"))
			surfaces.Add(screenSurfaces("masked image inspect", current)...)
			surfaces.AssertAbsent(t)
			if body := ansi.Strip(m.Render()); !strings.Contains(body, canary.Name+"=********") {
				t.Fatalf("the masked image inspect does not show %s=********:\n%s", canary.Name, body)
			}
			var argv canary.Surfaces
			argv.Add(canary.Lines("engine argv", func() []string {
				var out []string
				for _, call := range fake.Invocations() {
					out = append(out, call.Args...)
				}
				return out
			}))
			argv.AssertAbsent(t)

			// 2. Y copies exactly what is shown: masked.
			m = pressY(t, m)
			if got := clipboard.Items(); len(got) != 1 || !strings.Contains(got[0], canary.Name+"=********") {
				t.Fatalf("Y copied %q, want the masked document", got)
			}
			surfaces.AssertAbsent(t)

			// 3. Negative control: m reveals, and the surfaces CAN see the value, in every place
			// the engine put it.
			m = feedViewer(t, m, testutil.Key("m"))
			canary.AssertPresent(t, canary.Text("revealed image inspect: body", func() string { return ansi.Strip(m.Render()) }))
			if n, want := strings.Count(ansi.Strip(m.Render()), canary.Entry), maskedInDocument(name); n < want {
				t.Errorf("the revealed inspect shows %d copies of %s, want %d (Config.Env, and ContainerConfig.Env on docker)", n, canary.Entry, want)
			}
			target = &revealedClipboard
			m = pressY(t, m)
			canary.AssertPresent(t, revealedClipboard.Surface("clipboard after m"))

			// 4. A refresh while revealed, then the close: the reveal is state of the model only.
			next2, reload := m.Update(testutil.Key("ctrl+r"))
			m = next2.(viewer.Model)
			m = feedViewer(t, m, resolveCmd(t, reload)...)
			canary.AssertPresent(t, canary.Text("revealed image inspect after ctrl+r", func() string { return ansi.Strip(m.Render()) }))
			_, back := m.Update(testutil.Key("esc"))
			if _, ok := testutil.MsgOf[viewer.BackToOriginMsg](back); !ok {
				t.Fatal("esc did not leave the viewer")
			}
			var persistent canary.Surfaces
			persistent.Add(homeFiles, logs)
			persistent.AssertAbsent(t)
			canary.AssertAbsent(t, environ)

			// 5. The level is where the user left it, still masked; the next inspect of the same
			// image opens masked again.
			var after canary.Surfaces
			after.Add(persistent...)
			after.Add(ociSurfaces("the Layers level after the way back", currentLevel)...)
			after.AssertAbsent(t)
			reopened := feedViewer(t, openedImageInspect(t, cfg), testutil.Key("f"))
			canary.AssertAbsent(t, screenSurfaces("reopened image inspect", func() viewer.Model { return reopened })...)
			canary.AssertAbsent(t, clipboard.Surface("clipboard before m"))

			// The fake engine saw the history once per opening and the document once per load.
			for _, call := range fake.Invocations() {
				if len(call.Args) < 2 || call.Args[0] != "image" || (call.Args[1] != "history" && call.Args[1] != "inspect") {
					t.Errorf("the engine was asked %q, want `image history` and `image inspect` only", call.Args)
				}
			}
		})
	}
}

// An engine that fails after printing the document on its stdout: neither the viewer, nor the
// OCI view, nor the log, nor a file shows it. The failure is logged (something is, and it is
// not the value). The engine's stderr repeats the value on purpose: an unclassified failure logs no
// line of the engine (decision of OC-42, as OC-41), so it is in no surface.
func TestCanaryInAFailedImageInspectIsNowhereItMustNotBe(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			home, homeFiles := canary.Home(t)
			canary.AssertWired(t, home, homeFiles)
			logs := canary.CaptureLog(t, "DevDesk log")
			var clipboard canary.Recorder
			t.Cleanup(viewer.SwapClipboard(func(text string) error { clipboard.Record(text); return nil }))
			doc := imageInspectDocument(name, canary.Entry)
			fake := installImageEngine(t, name, fakecli.Reply{
				Stdout: doc,
				Stderr: "Error response from daemon: No such image: " + inspectImageID + " " + canary.Entry + "\n",
				Exit:   1,
			})

			level := openedImageLevel(t, config.Default())
			next, m := pressEnterOnTheLevel(t, level, config.Default())
			level = next
			m = feedViewer(t, m, testutil.Key("f"))

			var surfaces canary.Surfaces
			surfaces.Add(homeFiles, logs, clipboard.Surface("clipboard"), canary.Environ("DevDesk process environment"))
			surfaces.Add(screenSurfaces("failed image inspect", func() viewer.Model { return m })...)
			surfaces.Add(ociSurfaces("the Layers level", func() ociresources.Model { return level })...)
			surfaces.Add(canary.Lines("engine argv", func() []string {
				var out []string
				for _, call := range fake.Invocations() {
					out = append(out, call.Args...)
				}
				return out
			}))
			surfaces.AssertAbsent(t)

			parts, _ := logs.Read()
			var logged strings.Builder
			for _, p := range parts {
				logged.WriteString(p.Text)
			}
			if !strings.Contains(logged.String(), "viewer") {
				t.Errorf("a failed load logged nothing the viewer could be blamed for; log = %q", logged.String())
			}
		})
	}
}
