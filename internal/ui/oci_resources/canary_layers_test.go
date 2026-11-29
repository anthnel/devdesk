package ociresources

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-23 criterion 5 and OC-41 criterion 5 (DEVDESK-821, DEVDESK-852): the Layers level adds
// its surfaces to the canary test. SECRET=canary is what the engine prints in the history of
// the image (an ENV, an ARG, and the `|N` build-argument prefix of a RUN), and the test proves
// it is nowhere it must not be at each step: while the level loads, once it is answered
// (masked), after an empty answer, after an engine failure that repeats the value on its stderr,
// after `m` and after leaving the level.
//
// The surfaces are the named ones of internal/testutil/canary, reusable through
// layerSurfaces: a story that adds a place a layer can be shown adds one canary.Surface here.
// NOT surfaces, on purpose: the revealed table while `m` is on (the user asked to see it: the
// negative control below proves the test can see the value there), the engine's own stdout and
// stderr (that is where the value comes from).

// canaryLayers is the history the fake engine prints: the canary in the three places a build
// leaves a value in an instruction.
func canaryLayers() string {
	const at = "2023-03-14T09:26:53Z"
	return layerLine("sha256:"+strings.Repeat("b", 64), at, 0, `CMD ["nginx"]`) +
		layerLine("<missing>", at, 0, "ARG "+canary.Entry) +
		layerLine("<missing>", at, 0, "ENV "+canary.Entry) +
		layerLine("<missing>", at, 1234, "|1 "+canary.Entry+" /bin/sh -c echo built") +
		layerLine("<missing>", at, 0, "ENV LOG_LEVEL=info")
}

// layerSurfaces are the places the Layers level shows text, read from the model as it is when
// the surface is asserted. The rendered body is a surface only while the values are masked.
func layerSurfaces(prefix string, current func() Model, body bool) canary.Surfaces {
	var s canary.Surfaces
	s.Add(
		canary.Text(prefix+": title", func() string { return ansi.Strip(current().GetTitle()) }),
		canary.Text(prefix+": footer message", func() string { m := current(); return m.footer.Text() }),
		canary.Text(prefix+": footer status", func() string { return current().status().Text }),
		canary.Text(prefix+": rendered footer", func() string { return ansi.Strip(current().RenderFooter(current().width)) }),
		canary.Text(prefix+": header", func() string {
			var b strings.Builder
			for _, info := range current().GetHeaderInfo("") {
				b.WriteString(info.Key + " " + info.Value + "\n")
			}
			return b.String()
		}),
		canary.Text(prefix+": shortcuts", func() string {
			var b strings.Builder
			for _, sc := range current().GetShortcuts() {
				b.WriteString(sc.Key + " " + sc.Description + "\n")
			}
			return b.String()
		}),
	)
	if body {
		s.Add(canary.Text(prefix+": rendered view", func() string { return ansi.Strip(current().Render()) }))
		s.Add(canary.Text(prefix+": raw rendered view", func() string { return current().Render() }))
	}
	return s
}

// withoutFakeEnginePaths rewrites, in the environment the fake engine ran with, every path
// under the temporary directory to a marker, as canary.Environ does for the process: PATH,
// FAKECLI_STATE and the isolated HOME and XDG variables point into a directory named after the
// running test, which here is TestCanary..., so the case-insensitive canary would be "found"
// in a directory name. Every entry stays a surface: only the temporary prefix goes.
func withoutFakeEnginePaths(env []string) []string {
	tmp := filepath.Clean(os.TempDir())
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		elements := filepath.SplitList(value)
		for i, element := range elements {
			if filepath.IsAbs(element) && strings.HasPrefix(filepath.Clean(element), tmp+string(filepath.Separator)) {
				elements[i] = "<tmp>"
			}
		}
		out = append(out, key+"="+strings.Join(elements, string(filepath.ListSeparator)))
	}
	return out
}

