package jobsview

import (
	"image/color"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-64a1 (DEVDESK-882), step A2 (plan D8, D13, D14, D15, D21; UX review U1, U2, U3, U8): what `:jobs`
// says about stopping a cluster creation, which is where the user presses K.
//
// Needs, to compile and go green:
//
//	internal/jobs                 Kind.Compensates, Run.CancelledAt, Run.Leftover (step A1)
//	internal/ui/jobsview
//	  update.go     stopSelected: on a run of a kind that Compensates() whose item is RUNNING (at the runs level, the
//	                run's item; at the targets level, the target), post at level Info
//	                  "Cancelling — removing anything it made: <name>"
//	                where <name> is Item.Name() through components.Printable, cut at its END with an ellipsis so
//	                the whole notice is at most 78 cells (the fact first: the footer cuts the end), and ask the
//	                router (jobs.Cancel / jobs.CancelItem) as before. A queued creation and every other kind: no notice.
//	  availability.go  const reasonRunStopping = "This run is already stopping", returned for K (runs level AND
//	                targets level) when run.Cancelled() and the run is not finished, before the kind's refusal.
//	  model.go      State column: Cell "stopping" (not finished, Cancelled()), "cancelled, partial" (Leftover()),
//	                else string(State()); Search finds both words; Less keeps comparing State(); Sizing
//	                datatable.SizingContent, MinWidth 10, MaxWidth 18; the Style of "cancelled, partial" has a
//	                foreground that reaches 4.5:1 on ColorBackground and ColorTableLineSelected on every shipped
//	                theme (the colour of the Failed indicator where it does, the text colour where it does not).
//	  view.go       help: the paragraph and the State line quoted below.
//	internal/ui/components/job_activity.go  DescribeRun (see job_activity_stopping_test.go)

const (
	// leftoverDetail is cluster.MsgCancelLeftover, written out: this package has no reason to import the
	// package that owns the constant (TestTheLeftoverDetailIsTheOneOfTheClusterPackage in the cluster
	// tests holds the other half).
	leftoverDetail = "May be partially deleted; delete it from :clusters"
	// stopNotice puts the FACT first and the name last: the footer cuts the end of a line at 80 columns
	// (FooterMessage.View), so a long name may lose its tail and the fact never goes.
	stopNotice = "Cancelling — removing anything it made: cluster 'dev'"
	// stopNoticeLead is what precedes the name, and stopNoticeFact the part that must survive any cut.
	stopNoticeLead = "Cancelling — removing anything it made: "
	stopNoticeFact = "removing anything it made"
	// stopNoticeCells is the widest the notice may be, for any name: the footer is 80 columns wide.
	stopNoticeCells = 78
)

// registryRuns builds runs the only way possible, through a registry: the cancelled flag is unexported.
type registryRuns struct {
	t   *testing.T
	reg *jobs.Registry
}

func newRegistryRuns(t *testing.T) *registryRuns {
	t.Helper()
	return &registryRuns{t: t, reg: jobs.New()}
}

// provision starts a creation of the cluster name, running unless queued is true.
func (r *registryRuns) provision(name string, queued bool) jobs.JobID {
	r.t.Helper()
	target := "cluster:" + name
	run := jobs.NewRun(jobs.KindProvision, command.ViewClusters, testContext, name, target).
		WithDisplay(target, "cluster '"+name+"'")
	id := r.reg.Start(run)
	if !queued {
		r.reg.Advance(id, target, jobs.ItemRunning, "")
	}
	return id
}

// scan starts a one-target scan, running.
func (r *registryRuns) scan(label string) jobs.JobID {
	r.t.Helper()
	id := r.reg.Start(jobs.NewRun(jobs.KindScan, command.ViewWorkspaces, testContext, label, label+"/a"))
	r.reg.Advance(id, label+"/a", jobs.ItemRunning, "")
	return id
}

func (r *registryRuns) cancel(id jobs.JobID) {
	r.t.Helper()
	if !r.reg.Cancel(id) {
		r.t.Fatalf("Cancel(%d) refused", id)
	}
}

func (r *registryRuns) end(id jobs.JobID, target string, state jobs.ItemState, detail string) {
	r.t.Helper()
	if !r.reg.Advance(id, target, state, detail) {
		r.t.Fatalf("Advance(%d, %q) refused", id, target)
	}
}

func (r *registryRuns) model() Model {
	r.t.Helper()
	return withRuns(r.t, r.reg.Snapshot()...)
}

// stoppingCreation is a creation that was cancelled and has not reported yet.
func stoppingCreation(t *testing.T) *registryRuns {
	t.Helper()
	r := newRegistryRuns(t)
	r.cancel(r.provision("dev", false))
	return r
}

// leftoverCreation is a cancelled creation whose compensation failed.
func leftoverCreation(t *testing.T) *registryRuns {
	t.Helper()
	r := newRegistryRuns(t)
	id := r.provision("dev", false)
	r.cancel(id)
	r.end(id, "cluster:dev", jobs.ItemFailed, leftoverDetail)
	return r
}

func stateCell(r jobs.Run) string { return runColumns()[runColumnStateText].Cell(runRow{Run: r}) }

// ── U1: K says what it does ──────────────────────────────────────────────────

func TestKOnARunningCreationSaysWhatItDoes(t *testing.T) {
	t.Run("the runs level", func(t *testing.T) {
		r := newRegistryRuns(t)
		id := r.provision("dev", false)
		m, cmd := step(t, r.model(), testutil.Key(keymap.Kill))

		if msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd); !ok || msg.ID != id {
			t.Errorf("K asked for %+v, want the cancellation of run %d", msg, id)
		}
		if got := m.footer.Text(); got != stopNotice {
			t.Errorf("notice = %q, want %q", got, stopNotice)
		}
		if got := m.footer.Level(); got != sharedcomponents.LevelInfo {
			t.Errorf("notice level = %v, want Info: it states what the key does, nothing failed", got)
		}
	})

	t.Run("the targets level", func(t *testing.T) {
		r := newRegistryRuns(t)
		id := r.provision("dev", false)
		m, _ := step(t, r.model(), testutil.Key("right"))
		m, cmd := step(t, m, testutil.Key(keymap.Kill))

		if msg, ok := testutil.MsgOf[jobs.CancelItemMsg](cmd); !ok || msg.ID != id || msg.Target != "cluster:dev" {
			t.Errorf("K asked for %+v, want the target of run %d", msg, id)
		}
		if got := m.footer.Text(); got != stopNotice {
			t.Errorf("notice = %q, want %q", got, stopNotice)
		}
	})

	t.Run("a hostile name is drawn safely and bounded", func(t *testing.T) {
		r := newRegistryRuns(t)
		// The hostile characters come FIRST: a cut at the end would hide them, and they must be tamed, not cut.
		hostile := "x\x1b[31m\u202e\nz" + strings.Repeat("y", 60)
		r.provision(hostile, false)
		m, _ := step(t, r.model(), testutil.Key(keymap.Kill))

		text := m.footer.Text()
		if !strings.HasPrefix(text, stopNoticeLead) {
			t.Fatalf("notice = %q, want it to start with the fact %q", text, stopNoticeLead)
		}
		if w := ansi.StringWidth(text); w > stopNoticeCells {
			t.Errorf("the notice is %d cells (%q), want at most %d: the fact must not be cut", w, text, stopNoticeCells)
		}
		if name := strings.TrimPrefix(text, stopNoticeLead); name == "" {
			t.Errorf("the notice names nothing: %q", text)
		}
		for _, r := range text {
			if r < 0x20 || r == 0x7f || r == 0x202e {
				t.Errorf("notice %q holds the control or bidirectional character %U", text, r)
			}
		}
	})
}

