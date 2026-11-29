package containers

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-53 (DEVDESK-868), what the reviews asked for: the modals fit the screen, the read of the full
// IDs is followed and can be abandoned, the confirmation puts first what the verb changes, and a
// project name that may have been cut offers no scope.

// ── The modals fit 80 columns whatever the project is ───────────────────────────────────────

// A project of 200 characters (the engine allows 256 bytes) would push Cancel off the screen: ChoiceModal
// puts its buttons on one line. The button, the message and the status draw it cut; no line of either
// modal is wider than 80 columns, Cancel is there, and the count of a full lot still fits.
func TestALongProjectNeverPushesCancelOffTheScreen(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		project := strings.Repeat("longproject", 19)[:200]
		rows := make([]docker.Container, 0, 500)
		for i := range 500 {
			rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("c%03d", i), "running", project))
		}
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "c000"))
		if m.choiceModal == nil {
			t.Fatalf("K opened no modal; footer = %q", m.footer.Text())
		}

		for _, where := range []string{"scope", "verb"} {
			text := modalText(t, m)
			for _, line := range strings.Split(text, "\n") {
				if w := ansi.StringWidth(line); w > 80 {
					t.Errorf("a line of the %s modal is %d columns wide:\n%s", where, w, line)
				}
			}
			if !strings.Contains(text, "Cancel") {
				t.Errorf("Cancel is not in the %s modal:\n%s", where, text)
			}
			if strings.Contains(text, project) {
				t.Errorf("the %s modal draws the whole project", where)
			}
			if where == "scope" {
				m = o.pickLabel(t, m, modalOffers(m)[1])
			}
		}
	})
}

// ── A project that may have been cut offers no scope ────────────────────────────────────────

// parseProject cuts a project at 256 bytes, so two distinct projects can read the same: a value that
// reaches the bound gets the OC-29 modal. One a little shorter is a project like any other.
func TestAProjectThatMayHaveBeenCutOffersNoScope(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range []struct {
			length int
			scope  bool
		}{{256, false}, {253, false}, {252, true}, {100, true}} {
			t.Run(fmt.Sprint(tt.length), func(t *testing.T) {
				installScope(t, shape)
				project := strings.Repeat("p", tt.length)
				rows := []docker.Container{
					scopeCtr("a1a1a1a1a1a1", "one", "running", project),
					scopeCtr("b2b2b2b2b2b2", "two", "running", project),
				}
				o := &scopeOutcome{}

				m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "one"))

				got := modalOffers(m)
				if tt.scope {
					if len(got) != 2 || got[0] != thisContainer {
						t.Errorf("a project of %d bytes offers %q, want the scope", tt.length, got)
					}
				} else if !slices.Equal(got, runningActions(shape.Name)) {
					t.Errorf("a project of %d bytes offers %q, want the OC-29 actions", tt.length, got)
				}
			})
		}
	})
}

// ── The confirmation puts first what the verb changes ───────────────────────────────────────

// Thirty members: twenty-six run, two are stopped (the 25th and the 28th). The confirmation lists
// twenty names, the running ones and the stopped ones each in list order: both stopped names are
// there although they come after the twentieth; the note says the rest is not listed.
func TestTheConfirmationNamesWhatEachVerbChangesFirst(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		var rows []docker.Container
		for i := range 30 {
			state := "running"
			if i == 24 || i == 27 {
				state = "exited"
			}
			rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("m%02d", i), state, "big"))
		}
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "m00"))
		m = o.pickLabel(t, m, allLabel(30, "big"))
		text := modalText(t, m)

		wantModalNames(t, text, []string{"m24", "m27", "m00", "Running (28)", "Not running (2)", "Names beyond those shown are not listed"}, []string{"m26"})
		shown := 0
		for i := range 30 {
			if strings.Contains(text, fmt.Sprintf("m%02d", i)) {
				shown++
			}
		}
		if shown != verbNamesShown {
			t.Errorf("the confirmation names %d containers, want %d:\n%s", shown, verbNamesShown, text)
		}
	})
}

// With nothing running, the stopped ones take the whole budget; with nothing stopped, the running ones do.
func TestTheConfirmationBudgetGoesToTheGroupThatIsThere(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, state := range []string{"running", "exited"} {
			t.Run(state, func(t *testing.T) {
				installScope(t, shape)
				var rows []docker.Container
				for i := range 25 {
					rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("m%02d", i), state, "big"))
				}
				o := &scopeOutcome{}
				m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "m00"))
				m = o.pickLabel(t, m, allLabel(25, "big"))
				text := modalText(t, m)

				wantModalNames(t, text, []string{"m19", "and 5 more"}, []string{"m20"})
			})
		}
	})
}

// ── The read of the full IDs is followed ────────────────────────────────────────────────────

// readingOf walks K, the scope and the verb, and returns the model while the read is in flight,
// with the Cmd that reads (not run yet).
func readingOf(t *testing.T, shape engine.Shape, verb string) (Model, func() []any) {
	t.Helper()
	installScope(t, shape, verbsOnFull(strings.ToLower(verb), shopMembers()...)...)
	o := &scopeOutcome{}
	m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
	m = o.pickLabel(t, m, allLabel(4, scopeProject))
	next, cmd := pickInModal(t, m, verb)
	return next, func() []any {
		var out []any
		for _, msg := range testutil.Msgs(cmd) {
			out = append(out, msg)
		}
		return out
	}
}

