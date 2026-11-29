package containers

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870), criteria 1, 4 and 6 for `K`: the verb picker of a selection, the
// confirmation that lists the targets and counts the skipped, the batch by full IDs, and the
// selection cleared once the batch is launched.

// kCase is one verb applied to one selection.
type kCase struct {
	name    string
	marks   []string
	verb    string   // the button
	argv    string   // the engine verb
	targets []string // docker: the marked containers the verb applies to
	skipped string   // docker: the skipped line, "" when nothing is skipped
	// podman differs from docker where a paused container may not be stopped.
	podmanTargets []string
	podmanSkipped string
}

func (c kCase) targetsOn(engineName string) []string {
	if engineName == engine.Podman && c.podmanTargets != nil {
		return c.podmanTargets
	}
	return c.targets
}

func (c kCase) skippedOn(engineName string) string {
	if engineName == engine.Podman && c.podmanTargets != nil {
		return c.podmanSkipped
	}
	return c.skipped
}

var kCases = []kCase{
	// The literal case of the story: three marked, one running.
	{name: "stop with one running of three", marks: []string{"alpha", "charlie", "echo"}, verb: "Stop", argv: "stop",
		targets: []string{"alpha"}, skipped: skippedLine(2, reasonSkipNotRunning)},
	{name: "start applies to the stopped and the created", marks: []string{"alpha", "charlie", "echo"}, verb: "Start", argv: "start",
		targets: []string{"charlie", "echo"}, skipped: skippedLine(1, reasonSkipNotStopped)},
	{name: "restart applies to the running and the exited", marks: []string{"alpha", "charlie", "echo"}, verb: "Restart", argv: "restart",
		targets: []string{"alpha", "charlie"}, skipped: skippedLine(1, reasonSkipNoRestart)},
	{name: "pause applies to the running", marks: []string{"alpha", "charlie", "echo"}, verb: "Pause", argv: "pause",
		targets: []string{"alpha"}, skipped: skippedLine(2, reasonSkipNotRunning)},
	{name: "resume applies to the paused", marks: []string{"alpha", "charlie", "delta"}, verb: "Resume", argv: "unpause",
		targets: []string{"delta"}, skipped: skippedLine(2, reasonSkipNotPaused)},
	{name: "stop reaches a paused container on Docker only", marks: []string{"alpha", "charlie", "delta"}, verb: "Stop", argv: "stop",
		targets: []string{"alpha", "delta"}, skipped: skippedLine(1, reasonSkipNotRunning),
		podmanTargets: []string{"alpha"}, podmanSkipped: skippedLine(2, reasonSkipNotRunning)},
	{name: "everything applies", marks: []string{"alpha", "bravo", "golf"}, verb: "Stop", argv: "stop",
		targets: []string{"alpha", "bravo", "golf"}},
	{name: "restart of three running", marks: []string{"alpha", "bravo", "golf"}, verb: "Restart", argv: "restart",
		targets: []string{"alpha", "bravo", "golf"}},
}

// ── Criterion 1: the verb picker ────────────────────────────────────────────────────────────

// The buttons are the verbs that apply to at least ONE marked container (lifecycleActions per
// state and engine), and Cancel; Kill is never one of them (PROPOSED: the story does not
// specify a batch Kill). The order is the coder's: the sets are compared.
func TestKOnASelectionOffersTheVerbsThatApplyToAtLeastOneMember(t *testing.T) {
	tests := []struct {
		name          string
		marks         []string
		docker, pod   []string
		podSameAsDock bool
	}{
		{"two running", []string{"alpha", "bravo"}, []string{"Stop", "Restart", "Pause"}, nil, true},
		{"one exited", []string{"charlie"}, []string{"Restart", "Start"}, nil, true},
		{"one created", []string{"echo"}, []string{"Start"}, nil, true},
		{"one paused", []string{"delta"}, []string{"Resume", "Stop"}, []string{"Resume"}, false},
		{"exited and created", []string{"charlie", "echo"}, []string{"Restart", "Start"}, nil, true},
		{"running and dead", []string{"alpha", "foxtrot"}, []string{"Stop", "Restart", "Pause"}, nil, true},
		{"running, exited and paused", []string{"alpha", "charlie", "delta"}, []string{"Stop", "Restart", "Pause", "Start", "Resume"}, nil, true},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installSel(t, shape)
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				want := tt.docker
				if shape.Name == engine.Podman && !tt.podSameAsDock {
					want = tt.pod
				}
				o := &scopeOutcome{}
				m := o.pressScopeKey(t, marked(t, selModel(t), tt.marks...))

				got := slices.Clone(modalOffers(m))
				slices.Sort(got)
				wantSorted := slices.Clone(want)
				slices.Sort(wantSorted)
				if !slices.Equal(got, wantSorted) {
					t.Errorf("K offers %q, want the verbs %q", modalOffers(m), want)
				}
				if slices.Contains(got, "Kill (SIGKILL)") {
					t.Error("K offers Kill for a selection")
				}
				if !strings.Contains(modalText(t, m), nContainers(len(tt.marks))) {
					t.Errorf("the modal does not say how many containers are selected (%s):\n%s", nContainers(len(tt.marks)), modalText(t, m))
				}
			})
		}
		wantNoVerb(t, fake)
	})
}

