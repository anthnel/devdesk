package containers

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-54 (DEVDESK-869), the extension of the OC-50 and OC-53 canary: a decoy directory (.env with
// SECRET=canary, Compose files naming the value) is the current directory while `D` deletes a whole
// project. The value is on none of the surfaces (files under HOME, log, process environment, every
// screen and modal shown, the argv and the child environment of every engine call), the decoy is
// left exactly as it was made, no argv holds `compose`, no argv holds an option that forces or
// reaches a volume, and the NAME of the project is in no argv and no file DevDesk wrote.
//
// The project is named with a word of its own (decoyProject, project_scope_decoy_test.go), not
// with the canary: the modals show the project, so a project named after the value would make every
// screen "leak" it.

// A project deletion runs next to a decoy: nothing of it is anywhere, the project name travels
// nowhere but the screen, and the engine is asked `stop <full id>` then `rm <full id>` and nothing
// else.
func TestComposeDecoyReachesNothingWhenAProjectDeleteRuns(t *testing.T) {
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
		fake := installScopeWith(t, shape, psFull(members...), deleteExchanges(members...)...)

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

		// D, All 3, Delete: the whole path, modal by modal.
		o := &scopeOutcome{}
		m = selectNamed(t, m, "web")
		m = o.pressDeleteKey(t, m)
		show(m)
		m = o.pickLabel(t, m, allLabel(3, decoyProject))
		show(m)
		m = o.pickLabel(t, m, projectDeleteLabel)
		m = o.finish(t, m)
		show(m)

		var want []string
		for _, argv := range deleteJournal(members...) {
			want = append(want, strings.Join(argv, " "))
		}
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
				// The reads (`ps`) carry their own options; the verbs carry none.
				if (call.Args[0] == "stop" || call.Args[0] == "rm") && (strings.HasPrefix(w, "-") || w == "volume") || w == "volume" {
					t.Errorf("the engine was asked %q: no option, no volume (OC-22: never forced, containers only)", call.Args)
				}
			}
		}

		surfaces.AssertAbsent(t)
		decoy.AssertUntouched(t)
		assertProjectNameNotWritten(t, home)
	})
}
