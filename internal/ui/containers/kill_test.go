package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-30 (DEVDESK-828), `Kill (SIGKILL)` with a second confirmation.
//
//	1. a `running` container: the modal of `K` also offers `Kill (SIGKILL)`, after Pause;
//	2. picking it opens a second modal (default No) that says the process gets no time to stop;
//	3. `Yes`: the argv is `kill <ID>`, the ID of the row the first modal showed;
//	4. `esc` on either modal: nothing runs;
//	5. a container that is not running: `Kill` is not offered.
//
// Decisions the tests hold (the coder keeps them or asks):
//
//   - the button reads exactly `Kill (SIGKILL)` and sits between `Pause` and `Cancel`;
//   - the second modal is a ConfirmModal (default No). Its title and message are PROPOSED
//     wording, read from the named constants killConfirmTitle and killConfirmMessageFmt (the
//     name goes through Printable), compared for equality, never with Contains;
//   - the target is frozen when the FIRST modal opens (lifecycleTarget); picking `Kill` freezes
//     nothing new, and `Yes` reads that container again in the list in memory (gone, or no longer
//     `running`: Warn, no engine call, like runLifecycleChoice);
//   - `enter` alone on either modal runs nothing, and neither does Space or a letter: the only
//     way to Yes is to move to it (left) and press enter. The header of the second modal does not
//     advertise `y/n`, since `y` does not answer;
//   - a failed kill is not classified (the mutators return no typed error): `Action failed —
//     check logs`, none of the engine's words;
//   - the kill of a PAUSED container is not measured (docs/measurements/2026-11-28-container-lifecycle.md):
//     `Kill` is offered on `running` only;
//   - the busy text is `Killing <name>` (name through Printable); the answer is a
//     ContainerActionMsg{Action: "kill"}, which the router already delivers off screen.
//
// The engine is the test binary answering as docker or podman (fakecli, strict: an argv no
// exchange declares fails the test), on both engines (forEachEngine). No t.Parallel.

const killLabel = "Kill (SIGKILL)"

// openKillConfirmation presses K on the row of m, picks `Kill (SIGKILL)` the way a user does and
// returns the model with the second confirmation open, and the command the pick returned.
func openKillConfirmation(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m, _ = pressKey(t, m)
	m, cmd := pickInModal(t, m, killLabel)
	if m.confirmModal == nil {
		t.Fatalf("picking %q opened no confirmation; footer = %q", killLabel, m.footer.Text())
	}
	return m, cmd
}

// answerKillYes moves to Yes (left) and presses enter, then hands the answer to Update.
func answerKillYes(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	if m.confirmModal == nil {
		t.Fatalf("no confirmation is open to answer Yes to; footer = %q", m.footer.Text())
	}
	m = feed(t, m, testutil.Key("left"))
	m, cmd := step(t, m, testutil.Key("enter"))
	if _, ok := testutil.MsgOf[sharedcomponents.ConfirmModalYesMsg](cmd); !ok {
		t.Fatalf("left then enter produced %T, want ConfirmModalYesMsg", testutil.Msg(cmd))
	}
	return step(t, m, sharedcomponents.ConfirmModalYesMsg{})
}

// killAnswers are the ContainerActionMsg a command produced.
func killAnswers(t *testing.T, cmd tea.Cmd, id, name string) []ContainerActionMsg {
	t.Helper()
	answers := actionMessages(cmd)
	if len(answers) != 1 {
		t.Fatalf("the command produced %d ContainerActionMsg, want exactly one", len(answers))
	}
	if a := answers[0]; a.Action != "kill" || a.ID != id || a.Name != name {
		t.Errorf("answer = %+v, want {Action: \"kill\", ID: %q, Name: %q}", a, id, name)
	}
	return answers
}

// ── Criterion 1 and 5: where Kill is offered ─────────────────────────────────