// With nothing that applies (dead, restarting), K opens no modal, says why at level Warn, and
// asks the engine nothing. The header is greyed by the same computation (Rule 130).
func TestKOnASelectionNothingAppliesToSaysWhy(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installSel(t, shape)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "foxtrot", "juliet")

		if testutil.ShortcutEnabled(m.GetShortcuts(), "K") {
			t.Error("K is lit although no verb applies to the selection")
		}
		m = o.pressScopeKey(t, m)

		if anyModalOpen(m) {
			t.Errorf("K opened a modal %q although no verb applies", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, selNothingApplies)
		wantNothingRan(t, fake, o, m)
		wantSelection(t, m, "foxtrot", "juliet")
	})
}

// ── Criterion 1: the confirmation ───────────────────────────────────────────────────────────

// The confirmation lists ONLY the containers the verb applies to, with their number, and
// `N skipped (reason)` for the others, whose names it does not list. Nothing is said about
// skipped containers when none is.
func TestTheConfirmationListsTheTargetsAndCountsTheSkipped(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range kCases {
			t.Run(c.name, func(t *testing.T) {
				installSel(t, shape)
				o := &scopeOutcome{}
				m := o.walkToConfirmation(t, marked(t, selModel(t), c.marks...), c.verb)
				text := openModalText(t, m)

				targets := c.targetsOn(shape.Name)
				var skippedNames []string
				for _, n := range c.marks {
					if !slices.Contains(targets, n) {
						skippedNames = append(skippedNames, n)
					}
				}
				wantModalNames(t, text, targets, skippedNames)
				if want := nContainers(len(targets)); !strings.Contains(text, want) {
					t.Errorf("the confirmation does not say %q:\n%s", want, text)
				}
				if want := c.skippedOn(shape.Name); want != "" {
					if !strings.Contains(text, want) {
						t.Errorf("the confirmation does not say %q:\n%s", want, text)
					}
				} else if strings.Contains(text, "skipped") {
					t.Errorf("nothing is skipped, and the confirmation says so:\n%s", text)
				}
			})
		}
	})
}

// Cancel is the default of the confirmation: enter on it, esc, and Cancel run nothing and keep
// the selection, and so does Cancel of the verb picker; the engine is never asked, not even for
// the IDs.
func TestCancellingKRunsNothingAndKeepsTheSelection(t *testing.T) {
	marks := []string{"alpha", "bravo", "golf"}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Run("enter on the default of the confirmation", func(t *testing.T) {
			fake := installSel(t, shape)
			o := &scopeOutcome{}
			m := o.walkToConfirmation(t, marked(t, selModel(t), marks...), "Stop")
			m = o.pressEnterOnTheDefault(t, m)
			wantNothingRan(t, fake, o, m)
			wantSelection(t, m, marks...)
			if anyModalOpen(m) {
				t.Error("the confirmation is still open after enter on its default")
			}
		})
		t.Run("esc on the confirmation", func(t *testing.T) {
			fake := installSel(t, shape)
			o := &scopeOutcome{}
			m := o.walkToConfirmation(t, marked(t, selModel(t), marks...), "Stop")
			m = o.pressEsc(t, m)
			wantNothingRan(t, fake, o, m)
			wantSelection(t, m, marks...)
			if anyModalOpen(m) {
				t.Error("the confirmation is still open after esc")
			}
		})
		t.Run("esc on the verb picker", func(t *testing.T) {
			fake := installSel(t, shape)
			o := &scopeOutcome{}
			m := o.pressScopeKey(t, marked(t, selModel(t), marks...))
			m = o.pressEsc(t, m)
			wantNothingRan(t, fake, o, m)
			wantSelection(t, m, marks...)
		})
		t.Run("a pick that arrives after a cancel acts on nothing", func(t *testing.T) {
			fake := installSel(t, shape, verbsOnFull("stop", selRowsNamed(marks...)...)...)
			o := &scopeOutcome{}
			m := o.walkToConfirmation(t, marked(t, selModel(t), marks...), "Stop")
			m = o.pressEsc(t, m)
			m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Label: "Stop"})
			m = o.pump(t, m, cmd)
			m, cmd = step(t, m, sharedcomponents.ConfirmModalYesMsg{})
			m = o.pump(t, m, cmd)
			wantNothingRan(t, fake, o, m)
			wantSelection(t, m, marks...)
		})
	})
}