// The footer cuts the END of a line at 80 columns, so the notice puts the fact first and the name last, and
// a name too long for the line is cut with an ellipsis, never the fact (review of OC-64a1: the first wording
// lost "removing anything it made" for a name of 14 characters). Whatever the valid name, up to the 49
// characters the rule allows, the notice is at most 78 cells and says what the key does.
func TestTheStopNoticeKeepsItsFactWhateverTheName(t *testing.T) {
	for _, n := range []int{3, 20, 28, 49} {
		name := strings.Repeat("n", n)
		t.Run("a name of "+strconv.Itoa(n)+" characters", func(t *testing.T) {
			r := newRegistryRuns(t)
			r.provision(name, false)
			m, _ := step(t, r.model(), testutil.Key(keymap.Kill))
			text := m.footer.Text()

			if !strings.HasPrefix(text, stopNoticeLead) || !strings.Contains(text, stopNoticeFact) {
				t.Fatalf("notice = %q, want the fact first: %q", text, stopNoticeLead)
			}
			if w := ansi.StringWidth(text); w > stopNoticeCells {
				t.Errorf("the notice is %d cells, want at most %d: %q", w, stopNoticeCells, text)
			}
			if got := ansi.Strip(m.RenderFooter(80)); !strings.Contains(got, stopNoticeFact) {
				t.Errorf("the footer at 80 columns lost the fact:\n%s", got)
			}
			full := stopNoticeLead + "cluster '" + name + "'"
			if ansi.StringWidth(full) <= stopNoticeCells {
				if text != full {
					t.Errorf("notice = %q, want %q: a name that fits is not touched", text, full)
				}
				return
			}
			// Too long: the end of the name goes, with an ellipsis, and the start of it stays.
			if !strings.HasSuffix(text, theme.Ellipsis) {
				t.Errorf("notice = %q, want the cut name to end with an ellipsis", text)
			}
			if !strings.HasPrefix(text, stopNoticeLead+"cluster 'nnn") {
				t.Errorf("notice = %q, want the beginning of the name kept", text)
			}
		})
	}
}

