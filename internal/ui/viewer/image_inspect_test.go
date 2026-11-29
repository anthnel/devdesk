package viewer_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/components"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/viewer"
)

// OC-42 (DEVDESK-853), the viewer half: the inspect of an IMAGE, opened from the Layers level of
// the OCI view, is shown by the same viewer and the same masking as the inspect of a container
// (OC-13): `m` reveals and masks again, `Y` copies exactly what is shown, the header says
// `Env masked (N)` and the footer says that the masking can miss secrets. The test drives the
// real chain: the OCI view (→, enter), the Source it hands the router, the viewer's Init, the
// real docker.InspectImageContext against the fake CLI. Nothing here names the type of the
// Source or the function that masks it.
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED (see internal/docker/image_inspect_test.go).

const inspectImageID = "e1e1e1e1e1e1" // nginx:1.27

// imageInspectDocument is what the fake engine prints for nginx:1.27: docker's shape (Config and
// the ContainerConfig of the classic image store) or podman's (Config, a top-level Labels, a
// History). entries are the Config.Env entries, one per element.
func imageInspectDocument(engineName string, entries ...string) string {
	list := func(items []string) string { return `"` + strings.Join(items, `", "`) + `"` }
	if engineName == engine.Podman {
		return `[
    {
        "Id": "` + inspectImageID + strings.Repeat("0", 52) + `",
        "RepoTags": ["docker.io/library/nginx:1.27"],
        "Config": {
            "Env": [` + list(entries) + `],
            "Cmd": ["nginx", "-g", "daemon off;"]
        },
        "Labels": {"maintainer": "NGINX Docker Maintainers"},
        "History": [{"created": "2023-03-14T09:26:53Z", "created_by": "/bin/sh -c #(nop) ADD file:abc123 in / "}]
    }
]
`
	}
	return `[
    {
        "Id": "sha256:` + inspectImageID + strings.Repeat("0", 52) + `",
        "RepoTags": ["nginx:1.27"],
        "Config": {
            "Env": [` + list(entries) + `],
            "Cmd": ["nginx", "-g", "daemon off;"],
            "Labels": {"maintainer": "NGINX Docker Maintainers"}
        },
        "ContainerConfig": {
            "Env": [` + list(entries) + `]
        }
    }
]
`
}

// maskedInDocument is how many values the masking hides in imageInspectDocument(name, one sensitive
// entry): Config.Env, and on docker ContainerConfig.Env.
func maskedInDocument(engineName string) int {
	if engineName == engine.Docker {
		return 2
	}
	return 1
}

// imageHistoryText is what the fake engine prints for the history read that opens the level: two
// layers, one of which assigns the canary.
func imageHistoryText() string {
	return "sha256:" + inspectImageID + strings.Repeat("0", 52) + "\t2023-03-14T09:26:53Z\t0\tCMD [\"nginx\"]\n" +
		"<missing>\t2023-03-14T09:26:53Z\t0\tENV " + canary.Entry + "\n"
}

// pinEngine makes the engine under test current for one test.
func pinEngine(t *testing.T, name string) {
	t.Helper()
	previous := engine.Current()
	engine.SetCurrent(engine.ShapeFor(name))
	t.Cleanup(func() { engine.SetCurrent(previous) })
}

// installImageEngine puts the fake engine on PATH, answering the history of the image and its
// inspect with the given replies.
func installImageEngine(t *testing.T, name string, inspect fakecli.Reply) *fakecli.Fake {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	return fakecli.Install(t, fakecli.Scenario{
		{Tool: name, Args: []string{"image", "history"}, Prefix: true, Reply: fakecli.Reply{Stdout: imageHistoryText()}},
		{Tool: name, Args: []string{"image", "inspect", inspectImageID}, Reply: inspect},
	}, name)
}

// openedImageLevel is the OCI view on the Layers level of nginx:1.27, read from the fake engine.
func openedImageLevel(t *testing.T, cfg *config.Config) ociresources.Model {
	t.Helper()
	m := ociresources.New(cfg)
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: 200, Height: 30},
		ociresources.ImagesListMsg{Images: []docker.Image{{ID: inspectImageID, Repository: "nginx", Tag: "1.27"}}},
	} {
		next, _ := m.Update(msg)
		m = next.(ociresources.Model)
	}
	next, cmd := m.Update(testutil.Key("right"))
	m = next.(ociresources.Model)
	for _, msg := range resolveCmd(t, cmd) {
		next, _ = m.Update(msg)
		m = next.(ociresources.Model)
	}
	return m
}

