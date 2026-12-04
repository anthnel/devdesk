package clusters

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888): what the view says about a stop and a start, in the footer, in the activity column and in
// the State cell, and what it greys while one runs. As for a creation and a deletion, the view keeps the copy of
// the registry a jobs.ChangedMsg carries and derives everything from it, with no timer. What is new here is the
// State cell: while a start runs the row must not read `running` just because the engine says every node is up
// (the nodes run 0.6 s after the call and the API server answers 6 to 13 s later), nor `stopped` while a stop
// is still at it; and the key `D`, which a stop or a start of the same name greys.

const (
	poweringHint = " · runs in the background, see :jobs"
	powerFailed  = "Failed to start cluster 'dev' — " + cluster.MsgStartTimeout
)

func powerFailureRecord(seq uint64, kind jobs.Kind, name, contextName, detail string) jobs.Failure {
	n := mustExisting(name)
	return jobs.Failure{
		FailureKey: jobs.FailureKey{Kind: kind, Target: n.JobTarget(), Context: contextName},
		Display:    n.JobDisplay(), Detail: detail, Seq: seq,
	}
}

// ── The State cell (criterion 3) ─────────────────────────────────────────────

// While a start runs, the row reads `starting`, even though the list says every node runs: the proof that the
// API server answers comes at the end of the call, and until then the cluster is not "running".
func TestTheRowReadsStartingUntilTheStartEnds(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("ci", 1, 0), cluster.OriginDevDesk)}
	m := loaded(t, rows...)
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Fatalf("setup: the state is %q, want running", got)
	}

	reg := newRegistryAt(startAt)
	id := reg.power(ctxName, jobs.KindStart, "dev")
	m = feed(t, m, reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Errorf("a start that waits for the lane reads %q, want the state of the nodes (running): nothing started yet", got)
	}

	reg.startPowered(id, "dev")
	m = feed(t, m, reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "starting" {
		t.Errorf("a running start reads %q, want starting: the API server may not answer yet", got)
	}
	if got := stateOf(t, m, "ci"); got != "running" {
		t.Errorf("another cluster reads %q while dev starts, want running", got)
	}
	// A read in the middle of the wait (ctrl+r, the list of the engine) changes nothing: it says what the
	// containers say, and the registry says what the call is doing.
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
	if got := stateOf(t, m, "dev"); got != "starting" {
		t.Errorf("after a read during the wait the row reads %q, want starting", got)
	}

	reg.finishPowered(id, "dev", jobs.ItemDone, "")
	m = feed(t, m, reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Errorf("a finished start reads %q, want the state of the nodes (running)", got)
	}
}

func TestTheRowReadsStoppingWhileTheStopRuns(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)}
	m := loaded(t, rows...)
	reg := newRegistryAt(startAt)
	id := reg.power(ctxName, jobs.KindStop, "dev")
	m = feed(t, m, reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Errorf("a stop that waits for the lane reads %q, want running: nothing stopped yet", got)
	}

	reg.startPowered(id, "dev")
	m = feed(t, m, reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "stopping" {
		t.Errorf("a running stop reads %q, want stopping", got)
	}

	// A failed stop leaves the nodes as they are: the row says what the list says again.
	reg.finishPowered(id, "dev", jobs.ItemFailed, cluster.MsgStopTimeout)
	m = feed(t, m, reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Errorf("after a failed stop the row reads %q, want the state of the nodes", got)
	}
}

// The word is a fact about the engine's cluster, not about a context: a start another context began is a start.
// A run that is not a cluster's (a deletion of a directory with the same name) says nothing.
func TestThePendingWordIsAboutTheClusterWhateverTheContext(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 0, 1), cluster.OriginDevDesk)}

	reg := newRegistryAt(startAt)
	reg.startPowered(reg.power("other", jobs.KindStart, "dev"), "dev")
	m := feed(t, loaded(t, rows...), reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "starting" {
		t.Errorf("a start of another context reads %q, want starting: the cluster lives on the engine", got)
	}

	reg = newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "dev"), "dev")
	m = feed(t, loaded(t, rows...), reg.changed(ctxName))
	if got := stateOf(t, m, "dev"); got != "stopped" {
		t.Errorf("a deletion reads %q in the State cell, want the state of the nodes: its word is the activity column's", got)
	}
}

