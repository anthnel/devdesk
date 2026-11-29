package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-31 (DEVDESK-829), Rule 130: `T`, `Space` and every key that acts on the selected row are
// greyed with a reason when they have nothing to act on, and pressing a greyed key says why, at
// level Warn, and does nothing else. No key of the header answers in silence.
//
// The expectations below are written out from the criteria, not read back from the code they
// check. The reasons are read from the named constants of availability.go and compared for
// equality, never with Contains. The engine is the test binary answering as docker or podman
// (fakecli, strict): a greyed key must leave its journal untouched. No test here calls
// t.Parallel (the seams are global).

// ── What is expected, written by hand ────────────────────────────────────────

// actionKeys are the keys of the header that act on the selected row.
var actionKeys = []string{keymap.Kill, keymap.Space, keymap.Delete, keymap.Terminal, keymap.Logs, keymap.Jump, keymap.Scan, "enter"}

// actsOn says whether key has something to act on in a container in state. The states are the
// ones of kRows plus the empty string for no row at all.
func actsOn(key, state string, hasRow bool) bool {
	if !hasRow {
		return false
	}
	switch key {
	case keymap.Terminal:
		return state == "running"
	case keymap.Space:
		return state == "running" || state == "paused"
	case keymap.Kill:
		return slices.Contains([]string{"running", "paused", "created", "exited", "stopped"}, state)
	}
	return true // D, L, J, S and enter work on every state: the logs of a stopped container stay readable (S needs the image ID, which stateCases feeds)
}

// reasonFor is the sentence a greyed key says, per criterion 1 and 2 and the reasons of OC-29.
func reasonFor(key, state string, hasRow bool) string {
	if !hasRow {
		return reasonNoContainer
	}
	switch key {
	case keymap.Terminal:
		return reasonShellNeedsRunning
	case keymap.Space:
		return reasonPauseNeedsRunning
	}
	switch state { // only K is left, with the reasons of OC-29
	case "dead":
		return reasonDead
	case "restarting":
		return reasonRestarting
	case "removing":
		return reasonRemoving
	}
	return fmt.Sprintf(reasonUnknownStateFmt, sharedcomponents.Printable(state))
}

// ── Fixtures ─────────────────────────────────────────────────────────────────

// neverGreyedKeys are the keys of the header that do not act on a row.
var neverGreyedKeys = []string{keymap.Prune, "r", "p", "s", "t", "u", "z", ".", "ctrl+r", "/", "?"}

// stateCase is the view with the cursor on one row (or on none).
type stateCase struct {
	name   string
	state  string
	hasRow bool
	model  Model
}

// filteredOutModel holds a stopped container the default filter (running only) hides: the
// table has an item and no visible row, so nothing is selected.
func filteredOutModel(t *testing.T) Model {
	t.Helper()
	m := feed(t, newTestModel(t), ContainersListMsg{Containers: []docker.Container{
		{ID: "a500000000000000", Name: "ex000", Image: "busybox", State: "exited"},
	}})
	if c := m.getSelectedContainer(); c != nil {
		t.Fatalf("setup: the default filter left %q selected, want no visible row", c.Name)
	}
	return m
}

// stateCases is every state of the row Containers can be in for a key: no row at all, a table
// whose rows are all filtered out, and one container per state of kRows (the matrix of OC-29
// plus the states it does not name).
func stateCases(t *testing.T) []stateCase {
	t.Helper()
	cases := []stateCase{
		{name: "no row", model: newTestModel(t)},
		{name: "no visible row", model: filteredOutModel(t)},
	}
	for _, r := range kRows {
		cases = append(cases, stateCase{name: r.name + " (" + r.state + ")", state: r.state, hasRow: true, model: withImageID(t, kModel(t, r))})
	}
	return cases
}

// withImageID tells the view which image the selected container runs, as the grouped read does
// (OC-46): `S` needs it, and does not depend on the state of the row.
func withImageID(t *testing.T, m Model) Model {
	t.Helper()
	c := m.getSelectedContainer()
	if c == nil {
		t.Fatal("setup: no selected container to give an image ID to")
	}
	return feed(t, m, ContainerImageIDsMsg{IDs: map[string]string{c.ID: idImgA}})
}

