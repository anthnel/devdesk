package containers

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823), criterion 1, on the containers view: `D` on a RUNNING container
// offers `Cancel` (the default) and `Stop and delete`; the second runs `stop <id>` then
// `rm <id>` on the same ID, never forced. Any other state keeps the confirmation that
// exists today. The target of `D` is frozen when the modal opens: a list that reloads
// between the keypress and the answer never moves the action onto another row.
//
// What the code does today (and what these tests fail on): `D` opens the same
// ConfirmModal for every state, `Yes` reads the selected row again at that moment
// (so a row that shifted is the one removed), a running container is simply refused by
// the engine. Expected:
//
//   - running: a ChoiceModal (focus on Cancel, so enter alone destroys nothing) with
//     the choices `Cancel` and `Stop and delete`; its title and text are PROPOSED (the
//     criteria fix only the two buttons) and nothing here reads them beyond the
//     container's name; paused, exited, created, dead: the ConfirmModal;
//   - `Stop and delete` starts ONE Cmd that blocks on docker.StopAndRemoveContainer(id)
//     with the FULL ID read when the modal opened; the row is busy until the answer
//     (ContainerStopRemoveMsg, routed by the router so it also ends off screen, see
//     internal/app/delete_routing_test.go); the answer is one footer bilan
//     (FooterMessage.Removal), in the grammar of OC-27: removed or already gone is Info
//     (`1 container already gone`; one container removed is `Deleted '<name>'` since OC-34,
//     DEVDESK-832, and `Removed N containers` is P's), a container that started
//     again is Warning `1 container could not be removed (running)`, anything the engine
//     does not explain is Error `1 container could not be removed (see logs)` and none of
//     its words;
//   - the target is whatever the modal showed, for the choice and for the confirmation.
//
// The engine is the test binary answering as docker or podman (fakecli, strict: an
// argv no exchange declares fails the test). The refusal of a container that started
// is the recorded fixture containers/rm-running of the four recorded configurations.
// No test here calls t.Parallel (the seams are global).

const idAlpha = "9999111122223333" // running, sorts before every other fixture

// stopOK is the exchange of a successful `stop <id>`.
func stopOK(id string) fakecli.Exchange { return fakecli.Exchange{Args: []string{"stop", id}} }

// withAlpha is containerFixtures() plus a container named "alpha", which sorts first:
// the row under the cursor shifts down by one.
func withAlpha() []docker.Container {
	return append(containerFixtures(), docker.Container{ID: idAlpha, Name: "alpha", Image: "busybox", State: "running"})
}

// ── Criterion 1: the modal ───────────────────────────────────────────────────

// A running container: D opens the choice modal, not the confirmation; it names the
// container, offers `Stop and delete` and `Cancel`; it is visible and declared (a modal
// that renders nothing kills the view, see TestEveryModalIsVisibleAndDeclared).
func TestDeleteOnARunningContainerOffersStopAndDelete(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := selectNamed(t, loadedModel(t), "web")

		m, cmd := step(t, m, testutil.Key(keymap.Delete))

		if m.choiceModal == nil {
			t.Fatal("D on a running container opened no choice modal")
		}
		if m.confirmModal != nil {
			t.Error("D on a running container opened the plain confirmation too")
		}
		if cmd != nil {
			t.Error("D asked the engine before the user chose")
		}
		out := m.Render()
		for _, want := range []string{"Stop and delete", "Cancel", "web"} {
			if !strings.Contains(out, want) {
				t.Errorf("the modal does not show %q:\n%s", want, out)
			}
		}
		if !m.InEditMode() {
			t.Error("InEditMode() is false while a modal holds the keyboard")
		}
		if !hasShortcut(m.GetShortcuts(), "esc") {
			t.Error("the modal does not advertise the way out")
		}
		if calls := destructiveCalls(fake); len(calls) != 0 {
			t.Errorf("opening the modal ran %q", calls)
		}
	})
}

// Cancel is the default: enter alone destroys nothing and stops nothing.
func TestEnterAloneOnTheStopAndDeleteModalDestroysNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.choiceModal == nil {
			t.Fatal("D on a running container opened no choice modal")
		}

		m, cmd := step(t, m, testutil.Key("enter"))
		m = settle(t, m, cmd)

		if m.choiceModal != nil {
			t.Error("the modal stayed open after enter on Cancel")
		}
		if calls := destructiveCalls(fake); len(calls) != 0 {
			t.Errorf("enter on the default ran %q, want nothing: Cancel is the default", calls)
		}
		if m.containerTable.IsBusy(webID) {
			t.Error("the row was marked busy by a cancelled modal")
		}
	})
}

