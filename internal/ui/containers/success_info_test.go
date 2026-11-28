package containers

import (
	"errors"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-34 (DEVDESK-832), WCAG 4.1.3: an action that worked ends with a message a screen reader
// can read, instead of a glyph that changes.
//
//	1. a successful Stop of `web` says, in the footer at level Info, exactly `Stopped 'web'`;
//	   likewise `Started`, `Restarted`, `Resumed` (the `unpause` action), `Paused`, `Killed`
//	   and `Deleted`;
//	2. a failure shows only the error of OC-24 or OC-25, never a success message;
//	3. the message arrives with the engine's answer, not when the action starts;
//	4. a name with control characters is drawn through components.Printable.
//
// What the code does today (and what these tests fail on): handleContainerAction ends a
// success with `m.footer.Clear()`, so every K action, Space (pause/resume) and a D of a stopped
// container finish in silence, and `Stop and delete` says `Removed 1 container`.
//
// Decisions of the orchestrator the tests hold:
//
//   - the messages are exactly `<Past> '<name>'` (successPast), level Info, set once, with ONE
//     expiry timer, when the engine answers (ContainerActionMsg, ContainerStopRemoveMsg), also
//     off screen (the router already delivers both, internal/app/*_routing_test.go);
//   - `D` of ONE container (the confirmation of a stopped one, `Stop and delete` of a running
//     one) says `Deleted '<name>'` instead of silence or `Removed 1 container`; the name is the
//     one FROZEN when the modal opened. `P` keeps the grammar of OC-27 (`Removed N containers`,
//     prune_bilan_test.go); a `D` that did not remove (refused, already gone, engine down) keeps
//     the messages of OC-22, 24, 25 and 27;
//   - the success message survives the list refresh that follows the action (the view asks for
//     it in the same batch, and handleContainersList clears the footer: without this the
//     message would live a few milliseconds) and leaves with its own timer;
//   - a Warn or an Error on screen wins over the success (Rule 128); an older Info does not;
//   - a name that is empty after Printable gives PROPOSED wording: `<Past> the container`
//     (genericSuccess), never `''`.
//
// The engine is the test binary answering as docker or podman (fakecli, strict), on both
// engines (forEachEngine). No test here calls t.Parallel (the seams are global).

// successPast is the message of every action that can end well, by ContainerActionMsg.Action
// (`unpause` is Resume), with the name quoted after it. It is also the guard of
// TestEveryKAndDActionHasASuccessMessage: an action of K or D with no row fails there.
var successPast = map[string]string{
	"stop":    "Stopped",
	"start":   "Started",
	"restart": "Restarted",
	"unpause": "Resumed",
	"pause":   "Paused",
	"kill":    "Killed",
	"remove":  "Deleted",
}

// successText is the footer line of an action that worked on name.
func successText(verb, name string) string { return successPast[verb] + " '" + name + "'" }

// genericSuccess is the PROPOSED line for a name that Printable leaves empty.
func genericSuccess(verb string) string { return successPast[verb] + " the container" }

// kSuccess is one button of K that works, with the line the answer must end with. Names are
// the K fixtures' (kRows).
type kSuccess struct {
	row, label, verb, want string
	onlyOn                 string
}

var kSuccesses = []kSuccess{
	{"run1", "Stop", "stop", "Stopped 'run1'", ""},
	{"run1", "Restart", "restart", "Restarted 'run1'", ""},
	{"run1", "Pause", "pause", "Paused 'run1'", ""},
	{"ex000", "Start", "start", "Started 'ex000'", ""},
	{"ex000", "Restart", "restart", "Restarted 'ex000'", ""},
	{"stp1", "Start", "start", "Started 'stp1'", ""},
	{"cre1", "Start", "start", "Started 'cre1'", ""},
	{"pau1", "Resume", "unpause", "Resumed 'pau1'", ""},
	{"pau1", "Stop", "stop", "Stopped 'pau1'", engine.Docker},
}

// ── Helpers ──────────────────────────────────────────────────────────────────

// footerTimers are the IDs of the footer expiries among msgs.
func footerTimers(msgs []tea.Msg) []uint64 {
	var ids []uint64
	for _, msg := range msgs {
		if c, ok := msg.(sharedcomponents.ClearFooterMsg); ok {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// answered runs the engine command cmd, hands its one answer (ContainerActionMsg or
// ContainerStopRemoveMsg) to Update and returns the model and what Update returned run to its
// end: the footer's expiry and the list refresh. The timer is short (installEngine).
func answered(t *testing.T, m Model, cmd tea.Cmd) (Model, []tea.Msg) {
	t.Helper()
	var answer tea.Msg
	for _, msg := range testutil.Msgs(cmd) {
		switch msg.(type) {
		case ContainerActionMsg, ContainerStopRemoveMsg:
			if answer != nil {
				t.Fatalf("the command produced two answers: %T and %T", answer, msg)
			}
			answer = msg
		}
	}
	if answer == nil {
		t.Fatal("the command produced no ContainerActionMsg and no ContainerStopRemoveMsg")
	}
	m, next := step(t, m, answer)
	return m, testutil.Msgs(next)
}

// wantSuccess fails unless the footer holds exactly text at level Info, set once: ONE expiry
// among what Update returned, and it is the one of this message.
func wantSuccess(t *testing.T, m Model, after []tea.Msg, text string) {
	t.Helper()
	footerIsExactly(t, m, sharedcomponents.LevelInfo, text)
	if ids := footerTimers(after); len(ids) != 1 || ids[0] != m.footer.ID() {
		t.Errorf("footer timers = %v, want exactly one, for the message %d (Rule 128: one call, one timer)", ids, m.footer.ID())
	}
}

// wantNoSuccess fails when the message the footer holds is any success line.
func wantNoSuccess(t *testing.T, where string, m Model) {
	t.Helper()
	for verb, past := range successPast {
		if strings.Contains(m.footer.Text(), past) {
			t.Errorf("%s: footer = %q holds the success word %q of %q", where, m.footer.Text(), past, verb)
		}
	}
}

// drawsOnlyText reports whether s holds no control, format or line-separator character.
func drawsOnlyText(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return false
		}
	}
	return true
}

// failing is what a verb the engine refuses and nobody classified looks like: a canary in the
// words and in a URL, exit 1 (125 on podman, which refuses every lifecycle verb that way).
func failing(shape engine.Shape) fakecli.Reply {
	exit := 1
	if shape.Name == engine.Podman {
		exit = 125
	}
	return fakecli.Reply{
		Stderr: "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@" + canary.Value + ".example\n",
		Exit:   exit,
	}
}

// fakeDocker pins docker and puts the fake engine on PATH (strict: only the listings answer),
// for the tests that hand Update a message themselves and then run what it returned: the list
// refresh the answer asks for would otherwise reach an engine (G1).
func fakeDocker(t *testing.T) {
	t.Helper()
	installEngine(t, runEngine(t, engine.Docker))
}

// pending is what the view shows between the pick and the engine's answer. It is a snapshot:
// the table's busy marks are shared by every copy of the model, so the model returned by the
// pick would read as "not busy" once the answer was handled.
type pending struct {
	footerSet  bool
	footerText string
	rendered   string
	busy       bool
}

// pickAndAnswer presses K on the row of m, picks label, then runs the engine command and
// hands the answer to Update. wait is what the view showed while the engine worked, after the
// model that heard the answer, and next what Update returned.
func pickAndAnswer(t *testing.T, m Model, label string) (wait pending, after Model, next []tea.Msg) {
	t.Helper()
	m, _ = pressKey(t, m)
	picked, cmd := pickInModal(t, m, label)
	wait = pending{
		footerSet:  picked.footer.IsSet(),
		footerText: picked.footer.Text(),
		rendered:   footerText(picked, 160),
		busy:       picked.containerTable.IsBusy(selectedID(t, picked)),
	}
	after, next = answered(t, picked, cmd)
	return wait, after, next
}

// selectedID is the ID of the container the pick acted on: the row under the cursor, which the
// K fixtures keep still.
func selectedID(t *testing.T, m Model) string {
	t.Helper()
	c := m.getSelectedContainer()
	if c == nil {
		t.Fatal("no row is selected")
	}
	return c.ID
}

// deleteFlow is one way to delete ONE container with D: the modal it opens, the exchanges that
// make it succeed on an engine, and the line the answer ends with.
type deleteFlow struct {
	name      string
	row       string
	succeed   func() []fakecli.Exchange
	fail      func(fakecli.Reply) []fakecli.Exchange
	failsWith string // the sentence of OC-27 for a refusal nobody explained
	start     func(*testing.T, Model) (Model, tea.Cmd)
	want      string
}

func deleteFlows() []deleteFlow {
	yes := func(t *testing.T, m Model) (Model, tea.Cmd) {
		t.Helper()
		if m.confirmModal == nil {
			t.Fatalf("D opened no confirmation; footer = %q", m.footer.Text())
		}
		return step(t, m, sharedcomponents.ConfirmModalYesMsg{})
	}
	stopAndDelete := func(t *testing.T, m Model) (Model, tea.Cmd) {
		t.Helper()
		if m.choiceModal == nil {
			t.Fatalf("D opened no choice modal; footer = %q", m.footer.Text())
		}
		return step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
	}
	return []deleteFlow{
		{
			name: "the confirmation of a stopped container", row: "api",
			succeed:   func() []fakecli.Exchange { return rmOK(idAPI) },
			fail:      func(r fakecli.Reply) []fakecli.Exchange { return []fakecli.Exchange{rmRefused(idAPI, r)} },
			failsWith: "1 container could not be removed (see logs)",
			start:     yes, want: "Deleted 'api'",
		},
		{
			name: "Stop and delete of a running container", row: "web",
			succeed: func() []fakecli.Exchange {
				return []fakecli.Exchange{stopOK(webID), {Args: []string{"rm", webID}}}
			},
			fail: func(r fakecli.Reply) []fakecli.Exchange {
				return []fakecli.Exchange{{Args: []string{"stop", webID}, Reply: r}}
			},
			failsWith: "1 container could not be removed (see logs)",
			start:     stopAndDelete, want: "Deleted 'web'",
		},
	}
}

// deleteStarted selects the flow's row and presses D, optionally lets the list shift the cursor
// under the open modal, then answers it. It returns the model between the answer to the modal
// and the engine's, and the engine command.
func deleteStarted(t *testing.T, f deleteFlow, shiftCursor bool) (Model, tea.Cmd) {
	t.Helper()
	m := selectNamed(t, loadedModel(t), f.row)
	m, _ = step(t, m, testutil.Key(keymap.Delete))
	if shiftCursor {
		m = feed(t, m, ContainersListMsg{Containers: withAlpha()})
		if c := m.getSelectedContainer(); c == nil || c.Name == f.row {
			t.Fatalf("setup: the cursor still points at %q, the list did not shift it", f.row)
		}
	}
	return f.start(t, m)
}

// ── Criteria 1 and 3: each action ends with its message, at the answer ───────

// Each button of K: nothing in the footer while the engine works (the row's dot and busy words
// say it), then, when it answers, exactly the line of the criterion at level Info, with one
// timer. The journal is the one verb on the shown ID.
func TestEachKActionEndsWithItsInfoMessage(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range kSuccesses {
			if c.onlyOn != "" && c.onlyOn != shape.Name {
				continue
			}
			t.Run(c.row+"/"+c.label, func(t *testing.T) {
				row := kRowNamed(t, c.row)
				fake := installEngine(t, shape, verbOK(c.verb, row.id))

				wait, after, next := pickAndAnswer(t, kModel(t, row), c.label)

				if wait.footerSet {
					t.Errorf("footer = %q before the engine answered, want no message yet (criterion 3)", wait.footerText)
				}
				if strings.Contains(wait.rendered, c.want) {
					t.Errorf("rendered footer = %q says %q before the engine answered", wait.rendered, c.want)
				}
				if !wait.busy {
					t.Error("the row is not busy while the engine works")
				}
				wantJournal(t, fake, []string{c.verb, row.id})
				wantSuccess(t, after, next, c.want)
				if after.containerTable.IsBusy(row.id) {
					t.Error("the row is still busy after the answer")
				}
			})
		}
	})
}

