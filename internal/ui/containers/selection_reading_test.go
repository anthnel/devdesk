package containers

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870), review findings: what `Space`, `K` and `D` do WHILE the full IDs of an
// action on several containers are being read (m.reading != nil).
//
//   - A: `Space` stays active during the read. A mark set during the read is not a target (the
//     members were frozen when the confirmation opened), and when the lot is launched only the
//     marks of the FROZEN selection are cleared: any other mark stays, and MarkCount reflects it.
//   - B: while a read is under way, whatever its scope (a selection or a Compose project), `K` and
//     `D` are refused with a fixed Warn, even when `Space` emptied the selection and even on a row
//     with no project: no modal, no argv.
//
// PROPOSED wording: `projectReadingNotice` says "of a project", which is false for a selection, so
// the refusal for a selection read is neutral. Docker only: the engine is not what is under test.

// wantReadingNotice is the neutral sentence for a read that is not a project's (PROPOSED).
const wantReadingNotice = "Already reading the containers for an action — esc cancels it"

// A mark set while the IDs are read is not a target, and the launch clears only the frozen marks.
func TestAMarkSetDuringTheReadIsNotATargetAndSurvivesTheLaunch(t *testing.T) {
	shape := runEngine(t, engine.Docker)
	m, answers := readingOfSelection(t, shape, "Stop")
	frozen := selRowsNamed("alpha", "bravo", "golf")

	m = markNamed(t, m, "charlie") // Space during the read
	wantSelection(t, m, "alpha", "bravo", "golf", "charlie")

	o := &scopeOutcome{}
	for _, a := range answers() {
		m = o.pump(t, m, func() tea.Msg { return a })
	}
	if o.run == nil {
		t.Fatalf("the lot was not launched; footer = %q (%v)", m.footer.Text(), m.footer.Level())
	}
	if len(o.requests) != 1 || !targetsEqual(o.requests[0].Targets, frozen) {
		t.Errorf("requests = %+v, want ONE batch on the frozen %v only: a mark set during the read is no target", o.requests, namesOf(frozen))
	}
	wantSelection(t, m, "charlie") // only the frozen marks are spent
	if v, ok := selectedHeader(m); !ok || v != "1 selected" {
		t.Errorf("the header says %q (%v), want `1 selected`", v, ok)
	}
}

// targetsEqual compares a request's targets with the rows they must be, by name and full ID.
func targetsEqual(got []BatchTarget, rows []docker.Container) bool {
	want := targetsOf(rows)
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// While a selection is read, `Space` can empty the selection; `K` and `D` are refused all the
// same, on a row with no project: no modal, no argv, a fixed Warn.
func TestKAndDDuringTheReadOfASelectionAreRefusedEvenWithAnEmptiedSelection(t *testing.T) {
	shape := runEngine(t, engine.Docker)
	for _, key := range []string{keymap.Kill, keymap.Delete} {
		t.Run(key, func(t *testing.T) {
			m, _ := readingOfSelection(t, shape, "Stop")
			for _, n := range []string{"alpha", "bravo", "golf"} {
				m = markNamed(t, m, n) // unmarked again
			}
			wantSelection(t, m)
			if m.reading == nil {
				t.Fatal("setup: no read is under way")
			}

			next, cmd := step(t, m, testutil.Key(key))
			next = (&scopeOutcome{}).pump(t, next, cmd)

			if anyModalOpen(next) {
				t.Errorf("%s opened a modal while the IDs are read", key)
			}
			footerIsExactly(t, next, sharedcomponents.LevelWarning, wantReadingNotice)
		})
	}
}

// The same for the read of a Compose project, on a row that has no project.
func TestKAndDDuringTheReadOfAProjectAreRefusedOnARowWithNoProject(t *testing.T) {
	shape := runEngine(t, engine.Docker)
	for _, key := range []string{keymap.Kill, keymap.Delete} {
		t.Run(key, func(t *testing.T) {
			m, _ := readingOf(t, shape, "Stop")
			m = selectNamed(t, m, "solo") // no project, no mark
			if m.reading == nil || m.containerTable.MarkCount() != 0 {
				t.Fatal("setup: a read is under way and nothing is marked")
			}

			next, cmd := step(t, m, testutil.Key(key))
			next = (&scopeOutcome{}).pump(t, next, cmd)

			if anyModalOpen(next) {
				t.Errorf("%s opened a modal while the IDs of a project are read", key)
			}
			footerIsExactly(t, next, sharedcomponents.LevelWarning, projectReadingNotice)
		})
	}
}
