package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), step 15 and the router half of step 12b of the amended plan: the whole gesture
// through the real router, with clustertest.Fake as the backend. The router runs the next step of a creation
// whatever view is alive (63a1), which is what makes the gesture survive a context switch; what these tests
// add is the form, N to Create, and the bilan on screen.
//
// A creation is held in the backend with Fake.HoldCreate, so the registry can be read while it runs, and
// the held channel is closed at the end of every test (a Create that is never released would keep the lane
// of the process for the next test: useLane is the view package's seam, so here a test closes what it held).
//
// What the production code must provide for this file to compile: nothing beyond the form of
// internal/ui/clusters (clusters.ProfileChecksMsg is exported; the rest is behaviour).

// ── A program: the loop of Bubble Tea without a terminal ─────────────────────

// program delivers to the router the messages the Cmds it returns produce, as the program would, and lets a
// test wait for the traffic to settle. A Cmd that blocks (a held creation, a blink) does not hold the test
// up: its message is delivered whenever it arrives, by the next settle.
type program struct {
	t      *testing.T
	a      *App
	msgs   chan tea.Msg
	mu     sync.Mutex
	clears []components.ClearFooterMsg
}

func newProgram(t *testing.T, a *App) *program {
	t.Helper()
	p := &program{t: t, a: a, msgs: make(chan tea.Msg, 4096)}
	return p
}

func (p *program) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				p.run(c)
			}
			return
		}
		for _, m := range testutil.Msgs(func() tea.Msg { return msg }) {
			select {
			case p.msgs <- m:
			default:
			}
		}
	}()
}

// settle delivers messages until none has come for quiet.
func (p *program) settle() {
	p.t.Helper()
	for {
		select {
		case msg := <-p.msgs:
			if c, ok := msg.(components.ClearFooterMsg); ok {
				p.mu.Lock()
				p.clears = append(p.clears, c)
				p.mu.Unlock()
				continue
			}
			if strings.Contains(fmt.Sprintf("%T", msg), "link") { // a cursor blink: the chain would never end
				continue
			}
			_, cmd := p.a.Update(msg)
			p.run(cmd)
		case <-time.After(120 * time.Millisecond):
			return
		}
	}
}

func (p *program) key(name string) {
	p.t.Helper()
	p.run(feedKey(p.t, p.a, testutil.Key(name)))
	p.settle()
}

func (p *program) keys(names ...string) {
	p.t.Helper()
	for _, n := range names {
		p.key(n)
	}
}

func (p *program) command(line string) {
	p.t.Helper()
	p.a.enterCommandMode()
	typeCommand(p.t, p.a, line)
	p.run(feedKey(p.t, p.a, testutil.Key("enter")))
	p.settle()
}

// ── The bench ────────────────────────────────────────────────────────────────

// creationBench is :clusters on a fake backend that holds its creations until the test releases them.
type creationBench struct {
	a       *App
	fake    *clustertest.Fake
	p       *program
	hold    chan struct{}
	release sync.Once
}

func newCreationBench(t *testing.T) *creationBench { return newCreationBenchAt(t, 180, 40) }

func newCreationBenchAt(t *testing.T, width, height int) *creationBench {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	bench := newClusterBench(t) // a fake that finds a tool of a tested version, the Linux platform
	bench.fake.SetClusters(devAndCI()...)
	b := &creationBench{a: trueColorRouter(t, &fakeView{}, width, height), fake: bench.fake, hold: make(chan struct{})}
	b.fake.HoldCreate = b.hold
	b.p = newProgram(t, b.a)
	t.Cleanup(b.let)
	return b
}

// let releases every held creation, now and from here on.
func (b *creationBench) let() { b.release.Do(func() { close(b.hold) }) }

// open puts :clusters on screen and the form of the default profile in front of the user.
func (b *creationBench) openForm() {
	b.t().Helper()
	b.p.command("clusters")
	b.p.key("N")
	if !strings.Contains(clustersFrame(b.a), "New cluster") {
		b.t().Fatalf("N did not open the form:\n%s", clustersFrame(b.a))
	}
}

func (b *creationBench) t() *testing.T { return b.p.t }

