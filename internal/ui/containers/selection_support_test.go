package containers

import (
	"fmt"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870): `K` and `D` act on the containers MARKED with Space (OC-56). Helpers shared
// by the selection_*_test.go files.
//
// WHAT THE CODE IS EXPECTED TO DO (all of it is red today: `K` and `D` read the row under the
// cursor, or the Compose project of that row, and never the marks). What the story fixes is
// written as such; what it leaves open is marked PROPOSED and listed in the report. The words
// that are proposals are the constants below, so the answer to a question changes one line.
//
//   - PRIORITY: a non-empty selection beats the Compose scope of OC-53, which beats the row of
//     OC-29/OC-25. An empty selection leaves every behaviour of those stories as it was.
//   - `K` with a selection opens a ChoiceModal (the verb picker) whose buttons are the verbs that
//     apply to at least ONE selected container, whatever the filters hide, and Cancel. The
//     members are the marked containers of the list in memory at that moment, FROZEN there.
//     Kill is never offered for a selection (PROPOSED).
//   - The pick of a verb opens the confirmation: it lists ONLY the containers the verb applies
//     to (names, count) and `N skipped (<reason>)` for the others, whose names it does not list;
//     Cancel is the default. Picking its one action reads the FULL IDs with ONE
//     `ps -a -q --no-trunc` (docker.ResolveContainerIDs, the machinery of OC-53: fail closed,
//     ProjectResolvedMsg, m.reading, esc) and starts ONE batch of OC-52 on the applicable members.
//   - `D` with a selection opens ONE confirmation (Cancel by default) that lists the names and the
//     count; the batch is docker.BatchDelete: `stop <id>` then `rm <id>` per target, never `-f`.
//   - The selection is cleared (ClearMarks) when the batch is LAUNCHED, never before: a cancel, a
//     refusal, a failed read leave it as it was.
//   - A selection that cannot be read (MarkCount() != len(Marked()): the engine is down) is
//     refused with one fixed sentence and nothing runs.
//   - `P` ignores the selection.
//
// A confirmation is read through helpers that accept a ChoiceModal (one action button, then
// Cancel) or a ConfirmModal (Yes/No): the type of the second modal is the coder's.
//
// The engine is the test binary answering as docker or podman (fakecli, strict) on both engines.
// No test calls t.Parallel (the engine, the working directory and the seams are global).

// PROPOSED sentences and words. One constant each, so a decision changes one line.
const (
	// selNothingApplies is the Warn of `K` when no verb applies to any marked container.
	selNothingApplies = "No action applies to the selected containers"
	// selUnresolved is the Warn of `K` and `D` when the marks cannot be matched to the list in
	// memory (MarkCount() != len(Marked())), the architecture note asks for a fixed sentence.
	selUnresolved = "The selected containers cannot be read right now — nothing was done"
	// selReading is the status while the full IDs of a selection are read (the project one names
	// the project).
	selReading = "Reading the selected containers…"

	// The reasons after `N skipped (...)`. The three of the story's family are the criterion's
	// own wording for Stop and Pause (`not running`); Start and Resume are proposed after it.
	reasonSkipNotRunning = "not running"
	reasonSkipNotStopped = "not stopped"
	reasonSkipNotPaused  = "not paused"
	// Restart applies to a running or a stopped container (lifecycleActions): the rest is
	// skipped, and no single word of the family says why.
	reasonSkipNoRestart = "not running or stopped"
	// reasonSkipBusy is a marked container an action already runs on.
	reasonSkipBusy = "busy"
)

// skippedLine is the line of a confirmation for the containers a verb does not apply to.
func skippedLine(n int, reason string) string { return fmt.Sprintf("%d skipped (%s)", n, reason) }

// hiddenLine is what the modal and the footer say about the marked rows a filter hides.
func hiddenLine(n int) string {
	if n == 1 {
		return "1 selected row hidden by the filter"
	}
	return fmt.Sprintf("%d selected rows hidden by the filter", n)
}

// nContainers is `1 container`, `3 containers`.
func nContainers(n int) string {
	if n == 1 {
		return "1 container"
	}
	return fmt.Sprintf("%d containers", n)
}