// pressed is what one key press did, observed without running anything that reaches the engine.
type pressed struct {
	model    Model
	footer   string
	level    sharedcomponents.Level
	acted    bool // a modal, a busy row, a shell detection or any message besides the footer timer
	hasTimer bool // the refusal carries the command that clears it
}

// press hands key to the view and reports what it did. The command is run only when no state
// flag already says an action started (an action's command reaches the engine; the footer
// timer and the viewer or router requests do not).
func press(t *testing.T, m Model, key string) pressed {
	t.Helper()
	// The footer timer starts when the Cmd is built and Msgs below would sleep for
	// it, whatever model the test built (DEVDESK-958).
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	next, cmd := step(t, m, testutil.Key(key))
	p := pressed{model: next, footer: next.footer.Text(), level: next.footer.Level(), hasTimer: cmd != nil}
	p.acted = next.choiceModal != nil || next.confirmModal != nil || next.shellDetecting ||
		len(next.containerTable.BusyLabels()) > 0
	if !p.acted {
		for _, msg := range testutil.Msgs(cmd) {
			if _, timer := msg.(sharedcomponents.ClearFooterMsg); !timer {
				p.acted = true
			}
		}
	}
	return p
}

// ── Criteria 1 and 2: T and Space say why ────────────────────────────────────

// The sentence of criterion 1 is fixed by the story, word for word.
func TestTheShellReasonIsTheOneTheCriterionNames(t *testing.T) {
	if reasonShellNeedsRunning != "Shell needs a running container" {
		t.Errorf("reasonShellNeedsRunning = %q, want exactly %q", reasonShellNeedsRunning, "Shell needs a running container")
	}
}

// Criterion 2 only says the pause needs a running container: the exact sentence is proposed, it
// is read from the constant everywhere, and it must say both things.
func TestThePauseReasonSaysThePauseNeedsARunningContainer(t *testing.T) {
	lower := strings.ToLower(reasonPauseNeedsRunning)
	if !strings.Contains(lower, "pause") || !strings.Contains(lower, "running container") {
		t.Errorf("reasonPauseNeedsRunning = %q, want a sentence about the pause that names a running container", reasonPauseNeedsRunning)
	}
	if reasonPauseNeedsRunning == reasonShellNeedsRunning {
		t.Errorf("T and Space share the reason %q: each says what it needs", reasonPauseNeedsRunning)
	}
}

// Criterion 1: on a container that is not running, T is advertised and greyed, and pressing it
// says why at level Warn, with the footer's timer, and starts nothing: no shell detection, no
// process, no engine call, in place or in a new window.
func TestTIsGreyedOnAContainerThatIsNotRunningAndStartsNothing(t *testing.T) {
	for _, newWindow := range []bool{false, true} {
		t.Run(fmt.Sprintf("new window %v", newWindow), func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape)
				for _, r := range kRows {
					if r.state == "running" {
						continue
					}
					t.Run(r.state, func(t *testing.T) {
						m := kModel(t, r)
						m.config.App.TerminalNewWindow = newWindow
						if !testutil.HasShortcut(m.GetShortcuts(), keymap.Terminal) {
							t.Fatal("T is not advertised: an entry is greyed out, never removed (Rule 130)")
						}
						if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Terminal) {
							t.Errorf("T is not greyed on a %s container", r.state)
						}

						got := press(t, m, keymap.Terminal)

						footerIsExactly(t, got.model, sharedcomponents.LevelWarning, reasonShellNeedsRunning)
						if !got.hasTimer {
							t.Error("the refusal has no timer: it would never disappear")
						}
						if got.acted || got.model.shellDetecting {
							t.Errorf("T on a %s container started something (acted = %v, detecting = %v)", r.state, got.acted, got.model.shellDetecting)
						}
						if calls := fake.Invocations(); len(calls) != 0 {
							t.Errorf("T on a %s container reached the engine: %v", r.state, calls)
						}
					})
				}
			})
		})
	}
}

// T on a running container stays lit and starts the shell detection (the detection itself runs
// in a Cmd, engine_calls_unix_test.go).
func TestTIsLitOnARunningContainer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		m := kModel(t, kRowNamed(t, "run1"))
		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Terminal) {
			t.Error("T is greyed on a running container")
		}
		got := press(t, m, keymap.Terminal)
		if !got.model.shellDetecting || got.footer != "" {
			t.Errorf("T on a running container: detecting = %v, footer = %q, want a detection and no message", got.model.shellDetecting, got.footer)
		}
	})
}

