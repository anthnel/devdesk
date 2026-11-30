package clusters

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-62 (DEVDESK-879), PR 62b, step 6: the nodes level of `:clusters`. `→` on a cluster opens its
// nodes, `←` and `esc` go back, a breadcrumb sits under the table, and the nodes come from the list
// that was already read: opening a cluster reads nothing. Written first (TDD) against the plan
// .claude/plans/2026-11-30-oc-62-66-clusters-view-plan.md, sections 3.1 (V17, V19, V20), 4.3, 4.4 and
// step 6. What the production code must provide for this file to compile, on top of 62a:
//
//	type level: the constants levelClusters (the zero value) and levelNodes
//	type nodeRow struct{ Node cluster.Node }
//	Model.level level, Model.openName string (Cluster.Name of the opened cluster),
//	Model.nodeTable datatable.Model[nodeRow]
//	func observedNode(nodeRow) indicator.State
//	availability.Open, availability.Close, availability.Sort (shortcut.Availability)
//
// Every sentence below is the plan's (section 4.4), word for word.

// ── Fixtures ─────────────────────────────────────────────────────────────────

const longID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// richDev is a cluster with the three roles, published ports on two of them, and a stopped worker.
func richDev() cluster.Cluster {
	c := cluster.Cluster{Name: "dev"}
	c.Ref, _ = cluster.ParseName("dev")
	c.Nodes = []cluster.Node{
		{
			Name: "dev-control-plane", ContainerID: longID, Role: cluster.RoleControlPlane, Running: true,
			HostPorts: []cluster.HostPort{{Address: netip.MustParseAddr("127.0.0.1"), Port: 41234, Protocol: "tcp"}},
		},
		{
			Name: "dev-external-load-balancer", ContainerID: strings.Repeat("b", 64), Role: cluster.RoleLoadBalancer, Running: true,
			HostPorts: []cluster.HostPort{
				{Address: netip.MustParseAddr("127.0.0.1"), Port: 6443, Protocol: "tcp"},
				{Address: netip.MustParseAddr("::1"), Port: 80, Protocol: "tcp"},
			},
		},
		{Name: "dev-worker", ContainerID: strings.Repeat("c", 64), Role: cluster.RoleWorker, Running: false},
	}
	return c
}

// richClusters is threeClusters with the rich `dev` first.
func richClusters() []ClusterRow {
	return []ClusterRow{
		rowOf(richDev(), cluster.OriginDevDesk),
		rowOf(clusterOf("ci", 0, 2), cluster.OriginOther),
		rowOf(clusterOf("part", 1, 2), cluster.OriginDevDesk),
	}
}

// opened is m with the nodes of the cluster named name on screen, reached with the key a user presses.
func opened(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = selectName(t, m, name)
	m, _ = press(t, m, "right")
	if m.level != levelNodes {
		t.Fatalf("→ on %q did not open its nodes (level %v): %q", name, m.level, footerLine(m))
	}
	return m
}

// openedDev is the usual starting point: the rich cluster, opened.
func openedDev(t *testing.T) Model {
	t.Helper()
	return opened(t, loaded(t, richClusters()...), "dev")
}

func nodeCells(m Model) [][]string {
	rows := m.nodeTable.Table().Rows()
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = append([]string(nil), r...)
	}
	return out
}

func nodeNamesOf(m Model) []string {
	var out []string
	for _, r := range m.nodeTable.Visible() {
		out = append(out, r.Node.Name)
	}
	return out
}

// nodeCellsByName maps a node name to its cells without the activity column.
func nodeCellsByName(m Model) map[string][]string {
	out := map[string][]string{}
	for _, cells := range nodeCells(m) {
		out[cells[1]] = cells[1:]
	}
	return out
}

func nodeSortedBy(m Model) (string, bool) {
	column, desc := m.nodeTable.SortState()
	if column < 0 {
		return "", desc
	}
	return m.nodeTable.Shapes()[column].Title, desc
}

// noReadIn fails when the Cmd of a key press asks the router for anything or reads the list.
func noReadIn(t *testing.T, what string, m Model, key string) Model {
	t.Helper()
	next, cmd := press(t, m, key)
	for _, msg := range testutil.Msgs(cmd) {
		switch msg.(type) {
		case ClustersListedMsg, shared.ClusterPrerequisitesRequestMsg:
			t.Errorf("%s produced %T: the nodes come from the list already read, nothing is read again", what, msg)
		}
	}
	if next.listing || next.listSeq != m.listSeq {
		t.Errorf("%s started a read (listing %v, seq %d -> %d)", what, next.listing, m.listSeq, next.listSeq)
	}
	return next
}

// ── → opens the nodes ────────────────────────────────────────────────────────

