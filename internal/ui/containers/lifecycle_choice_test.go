package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-29 (DEVDESK-827), criteria 1 to 5 on the containers view: `K` offers the actions that have
// a meaning for the state of the selected row, opens nothing and says why when none has, and is
// greyed (Rule 130) exactly when it refuses.
//
// What the code does today (and what these tests fail on): `K` opens one modal, whatever the
// state, with `Stop` and `Restart`; `Stop` on a container that is not running returns
// silently; nothing starts a stopped container but `Restart`; the header never greys `K`.
//
// Expected, per state (the matrix of availability_test.go, written out here again by hand):
//
//	running  -> Stop, Restart, Pause, Kill (SIGKILL), Cancel      exited / stopped -> Start, Restart, Cancel
//	created  -> Start, Cancel                      paused -> Resume, Stop (Docker only), Cancel
//	dead, restarting, removing, any other state, no row -> no modal, a Warn that says why
//
// Cancel is last and focused: enter alone does nothing.

// What the matrix offers on each engine, by row name, as the buttons a user sees.
func kOffers(row kRow, eng string) []string {
	switch row.state {
	case "running":
		return []string{"Stop", "Restart", "Pause", "Kill (SIGKILL)"} // OC-30: after Pause
	case "exited", "stopped":
		return []string{"Start", "Restart"}
	case "created":
		return []string{"Start"}
	case "paused":
		if eng == engine.Podman {
			return []string{"Resume"}
		}
		return []string{"Resume", "Stop"}
	}
	return nil
}

// The reason the footer gives for a row that offers nothing.
func kReason(row kRow) string {
	switch row.state {
	case "dead":
		return reasonDead
	case "restarting":
		return reasonRestarting
	case "removing":
		return reasonRemoving
	}
	return fmt.Sprintf(reasonUnknownStateFmt, sharedcomponents.Printable(row.state))
}

// ── Criteria 1 to 3: the modal of a state ────────────────────────────────────

// K on a state that has actions opens ONE modal with exactly those buttons, in that order, then
// Cancel; it is visible and declared; it asks the engine nothing.
func TestKOffersTheActionsOfTheState(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			want := kOffers(row, shape.Name)
			if want == nil {
				continue
			}
			t.Run(row.name, func(t *testing.T) {
				fake := installEngine(t, shape)
				m := kModel(t, row)

				m, _ = pressKey(t, m)

				if m.choiceModal == nil {
					t.Fatalf("K on a %s container opened no modal; footer = %q", row.state, m.footer.Text())
				}
				if m.confirmModal != nil {
					t.Error("K opened the plain confirmation too")
				}
				if got := modalOffers(m); !slices.Equal(got, want) {
					t.Errorf("K on a %s container on %s offers %q, want exactly %q", row.state, shape.Name, got, want)
				}
				// Drawn in that order, Cancel last, and on screen (a modal that renders nothing
				// kills the view).
				box := ansi.Strip(m.choiceModal.View())
				at := 0
				for _, label := range append(slices.Clone(want), "Cancel") {
					next := strings.Index(box[at:], label)
					if next < 0 {
						t.Errorf("the modal does not draw %q after position %d:\n%s", label, at, box)
						break
					}
					at += next + len(label)
				}
				if !strings.Contains(box, row.name) {
					t.Errorf("the modal does not name the container %q:\n%s", row.name, box)
				}
				if !strings.Contains(ansi.Strip(m.Render()), "Cancel") {
					t.Error("the view does not render the modal")
				}
				if !m.InEditMode() {
					t.Error("InEditMode() is false while the modal holds the keyboard")
				}
				if !hasShortcut(m.GetShortcuts(), "esc") {
					t.Error("the modal does not advertise the way out")
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("opening the modal asked the engine %q", calls)
				}
			})
		}
	})
}