// Kill (SIGKILL) asks twice, then ends with `Killed '<name>'`, not before.
func TestKillEndsWithItsInfoMessage(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := kRowNamed(t, "run1")
		fake := installEngine(t, shape, verbOK("kill", row.id))
		m, _ := openKillConfirmation(t, kModel(t, row))

		before, cmd := answerKillYes(t, m)
		after, next := answered(t, before, cmd)

		if before.footer.IsSet() {
			t.Errorf("footer = %q before the engine answered, want no message yet (criterion 3)", before.footer.Text())
		}
		wantJournal(t, fake, []string{"kill", row.id})
		wantSuccess(t, after, next, "Killed 'run1'")
	})
}

// Space pauses a running container and resumes a paused one: the same messages as K's buttons.
func TestSpaceEndsPauseAndResumeWithTheirInfoMessage(t *testing.T) {
	cases := []struct{ row, verb, want string }{
		{"run1", "pause", "Paused 'run1'"},
		{"pau1", "unpause", "Resumed 'pau1'"},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range cases {
			t.Run(c.verb, func(t *testing.T) {
				row := kRowNamed(t, c.row)
				fake := installEngine(t, shape, verbOK(c.verb, row.id))

				before, cmd := step(t, kModel(t, row), testutil.Key(keymap.Space))
				after, next := answered(t, before, cmd)

				if before.footer.IsSet() {
					t.Errorf("footer = %q before the engine answered, want no message yet (criterion 3)", before.footer.Text())
				}
				wantJournal(t, fake, []string{c.verb, row.id})
				wantSuccess(t, after, next, c.want)
			})
		}
	})
}

