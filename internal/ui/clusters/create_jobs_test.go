package clusters

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a1 (DEVDESK-880), step 6: what the view says about a creation, in the footer and in the activity
// column, how it sums it up, and what it reads again. Plan 63a E1 to E8.
//
// The view does not read the registry: it keeps the copy a jobs.ChangedMsg carries (D1) and derives
// everything from it, with no timer. A creation of another context is not shown, but its name is taken
// whatever the context (beingCreated), because the cluster lives on the engine and not in a context.

const ctxName = "ctx"

var startAt = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// ── The sentences ────────────────────────────────────────────────────────────

func TestASuccessSaysTheClusterIsReadyAndReadsTheList(t *testing.T) {
	fake := fakeBackend(clusterOf("aa", 1, 0), clusterOf("bb", 1, 0), clusterOf("dev", 1, 0))
	m := loadedOn(t, fake, rowOf(clusterOf("aa", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("bb", 1, 0), cluster.OriginDevDesk))
	before := fake.ListCalls()

	m, cmd := step(t, m, ClusterCreatedMsg{Name: mustParse("dev")})

	// OC-66: Y copies the export of the kubeconfig the tool wrote, and the sentence names the key.
	if got, want := m.footer.Text(), "Cluster 'dev' is ready — Y copies the KUBECONFIG export"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
	if m.footer.Level() != components.LevelInfo {
		t.Errorf("level = %v, want Info: a creation that worked is a neutral fact", m.footer.Level())
	}
	if got := fake.ListCalls(); got != before {
		t.Fatalf("the list was read %d times in Update, want 0: the read is a Cmd (Rule 110)", got-before)
	}

	m, msgs := run(t, m, cmd)
	if got := fake.ListCalls(); got != before+1 {
		t.Errorf("the list was read %d times after the success, want exactly 1", got-before)
	}
	if _, ok := firstOf[ClustersListedMsg](msgs); !ok {
		t.Error("the command did not answer with the list")
	}
	if row, ok := m.table.Selected(); !ok || row.Cluster.Name != "dev" {
		t.Errorf("the cursor is on %+v, want the cluster that was just created, after two others", row.Cluster.Name)
	}

	// The cursor goes there once: later reads leave it where the user put it.
	m, _ = press(t, m, "up")
	m, _ = press(t, m, "up")
	m = listedBy(t, m, fake, prereqOK())
	if row, _ := m.table.Selected(); row.Cluster.Name != "aa" {
		t.Errorf("after a later read the cursor is on %q, want it to stay on aa", row.Cluster.Name)
	}
}

func firstOf[T any](msgs []tea.Msg) (T, bool) {
	for _, m := range msgs {
		if v, ok := m.(T); ok {
			return v, true
		}
	}
	var zero T
	return zero, false
}

func TestAFailureSaysItsFixedSentenceAndLogsItsCause(t *testing.T) {
	dev := mustParse("dev")
	docker := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, dev, "the daemon is down", dockerUnreachable())
	podman := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, dev, "the socket is gone", podmanUnreachable())
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"port taken", cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "port 8080 is already allocated", nil)},
		{"image pull", cluster.NewError(cluster.ClassImagePull, cluster.OpCreate, dev, "toomanyrequests", nil)},
		{"timeout", cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "Timed out waiting for Ready", nil)},
		{"name taken", cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "already exists", nil)},
		{"kubeconfig unsafe", cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, dev, "mode 0644", nil)},
		{"the Docker engine is down", docker},
		{"the Podman engine is down", podman},
		{"an unknown failure never shows its cause", cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "marker-xyz", nil)},
		{"an error of no class", errors.New("marker-xyz")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logged := capturedLog(t)
			fake := fakeBackend()
			m := loadedOn(t, fake)
			before := fake.ListCalls()

			m, cmd := step(t, m, ClusterCreatedMsg{Name: dev, Err: tc.err})

			want := "Failed to provision cluster 'dev' — " + cluster.UserMessage(tc.err)
			if got := m.footer.Text(); got != want {
				t.Errorf("footer = %q, want exactly %q", got, want)
			}
			if m.footer.Level() != components.LevelError {
				t.Errorf("level = %v, want Error", m.footer.Level())
			}
			if strings.Contains(m.footer.Text(), "marker-xyz") {
				t.Errorf("the cause of the tool reached the footer: %q", m.footer.Text())
			}
			wantLog := "ERROR [ui/clusters] create dev: " + cluster.LogText(tc.err)
			if !strings.Contains(logged.String(), wantLog) {
				t.Errorf("log = %q, want it to hold %q (the cause goes to the log, through LogText, never %%v)", logged.String(), wantLog)
			}
			if fake.ListCalls() != before {
				t.Error("the list was read in Update")
			}
			run(t, m, cmd)
			if got := fake.ListCalls(); got != before+1 {
				t.Errorf("the list was read %d times after the failure, want 1: a half-made cluster must appear", got-before)
			}
		})
	}
}

