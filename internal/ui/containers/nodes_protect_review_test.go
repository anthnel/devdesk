package containers

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// OC-86 (DEVDESK-973), review: the refusals fit the footer, the sentence of a project agrees in
// number once its nodes are left out, and a cluster whose name is nothing printable is not quoted.

// A refusal is a Warn: the footer cuts it at 78 cells, and the end (`:clusters`) is what tells where
// to go, so both refusals of D fit.
func TestTheNodesOnlyRefusalFitsAnEightyColumnFooter(t *testing.T) {
	if w := ansi.StringWidth(wantNodesOnlyReason); w > 78 {
		t.Errorf("the refusal of a selection of nodes is %d cells wide (%q), want at most 78", w, wantNodesOnlyReason)
	}
	m := marked(t, protModel(t), "bravo", "charlie")
	got := press(t, m, keymap.Delete)
	if w := ansi.StringWidth(got.footer); w > 78 {
		t.Errorf("the footer says %q (%d cells), want at most 78", got.footer, w)
	}
	if line := footerLine(got.model, 80); !strings.HasSuffix(line, ":clusters") {
		t.Errorf("the 80-column footer = %q, want it to end with where to go", line)
	}
}

// Deleting a project whose other members are nodes leaves ONE container: the sentence says so in the
// singular.
func TestAProjectDeleteLeavingOneContainerSaysItInTheSingular(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		members := []docker.Container{
			protCtr("f1f1f1f1f1f1", "api", "running", scopeProject, ""),
			protCtr("f3f3f3f3f3f3", "db", "running", scopeProject, "dev"),
		}
		installScopeWith(t, shape, psFull(members...))
		o := &scopeOutcome{}
		m := selectNamed(t, protModel(t, members...), "api")

		m = o.pressDeleteKey(t, m)
		m = o.pickLabel(t, m, allLabel(2, scopeProject))

		text := modalProse(t, m)
		if want := "Delete 1 container of '" + scopeProject + "'?"; !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, modalText(t, m))
		}
		if strings.Contains(text, "1 containers") {
			t.Errorf("the confirmation counts one container in the plural:\n%s", modalText(t, m))
		}
	})
}

// A cluster whose name is only an escape sequence has nothing printable to quote: the refusal says so without `”`.
func TestTheNodeRefusalOfANamelessClusterQuotesNothing(t *testing.T) {
	m := selectNamed(t, protModel(t, protCtr("a1a1a1a1a1a1", "n1", "running", "", "\x1b[31m\x1b[0m")), "n1")

	got := press(t, m, keymap.Delete)

	if want := "Cluster node" + wantNodeTail; got.footer != want {
		t.Errorf("refusal = %q, want %q", got.footer, want)
	}
	if got.model.deletion().Reason != got.footer {
		t.Errorf("the header's reason %q is not the footer's %q", got.model.deletion().Reason, got.footer)
	}
}