// D of ONE container, both ways: the confirmation of a stopped one and `Stop and delete` of a
// running one say `Deleted '<name>'`, at the answer (not `Removed 1 container`, not silence),
// and name the container the modal showed, even when the list moved the cursor since.
func TestDeleteOfOneContainerEndsWithDeletedAndItsFrozenName(t *testing.T) {
	for _, f := range deleteFlows() {
		for _, shifted := range []bool{false, true} {
			name := f.name
			if shifted {
				name += ", the cursor moved while the modal was open"
			}
			t.Run(name, func(t *testing.T) {
				forEachEngine(t, func(t *testing.T, shape engine.Shape) {
					installEngine(t, shape, f.succeed()...)

					before, cmd := deleteStarted(t, f, shifted)
					after, next := answered(t, before, cmd)

					if before.footer.IsSet() {
						t.Errorf("footer = %q before the engine answered, want no message yet (criterion 3)", before.footer.Text())
					}
					wantSuccess(t, after, next, f.want)
				})
			})
		}
	}
}

// ── The message outlives the refresh, and leaves with its own timer ──────────

// The view asks for the list in the same batch as the action's answer, and a list that
// succeeds clears the footer: the line has to survive it, or it lives a few milliseconds and
// the criterion is met on paper only. Only its own expiry removes it.
func TestTheSuccessMessageSurvivesTheRefreshAndLeavesWithItsOwnTimer(t *testing.T) {
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	row := kRowNamed(t, "run1")
	for _, verb := range []string{"stop", "remove"} {
		t.Run(verb, func(t *testing.T) {
			m := feed(t, kModel(t, row), ContainerActionMsg{Action: verb, ID: row.id, Name: row.name})
			want := successText(verb, row.name)
			footerIsExactly(t, m, sharedcomponents.LevelInfo, want)

			m = feed(t, m, ContainersListMsg{Containers: kFixtures()})
			footerIsExactly(t, m, sharedcomponents.LevelInfo, want)

			m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID() + 1000})
			footerIsExactly(t, m, sharedcomponents.LevelInfo, want)

			m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})
			if m.footer.IsSet() {
				t.Errorf("footer = %q after its own expiry, want it gone", m.footer.Text())
			}
		})
	}
}