// A footer sentence of the engine is the one of the engine layer, relayed word for word.
func TestAnEngineFailureRelaysTheSentenceOfTheEngineLayer(t *testing.T) {
	err := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, mustParse("dev"), "x", dockerUnreachable())
	m, _ := step(t, loadedOn(t, fakeBackend()), ClusterCreatedMsg{Name: mustParse("dev"), Err: err})
	if want := "Failed to provision cluster 'dev' — Cannot reach the Docker daemon — is it running?"; m.footer.Text() != want {
		t.Errorf("footer = %q, want %q", m.footer.Text(), want)
	}
}

func TestACancelledCreationSaysNothing(t *testing.T) {
	fake := fakeBackend()
	m := loadedOn(t, fake)
	before := fake.ListCalls()

	m, cmd := step(t, m, ClusterCreatedMsg{Name: mustParse("dev"), Err: context.Canceled})

	if m.footer.IsSet() {
		t.Errorf("the footer says %q: a creation that never started is :jobs' business, nothing failed", m.footer.Text())
	}
	run(t, m, cmd)
	if fake.ListCalls() != before {
		t.Error("the list was read after a cancelled creation: nothing was created")
	}
}

// E4: nodes may appear up to 30 s after a failed creation (measured on Docker): a second read follows.
// The delay is a command that waits on a timer of its own, NOT tea.Tick: the activity guard of the router
// (TestActivityGuardMigratedSourcesUseNoRetiredMechanism, A-16) fails on any reference to bubbletea's Tick
// in internal/ui/clusters, a migrated view whose rows are animated by the router's one tick.
func TestNodesThatMayRemainAreReadAgainLater(t *testing.T) {
	useRelistAfter(t, time.Millisecond)
	dev := mustParse("dev")
	remain := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "", nil)
	remain.NodesMayRemain = true

	for _, tc := range []struct {
		name      string
		err       error
		wantLater bool
	}{
		{"nodes may remain", remain, true},
		{"nodes may remain, wrapped", fmt.Errorf("creating: %w", remain), true},
		{"the deadline of DevDesk", fmt.Errorf("creating: %w", context.DeadlineExceeded), true},
		{"a timeout wrapping the deadline", cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", context.DeadlineExceeded), true},
		{"port taken, no flag", cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil), false},
		{"a success", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fakeBackend()
			m := loadedOn(t, fake)
			before := fake.ListCalls()

			m, cmd := step(t, m, ClusterCreatedMsg{Name: dev, Err: tc.err})
			var relist []clustersRelistMsg
			for _, msg := range testutil.Msgs(cmd) {
				switch v := msg.(type) {
				case clustersRelistMsg:
					relist = append(relist, v)
				case ClustersListedMsg:
					m, _ = step(t, m, v)
				}
			}

			if got := fake.ListCalls(); got != before+1 {
				t.Errorf("the immediate read happened %d times, want 1", got-before)
			}
			if !tc.wantLater {
				if len(relist) != 0 {
					t.Errorf("a delayed read was scheduled for %s", tc.name)
				}
				return
			}
			if len(relist) != 1 || relist[0].name != dev {
				t.Fatalf("delayed reads = %+v, want one for dev", relist)
			}
			m, cmd = step(t, m, relist[0])
			run(t, m, cmd)
			if got := fake.ListCalls(); got != before+2 {
				t.Errorf("the delayed read did not happen: %d reads, want 2", got-before)
			}
		})
	}
}

// The delayed read is the view's: with nothing answered yet there is no backend to ask.
func TestADelayedReadWithNoBackendDoesNothing(t *testing.T) {
	m := newModel(t)
	if _, cmd := step(t, m, clustersRelistMsg{name: mustParse("dev")}); cmd != nil {
		t.Errorf("a delayed read with no backend returned a command: %v", testutil.Msgs(cmd))
	}
}

// The default delay is the measured one, and nothing hard-codes another.
func TestTheDelayedReadWaitsForTheMeasuredDelay(t *testing.T) {
	if relistAfter != cluster.NodesMayAppearWithin {
		t.Errorf("relistAfter = %v, want cluster.NodesMayAppearWithin", relistAfter)
	}
	if cluster.NodesMayAppearWithin != 30*time.Second {
		t.Errorf("cluster.NodesMayAppearWithin = %v, want 30s", cluster.NodesMayAppearWithin)
	}
	if createTimeout != 15*time.Minute {
		t.Errorf("createTimeout = %v, want 15m (hypothesis X6: a pull plus the 5 minute wait)", createTimeout)
	}
}

