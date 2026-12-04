package clusters

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888), Rule 130: `K` has ONE availability, read by the header to grey the key and by the handler
// to refuse. It is greyed only when nothing at all could be offered or done: inside a cluster, with no row, for a
// name the rule refuses, while the prerequisites or the engine block, before the router answered, for a backend
// that cannot stop, and while another operation holds the name. A cluster that cannot be stopped (several
// nodes, a paused node) does NOT grey it: the choice opens with `Delete cluster` and says why.

// gestureOn is a model on dev (one node, running) and prod (one node, running), with the registry broadcast
// of reg (nil: none).
func gestureOn(t *testing.T, reg *registryAt) (Model, *clustertest.Stopping) {
	t.Helper()
	m, fake := gestureBase(t, 1, soloRow("dev", true), soloRow("prod", true))
	m = selectName(t, m, "dev")
	if reg != nil {
		m = feed(t, m, reg.changed(ctxName))
	}
	return m, fake
}

type kCase struct {
	name   string
	build  func(t *testing.T) (Model, *clustertest.Stopping)
	reason string // "" when K opens the choice
}

func kCases() []kCase {
	engineSentence := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()
	return []kCase{
		// ── what greys it, in the order of the table of reasons ──
		{"inside a cluster", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			return opened(t, m, "dev"), fake
		}, reasonGoBack},
		{"no row", func(t *testing.T) (Model, *clustertest.Stopping) { return gestureBase(t, 1) }, reasonNoCluster},
		{"a name that does not pass the rule", func(t *testing.T) (Model, *clustertest.Stopping) {
			return gestureBase(t, 1, rowOf(clusterOf("Bad Name", 1, 0), cluster.OriginOther))
		}, reasonKUnsafeName},
		{"the prerequisites block", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			p := prereqOn(cluster.PlatformDarwin)
			m.prereq = &p
			return m, fake
		}, cluster.ReasonPlatform},
		{"the engine cannot be asked", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m, fake
		}, engineSentence},
		{"the router has not answered with a backend", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			m.backend = nil
			return m, fake
		}, reasonDetecting},
		{"the router has not answered at all", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			m.prereq = nil
			return m, fake
		}, reasonDetecting},
		{"the backend cannot stop", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, _ := deleteBase(t, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
			return selectName(t, m, "dev"), nil
		}, cluster.ReasonStopNotOffered},
		{"its creation is running", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			reg.start(reg.provision(ctxName, "dev"), "dev")
			return gestureOn(t, reg)
		}, reasonBeingCreated},
		{"its creation is queued", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			reg.provision(ctxName, "dev")
			return gestureOn(t, reg)
		}, reasonBeingCreated},
		{"its deletion is queued", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			reg.deletion(ctxName, "dev")
			return gestureOn(t, reg)
		}, reasonBeingDeleted},
		{"its stop is running in another context: the cluster lives on the engine", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			id := reg.power("elsewhere", jobs.KindStop, "dev")
			reg.startPowered(id, "dev")
			return gestureOn(t, reg)
		}, reasonBeingStopped},
		{"its start is queued", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			reg.power(ctxName, jobs.KindStart, "dev")
			return gestureOn(t, reg)
		}, reasonBeingStarted},
		{"this view just started its stop", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			m, _ = startPowerOf(t, m, confirmedPowerFor(t, fake, "dev", cluster.OpStop))
			return m, fake
		}, reasonBeingStopped},
		{"this view just started its start", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			m, _ = startPowerOf(t, m, confirmedPowerFor(t, fake, "dev", cluster.OpStart))
			return m, fake
		}, reasonBeingStarted},

		// ── what does NOT grey it ──
		{"a running cluster of one node", func(t *testing.T) (Model, *clustertest.Stopping) { return gestureOn(t, nil) }, ""},
		{"a stopped cluster of one node", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureBase(t, 1, soloRow("dev", false))
			return selectName(t, m, "dev"), fake
		}, ""},
		{"a cluster of several nodes: only Delete is offered, and it says why", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureBase(t, 1, rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk))
			return selectName(t, m, "dev"), fake
		}, ""},
		{"a cluster with a paused node", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureBase(t, 1, pausedRow("dev", 0, 0))
			return selectName(t, m, "dev"), fake
		}, ""},
		{"a partial cluster", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureBase(t, 1, rowOf(clusterOf("dev", 1, 2), cluster.OriginDevDesk))
			return selectName(t, m, "dev"), fake
		}, ""},
		{"a cluster that is not DevDesk's", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureBase(t, 1, withOrigin(soloRow("dev", true), cluster.OriginOther))
			return selectName(t, m, "dev"), fake
		}, ""},
		{"an origin that could not be read: not knowing is not a no", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureBase(t, 1, withOrigin(soloRow("dev", true), cluster.OriginUnknown))
			return selectName(t, m, "dev"), fake
		}, ""},
		{"another cluster is being created", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			reg.start(reg.provision(ctxName, "prod"), "prod")
			return gestureOn(t, reg)
		}, ""},
		{"another cluster is being stopped: the lane makes this one wait", func(t *testing.T) (Model, *clustertest.Stopping) {
			reg := newRegistryAt(startAt)
			reg.startPowered(reg.power(ctxName, jobs.KindStop, "prod"), "prod")
			return gestureOn(t, reg)
		}, ""},
		{"a read of the list is in flight", func(t *testing.T) (Model, *clustertest.Stopping) {
			m, fake := gestureOn(t, nil)
			if cmd := m.startList(); cmd == nil || !m.listing {
				t.Fatal("setup: no read started")
			}
			return m, fake
		}, ""},
	}
}