// create presses down to the button and enter, from the form with the focus on Name.
func (b *creationBench) create() { b.p.keys("down", "enter") }

func (b *creationBench) provisions() []jobs.Run {
	var out []jobs.Run
	for _, r := range b.a.jobs.Snapshot() {
		if r.Kind == jobs.KindProvision {
			out = append(out, r)
		}
	}
	return out
}

func provisionState(t *testing.T, runs []jobs.Run, target string) jobs.ItemState {
	t.Helper()
	for _, r := range runs {
		for _, it := range r.Items {
			if it.Target == target {
				return it.State
			}
		}
	}
	t.Fatalf("no provision of %s in the registry: %+v", target, runs)
	return ""
}

func clustersView(t *testing.T, a *App) interface{ RenderFooter(int) string } {
	t.Helper()
	view, ok := a.views[command.ViewClusters].(interface{ RenderFooter(int) string })
	if !ok {
		t.Fatalf("the clusters view is %T", a.views[command.ViewClusters])
	}
	return view
}

func footerOfClusters(t *testing.T, a *App) string {
	t.Helper()
	return strings.TrimSpace(ansi.Strip(clustersView(t, a).RenderFooter(200)))
}

// ── The gesture, end to end ──────────────────────────────────────────────────

func TestCreatingAClusterFromTheView(t *testing.T) {
	b := newCreationBench(t)
	b.let() // nothing is held in this one
	b.openForm()
	listsBefore := b.fake.ListCalls()

	b.create()

	if got := b.fake.CreateCalls(); got != 1 {
		t.Fatalf("Create was called %d times, want exactly 1", got)
	}
	reqs := b.fake.Requests()
	if len(reqs) != 1 || reqs[0].Name.String() != "dev-2" {
		t.Fatalf("requests = %+v, want one for dev-2 (dev and ci are listed, dev is taken: the form proposes the first free name)", reqs)
	}
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemDone {
		t.Errorf("the provision is %q in the registry, want done", got)
	}
	if got := b.fake.ListCalls(); got <= listsBefore {
		t.Errorf("the list was read %d times since the creation, want a read after the bilan", got-listsBefore)
	}
	frame := clustersFrame(b.a)
	if strings.Contains(frame, "New cluster") {
		t.Errorf("the form is still on screen:\n%s", frame)
	}
	if line := lineWith(frame, "dev-2"); !strings.Contains(line, "running") {
		t.Errorf("the row of dev-2 is %q, want the cluster listed and running", line)
	}
	if got := footerOfClusters(t, b.a); !strings.Contains(got, "Cluster 'dev-2' is ready") {
		t.Errorf("footer = %q, want the bilan of the success", got)
	}
}

func lineWith(frame, sub string) string {
	for _, l := range strings.Split(frame, "\n") {
		if strings.Contains(l, sub) {
			return l
		}
	}
	return ""
}

// R17 (modified by the plan): the confirmation posts no timed message; once the router has admitted the
// run (a message later) the footer already says what is being created, derived.
func TestTheFooterSaysTheCreationOnceTheRunIsAdmitted(t *testing.T) {
	b := newCreationBench(t)
	b.openForm()

	b.create() // held in the backend: the creation is running

	got := footerOfClusters(t, b.a)
	if i := strings.Index(got, "Creating cluster"); i > 0 { // the activity dot comes first
		got = got[i:]
	}
	if !strings.HasPrefix(got, "Creating cluster 'dev-2' — ") || !strings.HasSuffix(got, ", see :jobs") || !strings.Contains(got, "runs in the background") {
		t.Errorf("footer = %q, want the creation line with the duration and the hint to :jobs", got)
	}
	if strings.Contains(got, "ready") || strings.Contains(got, "Created") {
		t.Errorf("footer = %q: the confirmation posted a message of its own", got)
	}
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemRunning {
		t.Errorf("the provision is %q, want running", got)
	}
}

