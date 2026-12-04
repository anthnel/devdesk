package containers

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-50 (DEVDESK-865), criterion 2, on the containers view: a .env holding SECRET=canary
// (and Compose files that name it as an image, a service, a container and a label) sit in
// the CURRENT directory while the view loads and while `K`, `D`, `P` and `L` run; the value
// is on none of the named surfaces of internal/testutil/canary: the files under HOME (the
// caches), the log, the process environment, every screen and footer the view showed, the
// argv of every engine call and the environment the engine was started with. The decoy
// directory itself is left exactly as it was made.
//
// This is the run-time half of the story. The static half (no code spells a Compose or .env
// name, no argv holds `compose`) is TestNoComposeFileIsRead in internal/engineguard. When
// OC-53 and OC-54 add `K` and `D` on a project, they add their actions to
// TestComposeDecoyReachesNothingWhileTheViewRuns's list of steps (or a sibling test that
// starts with composeDecoyDir(t)) and the same surfaces apply, plus the project's own.
//
// Not covered, and said: `T` (the shell needs a terminal and a detection that these tests
// do not run) and the launch form (the oci_resources half: internal/ui/oci_resources
// canary_launch_test.go types the canary itself; a decoy there is the same call). The
// clipboard is not a surface of this view (it has no copy key); the Recorder is used only by
// the witness below, to prove the seam would be seen.
//
// The engine is the test binary answering as docker or podman (fakecli, strict), on both
// engines (forEachEngine). No t.Parallel (the seams and the working directory are global).

// engineArgv is every word of every call the engine received, one entry per call.
func engineArgv(fake *fakecli.Fake) func() []string {
	return func() []string {
		var out []string
		for _, inv := range fake.Invocations() {
			out = append(out, inv.Tool+" "+strings.Join(inv.Args, " "))
		}
		return out
	}
}

// engineEnviron is the environment the engine was started with, minus the variables that
// name paths under the temporary directory (HOME, PATH of the fake CLI, XDG_*, PWD, TMPDIR):
// they are named after the test, which is not a leak (canary.Environ does the same).
func engineEnviron(fake *fakecli.Fake) func() []string {
	skip := []string{"PATH", "HOME", "USERPROFILE", "PWD", "OLDPWD", "TMPDIR", "TEMP", "TMP", "APPDATA", "LOCALAPPDATA"}
	return func() []string {
		var out []string
		for _, inv := range fake.Invocations() {
			for _, entry := range inv.Env {
				key, _, _ := strings.Cut(entry, "=")
				if slices.Contains(skip, key) || strings.HasPrefix(key, "XDG_") {
					continue
				}
				out = append(out, entry)
			}
		}
		return out
	}
}

// projectLabelName is the one occurrence of "compose" an engine argv may hold (OC-51,
// DEVDESK-866): the NAME of the label the Project column reads, inside the value of `--format`
// of a `ps`. Reading that label is the point of the column; a file or a `compose` word never is.
// Only this exact name, only there: io.podman.compose.project stays forbidden.
const projectLabelName = "com.docker.compose.project"

// composeArgvWord returns the first word of argv that holds "compose" (any letter case), or "".
// The one exception is projectLabelName inside the value that follows `--format` (or in
// `--format=<value>`) of an argv that starts with `ps`: that substring is removed before the
// word is judged, so the rest of the template, and every other word, still has to be clean.
func composeArgvWord(argv []string) string {
	isPS := len(argv) > 0 && argv[0] == "ps"
	for i, w := range argv {
		judged := w
		switch {
		case isPS && i > 0 && argv[i-1] == "--format":
			judged = strings.ReplaceAll(w, projectLabelName, "")
		case isPS && strings.HasPrefix(w, "--format="):
			judged = "--format=" + strings.ReplaceAll(strings.TrimPrefix(w, "--format="), projectLabelName, "")
		}
		if strings.Contains(strings.ToLower(judged), "compose") {
			return w
		}
	}
	return ""
}