// Cancel is the default and the last button: enter alone cancels, ←→ stays inside the buttons.
func TestTheKModalFocusesCancelSoEnterAloneDoesNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			if kOffers(row, shape.Name) == nil {
				continue
			}
			t.Run(row.name, func(t *testing.T) {
				fake := installEngine(t, shape)
				m, _ := pressKey(t, kModel(t, row))
				if m.choiceModal == nil {
					t.Fatal("K opened no modal")
				}

				m, cmd := step(t, m, testutil.Key("enter"))
				if _, ok := testutil.MsgOf[sharedcomponents.ChoiceModalCancelledMsg](cmd); !ok {
					t.Fatalf("enter on the default produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
				}
				m = settle(t, m, cmd)

				if m.choiceModal != nil || m.lifecycleTarget != nil {
					t.Error("the modal or its target survived the cancel")
				}
				if got := m.containerTable.BusyLabels(); len(got) != 0 {
					t.Errorf("a cancelled modal marked %q busy", got)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("enter on Cancel asked the engine %q", calls)
				}
			})
		}
	})
}

// The modal names the container through Printable: a name is engine text, and a terminal
// sequence in it must not reach the screen (the same rule as `D`).
func TestTheKModalNamesThePrintableName(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		hostile := kRow{"web\x1b[31m", "c100000000000000", "running"}
		m := activityModel(t, 160, append(kFixtures(), dockerContainer(hostile))...)
		m = selectNamed(t, m, hostile.name)

		m, _ = pressKey(t, m)
		if m.choiceModal == nil {
			t.Fatalf("K opened no modal on %q", hostile.name)
		}

		view := m.choiceModal.View()
		if strings.Contains(view, "web\x1b[31m") {
			t.Errorf("the modal draws the raw terminal sequence of the name:\n%q", view)
		}
		if box := ansi.Strip(view); !strings.Contains(box, "'"+sharedcomponents.Printable(hostile.name)+"'") {
			t.Errorf("the modal does not name the container as '%s':\n%s", sharedcomponents.Printable(hostile.name), box)
		}
	})
}

// ── Criteria 4 and 5: nothing to offer, and it says so ───────────────────────

// K on a state with no action opens no modal, asks the engine nothing, marks nothing busy and
// says why at level Warn, exactly the reason the matrix gives. The Cmd it returns is the footer's
// timer (Rule 128), never an engine call.
func TestKOnAStateWithNoActionWarnsAndOpensNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			if kOffers(row, shape.Name) != nil {
				continue
			}
			t.Run(row.name, func(t *testing.T) {
				fake := installEngine(t, shape)
				m := kModel(t, row)

				m, cmd := pressKey(t, m)

				if m.choiceModal != nil || m.confirmModal != nil {
					t.Fatalf("K on a %s container opened a modal (%q)", row.state, modalOffers(m))
				}
				if m.lifecycleTarget != nil {
					t.Error("K froze a target for a modal that never opened")
				}
				footerIsExactly(t, m, sharedcomponents.LevelWarning, kReason(row))
				if cmd == nil {
					t.Error("the refusal was set with no timer to clear it (Rule 128)")
				}
				if m.InEditMode() {
					t.Error("InEditMode() is true with no modal open: the view would swallow q and ?")
				}
				if got := m.containerTable.BusyLabels(); len(got) != 0 {
					t.Errorf("a refused K marked %q busy", got)
				}
				if calls := engineJournal(fake); len(calls) != 0 {
					t.Errorf("a refused K asked the engine %q", calls)
				}
				if strings.ContainsAny(m.footer.Text(), "\x1b") {
					t.Errorf("the reason %q carries a terminal sequence", m.footer.Text())
				}
			})
		}
	})
}

// No row: the table is empty (nothing listed, or the engine is down). K says so and opens nothing.
func TestKWithoutASelectionSaysSo(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := newTestModel(t) // no containers

		m, cmd := pressKey(t, m)

		if m.choiceModal != nil || m.lifecycleTarget != nil {
			t.Fatal("K with nothing selected opened a modal")
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, reasonNoContainer)
		if cmd == nil {
			t.Error("the refusal was set with no timer to clear it (Rule 128)")
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("K with nothing selected asked the engine %q", calls)
		}
	})
}