// Stopping a creation that still waits for the lane makes nothing: no notice (D13, plan E1).
func TestKOnAQueuedCreationSaysNothingMore(t *testing.T) {
	r := newRegistryRuns(t)
	id := r.provision("dev", true)
	m, cmd := step(t, r.model(), testutil.Key(keymap.Kill))

	if msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd); !ok || msg.ID != id {
		t.Errorf("K asked for %+v, want the cancellation of run %d", msg, id)
	}
	if m.footer.IsSet() {
		t.Errorf("the footer says %q: a creation that has not started has nothing to remove", m.footer.Text())
	}
}

// Only a kind that compensates says it: a scan in flight is stopped as before, with no notice.
func TestKOnAnotherKindSaysNothingMore(t *testing.T) {
	r := newRegistryRuns(t)
	id := r.scan("~/work")
	m, cmd := step(t, r.model(), testutil.Key(keymap.Kill))

	if msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd); !ok || msg.ID != id {
		t.Errorf("K asked for %+v, want the cancellation of run %d", msg, id)
	}
	if m.footer.IsSet() {
		t.Errorf("the footer says %q for a scan", m.footer.Text())
	}
}

// ── D8: a run that is stopping cannot be stopped again ───────────────────────

func TestAStoppingRunGreysK(t *testing.T) {
	for name, build := range map[string]func(*registryRuns){
		"a creation": func(r *registryRuns) { r.cancel(r.provision("dev", false)) },
		"a scan":     func(r *registryRuns) { r.cancel(r.scan("~/work")) },
	} {
		t.Run(name, func(t *testing.T) {
			runs := newRegistryRuns(t)
			build(runs)
			for _, level := range []string{"runs", "targets"} {
				m := runs.model()
				if level == "targets" {
					m, _ = step(t, m, testutil.Key("right"))
				}
				if !testutil.HasShortcut(m.GetShortcuts(), keymap.Kill) {
					t.Fatalf("%s: K was dropped rather than greyed (Rule 130)", level)
				}
				if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
					t.Errorf("%s: K is lit on a run that is already stopping", level)
				}
				m, cmd := step(t, m, testutil.Key(keymap.Kill))
				for _, msg := range testutil.Msgs(cmd) {
					switch msg.(type) {
					case jobs.CancelMsg, jobs.CancelItemMsg:
						t.Errorf("%s: a run that is stopping was asked to stop again: %T", level, msg)
					}
				}
				if reasonRunStopping != "This run is already stopping" {
					t.Fatalf("reasonRunStopping = %q", reasonRunStopping)
				}
				if got := m.footer.Text(); got != reasonRunStopping {
					t.Errorf("%s: refusal = %q, want %q", level, got, "This run is already stopping")
				}
				if got := m.footer.Level(); got != sharedcomponents.LevelWarning {
					t.Errorf("%s: refusal level = %v, want Warn", level, got)
				}
			}
		})
	}
}