// Criterion 2: on a container that cannot be paused, Space is advertised and greyed, and
// pressing it says why at level Warn, marks no row busy and asks the engine nothing. It stays
// lit on a running container (pause) and a paused one (resume).
func TestSpaceIsGreyedWhereThePauseHasNothingToDo(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		for _, r := range kRows {
			t.Run(r.state, func(t *testing.T) {
				m := kModel(t, r)
				shortcuts := m.GetShortcuts()
				if !testutil.HasShortcut(shortcuts, keymap.Space) {
					t.Fatal("space is not advertised: an entry is greyed out, never removed (Rule 130)")
				}
				got := press(t, m, keymap.Space)

				if r.state == "running" || r.state == "paused" {
					if !testutil.ShortcutEnabled(shortcuts, keymap.Space) {
						t.Errorf("space is greyed on a %s container", r.state)
					}
					if len(got.model.containerTable.BusyLabels()) != 1 || got.footer != "" {
						t.Errorf("space on a %s container: busy = %q, footer = %q, want one action running and no message", r.state, got.model.containerTable.BusyLabels(), got.footer)
					}
					return
				}
				if !testutil.ShortcutDisabled(shortcuts, keymap.Space) {
					t.Errorf("space is not greyed on a %s container", r.state)
				}
				footerIsExactly(t, got.model, sharedcomponents.LevelWarning, reasonPauseNeedsRunning)
				if !got.hasTimer {
					t.Error("the refusal has no timer: it would never disappear")
				}
				if got.acted || len(got.model.containerTable.BusyLabels()) != 0 {
					t.Errorf("space on a %s container started something: busy = %q", r.state, got.model.containerTable.BusyLabels())
				}
				if calls := fake.Invocations(); len(calls) != 0 {
					t.Errorf("space on a %s container reached the engine: %v", r.state, calls)
				}
			})
		}
	})
}

// Criterion 2, second half, held here next to the first: K never offers Pause on a container
// that is not running (OC-29, TestNoStateOffersPauseUnlessRunning and the K modal tests). What
// is new is that the two keys agree: Space is greyed on exactly the states where K does not
// offer Pause.
func TestSpaceIsLitExactlyWhereKCouldOfferAPauseOrAResume(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		for _, r := range kRows {
			offered := kOffers(r, shape.Name)
			canToggle := slices.Contains(offered, "Pause") || slices.Contains(offered, "Resume")
			if got := testutil.ShortcutEnabled(kModel(t, r).GetShortcuts(), keymap.Space); got != canToggle {
				t.Errorf("%s: space lit = %v but K offers %q", r.state, got, offered)
			}
		}
	})
}

// ── Criterion 3: L and enter work on a stopped container ─────────────────────

// The logs of a stopped container stay readable, and so does its inspect: neither key is
// greyed on any state, and each opens the viewer on the row's own container.
func TestLogsAndEnterWorkOnEveryStateOfARow(t *testing.T) {
	for _, r := range kRows {
		t.Run(r.state, func(t *testing.T) {
			m := kModel(t, r)
			shortcuts := m.GetShortcuts()
			for _, key := range []string{keymap.Logs, "enter"} {
				if !testutil.ShortcutEnabled(shortcuts, key) {
					t.Errorf("%s is greyed or missing on a %s container", key, r.state)
				}
			}

			_, cmd := step(t, m, testutil.Key(keymap.Logs))
			if logs, ok := openRequestSource(t, cmd).(logsSource); !ok || logs.ID != r.id || logs.Container != r.name {
				t.Errorf("L on a %s container opened %+v, want the logs of %s (%s)", r.state, openRequestSource(t, cmd), r.name, r.id)
			}
			after, cmd := step(t, m, testutil.Key("enter"))
			if inspect, ok := openRequestSource(t, cmd).(inspectSource); !ok || inspect.ID != r.id || inspect.Container != r.name {
				t.Errorf("enter on a %s container opened %+v, want the inspect of %s (%s)", r.state, openRequestSource(t, cmd), r.name, r.id)
			}
			if after.footer.IsSet() {
				t.Errorf("enter on a %s container refused: %q", r.state, after.footer.Text())
			}
		})
	}
}