// ── Rule 128: who wins the one slot ──────────────────────────────────────────

// A Warn or an Error already on screen is not replaced by a success that arrives while the user
// has not read it: it wins, and the success sets no second timer for that slot.
func TestAWarnOrAnErrorOnScreenWinsOverASuccess(t *testing.T) {
	fakeDocker(t)
	row := kRowNamed(t, "run1")
	running := docker.RemovalReport{{Target: row.id, Status: docker.RemovalRefused, Reason: docker.ReasonRunning}}
	setup := map[string]struct {
		msg   tea.Msg
		level sharedcomponents.Level
		text  string
	}{
		"a warning": {ContainerPruneMsg{Report: running}, sharedcomponents.LevelWarning, "1 container could not be removed (running)"},
		"an error":  {ContainersListMsg{Err: errors.New("exploded")}, sharedcomponents.LevelError, "Failed to load containers — check logs"},
	}
	for name, s := range setup {
		t.Run(name, func(t *testing.T) {
			m := feed(t, kModel(t, row), s.msg)
			footerIsExactly(t, m, s.level, s.text)
			held := m.footer.ID()

			m, next := step(t, m, ContainerActionMsg{Action: "stop", ID: row.id, Name: row.name})

			footerIsExactly(t, m, s.level, s.text)
			if m.footer.ID() != held {
				t.Errorf("the success replaced the message: id %d, want %d", m.footer.ID(), held)
			}
			for _, id := range footerTimers(testutil.Msgs(next)) {
				if id != held {
					t.Errorf("the success armed a timer for %d, which is not on screen (%d)", id, held)
				}
			}
		})
	}
}

