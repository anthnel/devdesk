package containers

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-29 (DEVDESK-827), criteria 2, 3 and 6 on the containers view, and DEVDESK-952: a pick runs
// `<verb> <ID>` (no option, the same argv on both engines) on the container the modal SHOWED,
// never on the row the cursor reached since; it re-reads that container's state in the list
// already in memory first, and refuses (Warn, no engine call) a container that left the list or
// whose state no longer allows the action.
//
// What the code does today (and what these tests fail on): the pick reads the row under the
// cursor at that moment (`stopSelectedContainer`, `restartSelectedContainer`); `Start`, `Pause`
// and `Resume` cannot be picked; a `Stop` of a container that is not running returns silently.
//
// The refusal texts of the re-check (msgNoLongerListed, msgStateChanged) are PROPOSED wording:
// the tests compare for equality against the named constants.

// What each button's row says while its action runs: `<Busy> <name>`.
var busyWords = map[string]string{
	"Stop": "Stopping", "Restart": "Restarting", "Pause": "Pausing", "Start": "Starting", "Resume": "Resuming",
}

// kAction is one button on one row, and the argv it runs. onlyOn restricts it to one engine
// ("" for both): a paused container offers Stop on Docker only.
type kAction struct {
	row, label, verb string
	onlyOn           string
}

var kActions = []kAction{
	{"run1", "Stop", "stop", ""},
	{"run1", "Restart", "restart", ""},
	{"run1", "Pause", "pause", ""},
	{"ex000", "Start", "start", ""},
	{"ex000", "Restart", "restart", ""},
	{"stp1", "Start", "start", ""},
	{"stp1", "Restart", "restart", ""},
	{"cre1", "Start", "start", ""},
	{"pau1", "Resume", "unpause", ""},
	{"pau1", "Stop", "stop", engine.Docker},
}

// ── Criteria 2, 3 and 6: each button runs its verb on the ID shown ───────────

// Pick a button: one Cmd, the row busy with `<Busy> <name>` until the answer, then exactly
// `<verb> <id>` in the engine's journal, on both engines, and the answer clears the row.
func TestEachActionRunsItsVerbOnTheShownID(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range kActions {
			if c.onlyOn != "" && c.onlyOn != shape.Name {
				continue
			}
			t.Run(c.row+"/"+c.label, func(t *testing.T) {
				row := kRowNamed(t, c.row)
				fake := installEngine(t, shape, verbOK(c.verb, row.id))
				m, _ := pressKey(t, kModel(t, row))

				m, cmd := pickInModal(t, m, c.label)

				if cmd == nil {
					t.Fatalf("%s returned no command", c.label)
				}
				if m.choiceModal != nil || m.lifecycleTarget != nil {
					t.Error("the modal or its target survived the pick")
				}
				if got, want := m.containerTable.BusyLabels(), []string{busyWords[c.label] + " " + row.name}; !slices.Equal(got, want) {
					t.Errorf("busy labels = %q, want exactly %q", got, want)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Fatalf("Update asked the engine %q: only the command does (Rule 110)", calls)
				}

				answers := actionMessages(cmd)

				if len(answers) != 1 {
					t.Fatalf("the command produced %d ContainerActionMsg, want exactly one", len(answers))
				}
				if a := answers[0]; a.Action != c.verb || a.ID != row.id || a.Name != row.name || a.Err != nil {
					t.Errorf("answer = %+v, want {Action: %q, ID: %q, Name: %q, Err: nil}", a, c.verb, row.id, row.name)
				}
				wantJournal(t, fake, []string{c.verb, row.id})

				m = feed(t, m, answers[0])
				if m.containerTable.IsBusy(row.id) {
					t.Error("the row is still busy after the answer")
				}
				// OC-34 (DEVDESK-832): the success is said, at level Info, instead of left in silence.
				footerIsExactly(t, m, sharedcomponents.LevelInfo, successText(c.verb, row.name))
			})
		}
	})
}

