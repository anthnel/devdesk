package clusters

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64a2 (DEVDESK-988), step C3 (plan D19, the minimal part of B2): a cluster that comes back after a stop
// that cleaned up. The compensation said it removed everything, and the delayed read of 30 s (the one the
// outcome armed) lists the name again: a node appeared after the delete. The view says so, once, derived like
// the other states (no timer), with the cursor on the row. Only THAT read looks: the immediate one, a ctrl+r,
// a delayed read after a failed creation and a view that was rebuilt do not.

// compensated is a view that saw the stop of dev end clean: the immediate read found no dev.
func compensated(t *testing.T) scene {
	t.Helper()
	return cancelledCreation(t, true, nil, nil, true)
}

// afterDelay is the delayed read of the scene's outcome, run with the fake listing `list` beside aa and bb.
//
// The 30 seconds have gone by, so the timed bilan of the stop (3 s) has expired.
func afterDelay(t *testing.T, m Model, s scene, list ...cluster.Cluster) (Model, []tea.Msg) {
	t.Helper()
	m = clearMessage(t, m)
	s.fake.SetClusters(append([]cluster.Cluster{clusterOf("aa", 1, 0), clusterOf("bb", 1, 0)}, list...)...)
	return received(t, m, delayedRead(t, s.msgs))
}

func saysCameBack(m Model) bool {
	return strings.Contains(m.status().Text, "came back after the cancellation")
}

func TestAClusterThatCameBackAfterTheCancellationIsSaid(t *testing.T) {
	s := compensated(t)
	if saysCameBack(s.m) {
		t.Fatalf("setup: status() = %q before the delayed read", s.m.status().Text)
	}

	m, _ := afterDelay(t, s.m, s, devPartial())

	st := m.status()
	if st.Text != wantCameBack {
		t.Fatalf("status() = %q, want %q", st.Text, wantCameBack)
	}
	if st.Level != components.LevelWarning || st.Activity {
		t.Errorf("status() = %+v, want a Warn with no activity dot: nothing failed, the user must act", st)
	}
	if got := footerLine(m); got != wantCameBack {
		t.Errorf("the footer says %q, want %q", got, wantCameBack)
	}
	if m.footer.IsSet() || m.WantsBlink() {
		t.Errorf("the line is derived: footer %q, WantsBlink %v", m.footer.Text(), m.WantsBlink())
	}
	if row, ok := m.table.Selected(); !ok || row.Cluster.Name != "dev" {
		t.Errorf("the cursor is on %q, want the row that came back", row.Cluster.Name)
	}
	// It tells the user to press D: D must be lit on that row.
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) {
		t.Error("the sentence says press D and the header greys D")
	}
}

// It persists with no key and no timer, like the other derived states.
func TestTheReturnIsNotTimed(t *testing.T) {
	s := compensated(t)
	m, msgs := afterDelay(t, s.m, s, devPartial())
	for _, msg := range msgs {
		if _, ok := msg.(components.ClearFooterMsg); ok {
			t.Error("the delayed read armed a footer timer")
		}
	}
	m = clearMessage(t, m)
	m = feed(t, m, testutil.Resize(100, 30))
	if got := m.status().Text; got != wantCameBack {
		t.Errorf("after an expiry and a resize status() = %q, want the sentence still said", got)
	}
}

func TestAReturnWhenDIsGreyedSaysToWait(t *testing.T) {
	for _, tc := range []struct {
		name string
		grey func(t *testing.T, s scene) Model
	}{
		{"a deletion of it is queued", func(t *testing.T, s scene) Model {
			s.reg.deletion("elsewhere", "dev")
			return feed(t, s.m, s.reg.changed(ctxName))
		}},
		{"this view is deleting it", func(t *testing.T, s scene) Model {
			m := s.m
			m.deleting = map[string]bool{"dev": true}
			return m
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := compensated(t)
			m, _ := afterDelay(t, tc.grey(t, s), s, devPartial())
			if m.deleteAvailabilityFor(mustExisting("dev")).Enabled() {
				t.Fatal("setup: D is available for dev")
			}
			if got := m.status().Text; got != wantCameBackGrey {
				t.Errorf("status() = %q, want %q", got, wantCameBackGrey)
			}
		})
	}
}

// A kubeconfig that is not safe is said as it is everywhere else.
func TestAReturnWithAnUnsafeKubeconfigSaysWhy(t *testing.T) {
	useReadDedicated(t, func(string) (map[string]cluster.DedicatedFile, error) {
		return map[string]cluster.DedicatedFile{"dev": cluster.DedicatedOther}, nil
	})
	s := compensated(t)
	m, _ := afterDelay(t, s.m, s, devPartial())
	if got, want := m.status().Text, cluster.KubeconfigUnsafeMessage(mustParse("dev")); got != want {
		t.Errorf("status() = %q, want %q", got, want)
	}
}

// ── Nothing came back ────────────────────────────────────────────────────────

func TestNoReturnSaysNothing(t *testing.T) {
	s := compensated(t)
	m, _ := afterDelay(t, s.m, s) // the delayed read lists no dev

	if saysCameBack(m) || m.footer.IsSet() {
		t.Errorf("status() = %q, footer %q: nothing came back, nothing to say", m.status().Text, m.footer.Text())
	}
	if len(namesOf(m)) != 2 {
		t.Errorf("rows = %q, want aa and bb", namesOf(m))
	}
}

