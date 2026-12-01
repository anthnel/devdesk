package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65b (DEVDESK-883), review finding (minor): the router keeps a view it leaves (the palette works from a
// focused field, so a confirmation can be open when the user goes elsewhere) and calls its Init again when
// the user comes back. The confirmation was still there, with its name typed and a frozen target that may be
// long out of date. The view is entered afresh: Init is the signal the router gives, and a Cmd is all it can
// return, so the Cmd Init returns closes the confirmation when its message reaches the view. The tests feed
// the view what Init returned, as the program does, and read what the user would see: the list, its header,
// its footer and its keyboard.

// reenter runs the Cmd of Init and hands the view every message it produced (the one that asks the router
// for the prerequisites is the router's, not the view's).
func reenter(t *testing.T, m Model) Model {
	t.Helper()
	m, _ = run(t, m, m.Init())
	return m
}

func TestTheConfirmationClosesWhenTheViewIsEnteredAgain(t *testing.T) {
	useLane(t)
	for _, tc := range []struct {
		name string
		keys []string
		typ  string
	}{
		{"the field, nothing typed", nil, ""},
		{"the field, the name typed", nil, "dev"},
		{"the action", []string{"enter"}, "dev"},
		{"Cancel", []string{"down", "down"}, "dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := deleteBase(t, deleteRows()...)
			m = selectName(t, m, "dev")
			listKeys := strings.Join(testutil.ShortcutKeys(m.GetShortcuts()), ",")
			listFooter := m.GetFooterHeight()

			m = openDelete(t, m, "dev")
			m = typeText(t, m, tc.typ)
			m, _ = answering(t, m, tc.keys...)
			if m.deleteModal == nil {
				t.Fatal("setup: the confirmation is closed")
			}

			m = reenter(t, m)

			if m.deleteModal != nil || m.deleteTarget != nil {
				t.Error("the confirmation is still open after the view was entered again")
			}
			if m.InEditMode() {
				t.Error("the view keeps the keyboard of a confirmation that is gone")
			}
			if got := strings.Join(testutil.ShortcutKeys(m.GetShortcuts()), ","); got != listKeys {
				t.Errorf("the header lists %q, want the keys of the list, %q", got, listKeys)
			}
			if got := m.GetFooterHeight(); got != listFooter {
				t.Errorf("the footer is %d lines, want the %d of the list", got, listFooter)
			}
			if text := joined(m.Render()); strings.Contains(text, "Delete cluster 'dev'?") || strings.Contains(text, "Cluster name") {
				t.Errorf("the confirmation is still on screen:\n%s", stripped(m.Render()))
			}
			if m.footer.IsSet() || len(m.deleting) != 0 {
				t.Errorf("closing the confirmation said %q or started %v", m.footer.Text(), m.deleting)
			}
			noDeletionReached(t, fake)
		})
	}
}

// The view is usable afterwards: D opens a new confirmation, empty, with its own frozen target.
func TestAfterTheViewIsEnteredAgainDOpensANewConfirmation(t *testing.T) {
	useLane(t)
	m, _ := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	m = typeText(t, m, "dev")
	m = reenter(t, m)

	m = openDelete(t, m, "dev")
	if got := m.deleteModal.Typed(); got != "" {
		t.Errorf("the new confirmation holds %q: it comes back with what was typed in the one that was closed", got)
	}
	if m.deleteModal.Focus() != 0 {
		t.Errorf("the new confirmation starts on the stop %v, want the field", m.deleteModal.Focus())
	}
	m, start := confirmDeletion(t, m, "dev")
	if len(start.Run.Items) != 1 || start.Run.Items[0].Target != "cluster:dev" || start.Run.Kind != jobs.KindDelete {
		t.Errorf("run = %+v, want one delete of cluster:dev", start.Run)
	}
}

// A view that has no confirmation open is not changed by being entered: the creation form and the filter are
// outside this decision.
func TestEnteringAViewWithNoConfirmationChangesNothing(t *testing.T) {
	m, _ := deleteBase(t, deleteRows()...)
	m = selectName(t, m, "ci")
	before := joined(m.Render())
	m = reenter(t, m)
	if row, ok := m.table.Selected(); !ok || row.Cluster.Name != "ci" {
		t.Errorf("the cursor moved from ci to %v", row.Cluster.Name)
	}
	if after := joined(m.Render()); after != before {
		t.Errorf("entering the view changed what it shows:\n%s\n--- became ---\n%s", before, after)
	}
}