// ── Criterion 4: the state is recomputed at every render ─────────────────────

// The same model, the same selection, and the row changes state under it because the list is
// read again: the header follows with no other event, and so does what the keys do. Nothing is
// cached between two renders.
func TestTheGreyedStateIsRecomputedWhenTheRowChangesState(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		listWith := func(state string) ContainersListMsg {
			return ContainersListMsg{Containers: []docker.Container{{ID: "a100000000000000", Name: "web", Image: "busybox", State: state}}}
		}
		m := activityModel(t, 160, listWith("running").Containers...)

		steps := []struct {
			state              string
			shell, pause, kill bool // lit
			shellWhy, pauseWhy string
		}{
			{"running", true, true, true, "", ""},
			{"exited", false, false, true, reasonShellNeedsRunning, reasonPauseNeedsRunning},
			{"paused", false, true, true, reasonShellNeedsRunning, ""},
			{"running", true, true, true, "", ""},
			{"dead", false, false, false, reasonShellNeedsRunning, reasonPauseNeedsRunning},
			{"created", false, false, true, reasonShellNeedsRunning, reasonPauseNeedsRunning},
		}
		for _, s := range steps {
			t.Run(s.state, func(t *testing.T) {
				m = feed(t, m, listWith(s.state))
				if c := m.getSelectedContainer(); c == nil || c.State != s.state {
					t.Fatalf("setup: the selected row is %+v after the refresh, want state %q", c, s.state)
				}
				shortcuts := m.GetShortcuts()
				for key, lit := range map[string]bool{keymap.Terminal: s.shell, keymap.Space: s.pause, keymap.Kill: s.kill} {
					if got := testutil.ShortcutEnabled(shortcuts, key); got != lit {
						t.Errorf("after the refresh to %s: %s lit = %v, want %v", s.state, key, got, lit)
					}
				}
				if got := m.shell().Reason; got != s.shellWhy {
					t.Errorf("after the refresh to %s: T's reason = %q, want %q", s.state, got, s.shellWhy)
				}
				if got := m.pause().Reason; got != s.pauseWhy {
					t.Errorf("after the refresh to %s: Space's reason = %q, want %q", s.state, got, s.pauseWhy)
				}
				// The press reads the new state too, not the one the last render showed.
				if s.shellWhy != "" {
					footerIsExactly(t, press(t, m, keymap.Terminal).model, sharedcomponents.LevelWarning, s.shellWhy)
				}
			})
		}

		t.Run("the row disappears", func(t *testing.T) {
			m = feed(t, m, ContainersListMsg{})
			for _, key := range actionKeys {
				if !testutil.ShortcutDisabled(m.GetShortcuts(), key) {
					t.Errorf("after the row left the list, %s is not greyed", key)
				}
			}
		})
	})
}

// ── Criterion 5: no greyed key answers in silence ────────────────────────────