// Criterion 5, stated over every state: K either opens a modal of at least one action or sets a
// Warn. Never neither (the `return m, nil` it replaces), never both.
func TestKNeverAnswersInSilence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			t.Run(row.name, func(t *testing.T) {
				installEngine(t, shape)
				m := kModel(t, row)

				m, cmd := pressKey(t, m)

				opened := m.choiceModal != nil && len(m.choiceModal.Choices()) > 0
				warned := m.footer.IsSet() && m.footer.Level() == sharedcomponents.LevelWarning && m.footer.Text() != ""
				if opened == warned {
					t.Errorf("K on %q: modal with actions = %v, Warn = %v (%q), want exactly one", row.state, opened, warned, m.footer.Text())
				}
				if warned && cmd == nil {
					t.Error("the Warn has no timer")
				}
			})
		}
	})
}

// Criterion 5, the other half: no variant without effect is offered. The engines answer 0 and do
// nothing to `start` of a running container and `stop` of an exited or created one (measured), and
// refuse `pause` of a stopped one and `unpause` of one that is not paused: so a modal never holds
// them. Checked on what the modal really offers, not on the matrix function alone.
func TestNoModalOffersAnActionTheStateCannotUse(t *testing.T) {
	allowed := map[string][]string{
		"Start":   {"exited", "stopped", "created"},
		"Stop":    {"running", "paused"},
		"Restart": {"running", "exited", "stopped"},
		"Pause":   {"running"},
		"Resume":  {"paused"},
		// OC-30: the kill of a paused container is NOT measured, so it is offered on running only.
		"Kill (SIGKILL)": {"running"},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, row := range kRows {
			t.Run(row.name, func(t *testing.T) {
				installEngine(t, shape)
				m, _ := pressKey(t, kModel(t, row))
				if kOffers(row, shape.Name) != nil && len(modalOffers(m)) == 0 {
					t.Fatalf("K offers nothing on a %s container: the check below would pass on an empty modal", row.state)
				}
				for _, label := range modalOffers(m) {
					if !slices.Contains(allowed[label], row.state) {
						t.Errorf("K offers %s on a %s container: the engine ignores or refuses it there", label, row.state)
					}
				}
			})
		}
	})
}

// ── Rule 130: the header and the handler share one computation ───────────────

// K is greyed exactly when pressing it refuses: for every state, for no row at all, on both
// engines. An entry is greyed, never dropped.
func TestKIsGreyedExactlyWhenItRefuses(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		cases := map[string]Model{"no row": newTestModel(t)}
		for _, row := range kRows {
			cases[row.state] = kModel(t, row)
		}
		for name, m := range cases {
			t.Run(name, func(t *testing.T) {
				installEngine(t, shape)
				shortcuts := m.GetShortcuts()
				if !testutil.HasShortcut(shortcuts, keymap.Kill) {
					t.Fatal("K is not advertised: an entry is greyed out, never removed (Rule 130)")
				}
				greyed := testutil.ShortcutDisabled(shortcuts, keymap.Kill)

				after, _ := pressKey(t, m)
				refused := after.choiceModal == nil

				if greyed != refused {
					t.Errorf("K greyed = %v but pressing it refused = %v (footer %q, modal %q)", greyed, refused, after.footer.Text(), modalOffers(after))
				}
				if testutil.ShortcutEnabled(shortcuts, keymap.Kill) == greyed {
					t.Errorf("ShortcutEnabled and ShortcutDisabled agree on K (greyed = %v)", greyed)
				}
				// One computation: the reason the header holds is the footer's, and it is empty
				// exactly when the modal opens.
				if reason := m.lifecycle().Reason; refused && after.footer.Text() != reason {
					t.Errorf("the handler says %q, the shared computation %q", after.footer.Text(), reason)
				} else if !refused && reason != "" {
					t.Errorf("K opened a modal while the shared computation refuses with %q", reason)
				}
			})
		}
	})
}