// Esc cancels too, and the view is usable again.
func TestEscapeOnTheStopAndDeleteModalDestroysNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.choiceModal == nil {
			t.Fatal("D on a running container opened no choice modal")
		}

		m, cmd := step(t, m, testutil.Key("esc"))
		m = settle(t, m, cmd)

		if m.choiceModal != nil || m.InEditMode() {
			t.Error("the view still holds the keyboard after esc")
		}
		if calls := destructiveCalls(fake); len(calls) != 0 {
			t.Errorf("esc ran %q", calls)
		}
	})
}

// Every state but running keeps the confirmation of today: the engine itself refuses
// what is not removable, and `stop` has nothing to say to a container that is not running.
// A paused container is deliberately in this list (the plan's recommendation: the
// behavior of `stop` on a paused container is not probed on podman).
func TestDeleteOnAContainerThatIsNotRunningKeepsTheConfirmation(t *testing.T) {
	for name, state := range map[string]string{"api": "exited", "cache": "paused", "zombie": "dead"} {
		t.Run(state, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				installEngine(t, shape)
				m := selectNamed(t, loadedModel(t), name)
				if c := m.getSelectedContainer(); c == nil || c.State != state {
					t.Fatalf("setup: %q is not %s", name, state)
				}

				m, _ = step(t, m, testutil.Key(keymap.Delete))

				if m.confirmModal == nil {
					t.Errorf("D on a %s container opened no confirmation", state)
				}
				if m.choiceModal != nil {
					t.Errorf("D on a %s container offered Stop and delete", state)
				}
			})
		})
	}
}

// ── Criterion 1: stop, then remove, the same ID ──────────────────────────────

// `Stop and delete`: exactly `stop <id>` then `rm <id>`, in that order, on the ID of
// the row the modal showed, with no option; the row is busy until the answer, and the
// answer is the one-line bilan.
func TestStopAndDeleteStopsThenRemovesTheSameID(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, stopOK(webID), fakecli.Exchange{Args: []string{"rm", webID}})
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.choiceModal == nil {
			t.Fatal("D on a running container opened no choice modal")
		}

		m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
		if cmd == nil {
			t.Fatal("Stop and delete returned no command")
		}
		if m.choiceModal != nil {
			t.Error("the modal stayed open after the choice")
		}
		if !m.containerTable.IsBusy(webID) {
			t.Error("the row is not marked busy while the engine works: the user cannot tell")
		}
		if got := footerText(m, 160); !strings.Contains(got, "Stopping and deleting web") {
			t.Errorf("footer = %q, want it to name \"Stopping and deleting web\"", got)
		}
		if calls := destructiveCalls(fake); len(calls) != 0 {
			t.Fatalf("Update ran %q: the engine is asked in the Cmd, never in Update (Rule 110)", calls)
		}

		m = settle(t, m, cmd)

		calls := destructiveCalls(fake)
		if len(calls) != 2 || !slices.Equal(calls[0], []string{"stop", webID}) || !slices.Equal(calls[1], []string{"rm", webID}) {
			t.Errorf("destructive calls = %q, want exactly [stop %s] then [rm %s]: same ID, no option, no force", calls, webID, webID)
		}
		// OC-34 (DEVDESK-832): one container deleted is `Deleted '<name>'`; `Removed N containers` is P's.
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 'web'")
		if m.containerTable.IsBusy(webID) {
			t.Error("the row is still busy after the answer")
		}
	})
}

// A second D on the row that is being stopped and deleted does not start a second one.
func TestStopAndDeleteIsNotStartedTwiceOnTheSameRow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, stopOK(webID), fakecli.Exchange{Args: []string{"rm", webID}})
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		m, first := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})

		m, _ = step(t, m, testutil.Key(keymap.Delete))
		m, second := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
		m = settle(t, m, second)
		_ = settle(t, m, first)

		calls := destructiveCalls(fake)
		if len(calls) != 2 {
			t.Errorf("destructive calls = %q, want one stop and one rm: a second D on a busy row started another", calls)
		}
	})
}