func TestRightOpensTheNodesOfTheSelectedCluster(t *testing.T) {
	m := loaded(t, richClusters()...)
	before := m.GetFooterHeight()
	m = selectName(t, m, "dev")

	m, cmd := press(t, m, "right")

	if m.level != levelNodes || m.openName != "dev" {
		t.Fatalf("level = %v, openName = %q, want the nodes of dev", m.level, m.openName)
	}
	for _, msg := range testutil.Msgs(cmd) {
		t.Errorf("→ produced %T: opening the nodes is a change of level, not a read", msg)
	}
	if got, want := m.GetTitle(), theme.IconKubernetes+" Clusters "+theme.IconChevronRight+" dev"; got != want {
		t.Errorf("GetTitle() = %q, want %q", got, want)
	}

	var titles []string
	for _, shape := range m.nodeTable.Shapes() {
		titles = append(titles, shape.Title)
	}
	if want := []string{"", "Name", "Role", "State", "Ports", "ID"}; !slices.Equal(titles, want) {
		t.Errorf("node columns = %q, want %q", titles, want)
	}
	if !m.nodeTable.Shapes()[0].Indicator {
		t.Error("column 0 of the nodes is not the activity column (datatable.IndicatorColumn)")
	}

	want := map[string][]string{
		"dev-control-plane":          {"dev-control-plane", "control-plane", "running", "127.0.0.1:41234/tcp", "0123456789ab"},
		"dev-external-load-balancer": {"dev-external-load-balancer", "load-balancer", "running", "127.0.0.1:6443/tcp, [::1]:80/tcp", "bbbbbbbbbbbb"},
		"dev-worker":                 {"dev-worker", "worker", "stopped", "-", "cccccccccccc"},
	}
	got := nodeCellsByName(m)
	if len(got) != len(want) {
		t.Fatalf("the nodes table has %d rows, want %d: %v", len(got), len(want), got)
	}
	for name, cells := range want {
		if !slices.Equal(got[name], cells) {
			t.Errorf("row %s = %q, want %q", name, got[name], cells)
		}
	}
	if got := nodeNamesOf(m); !slices.Equal(got, []string{"dev-control-plane", "dev-external-load-balancer", "dev-worker"}) {
		t.Errorf("the nodes open sorted by name: %q", got)
	}

	// The breadcrumb costs one line of the footer (Rule 123) and is the first of them, under the table.
	if got := m.GetFooterHeight(); got != before+1 {
		t.Errorf("GetFooterHeight() = %d, want %d: the breadcrumb takes a line", got, before+1)
	}
	lines := strings.Split(m.RenderFooter(120), "\n")
	if want := theme.RenderTrail([]theme.TabItem{{Label: "Clusters"}, {Label: "dev"}}, 120); lines[0] != want {
		t.Errorf("the first line of the footer is not the breadcrumb Clusters > dev:\n got: %q\nwant: %q", ansi.Strip(lines[0]), ansi.Strip(want))
	}
	if lipgloss.Height(m.RenderFooter(120)) != m.GetFooterHeight() {
		t.Errorf("the footer renders %d lines, GetFooterHeight() says %d", lipgloss.Height(m.RenderFooter(120)), m.GetFooterHeight())
	}
}

// The body is the table of the level on screen: the clusters are not drawn under the nodes.
func TestTheNodesReplaceTheClustersOnScreen(t *testing.T) {
	m := openedDev(t)
	view := plainRender(m)
	for _, want := range []string{"dev-control-plane", "Role", "Ports", "ID"} {
		if !strings.Contains(view, want) {
			t.Errorf("the nodes level does not show %q:\n%s", want, view)
		}
	}
	for _, not := range []string{"Origin", "part", "DevDesk"} {
		if strings.Contains(view, not) {
			t.Errorf("the nodes level still shows %q of the clusters level:\n%s", not, view)
		}
	}
}

// Criterion 3, at the nodes level: the rows are the nodes of ONE cluster, the opened one.
func TestTheNodesAreThoseOfTheOpenedClusterOnly(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("alpha", 2, 1), cluster.OriginDevDesk),
		rowOf(clusterOf("beta", 1, 0), cluster.OriginOther),
	)
	alpha := opened(t, m, "alpha")
	if got, want := nodeNamesOf(alpha), []string{"alpha-node-a", "alpha-node-b", "alpha-node-c"}; !slices.Equal(got, want) {
		t.Errorf("the nodes of alpha = %q, want %q", got, want)
	}

	back, _ := press(t, alpha, "esc")
	beta := opened(t, back, "beta")
	if got, want := nodeNamesOf(beta), []string{"beta-node-a"}; !slices.Equal(got, want) {
		t.Errorf("the nodes of beta = %q, want %q: alpha's nodes are still there", got, want)
	}
	for _, other := range []string{"alpha-node"} {
		if strings.Contains(plainRender(beta), other) {
			t.Errorf("the screen of beta shows %q of another cluster", other)
		}
	}
}

// The nodes come from the list already read: no process, no request, no read in flight, whether the
// level opens or closes.
func TestOpeningAndClosingTheNodesReadsNothing(t *testing.T) {
	fake := fakeBackend(richDev(), clusterOf("ci", 0, 2))
	m := listedBy(t, newModel(t), fake, prereqOK())
	if got := fake.ListCalls(); got != 1 {
		t.Fatalf("setup: %d reads, want one", got)
	}
	m = selectName(t, m, "dev")

	m = noReadIn(t, "→", m, "right")
	m = noReadIn(t, "↓ inside the nodes", m, "down")
	m = noReadIn(t, "esc", m, "esc")
	m = noReadIn(t, "→ again", m, "right")
	_ = noReadIn(t, "←", m, "left")

	if got := fake.ListCalls(); got != 1 {
		t.Errorf("the list was read %d times, want once: opening a cluster reads nothing", got)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("the backend was called: %v", calls)
	}
}

// A read in flight does not stop the nodes of what is on screen from opening.
func TestTheNodesOpenWhileARefreshIsInFlight(t *testing.T) {
	m := loaded(t, richClusters()...)
	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK())) // ctrl+r answered: a read is out
	if !m.listing {
		t.Fatal("setup: no read in flight")
	}
	m = opened(t, m, "dev")
	if !m.listing {
		t.Error("opening the nodes ended the read in flight")
	}
}

// ── The keys that go in and out ──────────────────────────────────────────────

func TestRightIsGreyedWhenThereIsNothingToOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) Model
		want  string
	}{
		{"no row", func(t *testing.T) Model { return loadedWith(t, newModel(t), prereqOK()) }, "No cluster selected"},
		{"a cluster with no node", func(t *testing.T) Model {
			return selectName(t, loaded(t, rowOf(clusterOf("empty", 0, 0), cluster.OriginOther)), "empty")
		}, "This cluster has no node"},
		{"already inside a cluster", openedDev, "Already inside a cluster"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.build(t)
			if !testutil.HasShortcut(m.GetShortcuts(), "→") || !testutil.ShortcutDisabled(m.GetShortcuts(), "→") {
				t.Errorf("→ is not advertised and greyed: %v", m.GetShortcuts())
			}
			if got := m.availability().Open.Reason; got != tc.want {
				t.Errorf("availability().Open = %q, want %q", got, tc.want)
			}
			level := m.level

			next, cmd := press(t, m, "right")

			if got := next.footer.Text(); got != tc.want || next.footer.Level() != components.LevelWarning {
				t.Errorf("pressing → says %q at level %v, want %q at Warn", got, next.footer.Level(), tc.want)
			}
			if next.level != level {
				t.Errorf("a refused → changed the level to %v", next.level)
			}
			for _, msg := range testutil.Msgs(cmd) {
				if _, ok := msg.(components.ClearFooterMsg); !ok {
					t.Errorf("a refused → produced %T", msg)
				}
			}
		})
	}
}