// For every key of the header that acts on a row, in every state a row can be in (running,
// exited, created, paused, dead, restarting, removing, stopped, an unknown state, a state that
// carries a terminal sequence, no row, a row the filter hides), on both engines:
//
//   - the key is advertised, greyed exactly where it has nothing to act on (hand-written table);
//   - a greyed key puts its reason in the footer at level Warn, with a timer, and does nothing
//     else: no modal, no busy row, no shell detection, no message but the timer, no engine call;
//   - a lit key does not refuse: it acts, and says nothing in the footer;
//   - the set of keys the header lists does not change from one state to another.
func TestNoGreyedKeyOfContainersAnswersInSilence(t *testing.T) {
	// What must be greyed, counted from the hand-written table (actsOn), not from the code.
	wantGreyed := 0
	for _, c := range stateCases(t) {
		for _, key := range actionKeys {
			if !actsOn(key, c.state, c.hasRow) {
				wantGreyed++
			}
		}
	}
	if wantGreyed == 0 {
		t.Fatal("the hand-written table greys nothing: the guard would pass on a header that greys nothing")
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		reference := testutil.ShortcutKeys(newTestModel(t).GetShortcuts())
		// Partition: the header holds the keys of the table and the keys that are never greyed,
		// nothing else. A key added to the header with no entry in either list fails here.
		known := append(slices.Clone(actionKeys), neverGreyedKeys...)
		if got, want := slices.Sorted(slices.Values(reference)), slices.Sorted(slices.Values(known)); !slices.Equal(got, want) {
			t.Errorf("the header lists %q, want the keys of actionKeys and neverGreyedKeys: %q", got, want)
		}
		greyed := 0

		for _, c := range stateCases(t) {
			t.Run(c.name, func(t *testing.T) {
				shortcuts := c.model.GetShortcuts()
				if got := testutil.ShortcutKeys(shortcuts); !slices.Equal(got, reference) {
					t.Errorf("the header lists %q, want the same keys as on an empty table: %q", got, reference)
				}
				for _, key := range actionKeys {
					if !testutil.HasShortcut(shortcuts, key) {
						t.Errorf("%s is not advertised: an entry is greyed out, never removed (Rule 130)", key)
						continue
					}
					isGreyed := testutil.ShortcutDisabled(shortcuts, key)
					if want := !actsOn(key, c.state, c.hasRow); isGreyed != want {
						t.Errorf("%s greyed = %v, want %v", key, isGreyed, want)
					}
					callsBefore := len(fake.Invocations())

					got := press(t, c.model, key)

					if isGreyed {
						greyed++
						want := reasonFor(key, c.state, c.hasRow)
						if got.footer == "" {
							t.Errorf("greyed %s answered in silence", key)
						} else if got.footer != want || got.level != sharedcomponents.LevelWarning {
							t.Errorf("greyed %s says %q at level %v, want exactly %q at Warn", key, got.footer, got.level, want)
						}
						if !got.hasTimer {
							t.Errorf("greyed %s: the refusal has no timer", key)
						}
						if got.acted {
							t.Errorf("greyed %s acted (modal %v, confirmation %v, busy %q, detecting %v)", key,
								got.model.choiceModal != nil, got.model.confirmModal != nil, got.model.containerTable.BusyLabels(), got.model.shellDetecting)
						}
						if calls := fake.Invocations(); len(calls) != callsBefore {
							t.Errorf("greyed %s reached the engine: %v", key, calls[callsBefore:])
						}
						continue
					}
					if !got.acted {
						t.Errorf("lit %s did nothing: it answers in silence", key)
					}
					if got.footer != "" {
						t.Errorf("lit %s refused with %q", key, got.footer)
					}
				}
			})
		}
		if greyed != wantGreyed {
			t.Errorf("the guard exercised %d greyed keys, want exactly %d: it would pass on a header that greys nothing", greyed, wantGreyed)
		}
	})
}

// A key that acts on the selected row never leaves its computation to two places (Rule 130):
// the header greys it exactly when the shared availability has a reason, and the footer says
// that very reason.
func TestEachRowKeyReadsOneAvailabilityForTheHeaderAndTheHandler(t *testing.T) {
	availability := map[string]func(Model) shortcut.Availability{
		keymap.Kill:     Model.lifecycle,
		keymap.Space:    Model.pause,
		keymap.Terminal: Model.shell,
		keymap.Delete:   Model.needsRow,
		keymap.Logs:     Model.needsRow,
		keymap.Jump:     Model.needsRow,
		keymap.Scan:     Model.imageScan,
		"enter":         Model.needsRow,
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		for _, c := range stateCases(t) {
			t.Run(c.name, func(t *testing.T) {
				for _, key := range actionKeys {
					a := availability[key](c.model)
					if got := testutil.ShortcutDisabled(c.model.GetShortcuts(), key); got == a.Enabled() {
						t.Errorf("%s: header greyed = %v but the shared availability is %+v", key, got, a)
					}
					if got := press(t, c.model, key); !a.Enabled() && got.footer != a.Reason {
						t.Errorf("%s: the handler says %q, the shared availability %q", key, got.footer, a.Reason)
					}
				}
			})
		}
	})
}

// The keys that do not act on a row (prune, the state filters, sort, refresh, filter, help) are
// never greyed, whatever the row, and none of them is the kind of key that refuses: they work
// on an empty table too.
func TestTheKeysThatDoNotActOnARowAreNeverGreyed(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		for _, c := range stateCases(t) {
			t.Run(c.name, func(t *testing.T) {
				for _, key := range neverGreyedKeys {
					if !testutil.ShortcutEnabled(c.model.GetShortcuts(), key) {
						t.Errorf("%s is greyed or missing with %s", key, c.name)
					}
				}
			})
		}
	})
}