// The modal froze the row and what it offered; the target is what the pick acts on.
func TestKFreezesTheRowAndTheOfferedActionsWhenTheModalOpens(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			if kOffers(row, shape.Name) == nil {
				continue
			}
			t.Run(row.name, func(t *testing.T) {
				installEngine(t, shape)

				m, _ := pressKey(t, kModel(t, row))

				if m.lifecycleTarget == nil {
					t.Fatal("K froze no target")
				}
				if got := m.lifecycleTarget.container; got.ID != row.id || got.Name != row.name || got.State != row.state {
					t.Errorf("frozen container = %+v, want %+v", got, row)
				}
				if got, want := labelsOf(m.lifecycleTarget.offered), modalOffers(m); !slices.Equal(got, want) {
					t.Errorf("frozen offers = %q, the modal shows %q: what is offered is what is frozen", got, want)
				}
			})
		}
	})
}

// ── DEVDESK-952: the container shown, not the row under the cursor ───────────

// A container sorting before `web` appears while the modal is open: the cursor, an index, now
// points at another row. The pick still acts on `web`, and on nothing else. The fake engine
// declares no exchange for any other ID, so touching another row fails the test.
func TestKActsOnTheContainerShownNotTheRowUnderTheCursor(t *testing.T) {
	for _, tc := range []struct{ label, verb string }{{"Stop", "stop"}, {"Restart", "restart"}} {
		t.Run(tc.label, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape, verbOK(tc.verb, webID))
				m := selectNamed(t, loadedModel(t), "web")
				m, _ = pressKey(t, m)
				if m.choiceModal == nil {
					t.Fatal("K on a running container opened no modal")
				}

				m = feed(t, m, ContainersListMsg{Containers: withAlpha()})
				if c := m.getSelectedContainer(); c == nil || c.ID == webID {
					t.Fatalf("setup: the cursor still points at web (%v), the list did not shift it", c)
				}
				m, cmd := pickInModal(t, m, tc.label)

				if !m.containerTable.IsBusy(webID) || m.containerTable.IsBusy(idAlpha) || m.containerTable.IsBusy(idAPI) {
					t.Errorf("busy labels = %q, want the row shown (web) and no other", m.containerTable.BusyLabels())
				}
				answers := actionMessages(cmd)
				if len(answers) != 1 || answers[0].ID != webID || answers[0].Name != "web" {
					t.Errorf("answers = %+v, want one about web (%s)", answers, webID)
				}
				wantJournal(t, fake, []string{tc.verb, webID})
			})
		})
	}
}

// ── The re-check at the pick: the list in memory, never a new engine call ────

// The container left the list while the modal was open (somebody removed it): Warn, no engine
// call, nothing busy.
func TestAContainerGoneBeforeThePickIsNotActedOn(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape) // declares no stop: asking for one fails the test
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = pressKey(t, m)
		if m.choiceModal == nil {
			t.Fatal("K opened no modal")
		}
		var rest []docker.Container
		for _, c := range containerFixtures() {
			if c.ID != webID {
				rest = append(rest, c)
			}
		}
		m = feed(t, m, ContainersListMsg{Containers: rest})

		m, cmd := pickInModal(t, m, "Stop")

		footerIsExactly(t, m, sharedcomponents.LevelWarning, fmt.Sprintf(msgNoLongerListed, "web"))
		if cmd == nil {
			t.Error("the refusal has no timer to clear it (Rule 128)")
		}
		if got := m.containerTable.BusyLabels(); len(got) != 0 {
			t.Errorf("busy = %q after a refused pick", got)
		}
		if m.choiceModal != nil || m.lifecycleTarget != nil {
			t.Error("the modal or its target survived a refused pick")
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("a refused pick asked the engine %q", calls)
		}
	})
}