func TestRightIsLitOnAClusterWithNodes(t *testing.T) {
	m := selectName(t, loaded(t, richClusters()...), "dev")
	if !testutil.ShortcutEnabled(m.GetShortcuts(), "→") {
		t.Errorf("→ is greyed on a cluster with nodes: %v", m.GetShortcuts())
	}
	if got := m.availability().Open.Reason; got != "" {
		t.Errorf("availability().Open = %q, want it available", got)
	}
}

func TestLeftAndEscGoBackAndTheCursorStaysOnTheCluster(t *testing.T) {
	for _, key := range []string{"left", "esc"} {
		t.Run(key, func(t *testing.T) {
			m := openedDev(t)
			m, _ = press(t, m, "down") // the cursor moves among the nodes
			if !testutil.ShortcutEnabled(m.GetShortcuts(), "esc") {
				t.Fatal("esc is greyed inside a cluster")
			}
			clusterHeight := loaded(t, richClusters()...).GetFooterHeight()

			back, cmd := press(t, m, key)

			if back.level != levelClusters {
				t.Fatalf("%s did not go back (level %v)", key, back.level)
			}
			for _, msg := range testutil.Msgs(cmd) {
				t.Errorf("%s produced %T: going back reads nothing", key, msg)
			}
			if row, ok := back.table.Selected(); !ok || row.Cluster.Name != "dev" {
				t.Errorf("the cursor is on %v after going back, want it on dev", row.Cluster.Name)
			}
			if got := back.GetTitle(); got != theme.IconKubernetes+" Clusters" {
				t.Errorf("GetTitle() = %q after going back", got)
			}
			if back.GetFooterHeight() != clusterHeight {
				t.Errorf("the footer is %d lines after going back, want %d: the breadcrumb is gone", back.GetFooterHeight(), clusterHeight)
			}
			if back.footer.IsSet() {
				t.Errorf("going back said %q", back.footer.Text())
			}
			if !testutil.ShortcutDisabled(back.GetShortcuts(), "esc") || back.availability().Close.Reason != "Already at the top level" {
				t.Errorf("esc is not greyed with %q at the top level (%q)", "Already at the top level", back.availability().Close.Reason)
			}
		})
	}
}

// At the top level there is nowhere to go and nothing to say: esc and ← do nothing, as in :jobs.
func TestLeftAndEscSayNothingAtTheTopLevel(t *testing.T) {
	m := loaded(t, richClusters()...)
	for _, key := range []string{"left", "esc"} {
		next, cmd := press(t, m, key)
		if cmd != nil || next.footer.IsSet() || next.level != levelClusters {
			t.Errorf("%s at the top level: Cmd %v, message %q, level %v", key, cmd != nil, next.footer.Text(), next.level)
		}
	}
}

// While the filter has the keyboard, esc closes the filter and nothing else (Rule 136).
func TestEscClosesTheFilterBeforeItLeavesTheCluster(t *testing.T) {
	m := openedDev(t)
	m, _ = press(t, m, "/")
	if !m.InEditMode() {
		t.Fatal("/ did not give the keyboard to the filter of the nodes")
	}

	m, _ = press(t, m, "esc")
	if m.level != levelNodes {
		t.Fatal("esc left the cluster while the filter had the keyboard")
	}
	if m.InEditMode() {
		t.Error("esc did not close the filter")
	}
	m, _ = press(t, m, "esc")
	if m.level != levelClusters {
		t.Error("a second esc did not leave the cluster")
	}
}

// ── D and Y act on a cluster, N on none ──────────────────────────────────────

func TestDeleteAndCopyAreGreyedInsideACluster(t *testing.T) {
	const reason = "Go back to the list of clusters first"
	m := openedDev(t)
	for _, key := range []string{"D", "Y"} {
		checkRefusal(t, m, key, reason)
		next, _ := press(t, m, key)
		if next.level != levelNodes {
			t.Errorf("a refused %s left the nodes level", key)
		}
	}
}

// N does not depend on a row, so it is the same key with the same availability at both levels. OC-63a2 lights
// it: inside a cluster it opens the form like at the top, and esc comes back to the nodes.
func TestCreateKeepsItsAvailabilityAtBothLevels(t *testing.T) {
	for name, p := range map[string]cluster.Prerequisites{"a tested version": prereqOK(), "an untested one": prereqWithVersion(untestedVersion)} {
		t.Run(name, func(t *testing.T) {
			m := clearMessage(t, loadedWith(t, newModel(t), p, richClusters()...))
			top := m.availability().Create
			in := opened(t, m, "dev")
			if got := in.availability().Create; got != top {
				t.Errorf("N at the nodes level = %+v, at the clusters level = %+v: it does not depend on a row", got, top)
			}
			if !top.Enabled() || !testutil.ShortcutEnabled(in.GetShortcuts(), "N") {
				t.Errorf("N is greyed at the nodes level (reason %q): nothing blocks", top.Reason)
			}
			next, _ := press(t, in, "N")
			if next.form == nil {
				t.Fatalf("N inside a cluster did not open the form (footer %q)", next.footer.Text())
			}
			back, _ := press(t, next, "esc")
			if back.form != nil || back.level != levelNodes || back.openName != "dev" {
				t.Errorf("esc after N inside a cluster: form open %v, level %v, cluster %q, want the nodes of dev again", back.form != nil, back.level, back.openName)
			}
		})
	}
}