// Greyed means the header and the handler agree (Rule 130): a K that was lit before the stop is lit again
// only for another run.
func TestAFinishedStoppingRunStillSaysItIsFinished(t *testing.T) {
	runs := leftoverCreation(t)
	m, _ := step(t, runs.model(), testutil.Key(keymap.Kill))
	if got := m.footer.Text(); got != reasonRunSettled {
		t.Errorf("refusal on a settled cancelled run = %q, want the settled reason %q", got, reasonRunSettled)
	}
}

// ── U2, U3: the State column says it in words ────────────────────────────────

func TestAStoppingRunReadsStoppingInTheStateColumn(t *testing.T) {
	runs := newRegistryRuns(t)
	creation := runs.provision("dev", false)
	scan := runs.scan("~/work")
	plain := runs.provision("other", false)
	runs.cancel(creation)
	runs.cancel(scan)
	snapshot := runs.reg.Snapshot()
	byID := map[jobs.JobID]jobs.Run{}
	for _, run := range snapshot {
		byID[run.ID] = run
	}

	for name, want := range map[string]struct {
		run  jobs.Run
		text string
	}{
		"a creation being stopped":            {byID[creation], "stopping"},
		"a scan being stopped (every kind)":   {byID[scan], "stopping"},
		"a run nobody asked to stop":          {byID[plain], "running"},
		"a run that settled after the cancel": {settledCancelled(t), "cancelled"},
	} {
		if got := stateCell(want.run); got != want.text {
			t.Errorf("%s: State cell = %q, want %q", name, got, want.text)
		}
	}

	m := withRuns(t, snapshot...)
	if view := ansi.Strip(m.Render()); !strings.Contains(view, "stopping") {
		t.Errorf("the runs table does not show the word stopping:\n%s", view)
	}

	// The sort is by State(): a stopping run and a running one are the same rank.
	less := runColumns()[runColumnStateText].Less
	if less(runRow{Run: byID[plain]}, runRow{Run: byID[creation]}) || less(runRow{Run: byID[creation]}, runRow{Run: byID[plain]}) {
		t.Error("the State sort ranks a stopping run apart from a running one: the display changes, the order does not")
	}
}

func settledCancelled(t *testing.T) jobs.Run {
	t.Helper()
	runs := newRegistryRuns(t)
	id := runs.provision("dev", false)
	runs.cancel(id)
	runs.end(id, "cluster:dev", jobs.ItemSkipped, jobs.CancelledDetail)
	return runs.reg.Snapshot()[0]
}

func TestALeftoverRunReadsCancelledPartial(t *testing.T) {
	leftover := leftoverCreation(t).reg.Snapshot()[0]
	if got := stateCell(leftover); got != "cancelled, partial" {
		t.Errorf("State cell of a cancelled creation whose clean-up failed = %q, want %q", got, "cancelled, partial")
	}
	if got := settledCancelled(t); stateCell(got) != "cancelled" {
		t.Errorf("State cell of a cleanly cancelled creation = %q, want cancelled", stateCell(got))
	}

	// A scan cancelled with a failed item is a plain cancellation: only a kind that compensates has a leftover.
	scans := newRegistryRuns(t)
	id := scans.scan("~/work")
	scans.cancel(id)
	scans.end(id, "~/work/a", jobs.ItemFailed, "scan failed")
	if got := stateCell(scans.reg.Snapshot()[0]); got != "cancelled" {
		t.Errorf("State cell of a cancelled scan with a failed target = %q, want cancelled", got)
	}

	// The sort keeps comparing State(): the word is display, not rank.
	less := runColumns()[runColumnStateText].Less
	clean := settledCancelled(t)
	if less(runRow{Run: clean}, runRow{Run: leftover}) || less(runRow{Run: leftover}, runRow{Run: clean}) {
		t.Error("the State sort ranks a partial run apart from a cancelled one")
	}

	// Without colour the word is still the whole message (WCAG 1.4.1).
	m := withRuns(t, leftover)
	if view := ansi.Strip(m.Render()); !strings.Contains(view, "cancelled, partial") {
		t.Errorf("the runs table does not show the words cancelled, partial:\n%s", view)
	}
}

