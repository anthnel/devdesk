package containers

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870), criterion 3: a filter that hides a marked row does not take it out of the
// selection. The confirmation lists it too and says `1 selected row hidden by the filter`, and so
// does the footer, as a state derived on every frame (Rule 128, no timer) for as long as a marked
// row is hidden. PROPOSED: the footer line is permanent while a marked row is hidden, not only
// while a modal is open.

func visibleNames(m Model) []string { return namesOf(m.containerTable.Visible()) }

// The footer says how many marked rows the filter hides, and stops when none is hidden.
func TestTheFooterSaysHowManyMarkedRowsTheFilterHides(t *testing.T) {
	m := marked(t, selModel(t), "alpha", "charlie", "hotel")
	if got := m.status().Text; strings.Contains(got, "hidden") {
		t.Fatalf("setup: the status says %q with every row on screen", got)
	}

	m = feed(t, m, testutil.Key("s")) // hides the exited ones: charlie and hotel
	if slices.Contains(visibleNames(m), "charlie") {
		t.Fatal("setup: the stopped filter did not hide charlie")
	}
	if got := m.status().Text; got != hiddenLine(2) {
		t.Errorf("status = %q, want %q", got, hiddenLine(2))
	}
	if !strings.Contains(footerText(m, 160), hiddenLine(2)) {
		t.Errorf("the footer does not show %q:\n%s", hiddenLine(2), footerText(m, 160))
	}
	if v, ok := selectedHeader(m); !ok || v != "3 selected" {
		t.Errorf("the header says %q (%v), want `3 selected`: a hidden mark still counts", v, ok)
	}

	m = feed(t, m, testutil.Key("s")) // shows them again
	if got := m.status().Text; strings.Contains(got, "hidden") {
		t.Errorf("status = %q after the rows came back: the line is derived, it must follow", got)
	}
}

// A search hides rows as well as a token.
func TestASearchThatHidesAMarkedRowIsSignalledToo(t *testing.T) {
	m := marked(t, selModel(t), "alpha", "bravo")
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("alpha")...)
	m = feed(t, m, testutil.Key("enter"))
	if slices.Contains(visibleNames(m), "bravo") {
		t.Fatal("setup: the search did not hide bravo")
	}
	if got := m.status().Text; got != hiddenLine(1) {
		t.Errorf("status = %q, want %q", got, hiddenLine(1))
	}
}

// The confirmation lists the hidden marked rows as well as the visible ones, says so, and the
// batch acts on all of them.
func TestTheConfirmationListsTheMarkedRowsAFilterHides(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := selRowsNamed("alpha", "charlie")
		fake := installSel(t, shape, verbsOnFull("restart", rows...)...)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "alpha", "charlie")
		m = feed(t, m, testutil.Key("s")) // charlie is hidden
		if slices.Contains(visibleNames(m), "charlie") {
			t.Fatal("setup: charlie is on screen")
		}

		m = o.walkToConfirmation(t, m, "Restart")
		text := openModalText(t, m)

		wantModalNames(t, text, []string{"alpha", "charlie"}, nil)
		if !strings.Contains(text, hiddenLine(1)) {
			t.Errorf("the confirmation does not say %q:\n%s", hiddenLine(1), text)
		}
		m = o.affirm(t, m)
		m = o.finish(t, m)
		wantJournal(t, fake, journalOnFull("restart", rows...)...)
		wantSelection(t, m)
	})
}

// D says it too.
func TestDListsTheMarkedRowsAFilterHides(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		o := &scopeOutcome{}
		m := marked(t, selModel(t), "alpha", "charlie", "hotel")
		m = feed(t, m, testutil.Key("s"))

		m = o.pressDelete(t, m)
		text := openModalText(t, m)

		wantModalNames(t, text, []string{"alpha", "charlie", "hotel"}, nil)
		if !strings.Contains(text, hiddenLine(2)) {
			t.Errorf("the confirmation of D does not say %q:\n%s", hiddenLine(2), text)
		}
	})
}

// No hidden row, no line, in the modal either.
func TestNothingIsSaidWhenNoMarkedRowIsHidden(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installSel(t, shape)
		o := &scopeOutcome{}
		m := o.walkToConfirmation(t, marked(t, selModel(t), "alpha", "bravo"), "Stop")
		if text := openModalText(t, m); strings.Contains(text, "hidden") {
			t.Errorf("the confirmation speaks of hidden rows with none hidden:\n%s", text)
		}
	})
}

// `z` brings the default filter back (running only): the exited marked rows are hidden by it, and
// the line follows.
func TestTheDefaultFilterHidesMarkedRowsLikeAnyOther(t *testing.T) {
	m := marked(t, selModel(t), "alpha", "charlie")
	m = feed(t, m, testutil.Key("z"))
	if got := m.status().Text; got != hiddenLine(1) {
		t.Errorf("status = %q after `z`, want %q", got, hiddenLine(1))
	}
}
