package containers

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-54 (DEVDESK-869): `D` on a container of a Compose project offers a scope (`This container`
// or `All N containers of '<project>'`), then a confirmation, then deletes the whole project
// through the batch of OC-52 (`BatchDelete`: `stop <id>` then `rm <id>` per member, by full ID,
// never forced), containers only, never a volume. Helpers shared by the project_delete_*_test.go
// files; they build on the helpers of OC-53 (project_scope_support_test.go).
//
// WHAT THE CODE IS EXPECTED TO DO (all of it is red today: `D` goes straight to the OC-25 modal
// whatever the project). Proposals the story leaves open are marked PROPOSED and listed in the
// report.
//
//   - D on a row whose Project is not empty, exactly equal to the Project of at least one OTHER
//     container of the list in memory, that may not have been cut (docker.ProjectMayBeCut), opens
//     the SAME scope modal as K (Model.projectMembers): `This container` and
//     `All N containers of '<project>'`, Cancel by default (not Safe()).
//   - `This container` is the OC-25 path of the row frozen at the opening, unchanged: the choice
//     `Stop and delete` for a running row, the confirmation for any other, the short ID of the
//     list, no read of the full IDs.
//   - `All N` opens ONE confirmation: a ChoiceModal whose only action is `Delete` (PROPOSED label),
//     Cancel by default, that names the project, the count, the members, says running containers
//     are stopped first and that volumes are not deleted. No Stop, Restart, Start, Pause or Kill.
//   - `Delete` reads the full IDs once (the OC-53 read, numbered, abandoned by esc) and starts ONE
//     batch whose verb is docker.BatchDelete over the members frozen at the opening, in list order.
//     The engine receives `stop <64 hex>` then `rm <64 hex>` per member and nothing else.
//
// The engine is the test binary answering as docker or podman (fakecli, strict). No test calls
// t.Parallel (the engine, the working directory and the seams are global).

// projectDeleteLabel is the action of the confirmation (PROPOSED).
const projectDeleteLabel = "Delete"

// delMembers are the four containers of `shop` the delete tests act on, in list order (which is
// name order): two running, one exited, one created. No paused one: Podman refuses `stop` of a
// paused container (see the open question in the report).
func delMembers() []docker.Container {
	return []docker.Container{
		scopeCtr("a1a1a1a1a1a1", "api", "running", scopeProject),
		scopeCtr("b2b2b2b2b2b2", "cache", "exited", scopeProject),
		scopeCtr("c3c3c3c3c3c3", "db", "running", scopeProject),
		scopeCtr("d4d4d4d4d4d4", "web", "created", scopeProject),
	}
}

// delRows are the members and the containers that are NOT members (another project, another
// case, a trailing space, none).
func delRows() []docker.Container { return append(delMembers(), elsewhere()...) }

// delModel is the view holding delRows (or rows) with every state filter on.
func delModel(t *testing.T, rows ...docker.Container) Model {
	t.Helper()
	if len(rows) == 0 {
		rows = delRows()
	}
	return scopeModel(t, rows...)
}

// installDelete puts the engine on PATH: `ps -a -q --no-trunc` answers the full IDs of delRows.
func installDelete(t *testing.T, shape engine.Shape, extra ...fakecli.Exchange) *fakecli.Fake {
	t.Helper()
	return installScopeWith(t, shape, psFull(delRows()...), extra...)
}

// deleteExchanges answers `stop <full id>` then `rm <full id>` with success for each row.
func deleteExchanges(rows ...docker.Container) []fakecli.Exchange {
	var out []fakecli.Exchange
	for _, r := range rows {
		out = append(out, verbOK("stop", fullOf(r.ID)), verbOK("rm", fullOf(r.ID)))
	}
	return out
}

// deleteJournal is the argv the engine must have received for rows: `stop <full>` then
// `rm <full>`, member after member, in list order.
func deleteJournal(rows ...docker.Container) [][]string {
	var out [][]string
	for _, r := range rows {
		out = append(out, []string{"stop", fullOf(r.ID)}, []string{"rm", fullOf(r.ID)})
	}
	return out
}

// pressDeleteKey presses D and lets every command it returns answer.
func (o *scopeOutcome) pressDeleteKey(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressDelete(t, m)
	return o.pump(t, m, cmd)
}

// pressDelete presses D and returns the model and the command.
func pressDelete(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	return step(t, m, testutil.Key(keymap.Delete))
}

// toConfirmation walks D and `All N` and returns the model with the confirmation open.
func (o *scopeOutcome) toConfirmation(t *testing.T, m Model, project string, count int) Model {
	t.Helper()
	m = o.pressDeleteKey(t, m)
	return o.pickLabel(t, m, allLabel(count, project))
}

// runProjectDelete walks D, `All N`, `Delete`, and runs the lot to its end. It returns the model
// after the bilan.
func (o *scopeOutcome) runProjectDelete(t *testing.T, m Model, project string, count int) Model {
	t.Helper()
	m = o.toConfirmation(t, m, project, count)
	m = o.pickLabel(t, m, projectDeleteLabel)
	return o.finish(t, m)
}

// modalProse is the open choice modal as running text: the border dropped, the lines joined by a
// space, the runs of blanks folded, so a sentence the modal wrapped over several lines reads as one.
func modalProse(t *testing.T, m Model) string {
	t.Helper()
	var parts []string
	for _, line := range strings.Split(modalText(t, m), "\n") {
		parts = append(parts, strings.Trim(line, "│┌┐└┘╭╮╰╯─ "))
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

// sentenceHolding reports whether one sentence of text (cut at a full stop) holds every word,
// compared in lower case.
func sentenceHolding(text string, words ...string) bool {
	for _, s := range strings.Split(text, ".") {
		l := strings.ToLower(s)
		all := true
		for _, w := range words {
			all = all && strings.Contains(l, w)
		}
		if all {
			return true
		}
	}
	return false
}

// screenWidthOK fails when a line of text is wider than 80 columns.
func screenWidthOK(t *testing.T, where, text string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if w := ansi.StringWidth(line); w > 80 {
			t.Errorf("a line of the %s is %d columns wide:\n%s", where, w, line)
		}
	}
}