// The matrix: `Kill (SIGKILL)` is the last action of a running container, on both engines, and
// of no other state, known or not.
func TestKillIsTheLastActionOfARunningContainerAndOfNoOtherState(t *testing.T) {
	states := []string{"exited", "stopped", "created", "paused", "dead", "restarting", "removing",
		"initialized", "configured", "unknown", "", "Running", "running ", "we\x1b[31mird"}
	for _, eng := range engine.Names() {
		actions, _ := lifecycleActions("running", eng)
		if len(actions) == 0 || actions[len(actions)-1] != actionKill {
			t.Errorf("lifecycleActions(running, %q) = %q, want Kill (SIGKILL) as the last one, after Pause", eng, labelsOf(actions))
		}
		if i := slices.Index(labelsOf(actions), "Pause"); i < 0 || i+1 >= len(actions) || labelsOf(actions)[i+1] != killLabel {
			t.Errorf("lifecycleActions(running, %q) = %q, want Kill (SIGKILL) right after Pause", eng, labelsOf(actions))
		}
		for _, state := range states {
			actions, _ := lifecycleActions(state, eng)
			if slices.Contains(labelsOf(actions), killLabel) {
				t.Errorf("lifecycleActions(%q, %q) offers Kill (SIGKILL): only a running container does", state, eng)
			}
		}
	}
}

// Criterion 1 on the view: the modal of a running container names the button exactly, between
// Pause and Cancel, and draws it. Opening it and reading it asks the engine nothing.
func TestKOnARunningContainerOffersKillBetweenPauseAndCancel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m, _ := pressKey(t, kModel(t, kRowNamed(t, "run1")))
		if m.choiceModal == nil {
			t.Fatalf("K on a running container opened no modal; footer = %q", m.footer.Text())
		}

		choices := m.choiceModal.Choices()
		if want := []string{"Stop", "Restart", "Pause", killLabel}; !slices.Equal(choices, want) {
			t.Errorf("K on a running container offers %q, want exactly %q", choices, want)
		}
		box := ansi.Strip(m.choiceModal.View())
		pause, kill, cancel := strings.Index(box, "Pause"), strings.Index(box, killLabel), strings.LastIndex(box, "Cancel")
		if pause < 0 || kill < pause || cancel < kill {
			t.Errorf("the modal does not draw Pause, then %q, then Cancel (at %d, %d, %d):\n%s", killLabel, pause, kill, cancel, box)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("opening the modal asked the engine %q", calls)
		}
	})
}

// Criterion 5: no other state offers Kill, on either engine, and a pick of it from any other
// modal opens no confirmation and runs nothing (the paused row included: its kill is not measured).
func TestKillIsNotOfferedOnAContainerThatIsNotRunning(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			if row.state == "running" {
				continue
			}
			t.Run(row.name, func(t *testing.T) {
				fake := installEngine(t, shape)
				m, _ := pressKey(t, kModel(t, row))
				if kOffers(row, shape.Name) != nil && m.choiceModal == nil {
					t.Fatalf("setup: K on a %s container opened no modal", row.state)
				}
				if slices.Contains(modalOffers(m), killLabel) {
					t.Errorf("K on a %s container offers %q", row.state, killLabel)
				}

				m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Label: killLabel})

				if m.confirmModal != nil {
					t.Errorf("a pick of %q on a %s container opened the kill confirmation", killLabel, row.state)
				}
				if cmd != nil {
					t.Errorf("a pick of %q on a %s container returned a command", killLabel, row.state)
				}
				if m.lifecycleTarget != nil || m.choiceModal != nil {
					t.Error("the modal or its target survived the pick")
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("the pick asked the engine %q", calls)
				}
			})
		}
	})
}

// A late `Kill (SIGKILL)` pick with no K modal open opens no confirmation either.
func TestAKillPickWithNoModalOpenOpensNoConfirmation(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := selectNamed(t, loadedModel(t), "web")

		m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Label: killLabel})

		if m.confirmModal != nil || cmd != nil {
			t.Errorf("a late pick opened a confirmation (%v) or returned a command (%v)", m.confirmModal != nil, cmd != nil)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("a late pick asked the engine %q", calls)
		}
	})
}

// ── Criterion 2: the second modal ────────────────────────────────────────────