// ── Criterion 1 and 4: what runs ────────────────────────────────────────────────────────────

// The verb acts on the applicable members only, by FULL ID (ONE `ps -a -q --no-trunc`), in the
// order of the table, one bare `<verb> <64 hex>` each and nothing else; the bilan is OC-52's; and
// the selection is gone afterwards (criterion 4), the skipped containers' marks included.
func TestTheVerbActsOnTheApplicableMembersByFullIDAndClearsTheSelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range kCases {
			t.Run(c.name, func(t *testing.T) {
				targetRows := selRowsNamed(c.targetsOn(shape.Name)...)
				fake := installSel(t, shape, verbsOnFull(c.argv, targetRows...)...)
				o := &scopeOutcome{}

				m := o.runSelection(t, marked(t, selModel(t), c.marks...), c.verb)

				wantJournal(t, fake, journalOnFull(c.argv, targetRows...)...)
				if n := resolveCalls(fake); n != 1 {
					t.Errorf("the full IDs were read %d times, want one `ps -a -q --no-trunc`", n)
				}
				for _, argv := range engineJournal(fake) {
					if len(argv) != 2 || len(argv[1]) != 64 {
						t.Errorf("lifecycle argv %q: want `<verb> <64 hex>`, nothing else", argv)
					}
				}
				if len(o.requests) != 1 || o.requests[0].Verb != batchVerbOf(c.argv) || !slices.Equal(o.requests[0].Targets, targetsOf(targetRows)) {
					t.Errorf("requests = %+v, want ONE batch of %q on %+v", o.requests, c.argv, targetsOf(targetRows))
				}
				footerIsExactly(t, m, sharedcomponents.LevelInfo, bilanOf(pastOf(c.argv), targetRows))
				wantSelection(t, m) // cleared
				if _, ok := selectedHeader(m); ok {
					t.Error("the header still says how many containers are selected")
				}
			})
		}
	})
}

// batchVerbOf is the OC-52 verb of an engine verb.
func batchVerbOf(argv string) docker.BatchVerb { return docker.BatchVerb(argv) }

// One marked container is a selection of one: K acts on IT, not on the row under the cursor.
func TestAnyMarkBeatsTheRowUnderTheCursor(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installSel(t, shape, verbsOnFull("start", selRowsNamed("charlie")...)...)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "charlie")
		m = selectNamed(t, m, "alpha") // a running row, which has its own OC-29 modal

		m = o.pressScopeKey(t, m)
		if got := slices.Clone(modalOffers(m)); !slices.Contains(got, "Start") || slices.Contains(got, "Pause") {
			t.Fatalf("K offers %q: it must be the verbs of the marked container (exited), not of the row under the cursor", got)
		}
		m = o.pickLabel(t, m, "Start")
		m = o.affirm(t, m)
		o.finish(t, m)

		wantJournal(t, fake, journalOnFull("start", selRowsNamed("charlie")...)...)
	})
}

// The selection beats the Compose scope of OC-53: no `This container`, no `All N containers`.
func TestASelectionBeatsTheProjectScope(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		o := &scopeOutcome{}
		m := marked(t, scopeModel(t), "api", "cache")
		m = selectNamed(t, m, "db") // a container of the project `shop`, with three others

		m = o.pressScopeKey(t, m)

		if m.choiceModal == nil {
			t.Fatalf("K opened no modal; footer = %q", m.footer.Text())
		}
		for _, label := range modalOffers(m) {
			if label == thisContainer || strings.HasPrefix(label, "All ") {
				t.Errorf("K offers %q: the scope of the project must not be asked with a selection", label)
			}
		}
		if strings.Contains(modalText(t, m), scopeProject) {
			t.Errorf("the modal speaks of the project:\n%s", modalText(t, m))
		}
	})
}

// With NO selection (a mark set then removed), K is what OC-29 and OC-53 made it.
func TestWithoutASelectionKIsTheModalOfTheRow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "charlie")
		m = markNamed(t, m, "charlie") // unmarked again
		m = selectNamed(t, m, "alpha")
		if m.containerTable.MarkCount() != 0 {
			t.Fatal("setup: the mark is still there")
		}

		m = o.pressScopeKey(t, m)

		want := []string{"Stop", "Restart", "Pause", "Kill (SIGKILL)"}
		if got := modalOffers(m); !slices.Equal(got, want) {
			t.Errorf("K on a running row offers %q, want %q (OC-29)", got, want)
		}
		if !strings.Contains(modalText(t, m), "'alpha'") {
			t.Errorf("the OC-29 modal does not name the row:\n%s", modalText(t, m))
		}
	})
}

// ── The members are frozen when K opens ────────────────────────────────────────────────────

