package clusters

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), PR 62a: the `:clusters` view, clusters level. These tests are written first
// (TDD) against the signatures below. What the production code must provide for this package to compile:
//
//	package clusters (internal/ui/clusters)
//	  func New(*config.Config) Model
//	  type Model: tea.Model + Render, View, GetTitle, GetIcon, GetHeaderInfo, GetShortcuts, GetFooterHeight,
//	    RenderFooter, GetHelpContent, InEditMode, ActivityTables, WantsBlink; the unexported fields
//	    prereq *cluster.Prerequisites, engineDown components.EngineDown, listSeq int, listing bool,
//	    table datatable.Model[ClusterRow], footer components.FooterMessage; the methods status(),
//	    rowLine(), availability() (fields Create, Delete, Copy, Sort: shortcut.Availability) and
//	    createAvailability() shortcut.Availability
//	  type ClusterRow struct { Cluster cluster.Cluster; Origin cluster.Origin; Kubeconfig string }
//	  type ClustersListedMsg struct { Seq int; Rows []ClusterRow; Err error }
//	  const listTimeout = 30 * time.Second
//	  func requestPrerequisites(refresh bool) tea.Cmd
//	  func observedCluster(ClusterRow) indicator.State
//
// and, outside the package: cluster.Origin, cluster.ReadOrigin, clustertest.Fake.ListCalls (step 62a.1).

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	// Not the machine's clipboard, through `Y` (DEVDESK-884, OC-66). A test that copies installs its own
	// recorder with useClipboard; reaching this one means a key wrote to the real clipboard.
	writeClipboard = func(text string) error {
		panic("DEVDESK-884: a test wrote to the real clipboard: " + text)
	}
	// Never a real wait of compensationSettle (10 s) in a test that cancels a creation (OC-64b): the
	// production value is kept for TestTheSettleWaitIsASeam, and a test that wants to see the wait
	// replaces the seam itself (useSettleWait, settleThrough).
	productionSettleWait = settleWait
	settleWait = func(context.Context, time.Duration) error { return nil }
	pinExportToPOSIX()
	os.Exit(m.Run())
}

// productionSettleWait is what settleWait held before TestMain neutralised it.
var productionSettleWait func(ctx context.Context, d time.Duration) error

const (
	toolPath        = "/usr/local/bin/tool"
	toolVersion     = "0.33.0"
	untestedVersion = "0.99.0"
)

// ── The prerequisites a view is handed ───────────────────────────────────────

// testCaps is a backend that runs on Linux and WSL2, creates, lists and deletes, and has tested one
// version.
func testCaps() cluster.Capabilities {
	return cluster.Capabilities{
		Platforms:      []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2},
		Operations:     []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete},
		TestedVersions: []string{toolVersion},
	}
}

// prereqOK is what the router would answer on a Linux machine with a tool of a tested version.
func prereqOK() cluster.Prerequisites { return prereqWithVersion(toolVersion) }

func prereqWithVersion(version string) cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: testCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: version},
	})
}

func prereqOn(platform cluster.Platform) cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{Platform: platform, Caps: testCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
}

func prereqWithDetectError(err error) cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: testCaps(), Detected: true, DetectErr: err})
}

// fakeBackend is a backend with tested caps that lists clusters.
func fakeBackend(clusters ...cluster.Cluster) *clustertest.Fake {
	f := clustertest.New(clusters...)
	f.Caps = testCaps()
	f.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
	return f
}

// answerOf is the router's broadcast: the backend that was judged and the verdict.
func answerOf(b cluster.Backend, p cluster.Prerequisites) shared.ClusterPrerequisitesMsg {
	return shared.ClusterPrerequisitesMsg{State: &shared.ClusterState{Backend: b, Prerequisites: p}}
}

// ── The engine, as the list of a backend reports it down ─────────────────────

// engineDownError is what a backend returns when the engine could not be asked: ClassEngineUnavailable
// wrapping the *docker.UnavailableError of the engine layer.
func engineDownError(unavailable error) error {
	return cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "", unavailable)
}

// ── Models ───────────────────────────────────────────────────────────────────

// isolateHome gives the test a home of its own: the list reads ~/.kube (os.Lstat), never the
// developer's.
func isolateHome(t testing.TB) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// newModel is the model before any message but a size. The footer timers are shortened first
// (DEVDESK-958: testutil.Msgs sleeps for a tea.Tick it runs), and HOME is isolated.
func newModel(t *testing.T) Model {
	t.Helper()
	isolateHome(t)
	return modelAtHome(t)
}

// modelAtHome is newModel for a test that has set HOME itself (internal/testutil/canary.Home).
func modelAtHome(t *testing.T) Model {
	t.Helper()
	return modelWithConfig(t, config.Default())
}

// newModelAt is newModel at a given size.
func newModelAt(t *testing.T, width, height int) Model {
	t.Helper()
	return feed(t, newModel(t), testutil.Resize(width, height))
}

// step sends one message and returns the model and the Cmd.
func step(t testing.TB, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	next, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want clusters.Model", updated)
	}
	return next, cmd
}

// feed sends the messages in order and drops the Cmds.
func feed(t testing.TB, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		m, _ = step(t, m, msg)
	}
	return m
}

// press sends one key.
func press(t testing.TB, m Model, key string) (Model, tea.Cmd) {
	t.Helper()
	return step(t, m, testutil.Key(key))
}

