package ociresources

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-26 (DEVDESK-824), criterion 3, step 3 of the plan: a launch the engine
// refuses for a name or a host port already taken says one fixed sentence in the
// footer, at level Error (the form is already closed: nothing to underline), and
// any other refusal keeps `Failed to launch container — check logs`. The text of
// the engine is the versioned fixtures of the campaign `launch`, replayed through
// fakecli on both engines; the sentences are written here as literals, not read
// from docker.NameTakenMessage, so a change of wording fails a test on purpose.
// The classification itself is internal/docker/launch_refusal_test.go.

const (
	genericLaunchFailure = "Failed to launch container — check logs"
	refusedNamePhrase    = "Name 'ddc-fixture-run-c1' is already used by another container"
	refusedPortPhrase    = "Port 18080 is already in use on this machine"
)

var refusalConfigs = []struct {
	tool    enginefixture.Tool
	version string
	mode    enginefixture.Mode
}{
	{enginefixture.Docker, "29.10.1", enginefixture.Rootful},
	{enginefixture.Docker, "28.5.2", enginefixture.Rootful},
	{enginefixture.Podman, "6.2.1", enginefixture.Rootless},
	{enginefixture.Podman, "5.8.11", enginefixture.Rootless},
}

// refusalFixture is the recorded fixture of one scenario for a configuration.
func refusalFixture(t *testing.T, scenario string, tool enginefixture.Tool, version string, mode enginefixture.Mode) enginefixture.Fixture {
	t.Helper()
	all, err := enginefixture.Load("launch")
	if err != nil {
		t.Fatalf("loading the recorded launch fixtures: %v", err)
	}
	var found []enginefixture.Fixture
	for _, f := range enginefixture.ForConfig(all, tool, version, mode) {
		if f.Scenario == scenario {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d fixtures of %q for %s %s %s, want exactly one", len(found), scenario, tool, version, mode)
	}
	return found[0]
}

// refusalOpts rebuilds from the argv of a fixture what the form would have sent:
// the name, the image, detached, and the ports as typed (without the loopback
// address LoopbackPort adds to argv).
func refusalOpts(f enginefixture.Fixture) docker.ContainerLaunchOptions {
	argv := f.Exchange.Argv
	opts := docker.ContainerLaunchOptions{Image: argv[len(argv)-1]}
	for i := 0; i < len(argv)-1; i++ {
		switch argv[i] {
		case "-d":
			opts.Detach = true
		case "--name":
			opts.Name = argv[i+1]
		case "-p":
			opts.Ports = append(opts.Ports, strings.TrimPrefix(argv[i+1], "127.0.0.1:"))
		}
	}
	return opts
}

// launchRefused submits opts to the model and returns it after the launch ended,
// with the timer the footer returned.
func launchRefused(t *testing.T, m Model, opts docker.ContainerLaunchOptions) (Model, ContainerLaunchCompleteMsg) {
	t.Helper()
	m, cmd := step(t, m, LaunchFormSubmitMsg{Opts: opts})
	if m.launchForm != nil {
		t.Fatal("the form is still open after the submit")
	}
	done, ok := run(t, cmd).(ContainerLaunchCompleteMsg)
	if !ok || done.Err == nil {
		t.Fatalf("the launch ended with %+v, want the engine's refusal", done)
	}
	return m, done
}

// footerSays asserts the footer holds exactly text, at level Error, with its
// Rule 128 timer, and draws that text.
func footerSays(t *testing.T, m Model, timer func() bool, text string) {
	t.Helper()
	if got := m.footer.Text(); got != text {
		t.Errorf("footer = %q, want %q", got, text)
	}
	if m.footer.Level() != sharedcomponents.LevelError {
		t.Errorf("footer level = %v, want Error", m.footer.Level())
	}
	if !timer() {
		t.Error("the footer returned no timer (Rule 128)")
	}
	if drawn := ansi.Strip(m.RenderFooter(m.width)); !strings.Contains(drawn, text) {
		t.Errorf("the rendered footer %q does not draw %q", drawn, text)
	}
}

// Both engines, both classes, the four recorded configurations: the engine is
// asked once, with exactly the argv of the launch, and the footer says the fixed
// sentence with the name or the port the launch asked for.
func TestAnEngineRefusalOfANameOrAPortSaysTheFixedSentence(t *testing.T) {
	for _, scenario := range []string{"name-taken", "port-taken"} {
		want := refusedNamePhrase
		if scenario == "port-taken" {
			want = refusedPortPhrase
		}
		for _, c := range refusalConfigs {
			t.Run(fmt.Sprintf("%s %s %s", scenario, c.tool, c.version), func(t *testing.T) {
				f := refusalFixture(t, scenario, c.tool, c.version, c.mode)
				useEngineNamed(t, string(c.tool))
				fake := fakecli.Install(t, fakecli.Fixtures(t, f), string(c.tool))
				logs := canary.CaptureLog(t, "DevDesk log")
				opts := refusalOpts(f)

				m, done := launchRefused(t, launchingModel(t, "80/tcp"), opts)
				m, timer := step(t, m, done)

				footerSays(t, m, func() bool { return timer != nil }, want)
				calls := fake.Invocations()
				if len(calls) != 1 {
					t.Fatalf("the engine was started %d times, want one run: %+v", len(calls), calls)
				}
				if calls[0].Tool != string(c.tool) || !calls[0].Matched || !slices.Equal(calls[0].Args, f.Exchange.Argv) {
					t.Errorf("run = %s %q (matched %v), want %s %q", calls[0].Tool, calls[0].Args, calls[0].Matched, c.tool, f.Exchange.Argv)
				}
				for _, word := range []string{"Conflict", "pasta", "allocated", "Address in use", "daemon", "127.0.0.1", "c6fb2d45", "822651da"} {
					if strings.Contains(m.footer.Text(), word) {
						t.Errorf("the footer %q holds %q, a word of the engine", m.footer.Text(), word)
					}
				}

				// The log keeps the summary (engine, exit code) and says the class; it
				// holds no value and none of the engine's words.
				log := logSnapshot(logs)
				if !strings.Contains(log, "launch container") || !strings.Contains(log, fmt.Sprintf("exit code %d", f.Exchange.Exit)) {
					t.Errorf("the log lacks the summary of the refusal (launch container, exit code %d): %q", f.Exchange.Exit, log)
				}
				wantClass := "name taken"
				if scenario == "port-taken" {
					wantClass = "port taken"
				}
				if !strings.Contains(log, wantClass) {
					t.Errorf("the log does not say the class %q: %q", wantClass, log)
				}
				for _, leak := range []string{"ddc-fixture", "18080", "Conflict", "pasta", "allocated", "c6fb2d45", "822651da"} {
					if strings.Contains(log, leak) {
						t.Errorf("the log holds %q: %q", leak, log)
					}
				}
			})
		}
	}
}

// What the engine said and DevDesk does not know stays the generic sentence: a
// text not recorded, a code it does not read, a quoted name that is not the
// requested one, a port nobody asked for.
func TestAnUnknownEngineRefusalKeepsTheGenericSentence(t *testing.T) {
	dockerName := func(quoted string) string {
		return fmt.Sprintf("docker: Error response from daemon: Conflict. The container name \"/%s\" is already in use by container \"c6fb2d45647e\".\n", quoted)
	}
	tests := []struct {
		name   string
		opts   docker.ContainerLaunchOptions
		stderr string
		exit   int
	}{
		{"an unrecorded text", docker.ContainerLaunchOptions{Name: "web", Image: "img"}, "docker: Error response from daemon: something new\n", 125},
		{"no text", docker.ContainerLaunchOptions{Name: "web", Image: "img"}, "", 125},
		{"the name text with exit 1", docker.ContainerLaunchOptions{Name: "web", Image: "img"}, dockerName("web"), 1},
		{"another name quoted", docker.ContainerLaunchOptions{Name: "web", Image: "img"}, dockerName("other"), 125},
		{"the name text prefixed by the container", docker.ContainerLaunchOptions{Name: "web", Image: "img"}, "app says: " + dockerName("web"), 125},
		{"a port nobody asked for", docker.ContainerLaunchOptions{Image: "img", Ports: []string{"18081:80"}},
			"docker: Error response from daemon: driver failed: Bind for 127.0.0.1:18080 failed: port is already allocated\n", 125},
		{"an image that is not there", docker.ContainerLaunchOptions{Name: "web", Image: "img"}, "Unable to find image 'img:latest' locally\n", 125},
	}
	for _, name := range engine.Names() {
		for _, tt := range tests {
			t.Run(name+" "+tt.name, func(t *testing.T) {
				useEngineNamed(t, name)
				installFakeTools(t, fakeScript{name + " run": {Stderr: tt.stderr, Exit: tt.exit}}, name)

				m, done := launchRefused(t, launchingModel(t), tt.opts)
				m, timer := step(t, m, done)

				footerSays(t, m, func() bool { return timer != nil }, genericLaunchFailure)
			})
		}
	}
}

// A name typed with a terminal sequence, echoed by the engine, never reaches the
// footer: the refusal is not recognised (it is not the form of an engine name), so
// the footer is the generic sentence and holds no control character.
func TestAHostileNameTheEngineEchoesNeverDrawsAControlCharacter(t *testing.T) {
	const hostile = "web\x1b[31m\u202e"
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			useEngineNamed(t, name)
			quoted := "\"/" + hostile + "\""
			if name == engine.Podman {
				quoted = "\"" + hostile + "\""
			}
			installFakeTools(t, fakeScript{name + " run": {
				Stderr: "Error: the container name " + quoted + " is already in use by c6fb2d45647e\n" +
					"docker: Error response from daemon: Conflict. The container name " + quoted + " is already in use by container \"c6fb2d45647e\".\n",
				Exit: 125,
			}}, name)

			m, done := launchRefused(t, launchingModel(t), docker.ContainerLaunchOptions{Name: hostile, Image: "img"})
			m, timer := step(t, m, done)

			footerSays(t, m, func() bool { return timer != nil }, genericLaunchFailure)
			for _, surface := range []string{m.footer.Text(), m.RenderFooter(m.width)} {
				for _, r := range ansi.Strip(surface) {
					if (unicode.IsControl(r) && r != '\n') || unicode.Is(unicode.Cf, r) { // the footer is drawn over lines
						t.Errorf("a control or format character %U reached %q", r, ansi.Strip(surface))
					}
				}
			}
			if strings.Contains(m.RenderFooter(m.width), "\x1b[31m\u202e") {
				t.Error("the terminal sequence of the name reached the rendered footer")
			}
		})
	}
}