// Picking Kill closes the first modal, opens a ConfirmModal about the container, asks the engine
// nothing and marks nothing busy; the container stays frozen from the opening of K.
func TestPickingKillOpensASecondConfirmationAndRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		row := kRowNamed(t, "run1")

		m, cmd := openKillConfirmation(t, kModel(t, row))

		if cmd != nil {
			t.Errorf("picking Kill returned a command (%T): nothing may run before the second answer", testutil.Msg(cmd))
		}
		if m.choiceModal != nil {
			t.Error("the first modal stayed open under the confirmation")
		}
		if m.lifecycleTarget == nil || m.lifecycleTarget.container.ID != row.id {
			t.Errorf("target = %+v, want the container the first modal showed (%s) still frozen", m.lifecycleTarget, row.id)
		}
		if got := m.containerTable.BusyLabels(); len(got) != 0 {
			t.Errorf("busy labels = %q while the second confirmation is open, want none", got)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("opening the confirmation asked the engine %q", calls)
		}
		if !m.InEditMode() {
			t.Error("InEditMode() is false while the confirmation holds the keyboard")
		}
	})
}

// The confirmation says what the criterion asks, in the words of the constants: the title, the
// message with the name through Printable, and the two buttons, No being the default. Drawn by
// the view, not only built.
func TestTheKillConfirmationSaysTheProcessGetsNoTimeToStop(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		row := kRowNamed(t, "run1")

		m, _ := openKillConfirmation(t, kModel(t, row))

		box := ansi.Strip(m.confirmModal.View())
		if !strings.Contains(box, killConfirmTitle) {
			t.Errorf("the confirmation does not show its title %q:\n%s", killConfirmTitle, box)
		}
		if want := fmt.Sprintf(killConfirmMessageFmt, sharedcomponents.Printable(row.name)); !strings.Contains(box, want) {
			t.Errorf("the confirmation does not show its message %q:\n%s", want, box)
		}
		if yes, no := strings.LastIndex(box, "Yes"), strings.LastIndex(box, "No"); yes < 0 || no < yes {
			t.Errorf("the confirmation does not draw Yes then No:\n%s", box)
		}
		if !strings.Contains(ansi.Strip(m.Render()), killConfirmTitle) {
			t.Error("the view does not render the confirmation (a modal that renders nothing kills the view)")
		}
		keys := m.GetShortcuts()
		if !hasShortcut(keys, "esc") {
			t.Error("the confirmation does not advertise the way out")
		}
		if testutil.HasShortcut(keys, keymap.Kill) {
			t.Error("the confirmation still lists K")
		}
		if testutil.HasShortcut(keys, "y/n") {
			t.Error("the header advertises y/n, but y does not answer Yes to a kill")
		}
	})
}

// The name is engine text: a terminal sequence in it never reaches the screen, in the first modal
// or the second.
func TestTheKillConfirmationNamesThePrintableName(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		hostile := kRow{"web\x1b[31m", "c100000000000000", "running"}
		m := selectNamed(t, activityModel(t, 160, append(kFixtures(), dockerContainer(hostile))...), hostile.name)

		m, _ = openKillConfirmation(t, m)

		view := m.confirmModal.View()
		if strings.Contains(view, "web\x1b[31m") {
			t.Errorf("the confirmation draws the raw terminal sequence of the name:\n%q", view)
		}
		if want := fmt.Sprintf(killConfirmMessageFmt, sharedcomponents.Printable(hostile.name)); !strings.Contains(ansi.Strip(view), want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, ansi.Strip(view))
		}
	})
}

// No is the default: enter alone cancels, and nothing runs. Only a move to Yes then enter, or a
// ConfirmModalYesMsg, kills. Space and the letters (y and Y included) do not answer.
func TestEnterAloneOnTheKillConfirmationDoesNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m, _ := openKillConfirmation(t, kModel(t, kRowNamed(t, "run1")))

		m, cmd := step(t, m, testutil.Key("enter"))
		if _, ok := testutil.MsgOf[sharedcomponents.ConfirmModalNoMsg](cmd); !ok {
			t.Fatalf("enter on the default produced %T, want ConfirmModalNoMsg", testutil.Msg(cmd))
		}
		m = settle(t, m, cmd)

		if m.confirmModal != nil || m.lifecycleTarget != nil || m.InEditMode() {
			t.Errorf("confirmation = %v, target = %v, editing = %v after enter on No, want all gone",
				m.confirmModal != nil, m.lifecycleTarget != nil, m.InEditMode())
		}
		if got := m.containerTable.BusyLabels(); len(got) != 0 {
			t.Errorf("a refused kill marked %q busy", got)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("enter on No asked the engine %q", calls)
		}
	})
}

