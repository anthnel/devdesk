package containers

import (
	"io/fs"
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
)

// OC-53 (DEVDESK-868), the extension of the OC-50 canary that compose_decoy_actions_test.go
// announces: a decoy directory (.env with SECRET=canary, Compose files naming the value) is the
// current directory while `K` acts on a whole project. The value is on none of the surfaces
// (files under HOME, log, process environment, every screen and modal shown, the argv and the
// child environment of every engine call), the decoy is left exactly as it was made, no argv
// holds `compose`, and the NAME of the project is in no argv and no file DevDesk wrote.
//
// The project is named with a word of its own (decoyProject), not with the canary: the modal
// shows the project, so a project named after the value would make every screen "leak" it.

const decoyProject = "projname-zq7"

// A project action runs next to a decoy: nothing of it is anywhere, and the project name travels
// nowhere but the screen.
func TestComposeDecoyReachesNothingWhenAProjectActionRuns(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		home, homeFiles := canary.Home(t)
		canary.AssertWired(t, home, homeFiles)
		logs := canary.CaptureLog(t, "DevDesk log")
		decoy := composeDecoyDir(t)
		canary.AssertPresent(t, decoy.Surface())

		rows := []struct{ short, name, state string }{
			{"a1a1a1a1a1a1", "web", "running"},
			{"b2b2b2b2b2b2", "db", "running"},
			{"c3c3c3c3c3c3", "cache", "exited"},
		}
		var members []docker.Container
		for _, r := range rows {
			members = append(members, scopeCtr(r.short, r.name, r.state, decoyProject))
		}
		// Every verb the project accepts is declared, on every member: the steps below use two.
		var exchanges = verbsOnFull("stop", members...)
		exchanges = append(exchanges, verbsOnFull("start", members...)...)
		fake := installScopeWith(t, shape, psFull(members...), exchanges...)

		var seen canary.Recorder
		show := func(m Model) {
			seen.Record(ansi.Strip(m.Render()))
			seen.Record(footerText(m, 160))
			seen.Record(m.footer.Text())
		}
		var surfaces canary.Surfaces
		surfaces.Add(
			homeFiles, logs, canary.Environ("DevDesk process environment"),
			seen.Surface("every screen, modal and footer shown"),
			canary.Lines("engine argv", engineArgv(fake)),
			canary.Lines("engine child environment", engineEnviron(fake)),
		)

		m := feed(t, newTestModel(t), ContainersListMsg{Containers: members})
		m = allStates(t, m)
		show(m)

		// K, All 3, Stop, then K, All 3, Start: the whole path, modal by modal.
		for _, verb := range []string{"Stop", "Start"} {
			o := &scopeOutcome{}
			m = selectNamed(t, m, "web")
			m = o.pressScopeKey(t, m)
			show(m)
			m = o.pickLabel(t, m, allLabel(3, decoyProject))
			show(m)
			m = o.pickLabel(t, m, verb)
			m = o.finish(t, m)
			show(m)
		}

		want := append(journalOnFullLines("stop", members), journalOnFullLines("start", members)...)
		sort.Strings(want)
		if got := journalLines(fake); !slices.Equal(got, want) {
			t.Errorf("engine calls = %q, want exactly %q: a call the action does not make is a read of the decoy showing up", got, want)
		}
		for _, call := range fake.Invocations() {
			if word := composeArgvWord(call.Args); word != "" {
				t.Errorf("the engine was asked %q: the word %q holds compose (S7)", call.Args, word)
			}
			for _, w := range call.Args {
				if strings.Contains(w, decoyProject) {
					t.Errorf("the engine was asked %q: the project name is in an argv (guard G9)", call.Args)
				}
			}
		}

		surfaces.AssertAbsent(t)
		decoy.AssertUntouched(t)
		assertProjectNameNotWritten(t, home)
	})
}

// journalOnFullLines is journalOnFull as the joined lines journalLines produces.
func journalOnFullLines(verb string, rows []docker.Container) []string {
	var out []string
	for _, argv := range journalOnFull(verb, rows...) {
		out = append(out, strings.Join(argv, " "))
	}
	return out
}

// assertProjectNameNotWritten fails when a file or a directory under dir holds the project name:
// DevDesk keeps no cache of a project, and the name is the engine's text, not a path.
func assertProjectNameNotWritten(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if strings.Contains(path, decoyProject) {
			t.Errorf("a path under HOME holds the project name: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		if body, readErr := os.ReadFile(path); readErr == nil && strings.Contains(string(body), decoyProject) {
			t.Errorf("a file under HOME holds the project name: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking HOME: %v", err)
	}
}
