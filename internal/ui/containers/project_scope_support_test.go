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
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-53 (DEVDESK-868): `K` on a container of a Compose project offers a scope (`This container`
// or `All N containers of '<project>'`), then Stop, Restart or Start on the whole project, as one
// batch of OC-52. Helpers shared by the project_scope_*_test.go files.
//
// WHAT THE CODE IS EXPECTED TO DO (all of it is red today: `K` opens the OC-29 modal whatever the
// project). The proposals the story leaves open are marked PROPOSED and listed in the report; the
// argv of the resolution is one constant (scopeResolveArgv) so the answer to that question
// changes one line here.
//
//   - K on a row whose Project is not empty and equal (exactly, case included) to the Project of at
//     least one OTHER container of the list in memory opens a ChoiceModal whose buttons are
//     `This container` and `All N containers of '<Printable project>'`, then Cancel (the default).
//     N counts the members of the whole list, in every state, whatever the state filters hide.
//     The modal names the members (at most 8, then `and M more`). The members are FROZEN there.
//   - `This container` goes on to the OC-29 modal of the row, byte for byte as without a project.
//   - `All N` opens a second ChoiceModal (PROPOSED: it is the confirmation, Cancel by default) with
//     `Stop`, `Restart`, `Start` that names the project, the count and the members again.
//   - The verb sends ONE BatchActionRequestMsg{Verb, Targets} whose Targets are the frozen members
//     in list order, with their FULL IDs (64 hex, DEVDESK-949), read by ONE `ps -a -q --no-trunc`
//     in a Cmd (PROPOSED), never by name, never with the project in an argv.
//   - A pressed K while a lot runs says batchBusyMessage; a busy row says busyMessage.
//
// The engine is the test binary answering as docker or podman (fakecli, strict) on both engines.
// No test calls t.Parallel (the engine, the working directory and the seams are global).

// scopeResolveArgv is the one call that turns the frozen short IDs into full IDs (PROPOSED: the
// `ps` OC-22 and OC-25 already use and probed on both engines, internal/docker ResolveContainerIDs).
var scopeResolveArgv = []string{"ps", "-a", "-q", "--no-trunc"}

const (
	scopeProject  = "shop"
	thisContainer = "This container"
)

// fullOf is the 64-hex ID whose first 12 characters are short, as `ps --no-trunc` prints it.
func fullOf(short string) string { return short + strings.Repeat(short[:4], 13) }

// scopeCtr is a running container of a project ("" for none).
func scopeCtr(short, name, state, project string) docker.Container {
	return docker.Container{ID: short, Name: name, Image: "busybox", State: state, Project: project}
}

// shopMembers are the four containers of `shop`, in list order, which is also name order, so
// "the order of the list" and "the order of the table" are the same thing.
func shopMembers() []docker.Container {
	return []docker.Container{
		scopeCtr("a1a1a1a1a1a1", "api", "running", scopeProject),
		scopeCtr("b2b2b2b2b2b2", "cache", "exited", scopeProject),
		scopeCtr("c3c3c3c3c3c3", "db", "paused", scopeProject),
		scopeCtr("d4d4d4d4d4d4", "web", "running", scopeProject),
	}
}

// elsewhere are the rows that are NOT members of `shop`: another project, the same word in
// another case, the same word with a trailing space, and no project. None of the names is a
// substring of anything else on screen.
func elsewhere() []docker.Container {
	return []docker.Container{
		scopeCtr("e5e5e5e5e5e5", "zeta", "running", "blog"),
		scopeCtr("f6f6f6f6f6f6", "omega", "running", "Shop"),
		scopeCtr("a7a7a7a7a7a7", "solo", "running", ""),
		scopeCtr("b8b8b8b8b8b8", "trail", "running", scopeProject+" "),
	}
}

func scopeRows() []docker.Container { return append(shopMembers(), elsewhere()...) }

// scopeModel is the view holding rows with every state filter on.
func scopeModel(t *testing.T, rows ...docker.Container) Model {
	t.Helper()
	if len(rows) == 0 {
		rows = scopeRows()
	}
	return activityModel(t, 160, rows...)
}

// scopeModelDefaultFilter is the view as it opens: only the running containers are on screen.
func scopeModelDefaultFilter(t *testing.T, rows ...docker.Container) Model {
	t.Helper()
	return feed(t, newTestModel(t), ContainersListMsg{Containers: rows})
}

// psFull is the answer of `ps -a -q --no-trunc` for rows, newest first (the reverse of the list,
// so a join by position fails).
func psFull(rows ...docker.Container) string {
	var b strings.Builder
	for i := len(rows) - 1; i >= 0; i-- {
		b.WriteString(fullOf(rows[i].ID) + "\n")
	}
	return b.String()
}

// installScope puts the engine on PATH. `ps -a -q --no-trunc` answers the full IDs of rows (the
// list as a whole when none is given); the listing the view issues on its own answers nothing; a
// verb nobody declared fails the test.
func installScope(t *testing.T, shape engine.Shape, extra ...fakecli.Exchange) *fakecli.Fake {
	t.Helper()
	return installScopeWith(t, shape, psFull(scopeRows()...), extra...)
}

// installScopeWith is installScope with the exact text `ps -a -q --no-trunc` prints.
func installScopeWith(t *testing.T, shape engine.Shape, psOut string, extra ...fakecli.Exchange) *fakecli.Fake {
	t.Helper()
	resolve := fakecli.Exchange{Args: scopeResolveArgv, Reply: fakecli.Reply{Stdout: psOut}}
	return installEngine(t, shape, append([]fakecli.Exchange{resolve}, extra...)...)
}

// verbsOnFull answers `<verb> <full id>` with success for each frozen member.
func verbsOnFull(verb string, rows ...docker.Container) []fakecli.Exchange {
	var out []fakecli.Exchange
	for _, r := range rows {
		out = append(out, verbOK(verb, fullOf(r.ID)))
	}
	return out
}

// journalOnFull is the argv the engine must have received: `<verb> <full id>`, in list order.
func journalOnFull(verb string, rows ...docker.Container) [][]string {
	var out [][]string
	for _, r := range rows {
		out = append(out, []string{verb, fullOf(r.ID)})
	}
	return out
}

// allLabel is the second button of the scope modal.
func allLabel(n int, project string) string {
	return fmt.Sprintf("All %d containers of '%s'", n, sharedcomponents.Printable(project))
}

// resolveCalls counts the `ps -a -q --no-trunc` the engine received.
func resolveCalls(fake *fakecli.Fake) int {
	n := 0
	for _, inv := range fake.Invocations() {
		if slices.Equal(inv.Args, scopeResolveArgv) {
			n++
		}
	}
	return n
}

// scopeOutcome is what a flow of keys, modals and commands produced besides the model: every
// BatchActionRequestMsg that went through Update, and the run the router would have registered.
type scopeOutcome struct {
	requests []BatchActionRequestMsg
	run      *batchRun
}

// pump hands every message of cmd back to Update the way the runtime does, and every command
// Update returns after it. A jobs.StartMsg is registered in a registry (what the router does) and
// its Work is NOT started: the caller decides (finish). Refresh and footer timers are dropped.
func (o *scopeOutcome) pump(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	return o.pumpDepth(t, m, cmd, 0)
}

func (o *scopeOutcome) pumpDepth(t *testing.T, m Model, cmd tea.Cmd, depth int) Model {
	t.Helper()
	if cmd == nil || depth > 8 {
		return m
	}
	for _, msg := range testutil.Msgs(cmd) {
		switch msg := msg.(type) {
		case jobs.StartMsg:
			if o.run != nil {
				t.Fatal("a second run was started")
			}
			reg := jobs.New()
			id := reg.Start(msg.Run)
			if msg.Cancel != nil {
				reg.AttachRun(id, msg.Cancel)
			}
			m = feed(t, m, jobs.ChangedMsg{Runs: reg.Snapshot()})
			o.run = &batchRun{reg: reg, id: id, start: msg}
			continue
		case ProjectResolvedMsg:
			// The validated answer carries the request the view hands to the batch directly (no
			// message in between): it counts as a request only if it started the run (an answer the
			// view drops starts none).
			hadRun := o.run != nil
			var next tea.Cmd
			m, next = step(t, m, msg)
			m = o.pumpDepth(t, m, next, depth+1)
			if !hadRun && o.run != nil {
				o.requests = append(o.requests, msg.Request)
			}
			continue
		case BatchActionRequestMsg:
			o.requests = append(o.requests, msg)
		default:
			if refreshOrTimer(msg) {
				continue
			}
		}
		var next tea.Cmd
		m, next = step(t, m, msg)
		m = o.pumpDepth(t, m, next, depth+1)
	}
	return m
}

// finish drives the registered run to its end (every target's Cmd, the engine is asked here).
func (o *scopeOutcome) finish(t *testing.T, m Model) Model {
	t.Helper()
	if o.run == nil {
		t.Fatalf("no run was started; footer = %q (%v)", m.footer.Text(), m.footer.Level())
	}
	return runToTheEnd(t, m, *o.run)
}

// pressScopeKey presses K and lets every command it returns answer.
func (o *scopeOutcome) pressScopeKey(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressKey(t, m)
	return o.pump(t, m, cmd)
}

// pickLabel presses enter on the button called label of the open modal and lets the answer run.
func (o *scopeOutcome) pickLabel(t *testing.T, m Model, label string) Model {
	t.Helper()
	m, cmd := pickInModal(t, m, label)
	return o.pump(t, m, cmd)
}

// runProject walks K, the scope, the verb, and runs the lot to its end. It returns the model after
// the bilan.
func (o *scopeOutcome) runProject(t *testing.T, m Model, project string, count int, verb string) Model {
	t.Helper()
	m = o.pressScopeKey(t, m)
	m = o.pickLabel(t, m, allLabel(count, project))
	m = o.pickLabel(t, m, verb)
	return o.finish(t, m)
}

// modalText is the open choice modal as drawn, without style.
func modalText(t *testing.T, m Model) string {
	t.Helper()
	if m.choiceModal == nil {
		t.Fatalf("no choice modal is open; footer = %q", m.footer.Text())
	}
	return ansi.Strip(m.choiceModal.View())
}

// wantModalNames fails unless every name is drawn in text, and none of absent.
func wantModalNames(t *testing.T, text string, present, absent []string) {
	t.Helper()
	for _, n := range present {
		if !strings.Contains(text, n) {
			t.Errorf("the modal does not name %q:\n%s", n, text)
		}
	}
	for _, n := range absent {
		if strings.Contains(text, n) {
			t.Errorf("the modal names %q, which is not a member:\n%s", n, text)
		}
	}
}

func namesOf(rows []docker.Container) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

// targetsOf is the BatchTarget list the request must carry for rows: the FULL ID and the name.
func targetsOf(rows []docker.Container) []BatchTarget {
	out := make([]BatchTarget, 0, len(rows))
	for _, r := range rows {
		out = append(out, BatchTarget{ID: fullOf(r.ID), Name: r.Name})
	}
	return out
}

// wantNoVerb fails when the engine received a lifecycle call (the listings, and the resolution
// of the full IDs, are not part of the journal).
func wantNoVerb(t *testing.T, fake *fakecli.Fake) {
	t.Helper()
	if got := engineJournal(fake); len(got) != 0 {
		t.Errorf("the engine was asked %q, want no lifecycle call", got)
	}
}