func TestTheShortcutKeysAreTheSameAtBothLevels(t *testing.T) {
	top := loaded(t, richClusters()...)
	in := opened(t, top, "dev")
	filtering, _ := press(t, in, "/")
	want := testutil.ShortcutKeys(top.GetShortcuts())
	for name, m := range map[string]Model{"the nodes": in, "the filter of the nodes": filtering} {
		if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, want) {
			t.Errorf("%s: keys = %v, want the same %v as the clusters level (Rule 130)", name, got, want)
		}
		for _, key := range []string{"ctrl+r", "/", "?", "."} {
			if !testutil.ShortcutEnabled(m.GetShortcuts(), key) {
				t.Errorf("%s: %s is greyed, it acts at both levels", name, key)
			}
		}
	}
	if got := in.availability().Sort.Reason; got != "" {
		t.Errorf("the nodes can be sorted, availability().Sort = %q", got)
	}
}

// ── Untrusted text (V17) ─────────────────────────────────────────────────────

func TestNodeNamesAreDrawnPrintable(t *testing.T) {
	c := clusterOf("zz", 0, 0)
	c.Nodes = []cluster.Node{{
		Name: hostileName, Role: cluster.RoleControlPlane, Running: true,
		ContainerID: "ab\x1b[2Jcdef0123456789abcdef",
	}}
	m := opened(t, loaded(t, rowOf(c, cluster.OriginOther)), "zz")

	view, footer := m.Render(), m.RenderFooter(160)
	for _, bad := range []string{"\x1b[2J", "\u202e"} {
		if strings.Contains(view, bad) || strings.Contains(footer, bad) {
			t.Errorf("the nodes level holds %q", bad)
		}
	}
	cells := nodeCells(m)[0]
	if cells[1] != "evil?name" {
		t.Errorf("the name cell = %q, want %q (Rule 122: measured plain text)", cells[1], "evil?name")
	}
	if id := cells[5]; strings.ContainsAny(id, "\x1b\u202e") || ansi.StringWidth(id) > 12 {
		t.Errorf("the ID cell = %q: it must be printable and at most 12 cells", id)
	}
	if got, want := m.rowLine(), "evil?name — control-plane, running"; got != want {
		t.Errorf("rowLine() = %q, want %q", got, want)
	}

	f := typeText(t, feed(t, m, testutil.Key("/")), "evil?name")
	if got := len(f.nodeTable.Visible()); got != 1 {
		t.Errorf("%d nodes match the drawn name, want 1: Search must read the printable text", got)
	}
}

// The name of the opened cluster is untrusted too: in the title and in the breadcrumb.
func TestTheNameOfTheOpenedClusterIsDrawnPrintable(t *testing.T) {
	hostile := clusterOf("zz", 1, 0)
	hostile.Name = hostileName
	m := opened(t, loaded(t, ClusterRow{Cluster: hostile, Origin: cluster.OriginOther}), hostileName)

	if got, want := m.GetTitle(), theme.IconKubernetes+" Clusters "+theme.IconChevronRight+" evil?name"; got != want {
		t.Errorf("GetTitle() = %q, want %q", got, want)
	}
	footer := m.RenderFooter(160)
	for _, bad := range []string{"\x1b[2J", "\u202e"} {
		if strings.Contains(footer, bad) || strings.Contains(m.GetTitle(), bad) {
			t.Errorf("the title or the breadcrumb holds %q", bad)
		}
	}
	first := ansi.Strip(strings.Split(footer, "\n")[0])
	if !strings.Contains(first, "Clusters") || !strings.Contains(first, "evil?name") {
		t.Errorf("the breadcrumb %q does not read Clusters > evil?name", first)
	}
}

// ── The cells ────────────────────────────────────────────────────────────────

func TestPortsRolesAndStatesOfTheCells(t *testing.T) {
	c := cluster.Cluster{Name: "cells"}
	c.Ref, _ = cluster.ParseName("cells")
	hp := func(addr string, port uint16) cluster.HostPort {
		var a netip.Addr
		if addr != "" {
			a = netip.MustParseAddr(addr)
		}
		return cluster.HostPort{Address: a, Port: port, Protocol: "tcp"}
	}
	c.Nodes = []cluster.Node{
		{Name: "n1-v4", Role: cluster.RoleControlPlane, Running: true, HostPorts: []cluster.HostPort{hp("127.0.0.1", 41234)}},
		{Name: "n2-v6", Role: cluster.RoleWorker, Running: true, HostPorts: []cluster.HostPort{hp("::1", 80)}},
		{Name: "n3-two", Role: cluster.RoleLoadBalancer, Running: true, HostPorts: []cluster.HostPort{hp("127.0.0.1", 8080), hp("::1", 8443)}},
		{Name: "n4-invalid", Role: cluster.RoleWorker, Running: false, HostPorts: []cluster.HostPort{hp("", 80)}},
		{Name: "n5-none", Role: cluster.RoleOther, Running: false},
	}
	m := opened(t, loaded(t, rowOf(c, cluster.OriginDevDesk)), "cells")

	got := nodeCellsByName(m)
	for name, want := range map[string][]string{
		"n1-v4":      {"control-plane", "running", "127.0.0.1:41234/tcp"},
		"n2-v6":      {"worker", "running", "[::1]:80/tcp"},
		"n3-two":     {"load-balancer", "running", "127.0.0.1:8080/tcp, [::1]:8443/tcp"},
		"n4-invalid": {"worker", "stopped", "80/tcp"}, // an address that is not valid is left out, never guessed
		"n5-none":    {"-", "stopped", "-"},           // no role the view knows, no published port
	} {
		if len(got[name]) < 4 || !slices.Equal(got[name][1:4], want) {
			t.Errorf("%s: Role, State, Ports = %q, want %q", name, got[name], want)
		}
	}
}