// ── What is being created, in the footer ─────────────────────────────────────

// OC-63a2 (UX review R15): the line says the user may leave, and the duration always comes BEFORE the hint,
// so a cut at 80 columns removes the hint and never the name or the time. `:jobs` is a command name and
// not a key (Rule 134 does not apply).
const (
	inBackground = " · runs in the background, see :jobs"
	seeJobs      = " · see :jobs"
)

func TestTheFooterSaysWhatIsBeingCreated(t *testing.T) {
	type creation struct {
		name  string
		since time.Duration // how long ago it started, -1 = still queued
		ctx   string
	}
	for _, tc := range []struct {
		name  string
		runs  []creation
		now   time.Duration
		want  string
		shown bool
	}{
		{"running", []creation{{"dev", 0, ctxName}}, 72 * time.Second, "Creating cluster 'dev' — 1m12s" + inBackground, true},
		{"just started", []creation{{"dev", 0, ctxName}}, 0, "Creating cluster 'dev' — 0s" + inBackground, true},
		{"seconds", []creation{{"dev", 0, ctxName}}, 12 * time.Second, "Creating cluster 'dev' — 12s" + inBackground, true},
		{"a clock that went back", []creation{{"dev", 0, ctxName}}, -time.Minute, "Creating cluster 'dev' — 0s" + inBackground, true},
		{"queued alone", []creation{{"dev", -1, ctxName}}, time.Minute, "Waiting to create cluster 'dev' — another cluster operation runs first" + seeJobs, true},
		{"running with two waiting", []creation{{"dev", 0, ctxName}, {"dev-2", -1, ctxName}, {"dev-3", -1, ctxName}}, 72 * time.Second,
			"Creating cluster 'dev' — 1m12s · 2 more waiting" + seeJobs, true},
		{"running with one waiting", []creation{{"dev", 0, ctxName}, {"dev-2", -1, ctxName}}, 72 * time.Second,
			"Creating cluster 'dev' — 1m12s · 1 more waiting" + seeJobs, true},
		{"two queued and none running", []creation{{"dev", -1, ctxName}, {"dev-2", -1, ctxName}}, 0,
			"Waiting to create cluster 'dev' — another cluster operation runs first · 1 more waiting" + seeJobs, true},
		{"a creation of another context is not shown", []creation{{"dev", 0, "other"}}, time.Minute, "", false},
		{"only the creations of this context are counted", []creation{{"dev", 0, ctxName}, {"dev-2", -1, "other"}}, 72 * time.Second,
			"Creating cluster 'dev' — 1m12s" + inBackground, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			for _, c := range tc.runs {
				id := reg.provision(c.ctx, c.name)
				if c.since >= 0 {
					reg.clock = startAt.Add(c.since)
					reg.start(id, c.name)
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
					t.Errorf("status = %q: a creation of another context is shown", m.status().Text)
				}
				return
			}
			if line.Text != tc.want || !line.Activity || line.Level != components.LevelInfo {
				t.Errorf("operationLine = %+v, want %q with the activity dot at level Info", line, tc.want)
			}
			if st := m.status(); st.Text != tc.want || !st.Activity {
				t.Errorf("status() = %+v, want the creation line", st)
			}
			if !m.WantsBlink() {
				t.Error("WantsBlink() = false while the footer shows the activity dot: it would stay fixed")
			}
		})
	}
}

// The wait for the lane is not counted: the clock starts when the item runs (RunningSince).
func TestTheElapsedTimeStartsWhenTheCreationRuns(t *testing.T) {
	reg := newRegistryAt(startAt)
	id := reg.provision(ctxName, "dev")
	reg.clock = startAt.Add(10 * time.Minute) // ten minutes in the queue
	reg.start(id, "dev")
	useNow(t, startAt.Add(10*time.Minute+5*time.Second))

	line, ok := feed(t, loaded(t), reg.changed(ctxName)).operationLine()
	if !ok || line.Text != "Creating cluster 'dev' — 5s"+inBackground {
		t.Errorf("operationLine = %q, want 5s: the time in the queue is not counted", line.Text)
	}
}