func TestCanaryInTheLayersOfAnImageIsNowhereItMustNotBe(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		home, homeFiles := canary.Home(t)
		canary.AssertWired(t, home, homeFiles)
		logs := canary.CaptureLog(t, "DevDesk log")
		clipboard := canaryClipboard(t)

		fake := layersEngine(t, shape, fakecli.Reply{Stdout: canaryLayers()})
		var latest Model
		current := func() Model { return latest }

		var persistent canary.Surfaces
		persistent.Add(homeFiles, logs, clipboard.Surface("clipboard"), canary.Environ("DevDesk process environment"))

		// 1. While it loads: nothing has been read, nothing is shown.
		m, cmd := openLayers(t, imagesAtWidth(t, 200))
		latest = m
		var surfaces canary.Surfaces
		surfaces.Add(persistent...)
		surfaces.Add(layerSurfaces("loading", current, true)...)
		surfaces.AssertAbsent(t)

		// `m` before the answer must not make the answer arrive revealed.
		m = feed(t, m, testutil.Key("m"))
		latest = m

		// 2. Answered, masked. The engine printed the value (the proof the test can see it),
		// and every surface is still without it, the one-line argv of the read included.
		m = answered(t, m, cmd)
		latest = m
		calls := fake.Invocations()
		if len(calls) != 1 {
			t.Fatalf("the engine was started %d times, want one `image history`", len(calls))
		}
		canary.AssertPresent(t, canary.Static("the engine's answer", canaryLayers()))
		surfaces.Add(canary.Lines("engine argv", func() []string { return append([]string{calls[0].Tool}, calls[0].Args...) }))
		surfaces.Add(canary.Lines("engine environment", func() []string { return withoutFakeEnginePaths(calls[0].Env) }))
		surfaces.AssertAbsent(t)
		if !strings.Contains(ansi.Strip(m.Render()), "ENV "+canary.Name+"="+layersMask) {
			t.Fatalf("setup: the canary entry is not masked on the level:\n%s", ansi.Strip(m.Render()))
		}

		// Y and ctrl+y have no meaning on the level; whatever they do, no value is copied.
		for _, key := range []string{"Y", "ctrl+y"} {
			next, copyCmd := step(t, m, testutil.Key(key))
			next = answered(t, next, copyCmd)
			m, latest = next, next
		}
		surfaces.AssertAbsent(t)

		// 3. Negative control (OC-23 criterion 3): with the masking off the test finds the value.
		m = feed(t, m, testutil.Key("m"))
		latest = m
		canary.AssertPresent(t, canary.Text("revealed rendered view", func() string { return ansi.Strip(current().Render()) }))
		// Even revealed, nothing but the table holds it.
		var revealed canary.Surfaces
		revealed.Add(persistent...)
		revealed.Add(layerSurfaces("revealed", current, false)...)
		revealed.AssertAbsent(t)

		// 4. OC-23 criterion 4: closing the level leaves no persistent surface with the value,
		// and coming back finds it masked again.
		m = feed(t, m, testutil.Key("esc"))
		latest = m
		surfaces.AssertAbsent(t)
		m, cmd = step(t, m, testutil.Key("right"))
		m = answered(t, m, cmd)
		latest = m
		surfaces.AssertAbsent(t)
		var after canary.Surfaces
		after.Add(persistent...)
		after.Add(layerSurfaces("reopened", current, true)...)
		after.AssertAbsent(t)
	})
}

// An empty answer and a failure that repeats the value on stderr: neither shows nor logs it,
// and the failure is logged (something is, and it is not the value).
func TestCanaryInAFailedOrEmptyLayersReadIsNowhereItMustNotBe(t *testing.T) {
	cases := map[string]fakecli.Reply{
		"empty":  {Stdout: "\n"},
		"failed": {Stderr: "Error: image " + imgNginx + " history failed near " + canary.Entry + " (" + canary.Value + ")\n", Exit: 1},
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				home, homeFiles := canary.Home(t)
				canary.AssertWired(t, home, homeFiles)
				logs := canary.CaptureLog(t, "DevDesk log")
				clipboard := canaryClipboard(t)
				layersEngine(t, shape, reply)

				m, cmd := openLayers(t, imagesAtWidth(t, 200))
				m = answered(t, m, cmd)
				// A footer message from the failure must not be what hides the surfaces:
				// read them with it present and once it expired.
				var latest = &m
				var surfaces canary.Surfaces
				surfaces.Add(homeFiles, logs, clipboard.Surface("clipboard"), canary.Environ("DevDesk process environment"))
				surfaces.Add(layerSurfaces(name, func() Model { return *latest }, true)...)
				surfaces.AssertAbsent(t)

				expired := feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 30})
				latest = &expired
				surfaces.AssertAbsent(t)

				if name == "failed" && logSnapshot(logs) == "" {
					t.Error("a failed read logged nothing")
				}
			})
		})
	}
}

// The files of the isolated HOME are a surface that stays empty of the level: reading the
// layers writes nothing the user did not ask for (no cache of a command, no revealed state).
func TestTheLayersLevelWritesNothingUnderHome(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		home, homeFiles := canary.Home(t)
		before := canary.Hits(homeFiles)
		m, _ := layersOf(t, shape, 200, fakecli.Reply{Stdout: canaryLayers()})
		m = feed(t, m, testutil.Key("m"), testutil.Key("m"), testutil.Key("esc"))
		_ = m

		if after := canary.Hits(homeFiles); len(after) != len(before) {
			t.Errorf("the level left the canary in a file under %s: %+v", filepath.Base(home), after)
		}
	})
}