func TestADashIsDimmed(t *testing.T) {
	m := opened(t, loaded(t, rowOf(richDev(), cluster.OriginDevDesk)), "dev")
	// dev-worker has no published port: its Ports cell is a dash, drawn dim (Rule 122: color through Style).
	var line string
	for _, l := range strings.Split(m.Render(), "\n") {
		if strings.Contains(l, "dev-worker") {
			line = l
		}
	}
	if line == "" {
		t.Fatal("no row for dev-worker")
	}
	plain := ansi.Strip(line)
	dash := strings.Index(plain, " - ")
	if dash < 0 {
		t.Fatalf("no dash in %q", plain)
	}
	cells := testutil.Cells(line)[0]
	fg := cells[ansi.StringWidth(plain[:dash+1])].FG
	if want := theme.Hex(theme.DimStyle.GetForeground()); fg != want {
		t.Errorf("the dash is %s, want the dim colour %s", fg, want)
	}
}

// ── Activity (Rule 125) ──────────────────────────────────────────────────────

func TestActivityGlyphOfANode(t *testing.T) {
	for _, tc := range []struct {
		name string
		node cluster.Node
		want indicator.State
	}{
		{"running", cluster.Node{Name: "a", Running: true}, indicator.Idle},
		{"stopped", cluster.Node{Name: "b", Running: false}, indicator.Skipped},
	} {
		if got := observedNode(nodeRow{Node: tc.node}); got != tc.want {
			t.Errorf("%s: observedNode = %v, want %v", tc.name, got, tc.want)
		}
	}
	m := openedDev(t)
	if glyph := indicator.Glyph(indicator.Skipped, true); strings.Count(m.Render(), glyph) != 1 {
		t.Errorf("the stopped node does not show %q once:\n%s", glyph, plainRender(m))
	}
	if strings.ContainsAny(plainRender(m), indicator.Glyph(indicator.Running, true)+indicator.Glyph(indicator.Running, false)) {
		t.Error("a running dot at the nodes level: a read is not a node's activity")
	}
}

// ── The footer line of the selected node ─────────────────────────────────────

func TestFooterSaysTheSelectedNode(t *testing.T) {
	long := strings.Repeat("n", 60)
	c := cluster.Cluster{Name: "dev"}
	c.Ref, _ = cluster.ParseName("dev")
	c.Nodes = []cluster.Node{
		{Name: "aa-cp", Role: cluster.RoleControlPlane, Running: true},
		{Name: "bb-worker", Role: cluster.RoleWorker, Running: false},
		{Name: "cc-bare", Role: cluster.RoleOther, Running: true},
		{Name: long, Role: cluster.RoleWorker, Running: true},
	}
	m := opened(t, loaded(t, rowOf(c, cluster.OriginDevDesk)), "dev")

	for name, want := range map[string]string{
		"aa-cp":     "aa-cp — control-plane, running",
		"bb-worker": "bb-worker — worker, stopped",
		"cc-bare":   "cc-bare — running",
		long:        theme.TruncateWidth(long, 40) + " — worker, running",
	} {
		sel, _ := press(t, m, "home")
		for range 6 {
			if row, ok := sel.nodeTable.Selected(); ok && row.Node.Name == name {
				break
			}
			sel, _ = press(t, sel, "down")
		}
		if row, _ := sel.nodeTable.Selected(); row.Node.Name != name {
			t.Fatalf("could not select %.12s", name)
		}
		if got := sel.rowLine(); got != want {
			t.Errorf("rowLine() on %.12s = %q, want %q", name, got, want)
		}
		if got := footerLine(sel); !strings.Contains(got, want) {
			t.Errorf("the footer on %.12s = %q, want it to say %q", name, got, want)
		}
	}
}

// Derived, never a message: moving the cursor arms no timer (Rule 128).
func TestTheNodeLineArmsNoTimer(t *testing.T) {
	m := openedDev(t)
	next, cmd := press(t, m, "down")
	if cmd != nil || next.footer.IsSet() {
		t.Errorf("moving the cursor among the nodes returned a Cmd (%v) or set %q", cmd != nil, next.footer.Text())
	}
}

// The glyph of a stopped node is in the footer once, and a running node has none (A-16, criterion 5).
func TestTheFooterOfANodeCarriesItsGlyphOnce(t *testing.T) {
	m := openedDev(t) // the cursor is on dev-control-plane, which runs
	if footer := footerLine(m); strings.ContainsAny(footer, "●○⊗⊖◌") {
		t.Errorf("the footer of a running node carries a glyph: %q", footer)
	}
	for range 2 {
		m, _ = press(t, m, "down")
	}
	if row, _ := m.nodeTable.Selected(); row.Node.Name != "dev-worker" {
		t.Fatalf("setup: selected %s", row.Node.Name)
	}
	glyph := indicator.Glyph(indicator.Skipped, true)
	if footer := footerLine(m); strings.Count(footer, glyph) != 1 {
		t.Errorf("the footer of a stopped node holds %q %d times, want once: %q", glyph, strings.Count(footerLine(m), glyph), footerLine(m))
	}
}

// The order of V10 holds at the nodes level: a notice at Error is said before the selected node.
func TestAnErrorNoticeIsSaidBeforeTheSelectedNode(t *testing.T) {
	m := loadedWith(t, newModel(t), prereqWithDetectError(fmt.Errorf("the tool did not answer")), richClusters()...)
	m = opened(t, m, "dev")
	if got := footerLine(m); !strings.Contains(got, cluster.NoticeToolUnanswered) || strings.Contains(got, "dev-control-plane") {
		t.Errorf("the footer says %q, want the notice and not the node", got)
	}
}

// ── Sort and filter ──────────────────────────────────────────────────────────

func threeNodesInReverse() cluster.Cluster {
	c := cluster.Cluster{Name: "dev"}
	c.Ref, _ = cluster.ParseName("dev")
	c.Nodes = []cluster.Node{
		{Name: "a-worker", Role: cluster.RoleWorker, Running: true},
		{Name: "b-cp", Role: cluster.RoleControlPlane, Running: false},
		{Name: "c-lb", Role: cluster.RoleLoadBalancer, Running: true},
	}
	return c
}