func TestALongNameIsCutInTheFooterLine(t *testing.T) {
	long := strings.Repeat("n", 49)
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, long), long)
	useNow(t, startAt.Add(time.Second))

	line, _ := feed(t, loaded(t), reg.changed(ctxName)).operationLine()
	want := "Creating cluster '" + theme.TruncateWidth(long, maxNameCells) + "' — 1s" + inBackground
	if line.Text != want {
		t.Errorf("operationLine = %q, want %q (the name is cut at %d cells)", line.Text, want, maxNameCells)
	}
	if strings.Contains(line.Text, long) {
		t.Error("the whole name of 49 characters is in the line")
	}
}

// Names are untrusted text and are drawn printable (components.Printable).
func TestTheNameInTheFooterIsPrintable(t *testing.T) {
	m := feed(t, loaded(t), jobs.ChangedMsg{Context: ctxName, Runs: []jobs.Run{{
		ID: 1, Kind: jobs.KindProvision, Context: ctxName, Label: "x",
		Items: []jobs.Item{{Target: "cluster:dev", Display: "cluster 'de\x1b[2Jv'", State: jobs.ItemRunning, RunningSince: startAt}},
	}}})
	line, ok := m.operationLine()
	if ok && strings.ContainsRune(line.Text, 0x1b) {
		t.Errorf("an escape sequence reached the footer line: %q", line.Text)
	}
}

// The order of the status line (plan E1): the load of an empty table, the engine, a notice at Error,
// THEN the creation, then the selected row, then a notice at Info.
func TestTheCreationLineComesBeforeTheSelectedRow(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "ci2"), "ci2")
	useNow(t, startAt.Add(time.Second))

	m := loaded(t, threeClusters()...)
	m = selectName(t, m, "dev")
	if m.status().Detail.Lead == "" {
		t.Fatal("setup: the selected row has no line of its own")
	}
	m = feed(t, m, reg.changed(ctxName))

	if st := m.status(); st.Text != "Creating cluster 'ci2' — 1s"+inBackground || st.Detail.Lead != "" {
		t.Errorf("status() = %+v, want the creation line and nothing of the selected row", st)
	}

	// When the creation ends the row's own line comes back.
	reg.finish(1, "ci2", jobs.ItemDone, "")
	m = feed(t, m, reg.changed(ctxName))
	if st := m.status(); st.Text != "" || st.Detail.Lead != "dev — 3 of 3 nodes running" {
		t.Errorf("status() = %+v after the creation ended, want the row's line back", st)
	}
}

func TestAnErrorNoticeComesBeforeTheCreationLine(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	m := loadedWith(t, newModel(t), prereqWithDetectError(fmt.Errorf("the tool did not answer")), threeClusters()...)
	m = feed(t, m, reg.changed(ctxName))

	if st := m.status(); st.Text != cluster.NoticeToolUnanswered || st.Level != components.LevelError {
		t.Errorf("status() = %+v, want the notice at Error before the creation", st)
	}
}

// ── The activity column ──────────────────────────────────────────────────────

// lineOf is the line of the rendered table that holds the cell name.
func lineOf(m Model, name string) string {
	for _, line := range strings.Split(plainRender(m), "\n") {
		for _, f := range strings.Fields(line) {
			if f == name {
				return line
			}
		}
	}
	return ""
}

func hasGlyph(line string, state indicator.State) bool {
	return strings.Contains(line, indicator.Glyph(state, true)) || strings.Contains(line, indicator.Glyph(state, false))
}

func TestARowShowsTheCreationOfItsCluster(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), rowOf(clusterOf("ci", 3, 0), cluster.OriginDevDesk)}

	t.Run("running", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.start(reg.provision(ctxName, "dev"), "dev")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Running) {
			t.Errorf("the dev row does not show the running dot: %q", line)
		}
		if line := lineOf(m, "ci"); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Queued) {
			t.Errorf("the ci row shows the activity of dev: %q", line)
		}
	})
	t.Run("queued", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.provision(ctxName, "dev")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Queued) {
			t.Errorf("the dev row does not show the queued mark: %q", line)
		}
	})
	t.Run("another context", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.start(reg.provision("other", "dev"), "dev")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); hasGlyph(line, indicator.Running) {
			t.Errorf("a creation of another context lights this one's row: %q", line)
		}
	})
	t.Run("failed, and the footer of the row says so", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		id := reg.provision(ctxName, "dev")
		reg.start(id, "dev")
		reg.finish(id, "dev", jobs.ItemFailed, cluster.MsgPortTaken)
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		m = selectName(t, m, "dev")
		if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Failed) {
			t.Errorf("the dev row does not show the failure: %q", line)
		}
		if got, want := footerLine(m), ": last provision failed — "+cluster.MsgPortTaken; !strings.Contains(got, want) {
			t.Errorf("footer = %q, want it to say %q", got, want)
		}
	})
	t.Run("done, the row is at rest again", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		id := reg.provision(ctxName, "dev")
		reg.start(id, "dev")
		reg.finish(id, "dev", jobs.ItemDone, "")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Failed) {
			t.Errorf("a finished creation still marks the row: %q", line)
		}
	})
}