// The word is searched and sorted like the state it replaces: a filter on `starting` finds the row.
func TestTheFilterFindsAClusterThatIsStarting(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("ci", 1, 0), cluster.OriginDevDesk)}
	reg := newRegistryAt(startAt)
	reg.startPowered(reg.power(ctxName, jobs.KindStart, "dev"), "dev")
	m := feed(t, loaded(t, rows...), reg.changed(ctxName))

	m, _ = press(t, m, "/")
	m = typeText(t, m, "starting")
	m, _ = press(t, m, "enter")

	if got := namesOf(m); len(got) != 1 || got[0] != "dev" {
		t.Errorf("rows after the filter `starting` = %v, want only dev", got)
	}
}

// ── The activity column and the line of the row ──────────────────────────────

func TestARowShowsTheStopOrStartOfItsCluster(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("ci", 1, 0), cluster.OriginDevDesk)}
	for _, p := range powerOps {
		t.Run(p.word+" running", func(t *testing.T) {
			reg := newRegistryAt(startAt)
			reg.startPowered(reg.power(ctxName, p.kind, "dev"), "dev")
			m := feed(t, loaded(t, rows...), reg.changed(ctxName))
			if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Running) {
				t.Errorf("the dev row does not show the running dot: %q", line)
			}
			if line := lineOf(m, "ci"); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Queued) {
				t.Errorf("the ci row shows the activity of dev: %q", line)
			}
		})
		t.Run(p.word+" queued", func(t *testing.T) {
			reg := newRegistryAt(startAt)
			reg.power(ctxName, p.kind, "dev")
			m := feed(t, loaded(t, rows...), reg.changed(ctxName))
			if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Queued) {
				t.Errorf("the dev row does not show the queued mark: %q", line)
			}
		})
		t.Run(p.word+" failed", func(t *testing.T) {
			reg := newRegistryAt(startAt)
			id := reg.power(ctxName, p.kind, "dev")
			reg.startPowered(id, "dev")
			reg.finishPowered(id, "dev", jobs.ItemFailed, cluster.MsgFailed)
			m := selectName(t, feed(t, loaded(t, rows...), reg.changed(ctxName)), "dev")
			if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Failed) {
				t.Errorf("the dev row does not show the failure: %q", line)
			}
			if got, want := footerLine(m), ": last "+p.word+" failed — "+cluster.MsgFailed; !strings.Contains(got, want) {
				t.Errorf("footer = %q, want it to say %q", got, want)
			}
		})
		t.Run(p.word+" done: the row is at rest again", func(t *testing.T) {
			reg := newRegistryAt(startAt)
			id := reg.power(ctxName, p.kind, "dev")
			reg.startPowered(id, "dev")
			reg.finishPowered(id, "dev", jobs.ItemDone, "")
			m := feed(t, loaded(t, rows...), reg.changed(ctxName))
			if line := lineOf(m, "dev"); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Failed) {
				t.Errorf("a finished %s still marks the row: %q", p.word, line)
			}
		})
	}
}

func TestTheSentenceOfARowNamesTheStopOrStartThatRunsOrWaits(t *testing.T) {
	for _, p := range powerOps {
		for _, tc := range []struct {
			name   string
			queued bool
			lead   string
		}{
			{"running", false, p.running + " "},
			{"queued", true, "Queued: " + p.word + " "},
		} {
			t.Run(p.word+" "+tc.name, func(t *testing.T) {
				reg := newRegistryAt(startAt)
				id := reg.power(ctxName, p.kind, "dev")
				if !tc.queued {
					reg.startPowered(id, "dev")
				}
				m := feed(t, loaded(t, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)), reg.changed(ctxName))
				row, ok := m.table.Selected()
				if !ok {
					t.Fatal("no row selected")
				}

				detail := components.DescribeRow(m.rowQuery(row)).Detail

				if detail.Lead != tc.lead || detail.Target != "cluster 'dev'" {
					t.Errorf("the row says %q %q, want %q 'cluster 'dev''", detail.Lead, detail.Target, tc.lead)
				}
			})
		}
	}
}

// ── What is being stopped or started, in the footer ──────────────────────────