func TestOnlyAMoveToYesThenEnterAnswersYesToTheKillConfirmation(t *testing.T) {
	for _, key := range []string{"y", "Y", "space", "k", "K", "s", "x"} {
		t.Run(key, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape)
				m, _ := openKillConfirmation(t, kModel(t, kRowNamed(t, "run1")))

				m, cmd := step(t, m, testutil.Key(key))
				m = settle(t, m, cmd)

				if m.confirmModal == nil {
					t.Errorf("%q closed the confirmation (cmd %T): only enter, esc, n and a move to Yes answer", key, testutil.Msg(cmd))
				}
				if _, yes := testutil.MsgOf[sharedcomponents.ConfirmModalYesMsg](cmd); yes {
					t.Errorf("%q answered Yes to the kill confirmation", key)
				}
				if got := m.containerTable.BusyLabels(); len(got) != 0 {
					t.Errorf("%q marked %q busy", key, got)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("%q asked the engine %q", key, calls)
				}
			})
		})
	}
}

// ── Criterion 3: Yes runs `kill <ID>` ────────────────────────────────────────

// Yes: one Cmd, the row busy with `Killing <name>`, nothing asked of the engine in Update
// (Rule 110), then exactly `kill <id>` in the journal, on both engines, and the answer releases
// the row and leaves the footer empty.
func TestYesOnTheKillConfirmationRunsKillOnTheShownID(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, name := range []string{"run1"} {
			t.Run(name, func(t *testing.T) {
				row := kRowNamed(t, name)
				fake := installEngine(t, shape, verbOK("kill", row.id))
				m, _ := openKillConfirmation(t, kModel(t, row))

				m, cmd := answerKillYes(t, m)

				if cmd == nil {
					t.Fatal("Yes returned no command")
				}
				if m.confirmModal != nil || m.choiceModal != nil || m.lifecycleTarget != nil {
					t.Error("a modal or the target survived the answer")
				}
				if got, want := m.containerTable.BusyLabels(), []string{"Killing " + row.name}; !slices.Equal(got, want) {
					t.Errorf("busy labels = %q, want exactly %q", got, want)
				}
				if got := footerText(m, 160); !strings.Contains(got, "Killing "+row.name) {
					t.Errorf("footer = %q, want it to name \"Killing %s\"", got, row.name)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Fatalf("Update asked the engine %q: only the command does (Rule 110)", calls)
				}

				answers := killAnswers(t, cmd, row.id, row.name)

				wantJournal(t, fake, []string{"kill", row.id})
				if answers[0].Err != nil {
					t.Errorf("answer error = %v, want nil", answers[0].Err)
				}
				m = feed(t, m, answers[0])
				if m.containerTable.IsBusy(row.id) {
					t.Error("the row is still busy after the answer")
				}
				if m.footer.IsSet() {
					t.Errorf("a successful kill left the footer message %q", m.footer.Text())
				}
			})
		}
	})
}

// The busy text goes through Printable: a name is engine text.
func TestTheBusyLabelOfAKillUsesThePrintableName(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		hostile := kRow{"web\x1b[31m", "c100000000000000", "running"}
		installEngine(t, shape, verbOK("kill", hostile.id))
		m := selectNamed(t, activityModel(t, 160, append(kFixtures(), dockerContainer(hostile))...), hostile.name)
		m, _ = openKillConfirmation(t, m)

		m, _ = answerKillYes(t, m)

		labels := m.containerTable.BusyLabels()
		if want := []string{"Killing " + sharedcomponents.Printable(hostile.name)}; !slices.Equal(labels, want) {
			t.Errorf("busy labels = %q, want exactly %q", labels, want)
		}
	})
}