func TestTheNodesOpenSortedByNameAndDotWalksTheColumns(t *testing.T) {
	m := opened(t, loaded(t, rowOf(threeNodesInReverse(), cluster.OriginDevDesk)), "dev")
	if title, desc := nodeSortedBy(m); title != "Name" || desc {
		t.Fatalf("the nodes open sorted by %q (desc %v), want Name ascending", title, desc)
	}

	var walked []string
	orders := map[string][]string{}
	for range 6 {
		next, cmd := press(t, m, ".")
		m = next
		if cmd != nil || m.footer.IsSet() {
			t.Fatalf("`.` at the nodes level answered with a Cmd or %q: the nodes can be sorted", m.footer.Text())
		}
		title, desc := nodeSortedBy(m)
		dir := "asc"
		if desc {
			dir = "desc"
		}
		walked = append(walked, title+" "+dir)
		orders[title+" "+dir] = nodeNamesOf(m)
	}
	want := []string{"Name desc", "Role asc", "Role desc", "State asc", "State desc", "Name asc"}
	if !slices.Equal(walked, want) {
		t.Errorf("`.` walked %q, want %q: Name, Role and State sort; the activity column, Ports and ID do not", walked, want)
	}
	if got := orders["Name desc"]; !slices.Equal(got, []string{"c-lb", "b-cp", "a-worker"}) {
		t.Errorf("Name desc = %q", got)
	}
	if got := orders["Role asc"]; !slices.Equal(got, []string{"b-cp", "c-lb", "a-worker"}) { // control-plane, load-balancer, worker
		t.Errorf("Role asc = %q, want control-plane, load-balancer, worker", got)
	}
	if got := orders["Role desc"]; !slices.Equal(got, []string{"a-worker", "c-lb", "b-cp"}) {
		t.Errorf("Role desc = %q", got)
	}
	if got := orders["State desc"]; got[0] != "b-cp" { // stopped after running, descending: stopped first
		t.Errorf("State desc = %q, want the stopped node first", got)
	}
	if got := orders["State asc"]; got[2] != "b-cp" {
		t.Errorf("State asc = %q, want the stopped node last", got)
	}
}

func TestSlashFiltersTheNodesAndTheLettersAreText(t *testing.T) {
	m := openedDev(t)
	m, _ = press(t, m, "/")
	if !m.InEditMode() {
		t.Fatal("/ did not give the keyboard to the filter: the router would keep reading the keys as actions")
	}
	if got, want := m.GetFooterHeight(), openedDev(t).GetFooterHeight()+m.nodeTable.FilterBar().ExtraHeight(); got != want {
		t.Errorf("GetFooterHeight() = %d with the filter open, want %d (breadcrumb and bar)", got, want)
	}
	m = typeText(t, m, "NDY")
	if m.footer.IsSet() || m.level != levelNodes {
		t.Errorf("typing N, D and Y fired an action: %q", m.footer.Text())
	}
	if got := m.nodeTable.FilterBar().SearchQuery(); got != "NDY" {
		t.Errorf("the filter holds %q, want NDY", got)
	}
}

func TestTheFilterOfTheNodesMatchesNameRoleAndState(t *testing.T) {
	m := openedDev(t)
	filter := func(query string) []string {
		return nodeNamesOf(typeText(t, feed(t, m, testutil.Key("/")), query))
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"balancer", []string{"dev-external-load-balancer"}},
		{"control", []string{"dev-control-plane"}},
		{"worker", []string{"dev-worker"}},
		{"stopped", []string{"dev-worker"}},
		{"running", []string{"dev-control-plane", "dev-external-load-balancer"}},
		{"zzzz", nil},
	} {
		if got := filter(tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("/%s shows %q, want %q", tc.query, got, tc.want)
		}
	}
}

// The filter of the nodes is the nodes' own: it neither reads nor changes the filter of the clusters.
func TestTheTwoLevelsHaveTheirOwnFilter(t *testing.T) {
	m := loaded(t, richClusters()...)
	m = typeText(t, feed(t, m, testutil.Key("/")), "dev")
	m = feed(t, m, testutil.Key("enter"))
	in := opened(t, m, "dev")
	if got := in.nodeTable.FilterBar().SearchQuery(); got != "" {
		t.Errorf("the nodes inherited the clusters' filter %q", got)
	}
	back, _ := press(t, in, "esc")
	if got := back.table.FilterBar().SearchQuery(); got != "dev" {
		t.Errorf("the clusters' filter is %q after the round trip, want dev", got)
	}
}

func TestUpAndDownMoveAmongTheNodesNotTheClusters(t *testing.T) {
	m := openedDev(t)
	clusterCursor := m.table.Cursor()
	m, _ = press(t, m, "down")
	if row, _ := m.nodeTable.Selected(); row.Node.Name != "dev-external-load-balancer" {
		t.Errorf("↓ selected %q among the nodes, want the second", row.Node.Name)
	}
	if m.table.Cursor() != clusterCursor {
		t.Error("↓ at the nodes level moved the cursor of the clusters")
	}
}

// ── Refreshing the list while a cluster is open (V20) ────────────────────────

func TestARefreshThatLosesTheOpenedClusterGoesBack(t *testing.T) {
	m := openedDev(t)
	rest := []ClusterRow{rowOf(clusterOf("ci", 0, 2), cluster.OriginOther), rowOf(clusterOf("part", 1, 2), cluster.OriginDevDesk)}

	m, _ = step(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rest})

	if m.level != levelClusters {
		t.Fatalf("the view stays on the nodes of a cluster that is not listed any more (level %v)", m.level)
	}
	if got, want := m.footer.Text(), "Cluster 'dev' is no longer listed"; got != want || m.footer.Level() != components.LevelInfo {
		t.Errorf("the footer says %q at level %v, want %q at Info", got, m.footer.Level(), want)
	}
	if got := namesOf(m); !slices.Equal(got, []string{"ci", "part"}) {
		t.Errorf("the clusters are %q after the refresh", got)
	}
}