// pressEnterOnTheLevel presses enter on the level and returns the model as Update left it and
// the viewer opened on the request, loaded.
func pressEnterOnTheLevel(t *testing.T, level ociresources.Model, cfg *config.Config) (ociresources.Model, viewer.Model) {
	t.Helper()
	next, cmd := level.Update(testutil.Key("enter"))
	level = next.(ociresources.Model)
	var open viewer.OpenRequestMsg
	for _, msg := range resolveCmd(t, cmd) {
		if request, ok := msg.(viewer.OpenRequestMsg); ok {
			open = request
		}
	}
	if open.Source == nil {
		t.Fatal("enter on the Layers level produced no viewer.OpenRequestMsg")
	}
	m := viewer.NewWithSource(cfg, open.Source)
	m.OriginView = command.ViewOCIResources // what the router records (handleViewerOpenRequest)
	m = feedViewer(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	init := m.Init()
	if init == nil {
		t.Fatal("the viewer's Init loads nothing")
	}
	return level, feedViewer(t, m, resolveCmd(t, init)...)
}

// openedImageInspect drives the chain to the loaded viewer.
func openedImageInspect(t *testing.T, cfg *config.Config) viewer.Model {
	t.Helper()
	_, m := pressEnterOnTheLevel(t, openedImageLevel(t, cfg), cfg)
	return m
}

func headerValue(m viewer.Model, key string) string {
	for _, h := range m.GetHeaderInfo("default") {
		if h.Key == key {
			return h.Value
		}
	}
	return ""
}

func footerOf(m viewer.Model) string { return ansi.Strip(m.RenderFooter(100)) }

// Criterion 2: Config.Env of an image is masked in the viewer like the inspect of a container,
// with `m` and `Y` identical. The document is on the tree first (masked there too), then on the
// text display, where every line is.
func TestTheImageInspectIsMaskedAndMRevealsIt(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			installImageEngine(t, name, fakecli.Reply{Stdout: imageInspectDocument(name, "API_TOKEN=canary", "LOG_LEVEL=info")})
			var shown, revealedCopy canary.Recorder
			target := &shown
			t.Cleanup(viewer.SwapClipboard(func(text string) error { target.Record(text); return nil }))
			n := maskedInDocument(name)

			m := openedImageInspect(t, config.Default())

			// Masked on the tree, before `f`, and the header and the footer say so.
			if body := ansi.Strip(m.Render()); strings.Contains(body, "canary") {
				t.Errorf("the tree shows the value:\n%s", body)
			}
			if got, want := headerValue(m, "Env"), "masked ("+string(rune('0'+n))+")"; got != want {
				t.Errorf("header Env = %q, want %q", got, want)
			}
			if footer := footerOf(m); !strings.Contains(footer, "masking can miss secrets") || !strings.Contains(footer, "m reveals them") {
				t.Errorf("footer = %q, want it to say the masking can miss secrets and that m reveals", footer)
			}
			if !testutil.ShortcutEnabled(m.GetShortcuts(), "m") {
				t.Errorf("m is absent or greyed on the image inspect: %v", testutil.ShortcutKeys(m.GetShortcuts()))
			}

			m = feedViewer(t, m, testutil.Key("f"))
			body := ansi.Strip(m.Render())
			if strings.Contains(body, "canary") || strings.Count(body, "API_TOKEN=********") < 1 {
				t.Errorf("the masked document is not API_TOKEN=******** everywhere:\n%s", body)
			}
			for _, kept := range []string{"LOG_LEVEL=info", "maintainer", "nginx"} {
				if !strings.Contains(body, kept) {
					t.Errorf("the masked document lost %q:\n%s", kept, body)
				}
			}

			// Y copies exactly what is shown.
			m = pressY(t, m)
			if got := shown.Items(); len(got) != 1 || strings.Contains(got[0], "canary") || !strings.Contains(got[0], "API_TOKEN=********") {
				t.Fatalf("Y copied %q, want the masked document", got)
			}
			if footer := footerOf(m); !strings.Contains(footer, "values masked") {
				t.Errorf("footer after Y = %q, want it to say the values are masked", footer)
			}

			// m reveals: the document, the header, the footer and the copy follow.
			m = feedViewer(t, m, testutil.Key("m"))
			body = ansi.Strip(m.Render())
			if got := strings.Count(body, "API_TOKEN=canary"); got < n {
				t.Errorf("the revealed document shows the value %d times, want %d (every place it is masked in)", got, n)
			}
			if got, want := headerValue(m, "Env"), "revealed ("+string(rune('0'+n))+")"; got != want {
				t.Errorf("header Env = %q, want %q", got, want)
			}
			if footer := footerOf(m); !strings.Contains(footer, "revealed") || !strings.Contains(footer, "m masks them again") {
				t.Errorf("footer after m = %q, want it to say the values are revealed and that m masks them again", footer)
			}
			target = &revealedCopy
			m = pressY(t, m)
			if got := revealedCopy.Items(); len(got) != 1 || !strings.Contains(got[0], "API_TOKEN=canary") {
				t.Errorf("Y after m copied %q, want the document as shown, revealed", got)
			}

			// m again masks, and the next opening starts masked.
			m = feedViewer(t, m, testutil.Key("m"))
			if strings.Contains(ansi.Strip(m.Render()), "canary") {
				t.Error("a second m did not mask the values again")
			}
			reopened := feedViewer(t, openedImageInspect(t, config.Default()), testutil.Key("f"))
			if strings.Contains(ansi.Strip(reopened.Render()), "canary") {
				t.Error("the next opening of the inspect started revealed")
			}
		})
	}
}