// A K on the row that is being killed says it is busy and starts nothing, like every action.
func TestAKillIsNotStartedTwiceOnTheSameRow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := kRowNamed(t, "run1")
		fake := installEngine(t, shape, verbOK("kill", row.id))
		m, _ := openKillConfirmation(t, kModel(t, row))
		m, first := answerKillYes(t, m)

		m, again := pressKey(t, m)

		if m.choiceModal != nil || m.confirmModal != nil || m.lifecycleTarget != nil {
			t.Error("K opened a modal on a row that is being killed")
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, busyMessage)
		if again == nil {
			t.Error("the refusal has no timer")
		}
		_ = settle(t, m, first)
		wantJournal(t, fake, []string{"kill", row.id})
	})
}

// ── The target is the container the first modal showed ───────────────────────

// A container sorting before `web` appears while the FIRST modal is open: the cursor, an index,
// now points at another row. Picking Kill and answering Yes still kill `web`, and nothing else.
// The fake engine declares no exchange for any other ID.
func TestKillActsOnTheContainerShownWhenTheListShiftsBeforeThePick(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, verbOK("kill", webID))
		m, _ := pressKey(t, selectNamed(t, loadedModel(t), "web"))
		if m.choiceModal == nil {
			t.Fatal("K on a running container opened no modal")
		}
		m = feed(t, m, ContainersListMsg{Containers: withAlpha()})
		if c := m.getSelectedContainer(); c == nil || c.ID == webID {
			t.Fatalf("setup: the cursor still points at web (%v), the list did not shift it", c)
		}

		m, _ = pickInModal(t, m, killLabel)
		m, cmd := answerKillYes(t, m)

		if !m.containerTable.IsBusy(webID) || m.containerTable.IsBusy(idAlpha) || m.containerTable.IsBusy(idAPI) {
			t.Errorf("busy labels = %q, want the row shown (web) and no other", m.containerTable.BusyLabels())
		}
		killAnswers(t, cmd, webID, "web")
		wantJournal(t, fake, []string{"kill", webID})
	})
}

// The same, with the shift between the pick and the answer: the second modal does not read the
// row under the cursor again.
func TestKillActsOnTheContainerShownWhenTheListShiftsBeforeTheAnswer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, verbOK("kill", webID))
		m, _ := openKillConfirmation(t, selectNamed(t, loadedModel(t), "web"))
		m = feed(t, m, ContainersListMsg{Containers: withAlpha()})
		if c := m.getSelectedContainer(); c == nil || c.ID == webID {
			t.Fatalf("setup: the cursor still points at web (%v), the list did not shift it", c)
		}

		m, cmd := answerKillYes(t, m)

		if !m.containerTable.IsBusy(webID) || m.containerTable.IsBusy(idAlpha) || m.containerTable.IsBusy(idAPI) {
			t.Errorf("busy labels = %q, want the row shown (web) and no other", m.containerTable.BusyLabels())
		}
		killAnswers(t, cmd, webID, "web")
		wantJournal(t, fake, []string{"kill", webID})
	})
}

// ── The re-check at Yes: the list in memory, never a new engine call ─────────