// ── The target is frozen when the modal opens ────────────────────────────────

// The list reloads while the modal is open and a container sorting first appears: the
// cursor, an index, now points at another row. `Stop and delete` still stops and removes
// the container the modal named, and never the one under the cursor.
func TestTheTargetOfStopAndDeleteIsFrozenWhenTheModalOpens(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		// No exchange for any other ID: stopping or removing another row fails the test.
		fake := installEngine(t, shape, stopOK(webID), fakecli.Exchange{Args: []string{"rm", webID}})
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.choiceModal == nil {
			t.Fatal("D on a running container opened no choice modal")
		}

		m = feed(t, m, ContainersListMsg{Containers: withAlpha()})
		if c := m.getSelectedContainer(); c == nil || c.ID == webID {
			t.Fatalf("setup: the cursor still points at web (%v), the list did not shift it", c)
		}
		m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
		m = settle(t, m, cmd)

		calls := destructiveCalls(fake)
		if len(calls) != 2 || !slices.Equal(calls[0], []string{"stop", webID}) || !slices.Equal(calls[1], []string{"rm", webID}) {
			t.Errorf("destructive calls = %q, want the container the modal showed (%s), not the row under the cursor", calls, webID)
		}
		for _, argv := range calls {
			if slices.Contains(argv, idAlpha) || slices.Contains(argv, "cccc111122223333") {
				t.Errorf("another row was touched: %q", argv)
			}
		}
	})
}

// The same for the plain confirmation of a stopped container.
func TestTheTargetOfTheConfirmationIsFrozenWhenItOpens(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmOK(idAPI)...)
		m := selectNamed(t, loadedModel(t), "api")
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.confirmModal == nil {
			t.Fatal("D on an exited container opened no confirmation")
		}

		m = feed(t, m, ContainersListMsg{Containers: withAlpha()})
		if c := m.getSelectedContainer(); c == nil || c.ID == idAPI {
			t.Fatalf("setup: the cursor still points at api (%v), the list did not shift it", c)
		}
		m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
		m = settle(t, m, cmd)

		wantRemoved(t, fake, idAPI)
		footerIs(t, m, sharedcomponents.LevelInfo)
	})
}

// The row can leave the list altogether (somebody removed it): the answer is still
// about the container shown, and the engine says what became of it.
func TestTheTargetOfTheConfirmationStaysEvenWhenItsRowLeavesTheList(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmRefused(idAPI, goneReply(shape, idAPI)))
		m := selectNamed(t, loadedModel(t), "api")
		m, _ = step(t, m, testutil.Key(keymap.Delete))

		var rest []docker.Container
		for _, c := range containerFixtures() {
			if c.ID != idAPI {
				rest = append(rest, c)
			}
		}
		m = feed(t, m, ContainersListMsg{Containers: rest})
		m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
		m = settle(t, m, cmd)

		if calls := destructiveCalls(fake); len(calls) != 1 || !slices.Equal(calls[0], []string{"rm", idAPI}) {
			t.Errorf("destructive calls = %q, want exactly [rm %s]: the answer is about the container shown", calls, idAPI)
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "1 container already gone")
	})
}

// ── Criterion 5: the bilan of `Stop and delete` ──────────────────────────────

// The container is already gone when `stop` runs: Info, and no `rm` (a stop that fails
// removes nothing).
func TestStopAndDeleteOfAContainerAlreadyGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, fakecli.Exchange{Args: []string{"stop", webID}, Reply: goneReply(shape, webID)})
		m := selectNamed(t, loadedModel(t), "web")
		m, _ = step(t, m, testutil.Key(keymap.Delete))

		m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
		m = settle(t, m, cmd)

		if calls := destructiveCalls(fake); len(calls) != 1 || !slices.Equal(calls[0], []string{"stop", webID}) {
			t.Errorf("destructive calls = %q, want exactly [stop %s]: no rm after a stop that failed", calls, webID)
		}
		footerIs(t, m, sharedcomponents.LevelInfo)
		if got := m.footer.Text(); got != "1 container already gone" {
			t.Errorf("footer = %q, want \"1 container already gone\"", got)
		}
		if m.containerTable.IsBusy(webID) {
			t.Error("the row is still busy after the answer")
		}
	})
}