func TestTheFooterSaysWhatIsBeingStoppedOrStarted(t *testing.T) {
	type op struct {
		kind  jobs.Kind
		name  string
		since time.Duration // how long ago it started, -1 = still queued
		ctx   string
	}
	for _, tc := range []struct {
		name  string
		ops   []op
		now   time.Duration
		want  string
		shown bool
	}{
		{"a stop runs", []op{{jobs.KindStop, "dev", 0, ctxName}}, 4 * time.Second, "Stopping cluster 'dev' — 4s" + poweringHint, true},
		{"a start runs", []op{{jobs.KindStart, "dev", 0, ctxName}}, 9 * time.Second, "Starting cluster 'dev' — 9s" + poweringHint, true},
		{"a long start", []op{{jobs.KindStart, "dev", 0, ctxName}}, 72 * time.Second, "Starting cluster 'dev' — 1m12s" + poweringHint, true},
		{"a stop waits", []op{{jobs.KindStop, "dev", -1, ctxName}}, time.Minute, "Waiting to stop cluster 'dev' — another cluster operation runs first" + waitingHint, true},
		{"a start waits", []op{{jobs.KindStart, "dev", -1, ctxName}}, time.Minute, "Waiting to start cluster 'dev' — another cluster operation runs first" + waitingHint, true},
		{"a start runs, a creation and a stop wait", []op{{jobs.KindStart, "dev", 0, ctxName}, {jobs.KindProvision, "prod", -1, ctxName}, {jobs.KindStop, "ci", -1, ctxName}}, 9 * time.Second,
			"Starting cluster 'dev' — 9s · 2 more waiting" + waitingHint, true},
		{"a creation runs, a stop waits", []op{{jobs.KindProvision, "dev", 0, ctxName}, {jobs.KindStop, "prod", -1, ctxName}}, 72 * time.Second,
			"Creating cluster 'dev' — 1m12s · 1 more waiting" + waitingHint, true},
		{"a stop and a deletion wait, none runs", []op{{jobs.KindStop, "dev", -1, ctxName}, {jobs.KindDelete, "prod", -1, ctxName}}, 0,
			"Waiting to stop cluster 'dev' — another cluster operation runs first · 1 more waiting" + waitingHint, true},
		{"a stop of another context is not shown", []op{{jobs.KindStop, "dev", 0, "other"}}, time.Minute, "", false},
		{"only the operations of this context are counted", []op{{jobs.KindStart, "dev", 0, ctxName}, {jobs.KindStop, "ci", -1, "other"}}, 9 * time.Second,
			"Starting cluster 'dev' — 9s" + poweringHint, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			for _, o := range tc.ops {
				var id jobs.JobID
				switch o.kind {
				case jobs.KindProvision:
					id = reg.provision(o.ctx, o.name)
				case jobs.KindDelete:
					id = reg.deletion(o.ctx, o.name)
				default:
					id = reg.power(o.ctx, o.kind, o.name)
				}
				if o.since >= 0 {
					reg.clock = startAt.Add(o.since)
					reg.Advance(id, mustExisting(o.name).JobTarget(), jobs.ItemRunning, "")
				}
			}
			useNow(t, startAt.Add(tc.now))
			m := feed(t, loaded(t), reg.changed(ctxName))

			line, ok := m.operationLine()
			if ok != tc.shown {
				t.Fatalf("operationLine shown = %v, want %v (%q)", ok, tc.shown, line.Text)
			}
			if !tc.shown {
				if strings.Contains(m.status().Text, "cluster '") {
					t.Errorf("status = %q: an operation of another context is shown", m.status().Text)
				}
				return
			}
			if line.Text != tc.want || !line.Activity || line.Level != components.LevelInfo {
				t.Errorf("operationLine = %+v, want %q with the activity dot at level Info", line, tc.want)
			}
			if st := m.status(); st.Text != tc.want || !st.Activity {
				t.Errorf("status() = %+v, want the operation line", st)
			}
			if !m.WantsBlink() {
				t.Error("WantsBlink() = false while the footer shows the activity dot: it would stay fixed")
			}
		})
	}
}

// The footer of an 80-column terminal says the whole sentence on one line, with no colour needed to read it.
func TestTheStopAndStartLinesFitAnEightyColumnFooter(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			reg.startPowered(reg.power(ctxName, p.kind, "dev"), "dev")
			useNow(t, startAt.Add(9*time.Second))
			m := feed(t, loaded(t), reg.changed(ctxName))

			footer := ansi.Strip(m.RenderFooter(80))

			want := p.running + " cluster 'dev' — 9s" + poweringHint
			if !strings.Contains(footer, want) {
				t.Errorf("the 80-column footer is %q, want it to say %q whole", footer, want)
			}
			for _, line := range strings.Split(footer, "\n") {
				if w := ansi.StringWidth(line); w > 80 {
					t.Errorf("a footer line is %d cells wide: %q", w, line)
				}
			}
		})
	}
}