// A container the list no longer holds in a state that allows the action: Warn naming the new
// state, no engine call (the engines answer 0 and do nothing to `start` of a running container
// and `stop` of an exited one: the criterion forbids the silent no-op). When the action is still
// valid for the new state ON THIS ENGINE, it runs on the ID that was shown.
func TestAStateThatChangedBeforeThePickIsNotActedOn(t *testing.T) {
	runsOn := func(engines ...string) func(string) bool {
		return func(eng string) bool { return slices.Contains(engines, eng) }
	}
	never := runsOn()
	cases := []struct {
		name     string
		row      string // a container of containerFixtures()
		id       string
		newState string
		label    string
		verb     string
		runs     func(engine string) bool
		onlyOn   string // the engine on which K offers this button at all ("" for both)
	}{
		{"running then exited, Stop", "web", webID, "exited", "Stop", "stop", never, ""},
		{"running then exited, Pause", "web", webID, "exited", "Pause", "pause", never, ""},
		{"running then dead, Restart", "web", webID, "dead", "Restart", "restart", never, ""},
		{"running then paused, Restart", "web", webID, "paused", "Restart", "restart", never, ""},
		{"running then paused, Pause", "web", webID, "paused", "Pause", "pause", never, ""},
		// Stop on a paused container: valid on Docker, refused by Podman (code 125), so offered
		// on Docker only; the re-check follows the engine, not the state alone.
		{"running then paused, Stop", "web", webID, "paused", "Stop", "stop", runsOn(engine.Docker), ""},
		{"exited then running, Start", "api", idAPI, "running", "Start", "start", never, ""},
		{"exited then created, Restart", "api", idAPI, "created", "Restart", "restart", never, ""},
		{"exited then restarting, Start", "api", idAPI, "restarting", "Start", "start", never, ""},
		{"exited then running, Restart", "api", idAPI, "running", "Restart", "restart", runsOn(engine.Docker, engine.Podman), ""},
		{"paused then running, Resume", "cache", "cccc111122223333", "running", "Resume", "unpause", never, ""},
		{"paused then exited, Stop", "cache", "cccc111122223333", "exited", "Stop", "stop", never, engine.Docker},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if tc.onlyOn != "" && tc.onlyOn != shape.Name {
					return // K does not offer this button on this engine: TestAPickNotOfferedRunsNothing covers it
				}
				var exchanges []fakecli.Exchange
				runs := tc.runs(shape.Name)
				if runs {
					exchanges = append(exchanges, verbOK(tc.verb, tc.id))
				}
				fake := installEngine(t, shape, exchanges...)
				m := selectNamed(t, loadedModel(t), tc.row)
				m, _ = pressKey(t, m)
				if !slices.Contains(modalOffers(m), tc.label) {
					t.Fatalf("setup: K on %s offers %q, not %s", tc.row, modalOffers(m), tc.label)
				}
				changed := containerFixtures()
				for i := range changed {
					if changed[i].ID == tc.id {
						changed[i].State = tc.newState
					}
				}
				m = feed(t, m, ContainersListMsg{Containers: changed})

				m, cmd := pickInModal(t, m, tc.label)

				if runs {
					answers := actionMessages(cmd)
					if len(answers) != 1 || answers[0].Action != tc.verb || answers[0].ID != tc.id {
						t.Errorf("answers = %+v, want one %s on %s: still valid for %q on %s", answers, tc.verb, tc.id, tc.newState, shape.Name)
					}
					wantJournal(t, fake, []string{tc.verb, tc.id})
					return
				}
				footerIsExactly(t, m, sharedcomponents.LevelWarning, fmt.Sprintf(msgStateChanged, tc.row, tc.newState))
				if cmd == nil {
					t.Error("the refusal has no timer to clear it (Rule 128)")
				}
				if got := m.containerTable.BusyLabels(); len(got) != 0 {
					t.Errorf("busy = %q after a refused pick", got)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("a refused pick asked the engine %q", calls)
				}
			})
		}
	})
}

// ── Cancelling, and picks nobody offered ─────────────────────────────────────