// The container is no longer running when Yes arrives, or is no longer listed: Warn, no engine
// call, nothing busy, and the confirmation and the target are gone. A container still running
// (the list was refreshed in the meantime) is killed, by the ID that was shown.
func TestAKillIsReadAgainAtYes(t *testing.T) {
	cases := []struct {
		name     string
		newState string // "" means unchanged, "gone" means no longer listed
	}{
		{"still running", ""},
		{"exited meanwhile", "exited"},
		{"paused meanwhile", "paused"},
		{"restarting meanwhile", "restarting"},
		{"dead meanwhile", "dead"},
		{"created meanwhile", "created"},
		{"removing meanwhile", "removing"},
		{"an unknown state meanwhile", "we\x1b[31mird"},
		{"gone meanwhile", "gone"},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var exchanges []fakecli.Exchange
				runs := tc.newState == ""
				if runs {
					exchanges = append(exchanges, verbOK("kill", webID))
				}
				fake := installEngine(t, shape, exchanges...)
				m, _ := openKillConfirmation(t, selectNamed(t, loadedModel(t), "web"))

				var list []docker.Container
				for _, c := range containerFixtures() {
					switch {
					case c.ID != webID:
					case tc.newState == "gone":
						continue
					case tc.newState != "":
						c.State = tc.newState
					}
					list = append(list, c)
				}
				m = feed(t, m, ContainersListMsg{Containers: list})

				m, cmd := answerKillYes(t, m)

				if m.confirmModal != nil || m.lifecycleTarget != nil {
					t.Error("the confirmation or its target survived the answer")
				}
				if runs {
					killAnswers(t, cmd, webID, "web")
					wantJournal(t, fake, []string{"kill", webID})
					return
				}
				want := fmt.Sprintf(msgStateChanged, "web", sharedcomponents.Printable(tc.newState))
				if tc.newState == "gone" {
					want = fmt.Sprintf(msgNoLongerListed, "web")
				}
				footerIsExactly(t, m, sharedcomponents.LevelWarning, want)
				if cmd == nil {
					t.Error("the refusal has no timer to clear it (Rule 128)")
				}
				if got := m.containerTable.BusyLabels(); len(got) != 0 {
					t.Errorf("busy = %q after a refused kill", got)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("a refused kill asked the engine %q", calls)
				}
			})
		}
	})
}

// ── Criterion 4: esc on either modal runs nothing ────────────────────────────

// esc, n and a cancel message on the FIRST modal, and the same keys on the SECOND: the
// modal closes, the target is forgotten, nothing is marked busy and the engine is never asked.
// A Yes that arrives late (a message already in flight) acts on nothing.
func TestEscOnEitherModalOfAKillRunsNothing(t *testing.T) {
	first := map[string]func(*testing.T, Model) Model{
		"esc on the first modal": func(t *testing.T, m Model) Model {
			m, cmd := step(t, m, testutil.Key("esc"))
			return settle(t, m, cmd)
		},
		"cancelled message on the first modal": func(t *testing.T, m Model) Model {
			return feed(t, m, sharedcomponents.ChoiceModalCancelledMsg{})
		},
	}
	second := map[string]func(*testing.T, Model) Model{
		"esc on the second modal": func(t *testing.T, m Model) Model {
			m, cmd := step(t, m, testutil.Key("esc"))
			return settle(t, m, cmd)
		},
		"n on the second modal": func(t *testing.T, m Model) Model {
			m, cmd := step(t, m, testutil.Key("n"))
			return settle(t, m, cmd)
		},
		"No message on the second modal": func(t *testing.T, m Model) Model {
			return feed(t, m, sharedcomponents.ConfirmModalNoMsg{})
		},
	}
	check := func(t *testing.T, shape engine.Shape, open func(*testing.T, Model) Model, cancel func(*testing.T, Model) Model) {
		fake := installEngine(t, shape)
		m := open(t, kModel(t, kRowNamed(t, "run1")))

		m = cancel(t, m)

		if m.choiceModal != nil || m.confirmModal != nil || m.lifecycleTarget != nil {
			t.Errorf("first = %v, second = %v, target = %v after cancelling, want all gone",
				m.choiceModal != nil, m.confirmModal != nil, m.lifecycleTarget != nil)
		}
		if m.InEditMode() {
			t.Error("the view still holds the keyboard")
		}
		if got := m.containerTable.BusyLabels(); len(got) != 0 {
			t.Errorf("a cancelled kill marked %q busy", got)
		}
		// A Yes already in flight finds no target.
		m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
		if cmd != nil {
			t.Errorf("a late Yes returned a command (%T)", testutil.Msg(cmd))
		}
		if got := m.containerTable.BusyLabels(); len(got) != 0 {
			t.Errorf("a late Yes marked %q busy", got)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("cancelling asked the engine %q", calls)
		}
	}
	openFirst := func(t *testing.T, m Model) Model {
		m, _ = pressKey(t, m)
		if m.choiceModal == nil {
			t.Fatal("setup: K opened no modal")
		}
		return m
	}
	openSecond := func(t *testing.T, m Model) Model {
		m, _ = openKillConfirmation(t, m)
		return m
	}
	for name, cancel := range first {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) { check(t, shape, openFirst, cancel) })
		})
	}
	for name, cancel := range second {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) { check(t, shape, openSecond, cancel) })
		})
	}
}