// The memory ends with the delayed read: a later listing of the name is somebody else's cluster.
func TestTheMemoryOfACompensationEndsWithTheDelayedRead(t *testing.T) {
	s := compensated(t)
	m, _ := afterDelay(t, s.m, s) // the delayed read lists no dev: the name is forgotten

	s.fake.SetClusters(clusterOf("aa", 1, 0), clusterOf("bb", 1, 0), devPartial())
	m = listedBy(t, m, s.fake, prereqOK()) // a ctrl+r later: dev is there
	if saysCameBack(m) {
		t.Errorf("status() = %q: a read after the delayed one said a return", m.status().Text)
	}

	// Even another delayed read of that name (a second armed timer) says nothing: it was forgotten.
	m, _ = received(t, m, delayedRead(t, s.msgs))
	if saysCameBack(m) {
		t.Errorf("status() = %q: a second delayed read said a return", m.status().Text)
	}
}

// Only the read the outcome armed for 30 seconds later looks for a return.
func TestOnlyTheDelayedReadLooksForAReturn(t *testing.T) {
	t.Run("the immediate read and a ctrl+r say nothing, the delayed read does", func(t *testing.T) {
		// dev is in the list from the first read on: the tool was slow to disappear.
		s := cancelledCreation(t, true, nil, []cluster.Cluster{devPartial()}, true)
		if saysCameBack(s.m) {
			t.Fatalf("the immediate read said %q", s.m.status().Text)
		}
		m := listedBy(t, s.m, s.fake, prereqOK())
		if saysCameBack(m) {
			t.Fatalf("a read of the user said %q", m.status().Text)
		}
		m, _ = afterDelay(t, m, s, devPartial())
		if got := m.status().Text; got != wantCameBack {
			t.Errorf("the delayed read says %q, want %q", got, wantCameBack)
		}
	})
	t.Run("a view that was rebuilt in between has no memory", func(t *testing.T) {
		s := compensated(t)
		fresh := fed(t, loadedOn(t, s.fake)) // what a context switch builds
		m, _ := afterDelay(t, fresh, s, devPartial())
		if saysCameBack(m) {
			t.Errorf("a view that never saw the compensation said %q", m.status().Text)
		}
	})
	t.Run("the delayed read of a failed creation is not a return", func(t *testing.T) {
		dev := mustParse("dev")
		fake := fakeBackend()
		m := fed(t, loadedOn(t, fake))
		timeout := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", context.DeadlineExceeded)
		m, msgs := received(t, m, ClusterCreatedMsg{Name: dev, Context: ctxName, Err: timeout, Started: true})
		m = clearMessage(t, m)
		fake.SetClusters(devPartial())
		m, _ = received(t, m, delayedRead(t, msgs))
		if saysCameBack(m) {
			t.Errorf("status() = %q: a creation that timed out left that cluster, it did not come back", m.status().Text)
		}
	})
	t.Run("a compensation that failed already says what is left", func(t *testing.T) {
		s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
		m, _ := press(t, s.m, "down") // the user read the leftover sentence
		m, _ = afterDelay(t, m, s, devPartial())
		if saysCameBack(m) {
			t.Errorf("status() = %q: the leftover is already said, nothing came back", m.status().Text)
		}
	})
}

// ── Read once ────────────────────────────────────────────────────────────────

func TestTheReturnIsReadOnce(t *testing.T) {
	t.Run("a key reads it and a later read does not say it again", func(t *testing.T) {
		s := compensated(t)
		m, _ := afterDelay(t, s.m, s, devPartial())
		if !saysCameBack(m) {
			t.Fatalf("setup: status() = %q", m.status().Text)
		}
		m, _ = press(t, m, "up")
		if saysCameBack(m) {
			t.Error("after a key the sentence is still said")
		}
		m = listedBy(t, m, s.fake, prereqOK())
		if saysCameBack(m) {
			t.Error("a later read said it again")
		}
	})
	t.Run("it goes with the row", func(t *testing.T) {
		s := compensated(t)
		m, _ := afterDelay(t, s.m, s, devPartial())
		s.fake.SetClusters(clusterOf("aa", 1, 0), clusterOf("bb", 1, 0))
		m = listedBy(t, m, s.fake, prereqOK())
		if saysCameBack(m) {
			t.Errorf("status() = %q: the row is gone, so is the sentence", m.status().Text)
		}
	})
	t.Run("a deletion that worked ends it", func(t *testing.T) {
		s := compensated(t)
		m, _ := afterDelay(t, s.m, s, devPartial())
		s.fake.SetClusters(clusterOf("aa", 1, 0), clusterOf("bb", 1, 0))
		m, _ = received(t, m, ClusterDeletedMsg{Name: mustParse("dev"), Context: ctxName})
		m = feed(t, m, s.reg.changed(ctxName))
		if saysCameBack(m) {
			t.Errorf("status() = %q after the cluster was deleted", m.status().Text)
		}
	})
}