// The container started again between `stop` and `rm`: the engine refuses (recorded
// wording of every configuration), nothing is forced, nothing is retried, and the
// footer says why in the fixed words.
func TestStopAndDeleteRefusedByTheEngineSaysTheFixedSentence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recordedRefusals(t, "containers", "rm-running", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				fake := installEngine(t, shape, stopOK(webID), rmRefused(webID, refusal))
				m := selectNamed(t, loadedModel(t), "web")
				m, _ = step(t, m, testutil.Key(keymap.Delete))

				m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
				m = settle(t, m, cmd)

				calls := destructiveCalls(fake)
				if len(calls) != 2 || !slices.Equal(calls[1], []string{"rm", webID}) {
					t.Errorf("destructive calls = %q, want [stop %s] then [rm %s], once each", calls, webID, webID)
				}
				footerIs(t, m, sharedcomponents.LevelWarning)
				if got := m.footer.Text(); got != "1 container could not be removed (running)" {
					t.Errorf("footer = %q, want \"1 container could not be removed (running)\"", got)
				}
			})
		}
	})
}

// Whatever the engine says that nobody explains stays an Error with the generic words,
// never its text (OC-24, criterion 6): not a name, an ID, a URL or a credential. The
// canary rides in the stderr of the failed stop and of the failed rm.
func TestAnUnexplainedStopAndDeleteFailureShowsNoEngineText(t *testing.T) {
	unknown := fakecli.Reply{Stderr: "Error response from daemon: " + canary.Value + " exploded at https://u:" + canary.Value + "@" + canary.Value + ".example\n", Exit: 1}
	for name, exchanges := range map[string][]fakecli.Exchange{
		"stop fails": {{Args: []string{"stop", webID}, Reply: unknown}},
		"rm fails":   {stopOK(webID), {Args: []string{"rm", webID}, Reply: unknown}},
	} {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape, exchanges...)
				m := selectNamed(t, loadedModel(t), "web")
				m, _ = step(t, m, testutil.Key(keymap.Delete))

				m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
				m = settle(t, m, cmd)

				footerIs(t, m, sharedcomponents.LevelError)
				if got := m.footer.Text(); got != "1 container could not be removed (see logs)" {
					t.Errorf("footer = %q, want \"1 container could not be removed (see logs)\"", got)
				}
				canary.AssertAbsent(t,
					canary.Text("footer message", func() string { return m.footer.Text() }),
					canary.Text("rendered footer", func() string { return footerText(m, 160) }),
				)
				if name == "stop fails" {
					for _, argv := range destructiveCalls(fake) {
						if argv[0] == "rm" {
							t.Errorf("rm ran after a stop that failed: %q", argv)
						}
					}
				}
			})
		})
	}
}

// ── The confirmation of a stopped container says the same fixed words ────────

// A container that started after the confirmation opened: `rm` is refused, the footer
// says `1 container could not be removed (running)`; an unexplained refusal says `see logs` and none of its
// text. (Characterisation of what `D` already does: it must keep doing it.)
func TestADeleteTheEngineRefusesSaysTheFixedSentence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		unknown := fakecli.Reply{Stderr: "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@host.example\n", Exit: 1}
		cases := map[string]struct {
			reply fakecli.Reply
			level sharedcomponents.Level
			want  string
		}{"unexplained": {unknown, sharedcomponents.LevelError, "1 container could not be removed (see logs)"}}
		for name, refusal := range recordedRefusals(t, "containers", "rm-running", enginefixture.Tool(shape.Name)) {
			cases["recorded "+name] = struct {
				reply fakecli.Reply
				level sharedcomponents.Level
				want  string
			}{refusal, sharedcomponents.LevelWarning, "1 container could not be removed (running)"}
		}
		for name, c := range cases {
			t.Run(name, func(t *testing.T) {
				installEngine(t, shape, rmRefused(idAPI, c.reply))
				m := selectNamed(t, loadedModel(t), "api")
				m, _ = step(t, m, testutil.Key(keymap.Delete))
				m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
				m = settle(t, m, cmd)

				footerIs(t, m, c.level)
				if got := m.footer.Text(); got != c.want {
					t.Errorf("footer = %q, want %q", got, c.want)
				}
				canary.AssertAbsent(t, canary.Text("footer message", func() string { return m.footer.Text() }))
			})
		}
	})
}