// After esc on the second modal, K works again from scratch: it freezes the row it is pressed on.
func TestKWorksAgainAfterACancelledKill(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := kRowNamed(t, "run1")
		fake := installEngine(t, shape, verbOK("kill", row.id))
		m, _ := openKillConfirmation(t, kModel(t, row))
		m, cmd := step(t, m, testutil.Key("esc"))
		m = settle(t, m, cmd)

		m, _ = openKillConfirmation(t, m)
		_, cmd = answerKillYes(t, m)

		killAnswers(t, cmd, row.id, row.name)
		wantJournal(t, fake, []string{"kill", row.id})
	})
}

// ── The result of a kill ─────────────────────────────────────────────────────

// A kill the engine refuses (the container stopped by itself a moment earlier, a runtime error, a
// daemon that went away) says `Action failed — check logs` at level Error, lifts the busy marker
// and shows none of the engine's words: not even the ones that would classify a list failure as
// "engine unreachable" (the mutators return no typed error). The canary rides in stderr.
func TestAKillThatFailsSaysActionFailedAndShowsNoEngineText(t *testing.T) {
	stderrs := map[string]string{
		"a plain refusal": "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@" + canary.Value + ".example\n",
		"a daemon that went away": "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running? " +
			canary.Value + "\n",
		"a container that is not running": "Error response from daemon: cannot kill container: " + canary.Value + ": container is not running\n",
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		exit := 1
		if shape.Name == engine.Podman {
			exit = 125 // measured: every Podman refusal exits 125
		}
		for name, stderr := range stderrs {
			t.Run(name, func(t *testing.T) {
				row := kRowNamed(t, "run1")
				fake := installEngine(t, shape, fakecli.Exchange{
					Args: []string{"kill", row.id}, Reply: fakecli.Reply{Stderr: stderr, Exit: exit},
				})
				m, _ := openKillConfirmation(t, kModel(t, row))

				m, cmd := answerKillYes(t, m)
				m = settle(t, m, cmd)

				footerIsExactly(t, m, sharedcomponents.LevelError, "Action failed — check logs")
				if m.containerTable.IsBusy(row.id) {
					t.Error("the row is still busy after the failure")
				}
				wantJournal(t, fake, []string{"kill", row.id})
				canary.AssertAbsent(t,
					canary.Text("footer message", func() string { return m.footer.Text() }),
					canary.Text("rendered footer", func() string { return footerText(m, 160) }),
					canary.Text("status line", func() string { return m.status().Text }),
				)
			})
		}
	})
}

// ── Rule 114: the help says what K offers ────────────────────────────────────

// The help of K lists Kill among the actions of a running container, by its label, and says the
// kill asks twice; the "Running Actions" section counts it among the background actions.
func TestTheHelpOfKNamesKillAndItsSecondConfirmation(t *testing.T) {
	m := loadedModel(t)
	var help string
	for _, kb := range m.GetHelpContent().KeyBindings {
		if kb.Key == keymap.Kill {
			help = kb.Description
		}
	}
	if help == "" {
		t.Fatal("the help has no entry for K")
	}
	if !strings.Contains(help, killLabel) {
		t.Errorf("the help for K = %q, it does not name %q", help, killLabel)
	}
	if lower := strings.ToLower(help); !strings.Contains(lower, "confirm") {
		t.Errorf("the help for K = %q, it does not say that the kill asks for a second confirmation", help)
	}

	var running string
	for _, section := range m.GetHelpContent().Sections {
		if section.Title == "Running Actions" {
			running = section.Body
		}
	}
	if !strings.Contains(strings.ToLower(running), "kill") {
		t.Errorf("the Running Actions section does not list kill among the background actions:\n%s", running)
	}
}
