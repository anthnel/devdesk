package clusters

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-70 (DEVDESK-888), the gesture: `K` on a cluster of `:clusters` opens ONE choice whose buttons depend on
// the state of the cluster; picking `Stop cluster` or `Start cluster` is the confirmation, picking
// `Delete cluster` opens the confirmation of `D`, which asks for the name again. These are the helpers the
// tests of the gesture share. They name no symbol of the production code that does not already exist: the
// keys, the rendered frame, the header and the messages the view returns are all they read.

// The labels of the buttons, and the sentences the choice says.
const (
	btnStop   = "Stop cluster"
	btnStart  = "Start cluster"
	btnDelete = "Delete cluster"

	reasonKUnsafeName = "DevDesk cannot act on a cluster with this name"
	wantChoiceChanged = "open the choice again"

	// OC-95 (DEVDESK-998): why a cluster has no stop and no start, by its shape.
	wantTooManyNodes       = "Stop and start handle up to 2 nodes; this cluster has 3."
	wantSeveralPlanes      = "Stop and start do not handle a cluster of several control planes."
	wantOtherRoles         = "A node of this cluster has a role stop and start do not handle."
	wantStartEffectSeveral = "Start brings its nodes back and waits until its API server answers."
	wantStartPodsOfSeveral = "Its nodes and pods can take a minute or two to be ready."
	wantPausedNode         = "A paused node blocks stop and start — resume it from :containers."
	wantStopEffect         = "Stop keeps the cluster and its data; its workloads stop until started."
	wantStopFrees          = "It frees the CPU and memory its nodes use."
	wantStartEffect        = "Start brings its node back and waits until its API server answers."
	wantStartPods          = "Its pods can take a minute or two to be ready."
	wantOriginOther        = "This cluster was not created by DevDesk — check that it is yours."
	wantOriginNone         = "DevDesk cannot tell who created this cluster — check it is yours."
)

// gestureCaps is a backend of tested version that creates, lists, deletes, stops and starts clusters of at most
// max nodes (0 is no limit) and one control plane, control-plane and worker roles, as the real backend does.
func gestureCaps(max int) cluster.Capabilities {
	c := testCaps()
	c.Operations = append(append([]cluster.Operation(nil), c.Operations...), cluster.OpStop, cluster.OpStart)
	c.PowerMaxNodes = max
	c.PowerMaxControlPlanes = 1
	c.PowerRoles = []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker}
	return c
}

// gestureBase is a model answered by a backend that stops and starts clusters of at most max nodes, and handed
// the rows. The registry is known (the context of the router), so the outcome of a stop reaches the view.
func gestureBase(t *testing.T, max int, rows ...ClusterRow) (Model, *clustertest.Stopping) {
	t.Helper()
	useLane(t)
	var clusters []cluster.Cluster
	for _, r := range rows {
		clusters = append(clusters, r.Cluster)
	}
	fake := clustertest.NewStopping(clusters...)
	fake.Caps = gestureCaps(max)
	fake.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
	p := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion},
	})
	m, _ := step(t, newModel(t), answerOf(fake, p))
	if m.listSeq == 0 {
		t.Fatal("the answer started no read")
	}
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
	return fed(t, m), fake
}

// A cluster of one node, running or stopped, of DevDesk.
func soloRow(name string, running bool) ClusterRow {
	if running {
		return rowOf(clusterOf(name, 1, 0), cluster.OriginDevDesk)
	}
	return rowOf(clusterOf(name, 0, 1), cluster.OriginDevDesk)
}

// withOrigin gives the row another origin.
func withOrigin(r ClusterRow, o cluster.Origin) ClusterRow {
	r.Origin = o
	return r
}

// shapedRow is a running cluster of DevDesk whose nodes have the roles given.
func shapedRow(name string, roles ...cluster.Role) ClusterRow {
	r := rowOf(clusterOf(name, len(roles), 0), cluster.OriginDevDesk)
	for i, role := range roles {
		r.Cluster.Nodes[i].Role = role
	}
	return r
}

// haRow is what a profile of several control planes makes: the control planes and the load balancer.
func haRow(name string, controlPlanes int) ClusterRow {
	var roles []cluster.Role
	for range controlPlanes {
		roles = append(roles, cluster.RoleControlPlane)
	}
	return shapedRow(name, append(roles, cluster.RoleLoadBalancer)...)
}

// pausedRow is a cluster whose first node the engine holds paused (it does not run).
func pausedRow(name string, running, stopped int) ClusterRow {
	r := rowOf(clusterOf(name, running, stopped+1), cluster.OriginDevDesk)
	r.Cluster.Nodes[len(r.Cluster.Nodes)-1].Paused = true
	return r
}