// The check of the engine's argv knows the label name of OC-51 and nothing else.
func TestNoEngineArgvHoldsComposeExceptTheProjectLabelOfPs(t *testing.T) {
	label := "{{json (.Label \"" + projectLabelName + "\")}}"
	tests := []struct {
		name string
		argv []string
		bad  bool
	}{
		{"compose up", []string{"compose", "up"}, true},
		{"docker-compose", []string{"docker-compose", "up"}, true},
		{"podman-compose", []string{"podman-compose", "ps"}, true},
		{"a compose file", []string{"run", "-v", "compose.yaml:/x", "img"}, true},
		{"another label in ps", []string{"ps", "--format", "{{.Label \"x.compose.y\"}}"}, true},
		{"the podman label stays forbidden", []string{"ps", "--format", "{{.Label \"io.podman.compose.project\"}}"}, true},
		{"the label of OC-51 in ps", []string{"ps", "--all", "--format", "{{.ID}}\t" + label}, false},
		{"the label of OC-51 in --format=", []string{"ps", "--format=" + label}, false},
		{"the label in inspect", []string{"inspect", "--format", label}, true},
		{"the label as a filter of ps", []string{"ps", "--filter", "label=" + projectLabelName}, true},
		{"the label and a compose word in one template", []string{"ps", "--format", label + " compose"}, true},
		{"the label in a word that is not the format value", []string{"ps", projectLabelName, "--format", "{{.ID}}"}, true},
		{"a plain ps", []string{"ps", "--all", "--format", "{{.ID}}"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := composeArgvWord(tt.argv) != ""; got != tt.bad {
				t.Errorf("composeArgvWord(%q) flagged = %v, want %v", tt.argv, got, tt.bad)
			}
		})
	}
}

// journalLines is the journal of a fake engine without the listings the view issues on its
// own, as sorted lines, to compare as a set.
func journalLines(fake *fakecli.Fake) []string {
	var out []string
	for _, argv := range engineJournal(fake) {
		out = append(out, strings.Join(argv, " "))
	}
	sort.Strings(out)
	return out
}

// The actions of the view run next to a decoy: nothing of it is anywhere.
func TestComposeDecoyReachesNothingWhileTheViewRuns(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		home, homeFiles := canary.Home(t)
		canary.AssertWired(t, home, homeFiles)
		logs := canary.CaptureLog(t, "DevDesk log")
		decoy := composeDecoyDir(t)
		canary.AssertPresent(t, decoy.Surface()) // the test CAN see the value where it was planted

		// The exchanges are those of the steps below and nothing else: a `compose` argv, or
		// any other call a read of the decoy would cause, is an undeclared argv and fails.
		fake := installEngine(t, shape,
			stopOK(webID),
			rmOK("cccc111122223333")[0],
			rmOK(idAPI)[0], rmOK(idZombie)[0], rmOK(idFresh)[0],
		)

		// Every screen and footer the view showed, after every step.
		var seen canary.Recorder
		show := func(m Model) {
			seen.Record(ansi.Strip(m.Render()))
			seen.Record(footerText(m, 160))
			seen.Record(m.footer.Text())
		}

		var surfaces canary.Surfaces
		surfaces.Add(
			homeFiles, logs, canary.Environ("DevDesk process environment"),
			seen.Surface("every screen and footer shown"),
			canary.Lines("engine argv", engineArgv(fake)),
			canary.Lines("engine child environment", engineEnviron(fake)),
		)

		// Loading the view: its own list, read from the (fake) engine.
		m := feed(t, newTestModel(t), testutil.Msgs(fetchContainers(""))...)
		show(m)

		// K: stop the running container.
		m = selectNamed(t, loadedModel(t), "web")
		m, _ = pressKey(t, m)
		m, cmd := pickInModal(t, m, "Stop")
		m = settle(t, m, cmd)
		show(m)

		// D: delete a paused container, after the confirmation.
		m = selectNamed(t, loadedModel(t), "cache")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.confirmModal == nil {
			t.Fatalf("D opened no confirmation; footer = %q", m.footer.Text())
		}
		show(m)
		m = confirm(t, m)
		show(m)

		// P: prune the stopped containers, after the preview and the confirmation.
		m = feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()})
		m = preview(t, m)
		show(m)
		m = confirm(t, m)
		show(m)

		// L: open the logs of a container (the request the router hands to the viewer).
		m = selectNamed(t, loadedModel(t), "web")
		m, cmd = step(t, m, testutil.Key(keymap.Logs))
		_ = openRequestSource(t, cmd)
		show(m)

		want := []string{
			"rm " + idAPI, "rm " + idFresh, "rm " + idZombie, "rm cccc111122223333", "stop " + webID,
		}
		sort.Strings(want)
		if got := journalLines(fake); !slices.Equal(got, want) {
			t.Errorf("engine calls = %q, want exactly %q: a call the actions do not make is a read of the decoy showing up", got, want)
		}
		for _, call := range fake.Invocations() {
			if word := composeArgvWord(call.Args); word != "" {
				t.Errorf("the engine was asked %q: the word %q holds compose (S7)", call.Args, word)
			}
		}

		surfaces.AssertAbsent(t)
		decoy.AssertUntouched(t)
	})
}