// ASSUMPTION (to confirm): an Info on screen, such as the bilan of a `P`, is replaced by the
// newer success; the user reads what just happened, not what happened before.
func TestASuccessReplacesAnOlderInfo(t *testing.T) {
	fakeDocker(t)
	row := kRowNamed(t, "run1")
	removed := docker.RemovalReport{{Target: "x", Status: docker.RemovalRemoved}}
	m := feed(t, kModel(t, row), ContainerPruneMsg{Report: removed})
	footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 1 container")

	m, next := step(t, m, ContainerActionMsg{Action: "stop", ID: row.id, Name: row.name})

	wantSuccess(t, m, testutil.Msgs(next), "Stopped 'run1'")
}

// ── Criterion 2: a failure shows only its error ──────────────────────────────

// A K action the engine refuses says the error of OC-24 and shows none of the engine's words;
// no success line appears before, at or after the answer. (Green today by design: it holds the
// criterion for the change that adds the success line.)
func TestAFailedKActionShowsOnlyItsError(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range kSuccesses {
			if c.onlyOn != "" && c.onlyOn != shape.Name {
				continue
			}
			t.Run(c.row+"/"+c.label, func(t *testing.T) {
				row := kRowNamed(t, c.row)
				installEngine(t, shape, fakecli.Exchange{Args: []string{c.verb, row.id}, Reply: failing(shape)})

				wait, after, next := pickAndAnswer(t, kModel(t, row), c.label)

				if wait.footerSet {
					t.Errorf("footer = %q before the answer, want no message", wait.footerText)
				}
				footerIsExactly(t, after, sharedcomponents.LevelError, "Action failed — check logs")
				if ids := footerTimers(next); len(ids) != 1 || ids[0] != after.footer.ID() {
					t.Errorf("footer timers = %v, want exactly one, for the error %d", ids, after.footer.ID())
				}
				canary.AssertAbsent(t,
					canary.Text("footer message", func() string { return after.footer.Text() }),
					canary.Text("rendered footer", func() string { return footerText(after, 160) }),
				)
			})
		}
	})
}