func TestTheStoppingAndPartialWordsAreFound(t *testing.T) {
	runs := newRegistryRuns(t)
	stopping := runs.provision("stopping-one", false)
	runs.cancel(stopping)
	runs.scan("~/work") // neither stopping nor partial
	partial := runs.provision("partial-one", false)
	runs.cancel(partial)
	runs.end(partial, "cluster:partial-one", jobs.ItemFailed, leftoverDetail)
	m := runs.model()
	if got := len(m.runTable.Visible()); got != 3 {
		t.Fatalf("the table holds %d runs, want 3", got)
	}

	for _, tc := range []struct{ query, label string }{
		{"stopping", "stopping-one"},
		{"partial", "partial-one"},
	} {
		mm, _ := step(t, m, testutil.Key("/"))
		for _, msg := range testutil.Type(tc.query) {
			mm, _ = step(t, mm, msg)
		}
		var labels []string
		for _, row := range mm.runTable.Visible() {
			labels = append(labels, row.Run.Label)
		}
		// The label of each creation also holds the word, so the filter is read on the State text: the
		// scan, which says neither, is out in both.
		if len(labels) != 1 || labels[0] != tc.label {
			t.Errorf("/%s leaves %q, want only %q", tc.query, labels, tc.label)
		}
	}
}

func TestTheStateColumnWidensOnlyForAPartialRun(t *testing.T) {
	stateWidth := func(m Model) (width int, started bool) {
		for _, c := range m.runTable.Table().Columns() {
			switch {
			case strings.HasPrefix(c.Title, "State"):
				width = c.Width
			case strings.HasPrefix(c.Title, "Started"):
				started = true
			}
		}
		return width, started
	}

	plain := withRuns(t, run(1, jobs.KindScan, "~/work", jobs.ItemRunning), run(2, jobs.KindScan, "~/other", jobs.ItemDone))
	plain.resize(80, 20)
	plain = feed(t, plain, jobs.ChangedMsg{Runs: plain.runs})
	if w, _ := stateWidth(plain); w != 10 {
		t.Errorf("the State column is %d cells wide with no partial run, want 10 (unchanged)", w)
	}
	if got := plain.runTable.RenderedWidth(); got != 78 {
		t.Errorf("RenderedWidth = %d at 80 columns without a partial run, want 78 (Rule 116)", got)
	}

	snapshot := append(leftoverCreation(t).reg.Snapshot(), run(2, jobs.KindScan, "~/work", jobs.ItemRunning))
	snapshot[0].ID = 1
	partial := withRuns(t, snapshot...)
	partial.resize(80, 20)
	partial = feed(t, partial, jobs.ChangedMsg{Runs: partial.runs})
	w, started := stateWidth(partial)
	if w != 18 {
		t.Errorf("the State column is %d cells wide with a partial run, want 18 (the width of %q)", w, "cancelled, partial")
	}
	if !started {
		t.Error("the Started column is dropped at 80 columns by the widening: it must stay")
	}
	if got := partial.runTable.RenderedWidth(); got != 78 {
		t.Errorf("RenderedWidth = %d at 80 columns with a partial run, want 78 (Rule 116)", got)
	}
}