// The name is untrusted text: drawn printable and cut, whatever the operation.
func TestThePowerNameInTheFooterIsPrintableAndCut(t *testing.T) {
	m := feed(t, loaded(t), jobs.ChangedMsg{Context: ctxName, Runs: []jobs.Run{
		{ID: 1, Kind: jobs.KindStop, Context: ctxName, Label: "x", Items: []jobs.Item{
			{Target: "cluster:de\x07v", Display: "cluster 'de\x07v'", State: jobs.ItemRunning, RunningSince: startAt}}},
	}})
	useNow(t, startAt.Add(time.Second))
	line, ok := m.operationLine()
	if !ok || line.Text != "Stopping cluster 'de?v' — 1s"+poweringHint {
		t.Errorf("operationLine = %q (%v), want the control character drawn as ?", line.Text, ok)
	}

	long := strings.Repeat("n", 49)
	reg := newRegistryAt(startAt)
	reg.startPowered(reg.power(ctxName, jobs.KindStart, long), long)
	line, _ = feed(t, loaded(t), reg.changed(ctxName)).operationLine()
	if strings.Contains(line.Text, long) || !strings.HasPrefix(line.Text, "Starting cluster '") || !strings.HasSuffix(line.Text, "' — 1s"+poweringHint) {
		t.Errorf("operationLine = %q, want the name cut at the width of a name", line.Text)
	}
}

// The line is derived at each render: the duration moves with the frame the router sends, and the view arms
// no timer of its own (the activity guard bans tea.Tick in this package).
func TestTheStartLineMovesWithTheFrameAndHasNoTimer(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.startPowered(reg.power(ctxName, jobs.KindStart, "dev"), "dev")
	m := feed(t, loaded(t), reg.changed(ctxName))

	useNow(t, startAt.Add(7*time.Second))
	if got := footerLine(m); !strings.Contains(got, "Starting cluster 'dev' — 7s") {
		t.Fatalf("footer = %q, want 7s", got)
	}
	useNow(t, startAt.Add(9*time.Second))
	m, cmd := step(t, m, jobs.FrameMsg{Blink: false})
	if got := footerLine(m); !strings.Contains(got, "Starting cluster 'dev' — 9s") {
		t.Errorf("footer = %q after a frame and no key, want 9s", got)
	}
	if cmd != nil {
		t.Error("the frame returned a Cmd: the view arms no timer of its own, the router owns the chain")
	}
}

// The failure nobody read is said again, in the words of its kind, until a key: derived, no timer.
func TestAFailedStopOrStartIsSaidAgainUntilAKey(t *testing.T) {
	for _, tc := range []struct {
		kind   jobs.Kind
		detail string
		want   string
	}{
		{jobs.KindStart, cluster.MsgStartTimeout, powerFailed},
		{jobs.KindStop, cluster.MsgStopTimeout, "Failed to stop cluster 'dev' — " + cluster.MsgStopTimeout},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			m := fed(t, loaded(t, threeClusters()...))
			m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{powerFailureRecord(7, tc.kind, "dev", ctxName, tc.detail)}})

			if st := m.status(); st.Text != tc.want || st.Level != components.LevelError || st.Activity {
				t.Fatalf("status() = %+v, want %q at Error with no activity dot", st, tc.want)
			}
			m = feed(t, m, jobs.FrameMsg{Blink: true})
			m = clearMessage(t, m)
			if st := m.status(); st.Text != tc.want {
				t.Errorf("after a frame and an expiry status() = %q, want the failure still said", st.Text)
			}
			m, _ = press(t, m, "down")
			if st := m.status(); strings.Contains(st.Text, "Failed to "+string(tc.kind)) {
				t.Errorf("after a key status() = %q, want the failure gone", st.Text)
			}
		})
	}
	t.Run("the failure of another context is not said", func(t *testing.T) {
		m := fed(t, loaded(t))
		m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{powerFailureRecord(7, jobs.KindStart, "dev", "other", cluster.MsgStartTimeout)}})
		if st := m.status(); strings.Contains(st.Text, "Failed to start") {
			t.Errorf("status() = %q: the failure belongs to another context", st.Text)
		}
	})
}