// selRows are the containers of the selection tests: no project, one of every state that
// changes what a verb applies to. Their names are in alphabetical order, which is also the order
// of the list and of the table, so "list order" and "table order" are one thing. No name is a
// substring of another, or of a word a modal draws.
func selRows() []docker.Container {
	return []docker.Container{
		scopeCtr("a1a1a1a1a1a1", "alpha", "running", ""),
		scopeCtr("b2b2b2b2b2b2", "bravo", "running", ""),
		scopeCtr("c3c3c3c3c3c3", "charlie", "exited", ""),
		scopeCtr("d4d4d4d4d4d4", "delta", "paused", ""),
		scopeCtr("e5e5e5e5e5e5", "echo", "created", ""),
		scopeCtr("f6f6f6f6f6f6", "foxtrot", "dead", ""),
		scopeCtr("a7a7a7a7a7a7", "golf", "running", ""),
		scopeCtr("b8b8b8b8b8b8", "hotel", "exited", ""),
		scopeCtr("c9c9c9c9c9c9", "juliet", "restarting", ""),
	}
}

// selRowsNamed returns the rows called names, in the order of selRows (the order of the table).
func selRowsNamed(names ...string) []docker.Container {
	var out []docker.Container
	for _, r := range selRows() {
		if slices.Contains(names, r.Name) {
			out = append(out, r)
		}
	}
	return out
}

// selModel is the view holding rows (selRows by default) with every state filter on.
func selModel(t *testing.T, rows ...docker.Container) Model {
	t.Helper()
	if len(rows) == 0 {
		rows = selRows()
	}
	return activityModel(t, 160, rows...)
}

// marked marks the containers called names, with Space, the way the user does. The first-use tip
// is spent first so the footer stays as the action leaves it.
func marked(t *testing.T, m Model, names ...string) Model {
	t.Helper()
	m.markTipShown = true
	for _, n := range names {
		m = markNamed(t, m, n)
	}
	if got := m.containerTable.MarkCount(); got != len(names) {
		t.Fatalf("setup: %d containers marked, want %d", got, len(names))
	}
	return m
}

// installSel puts the engine on PATH: `ps -a -q --no-trunc` answers the full IDs of selRows.
func installSel(t *testing.T, shape engine.Shape, extra ...fakecli.Exchange) *fakecli.Fake {
	t.Helper()
	return installScopeWith(t, shape, psFull(selRows()...), extra...)
}

// openModalText is the open modal as drawn, without style, whatever its type.
func openModalText(t *testing.T, m Model) string {
	t.Helper()
	switch {
	case m.choiceModal != nil:
		return ansi.Strip(m.choiceModal.View())
	case m.confirmModal != nil:
		return ansi.Strip(m.confirmModal.View())
	}
	t.Fatalf("no modal is open; footer = %q (%v)", m.footer.Text(), m.footer.Level())
	return ""
}

// anyModalOpen reports whether a modal of either type is open.
func anyModalOpen(m Model) bool { return m.choiceModal != nil || m.confirmModal != nil }

// affirmStep answers the open confirmation the way a user does and returns the Cmd of the
// answer: its one action button when it is a ChoiceModal (it must offer exactly one, then
// Cancel), Yes when it is a ConfirmModal.
func affirmStep(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	switch {
	case m.choiceModal != nil:
		choices := m.choiceModal.Choices()
		if len(choices) != 1 {
			t.Fatalf("the confirmation offers %q, want exactly one action and Cancel", choices)
		}
		return pickInModal(t, m, choices[0])
	case m.confirmModal != nil:
		return step(t, m, sharedcomponents.ConfirmModalYesMsg{})
	}
	t.Fatalf("no confirmation is open; footer = %q (%v)", m.footer.Text(), m.footer.Level())
	return m, nil
}

// affirm is affirmStep with every command it returns answered.
func (o *scopeOutcome) affirm(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := affirmStep(t, m)
	return o.pump(t, m, cmd)
}

// pressDelete presses D and lets every command it returns answer.
func (o *scopeOutcome) pressDelete(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := step(t, m, testutil.Key(keymap.Delete))
	return o.pump(t, m, cmd)
}