// ── Opening, reading and answering the choice ────────────────────────────────

// choiceTitle is the line the choice opens with: the state of the cluster in words.
var choiceTitle = regexp.MustCompile(`Cluster '([^']*)' — (running|stopped|partial)`)

// powerChoiceOpen reports whether the choice of `K` is on screen, holds the keyboard, and is for name.
func powerChoiceOpen(m Model, name string) bool {
	if !m.InEditMode() || m.deleteModal != nil || m.form != nil {
		return false
	}
	found := choiceTitle.FindStringSubmatch(joined(m.Render()))
	// The name is cut at the width a name keeps in the title of a choice, as in the footer after a copy.
	return found != nil && found[1] == theme.TruncateWidth(components.Printable(name), copiedNameCells)
}

// kOpens selects the row of name, presses K and requires the choice on it.
func kOpens(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = selectName(t, m, name)
	next, _ := press(t, m, keymap.Kill)
	if !powerChoiceOpen(next, name) {
		t.Fatalf("K on %q opened no choice (footer %q at %v):\n%s", name, next.footer.Text(), next.footer.Level(), stripped(next.Render()))
	}
	return next
}

// buttonsOf is the buttons of the open choice in the order they are drawn, Cancel last.
func buttonsOf(t testing.TB, m Model) []string {
	t.Helper()
	for _, line := range choiceLines(m.Render()) {
		if !strings.HasSuffix(line, "Cancel") {
			continue
		}
		parts := regexp.MustCompile(`\s{2,}`).Split(line, -1)
		if len(parts) > 0 && (parts[0] == btnStop || parts[0] == btnStart || parts[0] == btnDelete || parts[0] == "Cancel") {
			return parts
		}
	}
	t.Fatalf("the choice draws no line of buttons:\n%s", stripped(m.Render()))
	return nil
}

// actionsOf is the buttons without Cancel.
func actionsOf(t testing.TB, m Model) []string {
	t.Helper()
	b := buttonsOf(t, m)
	if b[len(b)-1] != "Cancel" {
		t.Fatalf("Cancel is not the last button: %q", b)
	}
	return b[:len(b)-1]
}

// keysTo are the keys that bring the focus from Cancel, where the choice opens, to the button label, then press it.
func keysTo(t testing.TB, m Model, label string) []string {
	t.Helper()
	b := buttonsOf(t, m)
	for i, name := range b {
		if name == label {
			var keys []string
			for range len(b) - 1 - i {
				keys = append(keys, "left")
			}
			return append(keys, "enter")
		}
	}
	t.Fatalf("the choice has no button %q: %q", label, b)
	return nil
}

// pick presses the keys that choose label and delivers everything they set going, as the program would.
func pick(t *testing.T, m Model, label string) (Model, []tea.Msg) {
	t.Helper()
	return answerChoice(t, m, keysTo(t, m, label)...)
}

// pickWithoutDelivering moves to label and presses enter, and returns the messages the last key produced
// WITHOUT handing them to the model: the answer in flight.
func pickWithoutDelivering(t *testing.T, m Model, label string) (Model, []tea.Msg) {
	t.Helper()
	keys := keysTo(t, m, label)
	for _, k := range keys[:len(keys)-1] {
		m, _ = press(t, m, k)
	}
	m, cmd := press(t, m, keys[len(keys)-1])
	return m, quickMsgs(cmd)
}

// deliverMsgs hands the messages to the model, one by one, and returns what the handling produced.
func deliverMsgs(t *testing.T, m Model, msgs []tea.Msg) (Model, []tea.Msg) {
	t.Helper()
	var after []tea.Msg
	for _, msg := range msgs {
		var cmd tea.Cmd
		m, cmd = step(t, m, msg)
		after = append(after, quickMsgs(cmd)...)
	}
	return m, after
}

// startOf is the registration of a run the messages carry, if any.
func registrationIn(msgs []tea.Msg) (jobs.StartMsg, bool) { return firstOf[jobs.StartMsg](msgs) }

// runOf takes a registration through the lane and the backend, as the router does, and returns the outcome.
func runOf(t *testing.T, start jobs.StartMsg) ClusterPowerDoneMsg {
	t.Helper()
	return poweredBy(t, powerStartedBy(t, start))
}

// nothingRan fails when the backend was asked to stop or start anything, or to delete.
func nothingRan(t *testing.T, fake *clustertest.Stopping, why string) {
	t.Helper()
	if calls := fake.PowerCalls(); len(calls) != 0 {
		t.Errorf("%s: the backend was asked to stop or start: %v", why, calls)
	}
	if n := fake.DeleteCalls(); n != 0 {
		t.Errorf("%s: the backend was asked to delete %d time(s)", why, n)
	}
}
