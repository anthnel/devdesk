package containers

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870): what K and D refuse, and what a refusal leaves: nothing runs, the engine is
// asked nothing, and the selection is NOT cleared (it is cleared only by a launched batch).

// unresolved is the view after the engine went away: the list is empty, the marks wait.
func unresolved(t *testing.T, marks ...string) Model {
	t.Helper()
	m := marked(t, selModel(t), marks...)
	m = feed(t, m, ContainersListMsg{Err: &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker, Label: "docker ps"}})
	if m.containerTable.MarkCount() != len(marks) || len(m.containerTable.Marked()) != 0 {
		t.Fatalf("setup: MarkCount = %d, Marked = %d, want %d and 0", m.containerTable.MarkCount(), len(m.containerTable.Marked()), len(marks))
	}
	return m
}

// A selection the list cannot resolve (the architecture note of OC-56): K and D refuse with ONE
// fixed sentence, at level Warn, the header greys them, nothing runs, the marks stay.
func TestAnUnresolvedSelectionIsRefusedByKAndD(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, key := range []string{keymap.Kill, keymap.Delete} {
			t.Run(key, func(t *testing.T) {
				fake := installSel(t, shape)
				o := &scopeOutcome{}
				m := unresolved(t, "alpha", "bravo")
				if testutil.ShortcutEnabled(m.GetShortcuts(), key) {
					t.Errorf("%s is lit on a selection that cannot be read", key)
				}

				m, cmd := step(t, m, testutil.Key(key))
				m = o.pump(t, m, cmd)

				if anyModalOpen(m) {
					t.Errorf("%s opened a modal on a selection that cannot be read", key)
				}
				footerIsExactly(t, m, sharedcomponents.LevelWarning, selUnresolved)
				wantNothingRan(t, fake, o, m)
				if m.containerTable.MarkCount() != 2 {
					t.Errorf("MarkCount = %d, want the 2 marks kept", m.containerTable.MarkCount())
				}
			})
		}
	})
}

// The same when only SOME marks resolve (MarkCount() != len(Marked()) with a list that is not
// empty): acting on the part that resolves would act on less than the user selected.
func TestAPartlyResolvedSelectionIsRefused(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, key := range []string{keymap.Kill, keymap.Delete} {
			t.Run(key, func(t *testing.T) {
				fake := installSel(t, shape)
				o := &scopeOutcome{}
				m := marked(t, selModel(t), "alpha", "bravo", "charlie")
				rest := slices.DeleteFunc(slices.Clone(m.containerTable.Items()), func(c docker.Container) bool { return c.Name == "charlie" })
				m.containerTable.SetItemsKeepingMarks(rest)
				if m.containerTable.MarkCount() != 3 || len(m.containerTable.Marked()) != 2 {
					t.Fatalf("setup: MarkCount = %d, Marked = %d, want 3 and 2", m.containerTable.MarkCount(), len(m.containerTable.Marked()))
				}

				m, cmd := step(t, m, testutil.Key(key))
				m = o.pump(t, m, cmd)

				if anyModalOpen(m) {
					t.Errorf("%s opened a modal on a partly resolved selection", key)
				}
				footerIsExactly(t, m, sharedcomponents.LevelWarning, selUnresolved)
				wantNothingRan(t, fake, o, m)
			})
		}
	})
}