// While the IDs are read the footer says so with the activity dot, esc is announced, and the
// answer then starts the lot.
func TestTheReadOfTheIDsHasAStatusAndAnAnswer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, answers := readingOf(t, shape, "Stop")

		st := m.status()
		if !st.Activity || st.Text != "Reading the containers of 'shop'…" {
			t.Errorf("status = %+v, want the reading line with the activity dot", st)
		}
		if !m.WantsBlink() {
			t.Error("the dot of the reading does not blink")
		}
		if d := shortcutDescription(m.GetShortcuts(), "esc"); !strings.HasPrefix(d, "Cancel") {
			t.Errorf("esc is described as %q while the IDs are read, want `Cancel...`", d)
		}
		escEntries := 0
		for _, s := range m.GetShortcuts() {
			if s.Key == "esc" {
				escEntries++
			}
		}
		if escEntries != 1 {
			t.Errorf("the header has %d esc entries, want one", escEntries)
		}

		o := &scopeOutcome{}
		for _, a := range answers() {
			m = o.pump(t, m, func() tea.Msg { return a })
		}
		if len(o.requests) != 1 || o.run == nil {
			t.Fatalf("the answer started %d requests (run %v), want one", len(o.requests), o.run != nil)
		}
		if m.reading != nil {
			t.Error("the read is still marked as running after its answer")
		}
	})
}

// esc while the IDs are read: nothing runs, whatever answer arrives afterwards. The `ps` did go
// out (it was in flight); no verb argv follows.
func TestEscDuringTheReadRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScope(t, shape, verbsOnFull("stop", shopMembers()...)...)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		m = o.pickLabel(t, m, allLabel(4, scopeProject))
		m, cmd := pickInModal(t, m, "Stop")
		answers := testutil.Msgs(cmd)

		m, escCmd := step(t, m, testutil.Key("esc"))
		m = o.pump(t, m, escCmd)
		for _, a := range answers {
			m = o.pump(t, m, func() tea.Msg { return a })
		}

		if resolveCalls(fake) != 1 {
			t.Errorf("the IDs were read %d times, want the one that was in flight", resolveCalls(fake))
		}
		wantNoVerb(t, fake)
		if o.run != nil || m.batch != nil || len(o.requests) != 0 || m.reading != nil {
			t.Error("a lot started, or the read is still awaited, after esc")
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, projectReadCancelled)
	})
}

// An answer of a view that was rebuilt (a context switch during the read), or of an older read,
// starts nothing and writes nothing in the footer.
func TestALateAnswerIsDroppedAfterTheViewWasRebuilt(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		_, answers := readingOf(t, shape, "Stop")
		fresh := feed(t, newTestModel(t), ContainersListMsg{Containers: scopeRows()})
		o := &scopeOutcome{}

		for _, a := range answers() {
			fresh = o.pump(t, fresh, func() tea.Msg { return a })
		}
		fresh = feed(t, fresh, ProjectActionFailedMsg{Seq: projectSeq.Load(), Err: context.Canceled})

		if len(o.requests) != 0 || o.run != nil || fresh.batch != nil {
			t.Error("a late answer started a lot on a view that did not ask for it")
		}
		if text := fresh.footer.Text(); text != "" {
			t.Errorf("a late answer wrote %q in the footer", text)
		}
	})
}

// A second read while one runs is refused with a fixed sentence (K on a project container is
// refused the same way), and a late failure of the first read does not overwrite what is on screen.
func TestASecondReadWhileOneRunsIsRefusedCorrectly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, answers := readingOf(t, shape, "Stop")
		first := m.reading.seq

		m, cmd := pressKey(t, m)
		m = (&scopeOutcome{}).pump(t, m, cmd)

		if m.choiceModal != nil {
			t.Errorf("K opened a modal (%q) while the IDs are read", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, projectReadingNotice)

		m, _ = step(t, m, ProjectActionFailedMsg{Seq: first - 1, Err: context.Canceled})
		footerIsExactly(t, m, sharedcomponents.LevelWarning, projectReadingNotice)
		_ = answers
	})
}

// A validated answer is handed to the batch by Update itself: no message is left in the queue for a
// view that was rebuilt in the meantime. The answer's Cmd runs, the view is replaced, and nothing
// that Update returned can start a lot on the new Model.
func TestAValidatedAnswerOfARebuiltViewStartsNoLot(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, answers := readingOf(t, shape, "Stop")
		var resolved ProjectResolvedMsg
		for _, a := range answers() {
			if r, ok := a.(ProjectResolvedMsg); ok {
				resolved = r
			}
		}
		if len(resolved.Request.Targets) == 0 {
			t.Fatal("setup: the read produced no answer")
		}

		m, cmd := step(t, m, resolved)
		queued := testutil.Msgs(cmd) // what the router would deliver later: the run, never a request
		for _, q := range queued {
			if _, ok := q.(BatchActionRequestMsg); ok {
				t.Errorf("Update re-emitted a %T: a rebuilt view would take it", q)
			}
		}

		fresh := feed(t, newTestModel(t), ContainersListMsg{Containers: scopeRows()})
		o := &scopeOutcome{}
		for _, q := range queued {
			fresh = o.pump(t, fresh, func() tea.Msg { return q })
		}
		if len(o.requests) != 0 || fresh.batch != nil {
			t.Error("the answer of a view that was rebuilt started a lot on the new one")
		}
		if m.batch == nil {
			t.Error("the view that asked did not start its lot")
		}
	})
}