// A stop that failed is not said again once a start of the same cluster worked, and the other way round: the
// registry clears the failure of the opposite operation, and the view, which reads its copy, stops saying it.
func TestAStopOrStartThatWorkedSilencesTheFailureOfTheOtherOne(t *testing.T) {
	for _, tc := range []struct {
		failed, worked jobs.Kind
		said           string
	}{
		{jobs.KindStop, jobs.KindStart, "Failed to stop cluster 'dev'"},
		{jobs.KindStart, jobs.KindStop, "Failed to start cluster 'dev'"},
	} {
		t.Run(string(tc.failed)+" then "+string(tc.worked), func(t *testing.T) {
			r := newRegistryAt(time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC))
			id := r.power(ctxName, tc.failed, "dev")
			r.startPowered(id, "dev")
			r.finishPowered(id, "dev", jobs.ItemFailed, cluster.MsgStopTimeout)

			m := fed(t, loaded(t, threeClusters()...))
			m = feed(t, m, r.changed(ctxName))
			if st := m.status(); !strings.Contains(st.Text, tc.said) || st.Level != components.LevelError {
				t.Fatalf("status() = %+v, want %q at Error before the other operation worked", st, tc.said)
			}

			id = r.power(ctxName, tc.worked, "dev")
			r.startPowered(id, "dev")
			r.finishPowered(id, "dev", jobs.ItemDone, "")
			m = feed(t, m, r.changed(ctxName))

			if st := m.status(); strings.Contains(st.Text, "Failed to") {
				t.Errorf("status() = %q, want the old failure of the %s gone after a %s worked", st.Text, tc.failed, tc.worked)
			}
		})
	}
}

// ── `D` while the cluster is being stopped or started (Rule 130) ─────────────

func TestDIsGreyedWhileTheClusterIsStoppedOrStarted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(reg *registryAt)
		reason string // "" when `D` stays available
	}{
		{"its stop is queued", func(reg *registryAt) { reg.power(ctxName, jobs.KindStop, "dev") }, reasonBeingStopped},
		{"its stop is running", func(reg *registryAt) { reg.startPowered(reg.power(ctxName, jobs.KindStop, "dev"), "dev") }, reasonBeingStopped},
		{"its start is queued", func(reg *registryAt) { reg.power(ctxName, jobs.KindStart, "dev") }, reasonBeingStarted},
		{"its start is running", func(reg *registryAt) { reg.startPowered(reg.power(ctxName, jobs.KindStart, "dev"), "dev") }, reasonBeingStarted},
		{"its start, begun in another context", func(reg *registryAt) { reg.startPowered(reg.power("other", jobs.KindStart, "dev"), "dev") }, reasonBeingStarted},
		{"another cluster's stop", func(reg *registryAt) { reg.startPowered(reg.power(ctxName, jobs.KindStop, "ci"), "ci") }, ""},
		{"its stop failed", func(reg *registryAt) {
			id := reg.power(ctxName, jobs.KindStop, "dev")
			reg.startPowered(id, "dev")
			reg.finishPowered(id, "dev", jobs.ItemFailed, cluster.MsgFailed)
		}, ""},
		{"its start is done", func(reg *registryAt) {
			id := reg.power(ctxName, jobs.KindStart, "dev")
			reg.startPowered(id, "dev")
			reg.finishPowered(id, "dev", jobs.ItemDone, "")
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			tc.setup(reg)
			m, _ := onDev(t, reg)

			got := m.availability().Delete
			if tc.reason == "" {
				if !got.Enabled() {
					t.Fatalf("`D` is greyed (%q) by an operation that is not on dev", got.Reason)
				}
				return
			}
			if got.Enabled() || got.Reason != tc.reason {
				t.Fatalf("availability.Delete = %+v, want greyed with %q", got, tc.reason)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
				t.Error("the header offers `D`: it must be greyed by the same computation")
			}
			next, cmd := step(t, m, testutil.Key(keymap.Delete))
			if next.deleteModal != nil {
				t.Error("`D` opened the confirmation while the cluster is being stopped or started")
			}
			testutil.Msgs(cmd)
			if next.footer.Text() != tc.reason || next.footer.Level() != components.LevelWarning {
				t.Errorf("`D` says %q at %v, want %q at Warn", next.footer.Text(), next.footer.Level(), tc.reason)
			}
		})
	}
}