// A launch that ended without the engine's output (the interactive path hands the
// terminal over: the error is the exit code alone) is never classified.
func TestAnInteractiveRefusalKeepsTheGenericSentence(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			useEngineNamed(t, name)
			installFakeTools(t, fakeScript{name + " run": {Stderr: "the engine's own diagnostic, which went to the terminal\n", Exit: 125}}, name)
			exitOnly := exec.Command(name, "run", "--pull=never", "-it", "--name", "web", "img").Run() //nolint:gosec // the fake engine of this test, on its own PATH
			var exitErr *exec.ExitError
			if !errors.As(exitOnly, &exitErr) {
				t.Fatalf("the fake engine did not exit with a code: %v", exitOnly)
			}
			m := launchingModel(t)
			m = feed(t, m, LaunchFormSubmitMsg{Opts: docker.ContainerLaunchOptions{Name: "web", Image: "img", Detach: true}})

			m, timer := step(t, m, ContainerLaunchCompleteMsg{Err: exitOnly})

			footerSays(t, m, func() bool { return timer != nil }, genericLaunchFailure)
		})
	}
}

// A refusal on the way in (a launch DevDesk itself refuses before any engine
// call) is not an engine refusal either.
func TestALaunchDevDeskRefusesKeepsTheGenericSentence(t *testing.T) {
	m := launchingModel(t)
	m = feed(t, m, LaunchFormSubmitMsg{Opts: docker.ContainerLaunchOptions{Name: "web", Image: "img"}})

	m, timer := step(t, m, ContainerLaunchCompleteMsg{Err: docker.ErrInvalidLaunchOption})

	footerSays(t, m, func() bool { return timer != nil }, genericLaunchFailure)
}