// More than 500 targets: refused with OC-52's sentence before anything is asked of the engine
// (not even the IDs), whatever the step it is refused at, and the selection stays.
func TestMoreThanFiveHundredMarkedContainersAreRefused(t *testing.T) {
	// Marking 501 rows is slow (the table is rebuilt for each), so it is done once, on one engine:
	// the model is a value and its marks are replaced, never edited.
	shape := runEngine(t, engine.Docker)
	rows := manyRunning(501)
	// A narrow table draws fewer columns, which is what makes the 501 rebuilds affordable.
	marks := markAll(t, activityModel(t, 24, rows...), len(rows))
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, o *scopeOutcome, m Model) Model
	}{
		{"K Stop", func(t *testing.T, o *scopeOutcome, m Model) Model {
			m = o.pressScopeKey(t, m)
			for i := 0; i < 2 && anyModalOpen(m); i++ {
				m = o.pickOrAffirm(t, m, "Stop")
			}
			return m
		}},
		{"D", func(t *testing.T, o *scopeOutcome, m Model) Model {
			m = o.pressDelete(t, m)
			for i := 0; i < 2 && anyModalOpen(m); i++ {
				m = o.pickOrAffirm(t, m, "")
			}
			return m
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := installScopeWith(t, shape, psFull(rows...))
			o := &scopeOutcome{}

			m := tt.run(t, o, marks)

			footerIsExactly(t, m, sharedcomponents.LevelWarning, batchTooManyMessage)
			wantNothingRan(t, fake, o, m)
			if m.containerTable.MarkCount() != 501 {
				t.Errorf("MarkCount = %d, want the 501 marks kept", m.containerTable.MarkCount())
			}
		})
	}
}

// pickOrAffirm answers whichever modal is open: label picks that button of a verb modal; with an
// empty label (or a confirmation of one action) it affirms.
func (o *scopeOutcome) pickOrAffirm(t *testing.T, m Model, label string) Model {
	t.Helper()
	if m.choiceModal != nil && label != "" && slices.Contains(m.choiceModal.Choices(), label) {
		return o.pickLabel(t, m, label)
	}
	return o.affirm(t, m)
}

// markAll marks the first n rows. It goes straight to the table (cursor, then Space) instead of
// through the view's key handling: nothing here is under test, and the table is rebuilt for each
// mark, which is what costs. There is no bulk marking API in datatable to avoid it.
func markAll(t *testing.T, m Model, n int) Model {
	t.Helper()
	m.markTipShown = true
	space := testutil.Key(keymap.Space)
	for i := range n {
		m.containerTable.SetCursor(i)
		m.containerTable.Update(space)
	}
	if got := m.containerTable.MarkCount(); got != n {
		t.Fatalf("setup: %d rows marked, want %d", got, n)
	}
	return m
}

// An action on several containers is already running: K and D say so with the existing sentence,
// and the selection stays.
func TestKAndDDuringALotAreRefused(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, key := range []string{keymap.Kill, keymap.Delete} {
			t.Run(key, func(t *testing.T) {
				installSel(t, shape)
				m, _ := startBatch(t, selModel(t), docker.BatchStop, batchTargets()[:2])
				m = marked(t, m, "alpha", "bravo")

				m, _ = step(t, m, testutil.Key(key))

				if anyModalOpen(m) {
					t.Errorf("%s opened a modal while a lot runs", key)
				}
				footerIsExactly(t, m, sharedcomponents.LevelWarning, batchBusyMessage)
				wantSelection(t, m, "alpha", "bravo")
			})
		}
	})
}

// A read of full IDs is under way: K and D say so with OC-53's sentence.
func TestKAndDWhileTheIDsAreReadAreRefused(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := readingOfSelection(t, shape, "Stop")
		for _, key := range []string{keymap.Kill, keymap.Delete} {
			next, _ := step(t, m, testutil.Key(key))
			if anyModalOpen(next) {
				t.Errorf("%s opened a modal while the IDs are read", key)
			}
			footerIsExactly(t, next, sharedcomponents.LevelWarning, projectReadingNotice)
		}
	})
}

// readingOfSelection walks K, the verb and the confirmation of a selection of three running containers,
// and returns the model while the IDs are read, with the answers of the read (not delivered).
func readingOfSelection(t *testing.T, shape engine.Shape, verb string) (Model, func() []any) {
	t.Helper()
	rows := selRowsNamed("alpha", "bravo", "golf")
	installSel(t, shape, verbsOnFull("stop", rows...)...)
	o := &scopeOutcome{}
	m := o.walkToConfirmation(t, marked(t, selModel(t), "alpha", "bravo", "golf"), verb)
	m, cmd := affirmStep(t, m)
	return m, func() []any {
		var out []any
		for _, msg := range testutil.Msgs(cmd) {
			out = append(out, msg)
		}
		return out
	}
}