// pressEnterOnTheDefault presses enter on the open modal without moving the focus: the default
// button must be the one that does nothing (Cancel, or No).
func (o *scopeOutcome) pressEnterOnTheDefault(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := step(t, m, testutil.Key("enter"))
	return o.pump(t, m, cmd)
}

// pressEsc presses esc and lets every command it returns answer.
func (o *scopeOutcome) pressEsc(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := step(t, m, testutil.Key("esc"))
	return o.pump(t, m, cmd)
}

// walkToConfirmation presses K and picks verb: the confirmation of the verb is open.
func (o *scopeOutcome) walkToConfirmation(t *testing.T, m Model, verb string) Model {
	t.Helper()
	m = o.pressScopeKey(t, m)
	if m.choiceModal == nil {
		t.Fatalf("K opened no verb modal on a selection; footer = %q (%v)", m.footer.Text(), m.footer.Level())
	}
	m = o.pickLabel(t, m, verb)
	if !anyModalOpen(m) {
		t.Fatalf("picking %q opened no confirmation; footer = %q (%v)", verb, m.footer.Text(), m.footer.Level())
	}
	return m
}

// runSelection walks K, the verb and the confirmation, and runs the batch to its end.
func (o *scopeOutcome) runSelection(t *testing.T, m Model, verb string) Model {
	t.Helper()
	m = o.walkToConfirmation(t, m, verb)
	m = o.affirm(t, m)
	return o.finish(t, m)
}

// runDelete walks D and its confirmation, and runs the batch to its end.
func (o *scopeOutcome) runDelete(t *testing.T, m Model) Model {
	t.Helper()
	m = o.pressDelete(t, m)
	if !anyModalOpen(m) {
		t.Fatalf("D opened no confirmation on a selection; footer = %q (%v)", m.footer.Text(), m.footer.Level())
	}
	m = o.affirm(t, m)
	return o.finish(t, m)
}

// wantNothingRan fails when the engine was asked anything (the reads of the list excepted), when a
// batch or a read of IDs is under way, or when the registry got a run.
func wantNothingRan(t *testing.T, fake *fakecli.Fake, o *scopeOutcome, m Model) {
	t.Helper()
	wantNoVerb(t, fake)
	if n := resolveCalls(fake); n != 0 {
		t.Errorf("the full IDs were read %d times, want none", n)
	}
	if o.run != nil || m.batch != nil || m.reading != nil || len(o.requests) != 0 {
		t.Errorf("something started: run %v, batch %v, reading %v, requests %d", o.run != nil, m.batch != nil, m.reading != nil, len(o.requests))
	}
}

// wantSelection fails unless exactly names are marked.
func wantSelection(t *testing.T, m Model, names ...string) {
	t.Helper()
	var got []string
	for _, c := range m.containerTable.Marked() {
		got = append(got, c.Name)
	}
	want := slices.Clone(names)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) || m.containerTable.MarkCount() != len(names) {
		t.Errorf("marked = %q (count %d), want exactly %q", got, m.containerTable.MarkCount(), want)
	}
}

// pastOf is the past tense the bilan of a verb starts with.
func pastOf(argv string) string {
	for _, w := range lifecycleWords {
		if w.verb == argv {
			return w.past
		}
	}
	return ""
}

// bilanOf is the footer of a batch that did everything: OC-52's line for one container, `<Past> n
// of n` for several.
func bilanOf(past string, rows []docker.Container) string {
	if len(rows) == 1 {
		return sharedcomponents.SuccessLine(past, sharedcomponents.ItemContainer, rows[0].Name)
	}
	return fmt.Sprintf("%s %d of %d", past, len(rows), len(rows))
}

// refusedOn is the exchange of `<verb> <full id>` that the engine refuses, with words that must
// never reach the screen.
func refusedOn(verb string, row docker.Container) fakecli.Exchange {
	return fakecli.Exchange{
		Args:  []string{verb, fullOf(row.ID)},
		Reply: fakecli.Reply{Exit: 1, Stderr: "Error: ENGINE WORDS THAT MUST NOT SHOW\n"},
	}
}