func TestTwoCreationsQueueAndRunInOrder(t *testing.T) {
	b := newCreationBench(t)
	b.openForm()
	b.create()
	b.p.key("N") // the second form proposes dev-3: dev-2 is being created
	if !strings.Contains(clustersFrame(b.a), "dev-3") {
		t.Fatalf("the second form does not propose dev-3 (dev-2 is being created):\n%s", clustersFrame(b.a))
	}
	b.create()

	runs := b.provisions()
	if len(runs) != 2 {
		t.Fatalf("%d provisions in the registry, want 2", len(runs))
	}
	if first, second := provisionState(t, runs, "cluster:dev-2"), provisionState(t, runs, "cluster:dev-3"); first != jobs.ItemRunning || second != jobs.ItemQueued {
		t.Errorf("dev-2 is %q and dev-3 is %q, want running then queued: one cluster operation at a time", first, second)
	}
	if got := b.fake.CreateCalls(); got != 1 {
		t.Errorf("Create was called %d times while the first is held, want 1", got)
	}
	if got := footerOfClusters(t, b.a); !strings.Contains(got, "1 more waiting") {
		t.Errorf("footer = %q, want it to say one more waits", got)
	}

	b.let()
	b.p.settle()
	b.p.settle()

	runs = b.provisions()
	if provisionState(t, runs, "cluster:dev-2") != jobs.ItemDone || provisionState(t, runs, "cluster:dev-3") != jobs.ItemDone {
		t.Errorf("registry = %+v, want both done", runs)
	}
	var order []string
	for _, r := range b.fake.Requests() {
		order = append(order, r.Name.String())
	}
	if strings.Join(order, ",") != "dev-2,dev-3" {
		t.Errorf("creations reached the backend in the order %v, want dev-2 then dev-3", order)
	}
}

// A creation outlives a context switch: the views are destroyed, the router runs the next step, the lane
// is not left held by a view that no longer exists (crit. 9).
func TestACreationOutlivesAContextSwitch(t *testing.T) {
	b := newCreationBench(t)
	b.openForm()
	b.create()
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemRunning {
		t.Fatalf("setup: the provision is %q, want running", got)
	}

	b.p.run(b.a.reinitializeViews()) // what a context switch does: every view is built again
	b.p.settle()
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemRunning {
		t.Fatalf("the provision is %q after the views were rebuilt, want it left running", got)
	}

	b.let()
	b.p.settle()
	b.p.settle()

	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemDone {
		t.Errorf("the provision is %q after the backend answered, want done: the outcome reached the registry through a view that was not the one that started it", got)
	}
	// The lane is free: a second creation, from the rebuilt view, reaches the backend.
	b.p.key("N")
	b.create()
	if got := b.fake.CreateCalls(); got != 2 {
		t.Errorf("Create was called %d times, want 2: the lane stayed held after the first creation", got)
	}
}

// ── The frame (Rule 115, DEVDESK-976) ────────────────────────────────────────

// riskyConfig gives the user a profile that warns four ways, one of them in a sentence that wraps on three
// lines at 80 columns.
func riskyConfig() func(*config.Config) {
	return func(cfg *config.Config) {
		image := "ghcr.io/x/" + strings.Repeat("very-long-repository-name/", 8) + "node:1"
		cfg.Kubernetes.Profiles = []config.ClusterProfile{{
			Name:   "risky",
			Nodes:  []config.ProfileNode{{Role: "control-plane", Image: image}},
			Ports:  []config.ProfilePort{{HostPort: 8080, NodePort: 80, ListenAddress: "0.0.0.0"}},
			Mounts: []config.ProfileMount{{HostPath: "/etc", NodePath: "/host-etc"}},
		}}
	}
}

// assertFilled is the frame check of Rule 115 for a frame that holds a button: rows and cells of the whole
// screen, none on the terminal's default background. testutil.AssertPainted asks every cell for the one
// background of the theme, which a button, drawn on its own, can never give.
func assertFilled(t *testing.T, frame string, width, height int, _ string) {
	t.Helper()
	rows := testutil.Cells(frame)
	if len(rows) != height {
		t.Errorf("the frame has %d rows, want %d", len(rows), height)
	}
	for r, row := range rows {
		if len(row) != width {
			t.Errorf("row %d has %d cells, want %d (the width of the frame)", r, len(row), width)
			break
		}
	}
	if bare := testutil.BareCells(frame); len(bare) > 0 {
		t.Errorf("%d cells are on the terminal's default background (Rule 115), first %+v", len(bare), bare[0])
	}
}