// The width is measured once and again only when the user changes what the table holds (datatable.Remeasure):
// a creation that turns partial WHILE the view is open must still show its whole state word, so the view asks
// for the new measure when a partial run appears or goes (cell "cancelled, partial" never cut to "cancelled…").
func TestAStateThatTurnsPartialWhileTheViewIsOpenIsNotCut(t *testing.T) {
	runs := newRegistryRuns(t)
	id := runs.provision("dev", false)
	runs.cancel(id)
	m := runs.model() // stopping
	m.resize(120, 20)
	m = feed(t, m, jobs.ChangedMsg{Runs: runs.reg.Snapshot()})

	runs.end(id, "cluster:dev", jobs.ItemFailed, leftoverDetail)
	m = feed(t, m, jobs.ChangedMsg{Runs: runs.reg.Snapshot()})

	for _, c := range m.runTable.Table().Columns() {
		if strings.HasPrefix(c.Title, "State") && c.Width < len("cancelled, partial") {
			t.Errorf("the State column is %d cells wide after the run turned partial, want %d: the word would be cut", c.Width, len("cancelled, partial"))
		}
	}
	if view := ansi.Strip(m.Render()); !strings.Contains(view, "cancelled, partial") {
		t.Errorf("the table cuts the state word:\n%s", view)
	}
}

// ── The footer sentence of the selected row ──────────────────────────────────

func TestTheRowSentenceOfAStoppingRun(t *testing.T) {
	m := stoppingCreation(t).model()
	want := indicator.Glyph(indicator.Running, true) + " Provision of dev is stopping"
	if got := m.status().Detail.String(); got != want {
		t.Errorf("the sentence of a run that is stopping = %q, want %q", got, want)
	}
	if got := ansi.Strip(m.RenderFooter(120)); !strings.Contains(got, "Provision of dev is stopping") {
		t.Errorf("the footer does not say the run is stopping:\n%s", got)
	}
}

func TestTheRowSentenceOfALeftoverRun(t *testing.T) {
	m := leftoverCreation(t).model()
	want := indicator.Glyph(indicator.Cancelled, true) + " Provision of dev was cancelled — " + leftoverDetail
	if got := m.status().Detail.String(); got != want {
		t.Errorf("the sentence of a leftover run = %q, want %q", got, want)
	}
}

func TestTheFailedTargetOfALeftoverRunSaysTheSameSentence(t *testing.T) {
	m, _ := step(t, leftoverCreation(t).model(), testutil.Key("right"))
	got := m.status().Detail.String()
	if !strings.Contains(got, "was cancelled — "+leftoverDetail) {
		t.Errorf("the failed target says %q, want the cancellation sentence ending with %q", got, leftoverDetail)
	}
	if strings.Contains(got, "last provision failed") {
		t.Errorf("the failed target of a cancelled creation says %q: the run was cancelled, it did not fail", got)
	}

	// A failed target of a run that was not cancelled keeps its own sentence.
	r := newRegistryRuns(t)
	id := r.provision("dev", false)
	r.end(id, "cluster:dev", jobs.ItemFailed, "The cluster did not become ready in time")
	failed, _ := step(t, r.model(), testutil.Key("right"))
	if got := failed.status().Detail.String(); !strings.Contains(got, "last provision failed") {
		t.Errorf("a failed creation that was not cancelled says %q, want its usual sentence", got)
	}
}

// ── Colour is never alone, and what carries the text is readable ─────────────

func TestTheCancellationIsReadableWithoutColour(t *testing.T) {
	// The notice, the state words and the row sentences must hold with every escape sequence removed.
	r := newRegistryRuns(t)
	r.provision("dev", false)
	m, _ := step(t, r.model(), testutil.Key(keymap.Kill))
	if got := ansi.Strip(m.RenderFooter(120)); !strings.Contains(got, stopNotice) {
		t.Errorf("the notice is not readable without colour:\n%s", got)
	}

	for what, runs := range map[string]*registryRuns{"stopping": stoppingCreation(t), "partial": leftoverCreation(t)} {
		view := ansi.Strip(runs.model().Render())
		want := map[string]string{"stopping": "stopping", "partial": "cancelled, partial"}[what]
		if !strings.Contains(view, want) {
			t.Errorf("%s: the table says no %q once the colours are removed:\n%s", what, want, view)
		}
	}
}