// esc and a ChoiceModalCancelledMsg both forget the target, close the modal and run nothing.
func TestCancellingKForgetsTheTarget(t *testing.T) {
	for name, cancel := range map[string]func(*testing.T, Model) Model{
		"esc": func(t *testing.T, m Model) Model {
			m, cmd := step(t, m, testutil.Key("esc"))
			return settle(t, m, cmd)
		},
		"cancelled message": func(t *testing.T, m Model) Model {
			return feed(t, m, sharedcomponents.ChoiceModalCancelledMsg{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape)
				m, _ := pressKey(t, kModel(t, kRowNamed(t, "run1")))
				if m.lifecycleTarget == nil {
					t.Fatal("setup: K froze no target")
				}

				m = cancel(t, m)

				if m.choiceModal != nil || m.lifecycleTarget != nil {
					t.Errorf("modal = %v, target = %v after cancelling, want both gone", m.choiceModal != nil, m.lifecycleTarget != nil)
				}
				if m.InEditMode() {
					t.Error("the view still holds the keyboard")
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("cancelling asked the engine %q", calls)
				}
			})
		})
	}
}

// A pick of something the modal did not offer runs nothing, closes the modal and forgets the
// target: for each state, every label of the five that is not offered there, on both engines
// (a paused container on Podman has no Stop), plus the label of `D`. The five say why in the
// log; none starts a command.
func TestAPickNotOfferedRunsNothing(t *testing.T) {
	// "Kill (SIGKILL)" is offered on a running row only (OC-30) and is skipped there; on every
	// other row, picking it runs nothing and opens no second confirmation. The bare "Kill" is
	// not a label of any modal.
	all := []string{"Stop", "Restart", "Pause", "Start", "Resume", "Stop and delete", "Kill", "Kill (SIGKILL)", ""}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			offered := kOffers(row, shape.Name)
			if offered == nil {
				continue
			}
			for _, label := range all {
				if slices.Contains(offered, label) {
					continue
				}
				t.Run(row.name+"/"+label, func(t *testing.T) {
					fake := installEngine(t, shape)
					logged := engineDownLog(t)
					m, _ := pressKey(t, kModel(t, row))
					if m.choiceModal == nil {
						t.Fatal("setup: K opened no modal")
					}

					m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Label: label})

					if cmd != nil {
						t.Errorf("picking %q, which %s does not offer, returned a command", label, row.state)
					}
					if m.choiceModal != nil || m.lifecycleTarget != nil {
						t.Error("the modal or its target survived the pick")
					}
					if got := m.containerTable.BusyLabels(); len(got) != 0 {
						t.Errorf("busy = %q after a pick nobody offered", got)
					}
					if calls := engineJournal(fake); len(calls) != 0 {
						t.Errorf("a pick nobody offered asked the engine %q", calls)
					}
					if slices.Contains(all[:5], label) {
						if got := logged.String(); !strings.Contains(got, "[containers] K") || !strings.Contains(got, strconv.Quote(label)) {
							t.Errorf("the log = %q, want it to say K got %s, which was not offered", got, strconv.Quote(label))
						}
					}
				})
			}
		}
	})
}

// A pick that arrives when no modal of K is open (a late message) acts on nothing.
func TestAPickWithNoModalOpenRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := selectNamed(t, loadedModel(t), "web")

		m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Label: "Stop"})

		if cmd != nil {
			t.Error("a late pick returned a command for the row under the cursor")
		}
		if got := m.containerTable.BusyLabels(); len(got) != 0 {
			t.Errorf("busy = %q after a late pick", got)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("a late pick asked the engine %q", calls)
		}
	})
}

// The name of the row, in its busy words, goes through Printable: it is engine text.
func TestTheBusyLabelOfKUsesThePrintableName(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		hostile := kRow{"web\x1b[31m", "c100000000000000", "running"}
		installEngine(t, shape, verbOK("stop", hostile.id))
		m := selectNamed(t, activityModel(t, 160, append(kFixtures(), dockerContainer(hostile))...), hostile.name)
		m, _ = pressKey(t, m)

		m, _ = pickInModal(t, m, "Stop")

		labels := m.containerTable.BusyLabels()
		if len(labels) != 1 || strings.Contains(labels[0], "\x1b") || !strings.HasPrefix(labels[0], "Stopping web") {
			t.Errorf("busy labels = %q, want one `Stopping web...` with no terminal sequence", labels)
		}
	})
}