func TestTheNameInTheNoLongerListedMessageIsPrintable(t *testing.T) {
	hostile := clusterOf("zz", 1, 0)
	hostile.Name = hostileName
	m := opened(t, loaded(t, ClusterRow{Cluster: hostile, Origin: cluster.OriginOther}, rowOf(clusterOf("ok", 1, 0), cluster.OriginOther)), hostileName)

	m, _ = step(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(clusterOf("ok", 1, 0), cluster.OriginOther)}})

	if got, want := m.footer.Text(), "Cluster 'evil?name' is no longer listed"; got != want {
		t.Errorf("the footer says %q, want %q", got, want)
	}
}

func TestARefreshKeepsTheNodesLevel(t *testing.T) {
	m := openedDev(t)
	m, _ = press(t, m, "down") // the cursor is on dev-external-load-balancer
	refreshed := richDev()
	refreshed.Nodes[2].Running = true // the worker started
	refreshed.Nodes = append(refreshed.Nodes, cluster.Node{Name: "dev-aaa-new", Role: cluster.RoleWorker, Running: true, ContainerID: strings.Repeat("d", 64)})
	rows := []ClusterRow{rowOf(refreshed, cluster.OriginDevDesk), rowOf(clusterOf("ci", 0, 2), cluster.OriginOther)}

	m, cmd := step(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})

	if m.level != levelNodes || m.openName != "dev" {
		t.Fatalf("the refresh left the nodes level (level %v, open %q)", m.level, m.openName)
	}
	if cmd != nil && m.footer.IsSet() {
		t.Errorf("the refresh said %q", m.footer.Text())
	}
	if got := nodeNamesOf(m); len(got) != 4 || got[0] != "dev-aaa-new" {
		t.Errorf("the nodes after the refresh = %q, want the four of the new list", got)
	}
	if got := nodeCellsByName(m)["dev-worker"]; len(got) < 3 || got[2] != "running" {
		t.Errorf("dev-worker = %q after the refresh, want it running", got)
	}
	if row, _ := m.nodeTable.Selected(); row.Node.Name != "dev-external-load-balancer" {
		t.Errorf("the cursor is on %q after the refresh, want it still on dev-external-load-balancer", row.Node.Name)
	}
	if got := m.GetTitle(); !strings.HasSuffix(got, " dev") {
		t.Errorf("GetTitle() = %q", got)
	}
}

// The whole path: the answer of the router starts one read, and its result refreshes the open nodes.
func TestTheRealRefreshKeepsTheNodesOfTheOpenedCluster(t *testing.T) {
	fake := fakeBackend(richDev())
	m := listedBy(t, newModel(t), fake, prereqOK())
	m = opened(t, m, "dev")

	changed := richDev()
	changed.Nodes[2].Running = true
	fake.SetClusters(changed)
	m = listedBy(t, m, fake, prereqOK()) // ctrl+r answered: one read

	if m.level != levelNodes {
		t.Fatalf("the read left the nodes level")
	}
	if got := nodeCellsByName(m)["dev-worker"]; len(got) < 3 || got[2] != "running" {
		t.Errorf("dev-worker = %q, want running after the read", got)
	}
	if got := fake.ListCalls(); got != 2 {
		t.Errorf("%d reads, want two: the entry and the refresh", got)
	}
}

// What empties the list leaves no node table behind: a verdict that blocks, or an engine that cannot be asked.
func TestWhatEmptiesTheListClosesTheNodes(t *testing.T) {
	t.Run("a verdict that blocks", func(t *testing.T) {
		m := feed(t, openedDev(t), answerOf(fakeBackend(), prereqOn(cluster.PlatformDarwin)))
		if m.level != levelClusters || len(m.table.Items()) != 0 {
			t.Errorf("level %v, %d clusters: the nodes of a list that is gone are still on screen", m.level, len(m.table.Items()))
		}
		if got := footerLine(m); !strings.Contains(got, cluster.ReasonPlatform) {
			t.Errorf("the footer says %q, want what blocks", got)
		}
	})
	t.Run("an engine that cannot be asked", func(t *testing.T) {
		m := openedDev(t)
		m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(dockerUnreachable())})
		if m.level != levelClusters || len(m.table.Items()) != 0 {
			t.Errorf("level %v, %d clusters after the engine went down", m.level, len(m.table.Items()))
		}
		if got := footerLine(m); !strings.Contains(got, "Cannot reach the Docker daemon") {
			t.Errorf("the footer says %q, want the sentence of the engine", got)
		}
	})
}

// Another failure keeps the rows, and with them the nodes on screen.
func TestAnotherFailureKeepsTheNodes(t *testing.T) {
	m := openedDev(t)
	err := cluster.NewError(cluster.ClassToolNotFound, cluster.OpList, cluster.Name{}, "", nil)

	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: err})

	if m.level != levelNodes || len(nodeNamesOf(m)) != 3 {
		t.Errorf("level %v with %d nodes: a failure that keeps the rows keeps the nodes", m.level, len(nodeNamesOf(m)))
	}
	if m.footer.Text() != cluster.MsgToolNotFound || m.footer.Level() != components.LevelError {
		t.Errorf("the footer says %q at %v", m.footer.Text(), m.footer.Level())
	}
}

// ── Rule 139, Rule 116 and Rule 115 ──────────────────────────────────────────

func TestTheBodyOfTheNodesIsAlwaysTheTable(t *testing.T) {
	m := openedDev(t)
	m = typeText(t, feed(t, m, testutil.Key("/")), "zzzz")
	m = feed(t, m, testutil.Key("enter"))
	if len(m.nodeTable.Visible()) != 0 {
		t.Fatal("setup: the filter matches")
	}
	view := plainRender(m)
	for _, title := range []string{"Name", "Role", "State"} {
		if !strings.Contains(view, title) {
			t.Errorf("a filter with no match left the nodes without their header %q:\n%s", title, view)
		}
	}
	for _, text := range []string{"No node", "No match", "Loading", "no node"} {
		if strings.Contains(view, text) {
			t.Errorf("the body shows %q: it belongs in the footer (Rule 139)", text)
		}
	}
}