// One computation, two readers: the header greys the key with the reason the handler says, and a greyed K opens
// nothing and starts nothing.
func TestKIsGreyedWithTheRightReason(t *testing.T) {
	for _, tc := range kCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := tc.build(t)
			k, ok := shortcutByKey(m, keymap.Kill)
			if !ok {
				t.Fatalf("K is not advertised: a key is greyed, never dropped (keys %v)", testutil.ShortcutKeys(m.GetShortcuts()))
			}
			if k.Description != "Stop or start" {
				t.Errorf("K says %q, want %q", k.Description, "Stop or start")
			}
			if greyed := k.Disabled; greyed != (tc.reason != "") {
				t.Fatalf("K greyed = %v, want %v for the reason %q", greyed, tc.reason != "", tc.reason)
			}
			next, cmd := press(t, m, keymap.Kill)
			if tc.reason == "" {
				if !next.InEditMode() || next.deleteModal != nil {
					t.Errorf("K, lit, opened no choice (footer %q)", next.footer.Text())
				}
				return
			}
			if next.InEditMode() {
				t.Error("a greyed K opened a modal")
			}
			if got := next.footer.Text(); got != tc.reason {
				t.Errorf("the footer says %q, want exactly %q", got, tc.reason)
			}
			if next.footer.Level() != components.LevelWarning {
				t.Errorf("level = %v, want Warn: nothing failed, the key cannot act", next.footer.Level())
			}
			if _, registered := registrationIn(quickMsgs(cmd)); registered {
				t.Error("a greyed K registered a run")
			}
			if fake != nil {
				nothingRan(t, fake, "a greyed K")
			}
		})
	}
}

// K sits between D and Y in the header, the same list in every state.
func TestKIsAdvertisedAfterDeleteInEveryState(t *testing.T) {
	for _, tc := range kCases() {
		m, _ := tc.build(t)
		keys := testutil.ShortcutKeys(m.GetShortcuts())
		if i, j := slices.Index(keys, "D"), slices.Index(keys, keymap.Kill); j != i+1 {
			t.Errorf("%s: keys %v, want K right after D", tc.name, keys)
		}
		if i, j := slices.Index(keys, keymap.Kill), slices.Index(keys, "Y"); j != i+1 {
			t.Errorf("%s: keys %v, want Y right after K", tc.name, keys)
		}
	}
}

// A backend that stops but cannot delete offers the stop alone: Delete cluster is there wherever D is lit.
func TestDeleteClusterIsOfferedOnlyWhereDIsLit(t *testing.T) {
	m, fake := gestureBase(t, 1, soloRow("dev", true))
	caps := gestureCaps(1)
	caps.Operations = slices.DeleteFunc(slices.Clone(caps.Operations), func(op cluster.Operation) bool { return op == cluster.OpDelete })
	fake.Caps = caps
	p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: caps, Detected: true, Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
	m, _ = step(t, m, answerOf(fake, p))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{soloRow("dev", true)}})
	if d, _ := shortcutByKey(m, "D"); !d.Disabled {
		t.Fatal("setup: D is lit for a backend that declares no deletion")
	}
	m = kOpens(t, m, "dev")
	if got := actionsOf(t, m); !slices.Equal(got, []string{btnStop}) {
		t.Errorf("the buttons are %q, want only %q: D is greyed, so is Delete cluster", got, btnStop)
	}
}

// The reasons of K are the ones the screen says: none is empty and none is longer than the footer's 78 cells.
func TestTheReasonsOfKFitTheFooter(t *testing.T) {
	for _, tc := range kCases() {
		if tc.reason == "" {
			continue
		}
		if w := lineWidth(tc.reason); w > 78 {
			t.Errorf("%s: the reason is %d cells wide, the footer has 78", tc.name, w)
		}
		if strings.TrimSpace(tc.reason) == "" {
			t.Errorf("%s: the reason is empty", tc.name)
		}
	}
}

// D is greyed with the same words while a stop or a start of its cluster is under way (machinery), and the two
// keys never contradict each other: where K says the cluster is being stopped, D does too.
func TestKAndDAgreeOnABusyName(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.startPowered(reg.power(ctxName, jobs.KindStart, "dev"), "dev")
	m, _ := gestureOn(t, reg)
	k, _ := shortcutByKey(m, keymap.Kill)
	d, _ := shortcutByKey(m, "D")
	if !k.Disabled || !d.Disabled {
		t.Fatalf("while dev starts K greyed = %v, D greyed = %v, want both", k.Disabled, d.Disabled)
	}
	kn, _ := press(t, m, keymap.Kill)
	dn, _ := press(t, m, "D")
	if kn.footer.Text() != dn.footer.Text() {
		t.Errorf("K says %q and D says %q about the same cluster", kn.footer.Text(), dn.footer.Text())
	}
}