// The set of keys does not change from one row to another (Rule 130): only `K`'s Disabled does.
func TestTheShortcutKeysDoNotChangeWithTheRow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		reference := testutil.ShortcutKeys(newTestModel(t).GetShortcuts())
		for _, row := range kRows {
			if got := testutil.ShortcutKeys(kModel(t, row).GetShortcuts()); !slices.Equal(got, reference) {
				t.Errorf("the keys on a %s row are %q, on an empty table %q", row.state, got, reference)
			}
		}
	})
}

// A modal replaces the whole list (a mode, Rule 130): K is not part of it, and nothing in it is
// greyed.
func TestTheKModalHasItsOwnShortcutList(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		m, _ := pressKey(t, kModel(t, kRowNamed(t, "run1")))
		if m.choiceModal == nil {
			t.Fatal("K opened no modal")
		}
		if testutil.HasShortcut(m.GetShortcuts(), keymap.Kill) {
			t.Error("the modal still lists K")
		}
	})
}

// A running action on the row is not a cause of greying (Rule 130): the row says so with its
// dot. K stays lit, and pressing it says the action is still running, at level Warn, without a
// modal.
func TestKOnABusyContainerStaysEnabledAndSaysBusy(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		run := kRowNamed(t, "run1")
		fake := installEngine(t, shape, verbOK("stop", run.id))
		m, _ := pressKey(t, kModel(t, run))
		m, cmd := pickInModal(t, m, "Stop")
		if cmd == nil || !m.containerTable.IsBusy(run.id) {
			t.Fatal("setup: Stop did not start")
		}

		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
			t.Error("K is greyed while an action runs on the row: an operation in progress is not a cause (Rule 130)")
		}
		m, again := pressKey(t, m)

		if m.choiceModal != nil || m.lifecycleTarget != nil {
			t.Error("K opened a modal on a row that is busy")
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, busyMessage)
		if again == nil {
			t.Error("the refusal has no timer")
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("Update asked the engine %q: only the command does (Rule 110)", calls)
		}
	})
}

// ── Rule 114: the help says what K offers ────────────────────────────────────

// The header names what K does now ("Start or stop": PROPOSED, the old "Stop or restart" is
// false for an exited container) and the help describes it per state.
func TestTheHelpDescribesKPerState(t *testing.T) {
	m := loadedModel(t)

	if got := shortcutDescription(m.GetShortcuts(), keymap.Kill); got != "Start or stop" {
		t.Errorf("the header describes K as %q, want \"Start or stop\"", got)
	}

	var help string
	for _, kb := range m.GetHelpContent().KeyBindings {
		if kb.Key == keymap.Kill {
			help = kb.Description
		}
	}
	if help == "" {
		t.Fatal("the help has no entry for K")
	}
	for _, word := range []string{"Start", "Stop", "Restart", "Pause", "Resume"} {
		if !strings.Contains(help, word) {
			t.Errorf("the help for K = %q, it does not mention %s", help, word)
		}
	}
	if strings.Contains(help, "stop or restart the selected container") {
		t.Errorf("the help for K still describes the old two-button modal: %q", help)
	}

	var running string
	for _, section := range m.GetHelpContent().Sections {
		if section.Title == "Running Actions" {
			running = section.Body
		}
	}
	if !strings.Contains(strings.ToLower(running), "start") {
		t.Errorf("the Running Actions section does not list start among the background actions:\n%s", running)
	}
}

// ── The footer shows K under a model nobody loaded ───────────────────────────

// The model of a fresh view (loading, nothing listed) has K greyed and says why: not a crash.
func TestKOnAViewStillLoadingSaysThereIsNoContainer(t *testing.T) {
	m := feed(t, New(config.Default()), testutil.Key(keymap.Kill))
	footerIsExactly(t, m, sharedcomponents.LevelWarning, reasonNoContainer)
}