func TestTheNodesTableIsSizedBeforeItIsOpened(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		m := newModelAt(t, width, 30)
		if got, want := m.nodeTable.RenderedWidth(), width-2; got != want {
			t.Errorf("width %d: the nodes table renders %d cells, want %d: the router's guard reads it closed", width, got, want)
		}
	}
	m := openedDev(t)
	m = feed(t, m, testutil.Resize(90, 28))
	if got, want := m.nodeTable.RenderedWidth(), 88; got != want {
		t.Errorf("after a resize to 90 the nodes render %d cells, want %d", got, want)
	}
	if got, want := m.table.RenderedWidth(), 88; got != want {
		t.Errorf("after a resize to 90 the clusters render %d cells, want %d", got, want)
	}
}

var nodeFrameSizes = [][2]int{{80, 24}, {100, 30}, {120, 35}, {160, 40}, {200, 50}}

func TestTheNodesFillTheViewportAndPaintEveryCellAtEverySize(t *testing.T) {
	for _, size := range nodeFrameSizes {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			base := loadedWith(t, newModelAt(t, width, height), prereqOK(), richClusters()...)
			in := opened(t, base, "dev")
			filtering, _ := press(t, in, "/")
			noMatch := feed(t, typeText(t, feed(t, in, testutil.Key("/")), "zzzz"), testutil.Key("enter"))

			long := strings.Repeat("n", 150)
			hostile := richDev()
			hostile.Name = long
			longOpen := opened(t, loadedWith(t, newModelAt(t, width, height), prereqOK(), rowOf(hostile, cluster.OriginDevDesk)), long)

			for name, m := range map[string]Model{"nodes": in, "filter open": filtering, "no match": noMatch, "a long cluster name": longOpen} {
				body := m.Render()
				if got, want := m.nodeTable.RenderedWidth(), width-2; got != want {
					t.Errorf("%s: RenderedWidth() = %d, want %d (Rule 116)", name, got, want)
				}
				for i, line := range strings.Split(body, "\n") {
					if w := ansi.StringWidth(line); w != width-2 {
						t.Errorf("%s: line %d of the table is %d cells wide, want %d: %q", name, i, w, width-2, ansi.Strip(line))
						break
					}
				}
				if bare := testutil.BareCells(body); len(bare) > 0 {
					t.Errorf("%s: %d cells of the table are on the terminal's default background (Rule 115), first %+v", name, len(bare), bare[0])
				}

				footer := m.RenderFooter(width)
				if got, want := lipgloss.Height(footer), m.GetFooterHeight(); got != want {
					t.Errorf("%s: the footer renders %d lines, GetFooterHeight() says %d (Rule 124)", name, got, want)
				}
				for i, line := range strings.Split(footer, "\n") {
					if w := ansi.StringWidth(line); w > width {
						t.Errorf("%s: footer line %d is %d cells wide in %d", name, i, w, width)
					}
				}
				if bare := testutil.BareCells(footer); len(bare) > 0 {
					t.Errorf("%s: %d footer cells are on the terminal's default background (Rule 115), first %+v", name, len(bare), bare[0])
				}
			}
			if filtering.GetFooterHeight() <= in.GetFooterHeight() {
				t.Errorf("the filter bar costs no line at the nodes level: %d with it, %d without", filtering.GetFooterHeight(), in.GetFooterHeight())
			}
			first := ansi.Strip(strings.Split(longOpen.RenderFooter(width), "\n")[0])
			if !strings.Contains(first, strings.Repeat("n", 20)) {
				t.Errorf("the breadcrumb of a long name lost the name: %q", first)
			}
		})
	}
}

// At a narrow width the optional columns give way as whole columns; the three that identify a node stay.
func TestANarrowTerminalKeepsNameRoleAndState(t *testing.T) {
	m := opened(t, loadedWith(t, newModelAt(t, 60, 24), prereqOK(), richClusters()...), "dev")
	view := plainRender(m)
	for _, title := range []string{"Name", "Role", "State"} {
		if !strings.Contains(view, title) {
			t.Errorf("at 60 columns the column %q is gone:\n%s", title, view)
		}
	}
	if got, want := m.nodeTable.RenderedWidth(), 58; got != want {
		t.Errorf("RenderedWidth() = %d, want %d", got, want)
	}
}

// ── The header stays what it was ─────────────────────────────────────────────

func TestTheHeaderIsTheSameAtBothLevels(t *testing.T) {
	top := loaded(t, richClusters()...)
	in := opened(t, top, "dev")
	got, want := in.GetHeaderInfo("work"), top.GetHeaderInfo("work")
	if len(got) != len(want) {
		t.Fatalf("header entries: %d inside a cluster, %d at the top", len(got), len(want))
	}
	for i := range want {
		if got[i].Key != want[i].Key || got[i].Value != want[i].Value {
			t.Errorf("entry %d: %q=%q inside a cluster, %q=%q at the top: a header that moves is unreadable", i, got[i].Key, got[i].Value, want[i].Key, want[i].Value)
		}
	}
}

// ── No text of the nodes level names the tool (the run-time double of G10) ───

func TestNoUserTextOfTheNodesLevelNamesTheTool(t *testing.T) {
	m := openedDev(t)
	texts := []string{m.GetTitle(), footerLine(m), m.rowLine(), m.RenderFooter(160), m.availability().Open.Reason,
		m.availability().Close.Reason, m.availability().Delete.Reason, m.availability().Copy.Reason}
	for _, info := range m.GetHeaderInfo("work") {
		texts = append(texts, info.Key, info.Value)
	}
	for _, s := range m.GetShortcuts() {
		texts = append(texts, s.Key, s.Description)
	}
	texts = append(texts, helpText(m.GetHelpContent())...)
	for _, key := range []string{"N", "D", "Y", "right"} {
		next, _ := press(t, m, key)
		texts = append(texts, next.footer.Text())
	}
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("the text %q names the cluster tool: say \"cluster tool\", never its name (guard G10)", text)
		}
	}
}
