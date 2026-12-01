package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-65b (DEVDESK-883), the gesture through the real router, with clustertest.Fake as the backend: `D`, the
// name typed again, enter twice, the lane, one Backend.Delete on the name that was frozen, the bilan, the
// frame at the sizes of the terminals. The plan is .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md, B3
// (tests 27 and 28) and the end-to-end test of the story. What the production code must provide for this
// file to compile: nothing beyond the view of internal/ui/clusters (behaviour only).
//
// A deletion is held in the backend with Fake.HoldDelete, so the registry and the footer can be read while it
// runs; the held channel is closed at the end of every test (a Delete that is never released would keep the
// lane of the process for the next test).

// deletionBench is :clusters on a fake backend that holds its deletions until the test releases them.
type deletionBench struct {
	a       *App
	fake    *clustertest.Fake
	p       *program
	hold    chan struct{}
	release sync.Once
}

func namedCluster(name string, nodes int) cluster.Cluster {
	c := cluster.Cluster{Name: name}
	for i := range nodes {
		role := cluster.RoleWorker
		if i == 0 {
			role = cluster.RoleControlPlane
		}
		c.Nodes = append(c.Nodes, cluster.Node{Name: fmt.Sprintf("%s-node-%d", name, i), Role: role, Running: true})
	}
	c.Ref, _ = cluster.ParseName(name)
	return c
}

func newDeletionBench(t *testing.T) *deletionBench {
	t.Helper()
	return newDeletionBenchAt(t, 180, 40, devAndCI()...)
}

func newDeletionBenchAt(t *testing.T, width, height int, clusters ...cluster.Cluster) *deletionBench {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	bench := newClusterBench(t)
	bench.fake.SetClusters(clusters...)
	b := &deletionBench{a: trueColorRouter(t, &fakeView{}, width, height), fake: bench.fake, hold: make(chan struct{})}
	b.fake.HoldDelete = b.hold
	b.p = newProgram(t, b.a)
	t.Cleanup(b.let)
	return b
}

// let releases every held deletion, now and from here on.
func (b *deletionBench) let() { b.release.Do(func() { close(b.hold) }) }

func (b *deletionBench) t() *testing.T { return b.p.t }

// open puts :clusters on screen with the cursor on name.
func (b *deletionBench) open(name string) {
	b.t().Helper()
	b.p.command("clusters")
	for range 6 {
		if strings.Contains(footerOfClusters(b.t(), b.a), theme.TruncateWidth(name, 40)+" — ") {
			return
		}
		b.p.key("down")
	}
	b.t().Fatalf("the cursor never reached %s:\n%s", name, clustersFrame(b.a))
}

// ask presses D and requires the confirmation of name on screen.
func (b *deletionBench) ask(name string) {
	b.t().Helper()
	b.p.key("D")
	if !strings.Contains(joinedFrame(clustersFrame(b.a)), "Delete cluster '"+name+"'?") {
		b.t().Fatalf("D did not open the confirmation of %s:\n%s", name, clustersFrame(b.a))
	}
}

// typeName types the name, one key at a time, each key delivered to the router in order, and lets the traffic
// settle once at the end: a letter typed in the confirmation starts nothing but the cursor blink, which
// settle drops, so a settle per letter only waited its quiet time (120 ms) once per letter.
func (b *deletionBench) typeName(name string) {
	b.t().Helper()
	for _, r := range name {
		b.p.run(feedKey(b.t(), b.a, testutil.Key(string(r))))
	}
	b.p.settle()
}

// confirm types the name again and answers with enter twice.
func (b *deletionBench) confirm(name string) {
	b.t().Helper()
	b.typeName(name)
	b.p.keys("enter", "enter")
}

func (b *deletionBench) deletes() []jobs.Run {
	var out []jobs.Run
	for _, r := range b.a.jobs.Snapshot() {
		if r.Kind == jobs.KindDelete {
			out = append(out, r)
		}
	}
	return out
}

func deleteState(t *testing.T, runs []jobs.Run, target string) jobs.ItemState {
	t.Helper()
	for _, r := range runs {
		for _, it := range r.Items {
			if it.Target == target {
				return it.State
			}
		}
	}
	t.Fatalf("no deletion of %s in the registry: %+v", target, runs)
	return ""
}

// joinedFrame reads a frame as sentences: borders and padding gone, lines joined by one space.
func joinedFrame(frame string) string {
	var parts []string
	for line := range strings.SplitSeq(ansi.Strip(frame), "\n") {
		line = strings.NewReplacer("│", "", "┌", "", "┐", "", "└", "", "┘", "", "─", "").Replace(line)
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " ")
}

// ── The gesture, end to end ──────────────────────────────────────────────────