// The same for Kill (SIGKILL), whose answer is also a ContainerActionMsg.
func TestAFailedKillShowsOnlyItsError(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := kRowNamed(t, "run1")
		installEngine(t, shape, fakecli.Exchange{Args: []string{"kill", row.id}, Reply: failing(shape)})
		m, _ := openKillConfirmation(t, kModel(t, row))

		before, cmd := answerKillYes(t, m)
		after, _ := answered(t, before, cmd)

		wantNoSuccess(t, "before the answer", before)
		footerIsExactly(t, after, sharedcomponents.LevelError, "Action failed — check logs")
		canary.AssertAbsent(t, canary.Text("footer message", func() string { return after.footer.Text() }))
	})
}

// A D that removed nothing never says `Deleted`: the refusal nobody explained keeps the
// sentence of OC-27 at level Error, and the engine's words stay out of the footer.
func TestAFailedDeleteNeverSaysDeleted(t *testing.T) {
	for _, f := range deleteFlows() {
		t.Run(f.name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				installEngine(t, shape, f.fail(failing(shape))...)

				before, cmd := deleteStarted(t, f, false)
				after, _ := answered(t, before, cmd)

				wantNoSuccess(t, "after the answer", after)
				footerIsExactly(t, after, sharedcomponents.LevelError, f.failsWith)
				canary.AssertAbsent(t, canary.Text("footer message", func() string { return after.footer.Text() }))
			})
		})
	}
}

// A container that is already gone is information in the words of OC-27, not a deletion DevDesk
// did: `Stop and delete` whose stop finds nothing, and `D` whose `rm` finds nothing.
func TestADeleteOfAContainerAlreadyGoneNeverSaysDeleted(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Run("the confirmation", func(t *testing.T) {
			installEngine(t, shape, rmRefused(idAPI, goneReply(shape, idAPI)))
			f := deleteFlows()[0]

			before, cmd := deleteStarted(t, f, false)
			after, _ := answered(t, before, cmd)

			wantNoSuccess(t, "after the answer", after)
			footerIsExactly(t, after, sharedcomponents.LevelInfo, "1 container already gone")
		})
		t.Run("Stop and delete", func(t *testing.T) {
			installEngine(t, shape, fakecli.Exchange{Args: []string{"stop", webID}, Reply: goneReply(shape, webID)})
			f := deleteFlows()[1]

			before, cmd := deleteStarted(t, f, false)
			after, _ := answered(t, before, cmd)

			wantNoSuccess(t, "after the answer", after)
			footerIsExactly(t, after, sharedcomponents.LevelInfo, "1 container already gone")
		})
	})
}

// An engine that cannot be asked says its sentence of OC-24 (the view's derived state, no
// footer message) and no action of K says it worked. (Green today by design.)
func TestAnActionOnAnUnavailableEngineSaysNoSuccess(t *testing.T) {
	useEngine(t, engine.Docker)
	err := &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker, Label: "docker stop"}
	row := kRowNamed(t, "run1")
	for _, verb := range []string{"stop", "start", "restart", "unpause", "pause", "kill"} {
		t.Run(verb, func(t *testing.T) {
			m := feed(t, kModel(t, row), ContainerActionMsg{Action: verb, ID: row.id, Name: row.name, Err: err})

			assertEngineDownSentence(t, m, sentenceDockerUnreach)
			wantNoSuccess(t, "after the answer", m)
		})
	}
}

// ── Criterion 4: the name goes through Printable ─────────────────────────────

// A hostile name is drawn the way the rest of the view draws one: the terminal sequence is
// stripped, the other control, format and line-separator characters become `?`. The literals
// are what components.Printable gives; the footer text carries nothing it would draw.
func TestTheNameInASuccessMessageGoesThroughPrintable(t *testing.T) {
	hostile := []struct{ name, shown string }{
		{"web\x1b[31m", "web"},
		{"we\nb", "we?b"},
		{"a\u202eb", "a?b"},
		{"tab\there", "tab?here"},
		{"\x1b]0;title\x07web", sharedcomponents.Printable("\x1b]0;title\x07web")},
	}
	row := kRowNamed(t, "run1")
	for verb := range successPast {
		t.Run(verb, func(t *testing.T) {
			for _, h := range hostile {
				m := feed(t, kModel(t, row), ContainerActionMsg{Action: verb, ID: row.id, Name: h.name})

				footerIsExactly(t, m, sharedcomponents.LevelInfo, successText(verb, h.shown))
				if !drawsOnlyText(m.footer.Text()) {
					t.Errorf("name %q: footer = %q holds a character that is not text", h.name, m.footer.Text())
				}
			}
		})
	}
}