// The name a view holds from the confirmation, before the registry hears of the run, greys `D` too, and so
// does a deletion that is started now: it is refused with the same sentence and registers nothing.
func TestADeletionIsRefusedOnANameBeingStoppedOrStarted(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.word, func(t *testing.T) {
			useLane(t)
			s := stoppable(clusterOf("dev", 1, 0))
			m, _ := deleteBase(t, deleteRows()...)
			m, _ = startPowerOf(t, selectName(t, m, "dev"), confirmedPowerFor(t, s, "dev", p.op))

			want := reasonBeingStopped
			if p.op == cluster.OpStart {
				want = reasonBeingStarted
			}
			if got := m.availability().Delete; got.Enabled() || got.Reason != want {
				t.Errorf("availability.Delete = %+v before the broadcast, want greyed with %q", got, want)
			}
			refusedWith(t, m, confirmedDeletionFor(t, fakeBackend(), "dev"), want)
		})
	}
	t.Run("through the registry", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.startPowered(reg.power("other", jobs.KindStop, "dev"), "dev")
		m := feed(t, newModel(t), reg.changed(ctxName))
		refusedWith(t, m, confirmedDeletionFor(t, fakeBackend(), "dev"), reasonBeingStopped)
	})
}

// ── What is read again, and never invented ───────────────────────────────────

// The view never makes a row up: a stop of a cluster the list does not hold changes no row.
func TestAPowerRunInventsNoRow(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.startPowered(reg.power(ctxName, jobs.KindStart, "ghost"), "ghost")
	m := feed(t, loaded(t, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)), reg.changed(ctxName))

	if got := namesOf(m); len(got) != 1 || got[0] != "dev" {
		t.Errorf("rows = %v, want only dev", got)
	}
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Errorf("dev reads %q, want running", got)
	}
}

// A cluster the fake started reads `running` on the next list: the end of the chain, with the engine's own
// answer (criterion 3, first half), and only the named cluster is touched (second half).
func TestAStartThatWorkedReadsRunningOnTheNextListAndTouchesOnlyItsCluster(t *testing.T) {
	useLane(t)
	s := stoppable(clusterOf("dev", 0, 1), clusterOf("prod", 1, 0), clusterOf("ci", 0, 1))
	m := listedBy(t, newModel(t), s, prereqOK())
	if got := []string{stateOf(t, m, "dev"), stateOf(t, m, "prod"), stateOf(t, m, "ci")}; strings.Join(got, ",") != "stopped,running,stopped" {
		t.Fatalf("setup: states = %v", got)
	}
	m = fed(t, m)
	m, start := startPowerOf(t, m, confirmedPowerFor(t, s, "dev", cluster.OpStart))

	done := poweredBy(t, powerStartedBy(t, start))
	m, cmd := step(t, m, done)
	if got, want := m.footer.Text(), "Started cluster 'dev'"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
	m, _ = run(t, m, cmd)

	if got, want := s.PowerCalls(), []clustertest.PowerCall{{Op: cluster.OpStart, Name: "dev"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the backend saw %v, want %v: a start of dev only", got, want)
	}
	for name, want := range map[string]string{"dev": "running", "prod": "running", "ci": "stopped"} {
		if got := stateOf(t, m, name); got != want {
			t.Errorf("%s reads %q after the start of dev, want %q", name, got, want)
		}
	}
}

// ── A refused or cancelled start leaves the list alone ───────────────────────

func TestACancelledPowerKeepsTheRowsAsTheyWere(t *testing.T) {
	useLane(t)
	s := stoppable(clusterOf("dev", 1, 0))
	m := settled(t, s, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
	m, _ = startPowerOf(t, m, confirmedPowerFor(t, s, "dev", cluster.OpStop))

	m, cmd := step(t, m, ClusterPowerDoneMsg{Name: dev, Op: cluster.OpStop, Context: ctxName, Err: context.Canceled})

	testutil.Msgs(cmd)
	if got := stateOf(t, m, "dev"); got != "running" {
		t.Errorf("dev reads %q after a cancelled stop, want running", got)
	}
}