// WCAG 1.4.3: the word "cancelled, partial" is text. Its colour is the Failed indicator's where that
// reaches the text ratio, and the plain text colour where it does not; either way every shipped theme
// reads it, on the background and on the selected row.
func TestThePartialStateColourReachesItsContrastOnEveryTheme(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the user's own themes are not part of the shipped set
	names, err := theme.ListThemes()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < 13 {
		t.Fatalf("ListThemes = %v, want the default and the twelve shipped themes", names)
	}
	t.Cleanup(func() { theme.ApplyTheme(theme.DefaultTheme()) })

	leftover := leftoverCreation(t).reg.Snapshot()[0]
	for _, name := range names {
		th, err := theme.LoadTheme(name)
		if err != nil {
			t.Errorf("theme %s: %v", name, err)
			continue
		}
		theme.ApplyTheme(theme.DefaultTheme())
		theme.ApplyTheme(th)
		fg := runColumns()[runColumnStateText].Style(runRow{Run: leftover}).GetForeground()
		for _, surface := range []struct {
			name string
			bg   color.Color
		}{
			{"ColorBackground", theme.ColorBackground},
			{"ColorTableLineSelected", theme.ColorTableLineSelected},
		} {
			ratio, err := theme.ContrastRatio(fg, surface.bg)
			if err != nil {
				t.Errorf("theme %s: %v", name, err)
				continue
			}
			if ratio < 4.5 {
				t.Errorf("theme %s: the partial state word %s on %s %s is %.2f:1, want >= 4.5:1", name, theme.Hex(fg), surface.name, theme.Hex(surface.bg), ratio)
			}
		}
	}
}

// ── U8: the help ─────────────────────────────────────────────────────────────

func TestTheHelpSaysACreationCanBeStopped(t *testing.T) {
	content := newModel(t).GetHelpContent()
	var runs, stopping string
	for _, s := range content.Sections {
		switch s.Title {
		case "Runs":
			runs = s.Body
		case "Stopping work":
			stopping = s.Body
		}
	}
	const paragraph = "A cluster creation can be stopped while it waits or runs, with no confirmation: what it had made is deleted, " +
		"which can take a few seconds, and the run reads 'stopping' until then, 'cancelled' after. " +
		"If that deletion fails the run reads 'cancelled, partial': delete the cluster from :clusters. " +
		"A cluster deletion cannot be stopped."
	if !strings.Contains(stopping, paragraph) {
		t.Errorf("the Stopping work section lacks the paragraph about a creation:\n%s", stopping)
	}
	for _, want := range []string{
		"stopping (asked to stop, not settled yet)",
		"'cancelled, partial' is a cancelled cluster creation whose clean-up failed",
	} {
		if !strings.Contains(runs, want) {
			t.Errorf("the State line of the Runs section lacks %q:\n%s", want, runs)
		}
	}
	// "at any time" was never true: the stop of a creation is not offered while it is stopping.
	if strings.Contains(stopping, "at any time") {
		t.Error("the help promises a stop at any time")
	}
}

// G10's run-time half for the new states: nothing the view says about a stop names the cluster tool.
func TestNoTextOfTheCancellationNamesTheTool(t *testing.T) {
	var texts []string
	notice, _ := step(t, newRegistryRunsModel(t), testutil.Key(keymap.Kill))
	texts = append(texts, notice.footer.Text(), reasonRunStopping, leftoverDetail, stopNotice)
	for name, runs := range map[string]*registryRuns{"stopping": stoppingCreation(t), "partial": leftoverCreation(t)} {
		m := runs.model()
		texts = append(texts, name+": "+ansi.Strip(m.Render()), ansi.Strip(m.RenderFooter(160)), m.status().Detail.String())
		inside, _ := step(t, m, testutil.Key("right"))
		texts = append(texts, ansi.Strip(inside.Render()), inside.status().Detail.String())
	}
	texts = append(texts, helpWords(newModel(t).GetHelpContent())...)
	for _, text := range texts {
		if loc := toolWord.FindStringIndex(text); loc != nil {
			from, to := max(loc[0]-30, 0), min(loc[1]+30, len(text))
			t.Errorf("a text of the cancellation holds the word of the tool (guard G10): ...%q...", text[from:to])
		}
	}
}

func newRegistryRunsModel(t *testing.T) Model {
	t.Helper()
	r := newRegistryRuns(t)
	r.provision("dev", false)
	return r.model()
}