// OC-12 criterion 3, here too: the context's list of names applies to the inspect of an image
// as it does to a container's.
func TestAConfiguredPatternMasksTheImageInspectToo(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			installImageEngine(t, name, fakecli.Reply{Stdout: imageInspectDocument(name, "INTERNAL_URL=http://corp.example", "LOG_LEVEL=info")})
			cfg := config.Default()
			cfg.Containers.SensitiveEnv = []string{"INTERNAL_URL"}

			m := feedViewer(t, openedImageInspect(t, cfg), testutil.Key("f"))

			body := ansi.Strip(m.Render())
			if strings.Contains(body, "corp.example") || !strings.Contains(body, "INTERNAL_URL=********") {
				t.Errorf("the configured pattern did not mask the image inspect:\n%s", body)
			}
		})
	}
}

// The inspect reads the engine once per opening, and the viewer's own refresh (ctrl+r) reads
// it again: that is the viewer's, and the count stays one per load.
func TestTheImageInspectIsReadOncePerOpening(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			fake := installImageEngine(t, name, fakecli.Reply{Stdout: imageInspectDocument(name, "API_TOKEN=canary")})

			_ = openedImageInspect(t, config.Default())

			var inspects int
			for _, inv := range fake.Invocations() {
				if len(inv.Args) >= 2 && inv.Args[0] == "image" && inv.Args[1] == "inspect" {
					inspects++
					if len(inv.Args) != 3 || inv.Args[2] != inspectImageID {
						t.Errorf("`image inspect` was asked as %v, want `image inspect %s`", inv.Args, inspectImageID)
					}
				}
			}
			if inspects != 1 {
				t.Errorf("the engine was asked %d `image inspect`, want one for one opening: %+v", inspects, fake.Invocations())
			}
		})
	}
}

// A failed read says a fixed sentence, shows no document and nothing the engine said; the
// viewer, as for a container, stays on its error and esc still leaves.
func TestAFailedImageInspectSaysAFixedSentence(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			installImageEngine(t, name, fakecli.Reply{Stdout: imageInspectDocument(name, "API_TOKEN=canary"), Stderr: "Error response from daemon: No such image: " + inspectImageID + "\n", Exit: 1})

			m := openedImageInspect(t, config.Default())

			footer := footerOf(m)
			if strings.Contains(footer, "canary") || strings.Contains(footer, "No such image") {
				t.Errorf("the footer repeats the engine: %q", footer)
			}
			if !strings.Contains(strings.ToLower(footer), "check logs") && !strings.Contains(strings.ToLower(footer), "image") {
				t.Errorf("footer = %q, want a fixed sentence that says the inspect failed", footer)
			}
			if strings.Contains(ansi.Strip(m.Render()), "canary") {
				t.Error("the body shows the engine's text")
			}
			_, cmd := m.Update(testutil.Key("esc"))
			if _, ok := testutil.MsgOf[viewer.BackToOriginMsg](cmd); !ok {
				t.Error("esc does not leave a viewer whose load failed")
			}
		})
	}
}