// The row is looked up by the registry identity of its cluster, never by the name the tool printed.
func TestOnlyTheRowOfTheCreatedNameIsMarked(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	m := feed(t, loaded(t,
		rowOf(clusterOf("dev-2", 1, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk),
	), reg.changed(ctxName))
	if line := lineOf(m, "dev-2"); hasGlyph(line, indicator.Running) {
		t.Errorf("dev-2 is marked by the creation of dev: %q", line)
	}
	if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Running) {
		t.Errorf("dev is not marked: %q", line)
	}
}

// A new list rebuilds the rows: the activity follows them (setRows calls refreshActivity).
func TestAListThatArrivesKeepsTheActivityOfItsRows(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := feed(t, loadedOn(t, fake), reg.changed(ctxName))
	m = listedBy(t, m, fake, prereqOK())
	if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Running) {
		t.Errorf("the row that arrived after the creation started is not marked: %q", line)
	}
}

// ── beingCreated ─────────────────────────────────────────────────────────────

func TestBeingCreatedKnowsEveryContextQueuedOrRunning(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.provision(ctxName, "queued")
	reg.start(reg.provision("other", "running"), "running")
	done := reg.provision(ctxName, "done")
	reg.start(done, "done")
	reg.finish(done, "done", jobs.ItemDone, "")
	failed := reg.provision(ctxName, "failed")
	reg.finish(failed, "failed", jobs.ItemFailed, "x")
	scan := reg.Start(jobs.NewRun(jobs.KindScan, command.ViewWorkspaces, ctxName, "x", "cluster:scanned"))
	_ = scan

	m := feed(t, newModel(t), reg.changed(ctxName))
	for name, want := range map[string]bool{
		"queued": true, "running": true, "done": false, "failed": false, "never": false, "scanned": false, "": false,
	} {
		if got := m.beingCreated(name); got != want {
			t.Errorf("beingCreated(%q) = %v, want %v", name, got, want)
		}
	}
}

// ── Rule 110 and the words ───────────────────────────────────────────────────

func TestNoMessageOfACreationDoesIOInUpdate(t *testing.T) {
	useLane(t)
	home := useHome(t, t.TempDir(), nil)
	reads := 0
	previous := readOrigin
	readOrigin = func(h string, ref cluster.Name) (cluster.Origin, string) { reads++; return previous(h, ref) }
	t.Cleanup(func() { readOrigin = previous })

	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := loadedOn(t, fake)
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	listed := fake.ListCalls()

	m, _ = step(t, m, reg.changed(ctxName))
	m, _ = startOf(t, m, confirmedFor(t, fake, "dev-2", profileFor("dev-2")))
	_, _ = step(t, m, ClusterCreatedMsg{Name: mustParse("dev")})
	_, _ = step(t, m, ClusterCreatedMsg{Name: mustParse("dev"), Err: context.DeadlineExceeded})
	_, _ = step(t, m, clustersRelistMsg{name: mustParse("dev")})

	if got := fake.CreateCalls(); got != 0 {
		t.Errorf("Create was called %d times from Update", got)
	}
	if got := fake.ListCalls() - listed; got != 0 {
		t.Errorf("the list was read %d times from Update", got)
	}
	if *home != 0 || reads != 0 {
		t.Errorf("Update asked for the home directory %d times and looked at %d origins, want none", *home, reads)
	}
	if !laneIsFree(t) {
		t.Error("Update took the lane")
	}
}

// Guard G10 at run time: no text of the creation holds the word of the tool.
func TestNoTextOfACreationNamesTheTool(t *testing.T) {
	dev := mustParse("dev")
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	reg.provision(ctxName, "dev-2")
	useNow(t, startAt.Add(time.Minute))

	var texts []string
	m := feed(t, loaded(t, threeClusters()...), reg.changed(ctxName))
	texts = append(texts, m.status().Text, footerLine(m), plainRender(m), reasonDetecting)
	for _, err := range []error{
		nil, context.DeadlineExceeded, cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "", nil),
		cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "cause", nil),
	} {
		after, _ := step(t, loadedOn(t, fakeBackend()), ClusterCreatedMsg{Name: dev, Err: err})
		texts = append(texts, after.footer.Text())
	}
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("a text of the creation names the tool: %q", text)
		}
	}
}

// ensure the fake type is the one the helpers were written for.
var _ cluster.Backend = (*clustertest.Fake)(nil)