// The witness: the same surfaces DO see the canary when code leaks it. A test that never
// finds the value anywhere proves nothing (the habit of canary.AssertPresent), so this one
// plays the leaks a project reader could commit, each on the surface it would reach, with the
// decoy as the source, and asserts the surface holds the value.
func TestTheDecoySurfacesWouldSeeALeak(t *testing.T) {
	home, homeFiles := canary.Home(t)
	logs := canary.CaptureLog(t, "DevDesk log")
	decoy := composeDecoyDir(t)

	secret, err := os.ReadFile(filepath.Join(decoy.Dir, ".env")) // what a project reader would read
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(secret))

	// 1. a cache written under HOME
	if err := os.MkdirAll(filepath.Join(home, ".devdesk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".devdesk", "project-cache.json"), []byte(`{"env":"`+line+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	canary.AssertPresent(t, homeFiles)

	// 2. the log
	log.Printf("ERROR [containers] project env: %s", line)
	canary.AssertPresent(t, logs)

	// 3. the process environment
	envSurface := canary.Environ("DevDesk process environment")
	t.Setenv("COMPOSE_LEAK", line)
	canary.AssertPresent(t, envSurface)

	// 4. a clipboard seam
	var clipboard canary.Recorder
	clipboard.Record(line)
	canary.AssertPresent(t, clipboard.Surface("clipboard"))

	// 5. a footer message and a rendered screen (a container named after the value)
	m := feed(t, newTestModel(t), ContainersListMsg{Containers: []docker.Container{
		{ID: "a100000000000000", Name: "web", Image: "nginx", State: "running"},
	}})
	m.footer.Error("project env " + line)
	canary.AssertPresent(t, canary.Text("footer", func() string { return footerText(m, 200) }))
	leaked := feed(t, newTestModel(t), ContainersListMsg{Containers: []docker.Container{
		{ID: "a100000000000000", Name: canary.Value + "-web", Image: canary.Value + "/web:latest", State: "running"},
	}})
	canary.AssertPresent(t, canary.Text("screen", func() string { return ansi.Strip(leaked.Render()) }))

	// 6. the argv and the child environment of an engine call
	canary.AssertPresent(t, canary.Lines("engine argv", func() []string { return []string{"docker run -e " + line + " nginx"} }))
	fakeEnv := []string{"PATH=/x", "SECRET=canary"}
	canary.AssertPresent(t, canary.Lines("engine child environment", func() []string { return fakeEnv }))

	// The decoy itself is untouched by the reader above: it only read.
	decoy.AssertUntouched(t)
}

// The decoy helper holds what it promises: every name the guard forbids, every file
// carrying the value, the current directory switched to it, and a changed file caught.
func TestComposeDecoyDirHoldsEveryForbiddenNameAndCatchesATouch(t *testing.T) {
	decoy := composeDecoyDir(t)

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if evaluated, _ := filepath.EvalSymlinks(decoy.Dir); evaluated != "" {
		if got, _ := filepath.EvalSymlinks(wd); got != evaluated {
			t.Errorf("current directory = %q, want the decoy %q", wd, decoy.Dir)
		}
	}
	for name := range decoyFiles {
		body, err := os.ReadFile(filepath.Join(decoy.Dir, name))
		if err != nil {
			t.Errorf("the decoy lacks %s: %v", name, err)
			continue
		}
		if !strings.Contains(string(body), canary.Value) {
			t.Errorf("the decoy file %s does not carry the value", name)
		}
	}
	decoy.AssertUntouched(t)

	// Problems reports a rewritten file and an added one.
	if err := os.WriteFile(filepath.Join(decoy.Dir, ".env"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(decoy.Problems()) == 0 {
		t.Error("the decoy accepted a rewritten .env")
	}
	if err := os.WriteFile(filepath.Join(decoy.Dir, ".env"), []byte(decoyFiles[".env"]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy.Dir, "cache.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(decoy.Problems()) == 0 {
		t.Error("the decoy accepted a file added next to the repository's own")
	}
}