// typeText types s one key at a time.
func typeText(t testing.TB, m Model, s string) Model {
	t.Helper()
	return feed(t, m, testutil.Type(s)...)
}

// run executes a Cmd and feeds every message it produced back to the model, as the program would, and
// returns the messages it saw. A message that carries a request for the router is returned, not fed.
func run(t testing.TB, m Model, cmd tea.Cmd) (Model, []tea.Msg) {
	t.Helper()
	msgs := testutil.Msgs(cmd)
	for _, msg := range msgs {
		switch msg.(type) {
		case shared.ClusterPrerequisitesRequestMsg:
			continue
		}
		m, _ = step(t, m, msg)
	}
	return m, msgs
}

// listedBy answers the prerequisites with b and p, runs the Cmd the model returned (the one read) and
// feeds its answer back. This is the whole path a router answer takes.
func listedBy(t *testing.T, m Model, b cluster.Backend, p cluster.Prerequisites) Model {
	t.Helper()
	m, cmd := step(t, m, answerOf(b, p))
	m, _ = run(t, m, cmd)
	return m
}

// loaded answers the prerequisites with an untouched fake and delivers rows built by hand, as the
// answer of the read the answer started. The Cmd is not run: the fake is not asked.
func loaded(t *testing.T, rows ...ClusterRow) Model {
	t.Helper()
	return loadedWith(t, newModel(t), prereqOK(), rows...)
}

func loadedWith(t *testing.T, m Model, p cluster.Prerequisites, rows ...ClusterRow) Model {
	t.Helper()
	m, _ = step(t, m, answerOf(fakeBackend(), p))
	if p.Blocks() { // nothing is read when something stands in the way
		if len(rows) > 0 {
			t.Fatal("rows given to a verdict that blocks")
		}
		return m
	}
	if m.listSeq == 0 {
		t.Fatal("the answer started no read: listSeq is still 0")
	}
	return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
}

// ── Clusters and rows ────────────────────────────────────────────────────────

func nodeOf(name string, role cluster.Role, running bool) cluster.Node {
	return cluster.Node{Name: name, Role: role, Running: running, ContainerID: strings.Repeat("a", 12)}
}

// clusterOf is a cluster named name with running and stopped nodes: the first is the control plane,
// the others workers. A name the validated rule refuses has a zero Ref, as a backend reports it.
func clusterOf(name string, running, stopped int) cluster.Cluster {
	c := cluster.Cluster{Name: name}
	if ref, err := cluster.ParseName(name); err == nil {
		c.Ref = ref
	}
	for i := range running + stopped {
		role := cluster.RoleWorker
		if i == 0 {
			role = cluster.RoleControlPlane
		}
		c.Nodes = append(c.Nodes, nodeOf(name+"-node-"+string(rune('a'+i)), role, i < running))
	}
	return c
}

// rowOf is a listed cluster with an origin; the kubeconfig path is the one ReadOrigin would compute.
func rowOf(c cluster.Cluster, origin cluster.Origin) ClusterRow {
	row := ClusterRow{Cluster: c, Origin: origin}
	if !c.Ref.IsZero() {
		row.Kubeconfig = "/home/test/.kube/devdesk-" + c.Ref.String() + ".yaml"
	}
	return row
}

// threeClusters: dev 3/3, ci 0/2 (stopped), part 1/3 (partial).
func threeClusters() []ClusterRow {
	return []ClusterRow{
		rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("ci", 0, 2), cluster.OriginOther),
		rowOf(clusterOf("part", 1, 2), cluster.OriginDevDesk),
	}
}

// ── Reading what the model shows ─────────────────────────────────────────────

// cellsOf is the text of every cell of the table, as the datatable built it (Rule 122: plain text).
func cellsOf(m Model) [][]string {
	rows := m.table.Table().Rows()
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = append([]string(nil), r...)
	}
	return out
}

// namesOf is the Cluster.Name of the visible rows, in the order they are on screen.
func namesOf(m Model) []string {
	var out []string
	for _, r := range m.table.Visible() {
		out = append(out, r.Cluster.Name)
	}
	return out
}

// footerLine is the last line of the footer, stripped and trimmed: what the user reads there.
func footerLine(m Model) string {
	lines := strings.Split(ansi.Strip(m.RenderFooter(160)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// clearMessage expires the timed footer message, if any, the way its timer would.
func clearMessage(t testing.TB, m Model) Model {
	t.Helper()
	return feed(t, m, components.ClearFooterMsg{ID: m.footer.ID()})
}

// plainRender is the table, stripped.
func plainRender(m Model) string { return ansi.Strip(m.Render()) }

// capturedLog captures what the log package prints until the test ends.
func capturedLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return &buf
}

// dockerUnreachable is what the engine layer returns when the Docker daemon does not answer.
func dockerUnreachable() error {
	return &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker, Label: "docker ps"}
}

// podmanUnreachable is the same for Podman.
func podmanUnreachable() error {
	return &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Podman, Label: "podman ps"}
}

// ── What the OC-63a2 tests share ─────────────────────────────────────────────

// errToolSilent is what Detect returns when the tool is there and does not answer.
var errToolSilent = errors.New("the tool did not answer")

func stripped(s string) string { return ansi.Strip(s) }

func lineWidth(s string) int { return ansi.StringWidth(s) }