// While the IDs are read the status says it with the activity dot and esc is announced; esc
// abandons the read: nothing runs, whatever answer arrives, and the SELECTION STAYS (only a
// launched batch clears it).
func TestEscDuringTheReadOfASelectionRunsNothingAndKeepsTheSelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, answers := readingOfSelection(t, shape, "Stop")

		if st := m.status(); !st.Activity || st.Text != selReading {
			t.Errorf("status = %+v, want %q with the activity dot", st, selReading)
		}
		if d := shortcutDescription(m.GetShortcuts(), "esc"); !strings.HasPrefix(d, "Cancel") {
			t.Errorf("esc is described as %q while the IDs are read, want `Cancel...`", d)
		}

		o := &scopeOutcome{}
		m, escCmd := step(t, m, testutil.Key("esc"))
		m = o.pump(t, m, escCmd)
		for _, a := range answers() {
			a := a
			m = o.pump(t, m, func() tea.Msg { return a })
		}

		if o.run != nil || m.batch != nil || len(o.requests) != 0 || m.reading != nil {
			t.Error("a lot started, or the read is still awaited, after esc")
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, projectReadCancelled)
		wantSelection(t, m, "alpha", "bravo", "golf")
	})
}

// A read that cannot be trusted (the engine fails, or prints what is not a full ID) starts
// nothing, says so in DevDesk's words, and leaves the selection: nothing was launched.
func TestAFailedReadOfASelectionStartsNothingAndKeepsTheSelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, fakecli.Exchange{
			Args: scopeResolveArgv, Reply: fakecli.Reply{Exit: 1, Stderr: "Error: ENGINE WORDS THAT MUST NOT SHOW\n"},
		})
		o := &scopeOutcome{}
		m := o.walkToConfirmation(t, marked(t, selModel(t), "alpha", "bravo"), "Stop")

		m = o.affirm(t, m)

		wantNoVerb(t, fake)
		if o.run != nil || m.batch != nil || m.reading != nil {
			t.Error("a lot started although the IDs could not be read")
		}
		if m.footer.Level() != sharedcomponents.LevelError || strings.Contains(m.footer.Text(), "ENGINE WORDS") {
			t.Errorf("footer = %q (%v), want an Error in DevDesk's words", m.footer.Text(), m.footer.Level())
		}
		wantSelection(t, m, "alpha", "bravo")
	})
}

// A marked container an action already runs on is skipped, not acted on twice: the confirmation
// says `1 skipped (busy)` and the engine is never asked for it. PROPOSED word: busy.
func TestABusyMarkedContainerIsSkipped(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := selRowsNamed("bravo", "golf")
		fake := installSel(t, shape, verbsOnFull("stop", rows...)...)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "alpha", "bravo", "golf")
		m.containerTable.MarkBusy("a1a1a1a1a1a1", "Stopping alpha")

		m = o.walkToConfirmation(t, m, "Stop")
		text := openModalText(t, m)
		wantModalNames(t, text, []string{"bravo", "golf"}, []string{"alpha"})
		if want := skippedLine(1, reasonSkipBusy); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
		m = o.affirm(t, m)
		o.finish(t, m)

		wantJournal(t, fake, journalOnFull("stop", rows...)...)
	})
}

// Several reasons in one confirmation. PROPOSED format: one count, the reasons in a fixed order
// (the state first, `busy` last).
func TestSeveralSkipReasonsShareOneLine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "alpha", "bravo", "charlie")
		m.containerTable.MarkBusy("a1a1a1a1a1a1", "Stopping alpha")

		m = o.walkToConfirmation(t, m, "Stop")

		want := skippedLine(2, reasonSkipNotRunning+", "+reasonSkipBusy)
		if text := openModalText(t, m); !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
	})
}