// A name that Printable leaves empty is not quoted as ”. PROPOSED wording: `<Past> the
// container`.
func TestAnEmptyNameGivesTheGenericSentence(t *testing.T) {
	row := kRowNamed(t, "run1")
	for verb := range successPast {
		t.Run(verb, func(t *testing.T) {
			for _, name := range []string{"", "\x1b[31m"} {
				m := feed(t, kModel(t, row), ContainerActionMsg{Action: verb, ID: row.id, Name: name})

				footerIsExactly(t, m, sharedcomponents.LevelInfo, genericSuccess(verb))
			}
		})
	}
}

// End to end, a container whose name carries a terminal sequence: Stop (K) and Stop and delete
// (D) end with the filtered name, never the raw one.
func TestAHostileContainerNameEndsWithItsPrintableName(t *testing.T) {
	hostile := kRow{"web\x1b[31m", "c100000000000000", "running"}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		model := func() Model {
			m := activityModel(t, 160, append(kFixtures(), dockerContainer(hostile))...)
			return selectNamed(t, m, hostile.name)
		}
		t.Run("Stop", func(t *testing.T) {
			installEngine(t, shape, verbOK("stop", hostile.id))
			m, _ := pressKey(t, model())
			before, cmd := pickInModal(t, m, "Stop")

			after, next := answered(t, before, cmd)

			wantSuccess(t, after, next, "Stopped 'web'")
		})
		t.Run("Stop and delete", func(t *testing.T) {
			installEngine(t, shape, stopOK(hostile.id), fakecli.Exchange{Args: []string{"rm", hostile.id}})
			m, _ := step(t, model(), testutil.Key(keymap.Delete))
			before, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})

			after, next := answered(t, before, cmd)

			wantSuccess(t, after, next, "Deleted 'web'")
		})
	})
}

// ── The guard: no action of K or D ends in silence ───────────────────────────

// Every verb a K button or a D can run has a row in successPast, and none of its rows is stale;
// each one, answered without error, leaves a message at level Info that names the container.
// A new action added to lifecycleWords fails here until it has its line.
func TestEveryKAndDActionHasASuccessMessage(t *testing.T) {
	verbs := map[string]bool{"remove": true}
	for a := range lifecycleWords {
		verbs[a.verb()] = true
	}
	for verb := range verbs {
		if _, ok := successPast[verb]; !ok {
			t.Errorf("the action %q has no success message: a success must never be silent (WCAG 4.1.3)", verb)
		}
	}
	for verb := range successPast {
		if !verbs[verb] {
			t.Errorf("successPast holds %q, which no action of K or D runs", verb)
		}
	}

	row := kRowNamed(t, "run1")
	for verb := range verbs {
		t.Run(verb, func(t *testing.T) {
			m := feed(t, kModel(t, row), ContainerActionMsg{Action: verb, ID: row.id, Name: row.name})

			if !m.footer.IsSet() {
				t.Fatalf("a successful %q left the footer empty", verb)
			}
			footerIsExactly(t, m, sharedcomponents.LevelInfo, successText(verb, row.name))
		})
	}
}

// `Stop and delete` answers with ContainerStopRemoveMsg, not ContainerActionMsg: it too ends
// with `Deleted '<name>'` when the one item was removed, wherever the user is.
func TestAStopAndDeleteAnswerSaysDeleted(t *testing.T) {
	fakeDocker(t)
	m := selectNamed(t, loadedModel(t), "web")
	report := docker.RemovalReport{{Target: webID, Status: docker.RemovalRemoved}}

	m, next := step(t, m, ContainerStopRemoveMsg{ID: webID, Name: "web", Report: report})

	wantSuccess(t, m, testutil.Msgs(next), "Deleted 'web'")
}