// Criteria 2, 3 and 4 through the router: the name is typed again, the deletion waits for the lane, the
// backend gets ONE Delete on that name and its dedicated kubeconfig, the bilan is said, the list is read
// again and the other cluster is untouched.
func TestDeletingAClusterFromTheView(t *testing.T) {
	b := newDeletionBench(t)
	b.let() // nothing is held in this one
	b.open("dev")
	b.ask("dev")
	listsBefore := b.fake.ListCalls()

	b.confirm("dev")

	if got := b.fake.DeleteCalls(); got != 1 {
		t.Fatalf("Delete was called %d times, want exactly 1", got)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	calls := b.fake.Calls()
	want := clustertest.Call{Op: cluster.OpDelete, Name: "dev", Kubeconfig: filepath.Join(home, ".kube", "devdesk-dev.yaml")}
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("calls = %+v, want exactly %+v: one cluster, its own kubeconfig, never ~/.kube/config", calls, want)
	}
	if got := deleteState(t, b.deletes(), "cluster:dev"); got != jobs.ItemDone {
		t.Errorf("the deletion is %q in the registry, want done", got)
	}
	if got := b.fake.ListCalls(); got <= listsBefore {
		t.Errorf("the list was read %d times since the deletion, want a read after the bilan", got-listsBefore)
	}
	frame := clustersFrame(b.a)
	if strings.Contains(frame, "Delete cluster") {
		t.Errorf("the confirmation is still on screen:\n%s", frame)
	}
	if line := lineWith(frame, "dev"); strings.Contains(line, "running") {
		t.Errorf("a row of dev is still listed: %q", line)
	}
	if line := lineWith(frame, "ci"); !strings.Contains(line, "stopped") {
		t.Errorf("the row of ci is %q, want it untouched", line)
	}
	if got := footerOfClusters(t, b.a); !strings.Contains(got, "Deleted cluster 'dev'") {
		t.Errorf("footer = %q, want the bilan of the deletion", got)
	}
}

// U15, modified: the confirmation posts no timed message; once the router has admitted the run, the footer
// already says what is being deleted, derived.
func TestTheFooterSaysTheDeletionOnceTheRunIsAdmitted(t *testing.T) {
	b := newDeletionBench(t)
	b.open("dev")
	b.ask("dev")

	b.confirm("dev") // held in the backend: the deletion is running

	got := footerOfClusters(t, b.a)
	if i := strings.Index(got, "Deleting cluster"); i > 0 { // the activity dot comes first
		got = got[i:]
	}
	if !strings.HasPrefix(got, "Deleting cluster 'dev' — ") || !strings.HasSuffix(got, ", see :jobs") || !strings.Contains(got, "runs in the background") {
		t.Errorf("footer = %q, want the deletion line with the duration and the hint to :jobs", got)
	}
	if strings.Contains(got, "Deleted") {
		t.Errorf("footer = %q: the confirmation posted a message of its own", got)
	}
	if got := deleteState(t, b.deletes(), "cluster:dev"); got != jobs.ItemRunning {
		t.Errorf("the deletion is %q, want running", got)
	}
	if b.fake.DeleteCalls() != 1 {
		t.Errorf("Delete was called %d times, want 1", b.fake.DeleteCalls())
	}
}

// Criterion 8's other half and the lane: a second deletion waits behind the first, in order, and says so.
func TestTwoDeletionsQueueInTheLane(t *testing.T) {
	b := newDeletionBench(t)
	b.open("dev")
	b.ask("dev")
	b.confirm("dev")
	b.p.key("up") // ci, the other row
	b.ask("ci")
	b.confirm("ci")

	runs := b.deletes()
	if len(runs) != 2 {
		t.Fatalf("%d deletions in the registry, want 2", len(runs))
	}
	if first, second := deleteState(t, runs, "cluster:dev"), deleteState(t, runs, "cluster:ci"); first != jobs.ItemRunning || second != jobs.ItemQueued {
		t.Errorf("dev is %q and ci is %q, want running then queued: one cluster operation at a time", first, second)
	}
	if got := b.fake.DeleteCalls(); got != 1 {
		t.Errorf("Delete was called %d times while the first is held, want 1", got)
	}
	got := footerOfClusters(t, b.a)
	if !strings.Contains(got, "Deleting cluster 'dev' — ") || !strings.Contains(got, "1 more waiting") {
		t.Errorf("footer = %q, want the line of dev and one more waiting", got)
	}

	b.let()
	b.p.settle()
	b.p.settle()

	runs = b.deletes()
	if deleteState(t, runs, "cluster:dev") != jobs.ItemDone || deleteState(t, runs, "cluster:ci") != jobs.ItemDone {
		t.Errorf("registry = %+v, want both done", runs)
	}
	var order []string
	for _, c := range b.fake.Calls() {
		order = append(order, c.Name)
	}
	if strings.Join(order, ",") != "dev,ci" {
		t.Errorf("deletions reached the backend in the order %v, want dev then ci", order)
	}
}