// ── Criterion 5, results: a failed start, a warned stop, an engine down ──────

// A start the engine refuses says `Action failed — check logs` at level Error, lifts the busy
// marker, and shows none of the engine's words: a name, a URL, a credential in its stderr stay in
// the log (OC-24 criterion 6). The canary rides in that stderr.
func TestAStartThatFailsSaysActionFailedAndShowsNoEngineText(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		exit := 1
		if shape.Name == engine.Podman {
			exit = 125 // measured: every Podman refusal exits 125
		}
		stderr := "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@" + canary.Value + ".example\n"
		row := kRowNamed(t, "ex000")
		fake := installEngine(t, shape, fakecli.Exchange{
			Args: []string{"start", row.id}, Reply: fakecli.Reply{Stderr: stderr, Exit: exit},
		})
		m, _ := pressKey(t, kModel(t, row))

		m, cmd := pickInModal(t, m, "Start")
		m = settle(t, m, cmd)

		footerIsExactly(t, m, sharedcomponents.LevelError, "Action failed — check logs")
		if m.containerTable.IsBusy(row.id) {
			t.Error("the row is still busy after the failure")
		}
		wantJournal(t, fake, []string{"start", row.id})
		canary.AssertAbsent(t,
			canary.Text("footer message", func() string { return m.footer.Text() }),
			canary.Text("rendered footer", func() string { return footerText(m, 160) }),
			canary.Text("status line", func() string { return m.status().Text }),
		)
	})
}

// Podman writes a warning on stderr when it had to resort to SIGKILL and exits 0 (measured
// 2026-11-28): stderr is not a failure signal. The row is released, the footer says nothing.
func TestAStopThatWarnsOnStderrButExitsZeroIsASuccess(t *testing.T) {
	const warning = `time="2026-11-28T10:00:00Z" level=warning msg="StopSignal SIGTERM failed to stop container ddc-x-c1 in 10 seconds, resorting to SIGKILL"` + "\n"
	for _, label := range []struct{ button, verb string }{{"Stop", "stop"}, {"Restart", "restart"}} {
		t.Run(label.button, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				row := kRowNamed(t, "run1")
				fake := installEngine(t, shape, fakecli.Exchange{
					Args: []string{label.verb, row.id}, Reply: fakecli.Reply{Stderr: warning + row.id + "\n"},
				})
				m, _ := pressKey(t, kModel(t, row))

				m, cmd := pickInModal(t, m, label.button)
				m = settle(t, m, cmd)

				// OC-34 (DEVDESK-832): exit 0 is a success whatever stderr said, and it is said at Info.
				footerIsExactly(t, m, sharedcomponents.LevelInfo, successText(label.verb, row.name))
				if m.containerTable.IsBusy(row.id) {
					t.Error("the row is still busy after the answer")
				}
				wantJournal(t, fake, []string{label.verb, row.id})
			})
		})
	}
}

// A start on an engine that cannot be asked at all says the engine's state, like a list does
// (OC-24). The mutators still return the engine's own error, so the typed error is built here, as
// engine_down_test.go does for stop.
func TestAStartOnAnUnavailableEngineSaysTheSentence(t *testing.T) {
	useEngine(t, engine.Docker)
	err := &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker, Label: "docker start"}
	row := kRowNamed(t, "ex000")
	m := kModel(t, row)
	m = feed(t, m, ContainerActionMsg{Action: "start", ID: row.id, Name: row.name, Err: err})

	assertEngineDownSentence(t, m, sentenceDockerUnreach)
	if m.footer.Text() == "Action failed — check logs" {
		t.Error(`the footer still says "Action failed — check logs"`)
	}
}
