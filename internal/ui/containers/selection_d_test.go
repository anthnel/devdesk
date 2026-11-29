package containers

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-55 (DEVDESK-870), criteria 2, 4 and 6 for `D`: one confirmation that lists the names and the
// count, Cancel by default; the running containers are stopped then deleted by FULL ID, never
// forced (OC-22); the bilan is OC-52's and the selection is gone.

// selDeleteJournal is `stop <id>` then `rm <id>` per target, in the order of the table (BatchDelete).
func selDeleteJournal(rows ...docker.Container) [][]string {
	var out [][]string
	for _, r := range rows {
		out = append(out, []string{"stop", fullOf(r.ID)}, []string{"rm", fullOf(r.ID)})
	}
	return out
}

// selDeleteExchanges answers the pair of every target with success.
func selDeleteExchanges(rows ...docker.Container) []fakecli.Exchange {
	var out []fakecli.Exchange
	for _, r := range rows {
		out = append(out, verbsOnFull("stop", r)...)
		out = append(out, verbsOnFull("rm", r)...)
	}
	return out
}

// D lists the marked containers, in every state, and their number; the running ones are said to
// be stopped first. Cancel is the default.
func TestDOnASelectionListsTheNamesAndTheCount(t *testing.T) {
	marks := []string{"alpha", "charlie", "echo"}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installSel(t, shape)
		o := &scopeOutcome{}
		m := o.pressDelete(t, marked(t, selModel(t), marks...))
		if !anyModalOpen(m) {
			t.Fatalf("D opened no confirmation on a selection; footer = %q (%v)", m.footer.Text(), m.footer.Level())
		}
		text := openModalText(t, m)

		wantModalNames(t, text, marks, []string{"bravo", "delta", "foxtrot", "golf"})
		if !strings.Contains(text, nContainers(3)) {
			t.Errorf("the confirmation does not say %s:\n%s", nContainers(3), text)
		}
		if l := strings.ToLower(text); !strings.Contains(l, "running") || !strings.Contains(l, "stop") {
			t.Errorf("the confirmation does not say that the running container is stopped first:\n%s", text)
		}

		m = o.pressEnterOnTheDefault(t, m)
		wantNothingRan(t, fake, o, m)
		wantSelection(t, m, marks...)
	})
}

// A long selection is cut with `and N more`.
func TestDOnALongSelectionIsCut(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := manyRunning(25)
		installScopeWith(t, shape, psFull(rows...))
		o := &scopeOutcome{}
		m := o.pressDelete(t, marked(t, selModel(t, rows...), namesOf(rows)...))
		text := openModalText(t, m)
		if !andMore.MatchString(text) || !strings.Contains(text, nContainers(25)) || strings.Contains(text, rows[24].Name) {
			t.Errorf("a selection of 25 is not listed as a cut list with its count:\n%s", text)
		}
	})
}

// The batch is a delete: `stop <id>` then `rm <id>` for each marked container, by FULL ID, in the
// order of the table, never forced; one `ps -a -q --no-trunc`; the bilan is OC-52's; the selection
// is gone.
func TestDOnASelectionStopsThenRemovesEachByFullID(t *testing.T) {
	marks := []string{"alpha", "charlie", "delta"}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := selRowsNamed(marks...)
		fake := installSel(t, shape, selDeleteExchanges(rows...)...)
		o := &scopeOutcome{}

		m := o.runDelete(t, marked(t, selModel(t), marks...))

		wantJournal(t, fake, selDeleteJournal(rows...)...)
		if n := resolveCalls(fake); n != 1 {
			t.Errorf("the full IDs were read %d times, want one", n)
		}
		for _, argv := range engineJournal(fake) {
			if len(argv) != 2 || len(argv[1]) != 64 || (argv[0] != "stop" && argv[0] != "rm") {
				t.Errorf("argv %q: want `stop <64 hex>` or `rm <64 hex>`, never -f, never a volume", argv)
			}
		}
		if len(o.requests) != 1 || o.requests[0].Verb != docker.BatchDelete || !slices.Equal(o.requests[0].Targets, targetsOf(rows)) {
			t.Errorf("requests = %+v, want ONE delete batch on %+v", o.requests, targetsOf(rows))
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 3 of 3")
		wantSelection(t, m)
	})
}

// A selection of one marked container deletes IT, whatever row the cursor is on.
func TestDDeletesTheMarkedContainerNotTheRowUnderTheCursor(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := selRowsNamed("charlie")
		fake := installSel(t, shape, selDeleteExchanges(rows...)...)
		o := &scopeOutcome{}
		m := selectNamed(t, marked(t, selModel(t), "charlie"), "alpha")

		o.runDelete(t, m)

		wantJournal(t, fake, selDeleteJournal(rows...)...)
	})
}

// One container refuses its removal: the others are processed, the bilan is OC-52's, the engine's
// words are nowhere, and the selection is gone.
func TestDPartialFailureIsTheBilanOfTheBatch(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := selRowsNamed("alpha", "bravo", "golf")
		var exchanges []fakecli.Exchange
		exchanges = append(exchanges, selDeleteExchanges(rows[0], rows[2])...)
		exchanges = append(exchanges, verbsOnFull("stop", rows[1])...)
		exchanges = append(exchanges, refusedOn("rm", rows[1]))
		fake := installSel(t, shape, exchanges...)
		o := &scopeOutcome{}

		m := o.runDelete(t, marked(t, selModel(t), "alpha", "bravo", "golf"))

		wantJournal(t, fake, selDeleteJournal(rows...)...)
		if text := m.footer.Text(); !strings.HasPrefix(text, "Deleted 2 of 3") || !strings.Contains(text, "'bravo'") || strings.Contains(text, "ENGINE WORDS") {
			t.Errorf("footer = %q, want OC-52's bilan `Deleted 2 of 3 — 'bravo' could not be deleted...`", text)
		}
		wantSelection(t, m)
	})
}

// The row is what D opened on before, with no selection (OC-25): a running container still gets
// `Stop and delete`, one Cmd, no OC-52 batch.
func TestDWithoutASelectionIsStillTheModalOfTheRow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		o := &scopeOutcome{}
		m := o.pressDelete(t, selectNamed(t, selModel(t), "alpha"))
		if got := modalOffers(m); !slices.Equal(got, []string{choiceStopAndDelete}) {
			t.Errorf("D on a running row offers %q, want [%q]", got, choiceStopAndDelete)
		}
	})
}

// A hostile name is drawn tame in the confirmation of D.
func TestDHostileNamesAreMadePrintable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		rows := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "web\x1b[31m", "running", ""),
			scopeCtr("b2b2b2b2b2b2", "dbase\u202e", "exited", ""),
		}
		o := &scopeOutcome{}
		m := o.pressDelete(t, marked(t, selModel(t, rows...), rows[0].Name, rows[1].Name))
		assertTame(t, "confirmation of D", openModalTextRaw(t, m))
	})
}