// S9 and the canary (OC-23), end to end for a classified refusal: SECRET=canary
// is typed in Environment, the engine refuses the name AND repeats the entry on
// its stderr. The footer says the fixed sentence; the value is in the child's
// environment (the proof the test sees it) and nowhere else, the argv carrying
// only `-e SECRET`.
func TestACanaryIsNowhereAfterAClassifiedRefusal(t *testing.T) {
	for _, scenario := range []string{"name-taken", "port-taken"} {
		want := refusedNamePhrase
		if scenario == "port-taken" {
			want = refusedPortPhrase
		}
		for _, c := range []struct {
			tool    enginefixture.Tool
			version string
			mode    enginefixture.Mode
		}{
			{enginefixture.Docker, "29.10.1", enginefixture.Rootful},
			{enginefixture.Podman, "6.2.1", enginefixture.Rootless},
		} {
			t.Run(fmt.Sprintf("%s %s", scenario, c.tool), func(t *testing.T) {
				useEngineNamed(t, string(c.tool))
				home, homeFiles := canary.Home(t)
				canary.AssertWired(t, home, homeFiles)
				logs := canary.CaptureLog(t, "DevDesk log")

				// The recorded exchange, with the variable in the argv the launch
				// builds (-e SECRET, before the image) and the entry echoed on stderr.
				f := refusalFixture(t, scenario, c.tool, c.version, c.mode)
				opts := refusalOpts(f)
				opts.Env = []string{canary.Entry}
				last := len(f.Exchange.Argv) - 1
				f.Exchange.Argv = slices.Concat(f.Exchange.Argv[:last], []string{"-e", canary.Name}, f.Exchange.Argv[last:])
				f.Exchange.Stderr = append(slices.Clone(f.Exchange.Stderr), []byte("\nInvalid environment "+canary.Entry+" ("+canary.Value+")\n")...)
				fake := fakecli.Install(t, fakecli.Fixtures(t, f), string(c.tool))

				m := typeCanary(t, launchingModel(t, "80/tcp"))
				m, done := launchRefused(t, m, opts)
				canary.AssertPresent(t, canary.Text("the engine's own error", done.Err.Error))
				m, _ = step(t, m, done)

				if got := m.footer.Text(); got != want {
					t.Errorf("footer = %q, want %q", got, want)
				}
				calls := fake.Invocations()
				if len(calls) != 1 || !calls[0].Matched {
					t.Fatalf("the engine was started %d times (%+v), want one matched run", len(calls), calls)
				}
				canary.AssertPresent(t, canary.Lines("child environment", func() []string { return calls[0].Env }))
				if !slices.Contains(calls[0].Env, canary.Entry) {
					t.Fatalf("the child environment lacks %s", canary.Entry)
				}
				if !containsPair(calls[0].Args, "-e", canary.Name) {
					t.Errorf("argv = %q, want -e %s", calls[0].Args, canary.Name)
				}

				var surfaces canary.Surfaces
				surfaces.Add(homeFiles, logs, canary.Environ("DevDesk process environment"))
				surfaces.Add(canary.Lines("engine argv", func() []string { return append([]string{calls[0].Tool}, calls[0].Args...) }))
				surfaces.Add(viewSurfaces("after a classified refusal", func() Model { return m }, true)...)
				surfaces.AssertAbsent(t)
			})
		}
	}
}