// The answer of the confirmation is not carried to another view: a Yes that arrives where the modal is not
// deletes nothing.
func TestAYesThatReachesAnotherViewDeletesNothing(t *testing.T) {
	b := newDeletionBench(t)
	b.open("dev")
	b.ask("dev")
	b.typeName("dev")

	b.p.command("jobs") // the palette works from a focused field
	_, cmd := b.a.Update(components.TypedConfirmModalYesMsg{Typed: "dev"})
	b.p.run(cmd)
	b.p.settle()

	if got := b.fake.DeleteCalls(); got != 0 {
		t.Errorf("Delete was called %d times by a Yes that arrived on another view", got)
	}
	if runs := b.deletes(); len(runs) != 0 {
		t.Errorf("a deletion was registered: %+v", runs)
	}
}

// Every letter is text while the confirmation is open, the router's own keys included.
func TestTheRouterLeavesTheKeyboardToTheConfirmation(t *testing.T) {
	b := newDeletionBench(t)
	b.open("dev")
	b.ask("dev")

	b.p.keys("q", "?", "D", "N", "Y")

	frame := clustersFrame(b.a)
	// The field is as wide as the name plus one, so it shows the end of what was typed; the line above the
	// buttons is what proves the five letters were taken as text: they match nothing.
	if !strings.Contains(joinedFrame(frame), "The cluster name does not match") {
		t.Errorf("the letters did not reach the field:\n%s", frame)
	}
	if !strings.Contains(joinedFrame(frame), "Delete cluster 'dev'?") {
		t.Errorf("a letter closed the confirmation:\n%s", frame)
	}
	if b.a.currentView != command.ViewClusters {
		t.Errorf("current view = %s: a letter left the view", b.a.currentView)
	}
}

// ── The frame (Rule 115, DEVDESK-976) ────────────────────────────────────────

// B3-27: the whole screen is painted, with the confirmation open, at the sizes of the terminals, also when a
// search was active before D (the footer goes back to two lines).
func TestTheDeleteModalPaintsItsWholeFrame(t *testing.T) {
	useDefaultTheme(t)
	bg := theme.Hex(theme.ColorBackground)
	// Each case costs about a second of settling, so a search before D (the footer goes back to two lines) is
	// tried at 80x24, where the height is tightest, and at 200x50, where the footer sits far from the modal.
	for _, tc := range []struct {
		size     [2]int
		searched []bool
	}{{[2]int{80, 24}, []bool{false, true}}, {[2]int{120, 40}, []bool{false}}, {[2]int{200, 50}, []bool{true}}} {
		width, height := tc.size[0], tc.size[1]
		for _, searched := range tc.searched {
			t.Run(fmt.Sprintf("%dx%d searched=%v", width, height, searched), func(t *testing.T) {
				b := newDeletionBenchAt(t, width, height, devAndCI()...)
				b.let()
				b.open("dev")
				if searched {
					b.p.key("/")
					b.typeName("dev")
					b.p.key("enter")
				}
				b.ask("dev")
				assertFilled(t, b.a.Render(), width, height, bg)

				b.typeName("dev")
				assertFilled(t, b.a.Render(), width, height, bg)
				b.p.key("enter") // the action is focused
				assertFilled(t, b.a.Render(), width, height, bg)
			})
		}
	}
}

// B3-14 through the router: at 80x24 the frame holds the whole question, buttons included, for a cluster of
// DevDesk and for one that is not, with a name of 49 characters.
func TestTheDeleteModalShowsItsButtonsAt80x24(t *testing.T) {
	useDefaultTheme(t)
	name := strings.Repeat("a", cluster.MaxNameLength)
	for _, tc := range []struct {
		origin string
		kube   bool
	}{{"DevDesk", true}, {"other", false}} {
		t.Run(tc.origin, func(t *testing.T) {
			b := newDeletionBenchAt(t, 80, 24, namedCluster(name, 3))
			b.let()
			if tc.kube {
				home, err := os.UserHomeDir()
				if err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(home, ".kube")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "devdesk-"+name+".yaml"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			b.open(name)
			b.ask(name)

			frame := clustersFrame(b.a)
			text := joinedFrame(frame)
			for _, want := range []string{"Delete cluster '" + name + "'?", "Cluster name", "Type the cluster name exactly to enable Delete"} {
				if !strings.Contains(text, want) {
					t.Errorf("the frame does not say %q:\n%s", want, frame)
				}
			}
			buttons := false
			for _, line := range strings.Split(frame, "\n") {
				if strings.Contains(line, "Delete") && strings.Contains(line, "Cancel") && !strings.Contains(line, "esc") {
					buttons = true // the header says "esc Cancel" too, and has no Delete button
				}
			}
			if !buttons {
				t.Errorf("no line holds both buttons:\n%s", frame)
			}
			if strings.Contains(text, "lines hidden") {
				t.Errorf("something was hidden at 80x24:\n%s", frame)
			}
		})
	}
}