func TestTheCreateFormPaintsItsWholeFrame(t *testing.T) {
	useDefaultTheme(t)
	bg := theme.Hex(theme.ColorBackground)
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 50}} {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			b := newCreationBenchAt(t, width, height)
			b.let()
			riskyConfig()(b.a.config)
			b.openForm()

			assertFilled(t, b.a.Render(), width, height, bg)

			// The focus on the button: the window is at the bottom, the hint of the top is drawn.
			b.p.keys("up", "up", "up", "up", "right") // Profile: the risky one has warnings
			b.p.keys("down", "down", "down", "down", "down")
			frame := b.a.Render()
			assertFilled(t, frame, width, height, bg)
			if width == 80 {
				plain := ansi.Strip(frame)
				if !strings.Contains(plain, theme.IconArrowUp+" Profile, Workers, Kubernetes, Routing and Name above") && !strings.Contains(plain, theme.IconArrowUp+" More above") {
					t.Errorf("at 80x24 with the focus on the button the frame shows no hint above:\n%s", plain)
				}
				if !strings.Contains(plain, "Create anyway") {
					t.Errorf("the button is not in the frame at 80x24:\n%s", plain)
				}
			}
		})
	}
}

// R5: at 120x40 the default profile fits whole.
func TestTheCreateFormFitsAt120x40(t *testing.T) {
	b := newCreationBenchAt(t, 120, 40)
	b.let()
	b.openForm()
	plain := clustersFrame(b.a)
	for _, hint := range []string{theme.IconArrowUp + " ", theme.IconArrowDown + " "} {
		if strings.Contains(plain, hint) {
			t.Errorf("the frame holds a scroll hint (%q) although the default profile fits 120x40:\n%s", hint, plain)
		}
	}
	for _, want := range []string{"What will be created", "Warnings (1)", "Create anyway"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the frame lacks %q:\n%s", want, plain)
		}
	}
}

// ── R16, R18 ─────────────────────────────────────────────────────────────────

// R16: the router keeps its 500 ms chain while a creation is unfinished, even in static motion, so the
// duration of the footer moves. It stops when nothing runs.
func TestACreationKeepsTheAnimationChainUnderStaticMotion(t *testing.T) {
	b := newCreationBench(t)
	b.a.motionStatic = true
	b.openForm()
	if _, ok := b.a.wantedCadence(); ok {
		t.Fatal("setup: the chain is wanted with nothing running and static motion")
	}

	b.create()

	if cadence, ok := b.a.wantedCadence(); !ok || cadence <= 0 {
		t.Errorf("wantedCadence() = %v, %v while a creation runs under app.motion: static, want the chain kept (the duration of the footer would freeze)", cadence, ok)
	}

	b.let()
	b.p.settle()
	b.p.settle()

	if _, ok := b.a.wantedCadence(); ok {
		t.Error("the chain is still wanted after the creation ended")
	}
}

// R18: a creation that ends in failure while the user is elsewhere is said again when they come back, with
// no timer, until the next key.
func TestAFailureOffScreenIsSaidOnReturn(t *testing.T) {
	b := newCreationBench(t)
	b.fake.CreateErr = cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, cluster.Name{}, "", nil)
	b.openForm()
	b.create() // running, held

	b.p.command("jobs") // the user goes elsewhere
	b.let()
	b.p.settle()
	b.p.settle()
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemFailed {
		t.Fatalf("setup: the provision is %q, want failed", got)
	}
	// The timed message of the bilan expires off screen, as it does after three seconds.
	b.p.mu.Lock()
	clears := append([]components.ClearFooterMsg(nil), b.p.clears...)
	b.p.mu.Unlock()
	for _, c := range clears {
		b.a.Update(c)
	}

	b.p.command("clusters")

	want := "Failed to provision cluster 'dev-2' — " + cluster.MsgPortTaken
	if got := footerOfClusters(t, b.a); !strings.Contains(got, want) {
		t.Fatalf("footer = %q on return, want %q said again", got, want)
	}
	b.p.key("down")
	if got := footerOfClusters(t, b.a); strings.Contains(got, "Failed to provision") {
		t.Errorf("footer = %q after a key, want the failure gone", got)
	}
}