// The 2 s refresh arrives while the modals are open: a state changes, a container leaves the list,
// another appears. The batch acts on the members the user was shown, by the IDs it was shown.
func TestTheMembersAreFrozenWhenKOpens(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		frozen := selRowsNamed("alpha", "bravo")
		newcomer := scopeCtr("d0d0d0d0d0d0", "zulu", "running", "")
		fake := installScopeWith(t, shape, psFull(append(selRows(), newcomer)...), verbsOnFull("stop", frozen...)...)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, marked(t, selModel(t), "alpha", "bravo", "charlie"))

		// alpha changed state, charlie is gone, zulu is new (and not marked).
		changed := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "alpha", "exited", ""),
			scopeCtr("b2b2b2b2b2b2", "bravo", "running", ""),
			newcomer,
		}
		m = feed(t, m, ContainersListMsg{Containers: changed})
		m = o.pickLabel(t, m, "Stop")
		m = feed(t, m, ContainersListMsg{Containers: changed})
		m = o.affirm(t, m)
		m = o.finish(t, m)

		wantJournal(t, fake, journalOnFull("stop", frozen...)...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 2 of 2")
	})
}

// A member the engine no longer holds when the IDs are read is never asked for by its short ID
// (DEVDESK-949) and is reported `already gone`, as OC-53 does.
func TestAMarkedContainerTheEngineLostIsAlreadyGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		survivors := selRowsNamed("alpha", "golf")
		without := slices.DeleteFunc(selRows(), func(c docker.Container) bool { return c.Name == "bravo" })
		fake := installScopeWith(t, shape, psFull(without...), verbsOnFull("stop", survivors...)...)
		o := &scopeOutcome{}

		m := o.runSelection(t, marked(t, selModel(t), "alpha", "bravo", "golf"), "Stop")

		wantJournal(t, fake, journalOnFull("stop", survivors...)...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 3 of 3 — 1 already gone")
	})
}

// A failure of one target is OC-52's bilan, and the selection is gone all the same: the batch
// was launched.
func TestAPartialFailureIsTheBilanOfTheBatchAndTheSelectionIsGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := selRowsNamed("alpha", "bravo", "golf")
		exchanges := append(verbsOnFull("restart", rows[0], rows[2]),
			refusedOn("restart", rows[1]))
		fake := installSel(t, shape, exchanges...)
		o := &scopeOutcome{}

		m := o.runSelection(t, marked(t, selModel(t), "alpha", "bravo", "golf"), "Restart")

		wantJournal(t, fake, journalOnFull("restart", rows...)...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Restarted 2 of 3 — 'bravo' could not be restarted")
		wantSelection(t, m)
	})
}

// ── Names ──────────────────────────────────────────────────────────────────────────────────

var andMore = regexp.MustCompile(`and \d+ more`)

// A long list is cut with `and N more` (never the whole 25), and the count is the real one.
func TestALongSelectionIsListedWithAndMore(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := manyRunning(25)
		installScopeWith(t, shape, psFull(rows...))
		o := &scopeOutcome{}
		names := namesOf(rows)
		m := o.walkToConfirmation(t, marked(t, selModel(t, rows...), names...), "Stop")
		text := openModalText(t, m)

		if !andMore.MatchString(text) {
			t.Errorf("a selection of 25 is not cut with `and N more`:\n%s", text)
		}
		if !strings.Contains(text, nContainers(25)) {
			t.Errorf("the confirmation does not say %s:\n%s", nContainers(25), text)
		}
		if strings.Contains(text, names[24]) {
			t.Errorf("the last of 25 names is listed:\n%s", text)
		}
	})
}

// manyRunning is n running containers named c00, c01, ... in list order.
func manyRunning(n int) []docker.Container {
	rows := make([]docker.Container, 0, n)
	for i := range n {
		rows = append(rows, scopeCtr(fmt.Sprintf("%012x", 0xabc000+i), fmt.Sprintf("c%03d", i), "running", ""))
	}
	return rows
}

// A name is engine text: neither modal draws a terminal sequence or a bidi control.
func TestAHostileNameIsMadePrintableInBothModals(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		rows := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "web\x1b[31m", "running", ""),
			scopeCtr("b2b2b2b2b2b2", "dbase\u202e", "running", ""),
		}
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, marked(t, selModel(t, rows...), rows[0].Name, rows[1].Name))
		assertTame(t, "verb picker", m.choiceModal.View())

		m = o.pickLabel(t, m, "Stop")
		assertTame(t, "confirmation", openModalTextRaw(t, m))
	})
}

// openModalTextRaw is the open modal as drawn, with its style, whatever its type.
func openModalTextRaw(t *testing.T, m Model) string {
	t.Helper()
	switch {
	case m.choiceModal != nil:
		return m.choiceModal.View()
	case m.confirmModal != nil:
		return m.confirmModal.View()
	}
	t.Fatalf("no modal is open; footer = %q", m.footer.Text())
	return ""
}
