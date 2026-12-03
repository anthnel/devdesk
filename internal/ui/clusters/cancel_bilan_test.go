package clusters

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-64a2 (DEVDESK-988), step C2 (plan D10, D18, D20): what `:clusters` says when a creation that was asked to
// stop is over. A creation that started and was stopped with nothing left says one Info bilan; a failed
// compensation says nothing timed (the sentence of what is left is derived, see cancel_leftover_test.go); a
// creation that won the race against the key says so instead of "is ready".

// ── The bilan of a stop that left nothing (D18) ──────────────────────────────

func TestACancelOfARunningCreationEndsWithABilan(t *testing.T) {
	dev := mustParse("dev")
	for _, tc := range []struct {
		name string
		msg  ClusterCreatedMsg
		want string // "" = nothing said
	}{
		{"E3: stopped before the tool began", ClusterCreatedMsg{Name: dev, Context: ctxName, Err: context.Canceled, Started: true}, wantCancelledBilan},
		{"E4: the tool was killed and what it made deleted", ClusterCreatedMsg{Name: dev, Context: ctxName, Err: interrupted("dev"), Started: true, Undone: true}, wantCancelledBilan},
		{"E6: a complete creation that was deleted", ClusterCreatedMsg{Name: dev, Context: ctxName, Err: context.Canceled, Started: true, Undone: true}, wantCancelledBilan},
		{"E1: it never ran, nothing to say", ClusterCreatedMsg{Name: dev, Context: ctxName, Err: context.Canceled}, ""},
		{"a view of another context says nothing", ClusterCreatedMsg{Name: dev, Context: "elsewhere", Err: interrupted("dev"), Started: true, Undone: true}, ""},
		{"the clean-up failed: what is left is not a bilan", ClusterCreatedMsg{Name: dev, Context: ctxName, Err: interrupted("dev"), Started: true, Undone: true, UndoErr: failedUndo()}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useRelistAfter(t, time.Millisecond)
			m := fed(t, loadedOn(t, fakeBackend()))

			m, _ = received(t, m, tc.msg)

			if tc.want == "" {
				if m.footer.IsSet() {
					t.Errorf("the footer says %q (level %v), want nothing", m.footer.Text(), m.footer.Level())
				}
				return
			}
			if got := m.footer.Text(); got != tc.want {
				t.Errorf("footer = %q, want %q", got, tc.want)
			}
			if m.footer.Level() != components.LevelInfo {
				t.Errorf("level = %v, want Info: a cancellation that left nothing is a neutral fact", m.footer.Level())
			}
		})
	}
}

// E1: a queued creation that was stopped says nothing here, and reads nothing.
func TestAQueuedCancelSaysNothingInClusters(t *testing.T) {
	fake := fakeBackend()
	m := fed(t, loadedOn(t, fake))
	reg := newRegistryAt(startAt)
	id := reg.provision(ctxName, "dev")
	reg.Cancel(id)
	m = feed(t, m, reg.changed(ctxName))
	before := fake.ListCalls()

	m, msgs := received(t, m, ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Err: context.Canceled})

	if m.footer.IsSet() || strings.Contains(m.status().Text, "ancel") {
		t.Errorf("the view says %q / %q about a creation that never ran", m.footer.Text(), m.status().Text)
	}
	if hasMsg[ClustersListedMsg](msgs) || hasMsg[clustersRelistMsg](msgs) || fake.ListCalls() != before {
		t.Error("the view read the list for a creation that never ran")
	}
}

// ── A creation that won the race against the key (E7, D20) ───────────────────

func TestACreationThatWonTheRaceSaysItWasCreatedBeforeTheCancellation(t *testing.T) {
	succeeded := ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Started: true}
	for _, tc := range []struct {
		name         string
		registryLate bool // the registry copy already holds the outcome when the message comes
	}{
		{"the message comes before the registry broadcast", false},
		{"the message comes after the registry broadcast", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aa, bb := clusterOf("aa", 1, 0), clusterOf("bb", 1, 0)
			fake := fakeBackend(aa, bb, clusterOf("dev", 1, 0))
			m := fed(t, loadedOn(t, fake, rowOf(aa, cluster.OriginDevDesk), rowOf(bb, cluster.OriginDevDesk)))
			reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second) // `K` landed first, the item still ran
			if tc.registryLate {
				if !reg.Apply(succeeded.Transition()) {
					t.Fatal("setup: the registry did not take the success")
				}
			}
			m = feed(t, m, reg.changed(ctxName))

			m, _ = received(t, m, succeeded)

			if got := m.footer.Text(); got != wantWonTheRace {
				t.Errorf("footer = %q, want %q", got, wantWonTheRace)
			}
			if m.footer.Level() != components.LevelInfo {
				t.Errorf("level = %v, want Info", m.footer.Level())
			}
			if strings.Contains(m.footer.Text(), "is ready") {
				t.Errorf("footer = %q: the user asked to stop it, it is not the success they will see", m.footer.Text())
			}
			if row, ok := m.table.Selected(); !ok || row.Cluster.Name != "dev" {
				t.Errorf("the cursor is on %+v, want the cluster that was created", row.Cluster.Name)
			}
		})
	}
}

// The ordinary success is unchanged, even when an OLDER creation of the same name was stopped: only the run of
// this creation counts.
func TestAnOlderCancelledRunOfTheSameNameDoesNotMakeANewSuccessACancelledOne(t *testing.T) {
	succeeded := ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Started: true}
	for _, applied := range []bool{false, true} {
		name := "before the outcome reached the registry"
		if applied {
			name = "after the outcome reached the registry"
		}
		t.Run(name, func(t *testing.T) {
			fake := fakeBackend(clusterOf("dev", 1, 0))
			m := fed(t, loadedOn(t, fake))

			reg, first := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
			old := ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Err: interrupted("dev"), Started: true, Undone: true}
			if !reg.Apply(old.Transition()) {
				t.Fatal("setup: the first creation did not end")
			}
			second := reg.provision(ctxName, "dev")
			reg.start(second, "dev")
			if first == second {
				t.Fatal("setup: the two creations share a run")
			}
			if applied && !reg.Apply(succeeded.Transition()) {
				t.Fatal("setup: the registry did not take the success of the second creation")
			}
			m = feed(t, m, reg.changed(ctxName))

			m, _ = received(t, m, succeeded)

			if got := m.footer.Text(); got != wantReady {
				t.Errorf("footer = %q, want the ordinary %q", got, wantReady)
			}
		})
	}
}

// A creation nobody asked to stop keeps the sentence it always had.
func TestAnOrdinarySuccessIsStillReady(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	m := fed(t, loadedOn(t, fakeBackend(clusterOf("dev", 1, 0))))
	m = feed(t, m, reg.changed(ctxName))
	m, _ = received(t, m, ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Started: true})
	if got := m.footer.Text(); got != wantReady {
		t.Errorf("footer = %q, want %q", got, wantReady)
	}
}

// The compensation that failed leaves the Error to the derived line: no timed message of any level, and the
// cursor goes to the row once the list comes back (D17).
func TestAFailedCompensationPostsNothingTimed(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
	if s.m.footer.IsSet() {
		t.Errorf("the footer holds %q at %v: what is left is said by a derived line, never a timed message", s.m.footer.Text(), s.m.footer.Level())
	}
	for _, msg := range s.msgs {
		if _, ok := msg.(components.ClearFooterMsg); ok {
			t.Error("the outcome armed a footer timer: nothing was posted for it to clear")
		}
	}
	if row, ok := s.m.table.Selected(); !ok || row.Cluster.Name != "dev" {
		t.Errorf("the cursor is on %q, want the row of dev, which is what is left", row.Cluster.Name)
	}
	if !hasMsg[ClustersListedMsg](s.msgs) || !hasMsg[clustersRelistMsg](s.msgs) {
		t.Error("the list was not read now and later")
	}
}

// What is said does not depend on whether the registry broadcast or the outcome reaches the view first.
func TestTheLeftoverIsTheSameWhicheverMessageArrivesFirst(t *testing.T) {
	var got [2]string
	for i, registryFirst := range []bool{true, false} {
		s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, registryFirst)
		got[i] = s.m.status().Text
	}
	if got[0] != wantLeftoverV1 || got[1] != wantLeftoverV1 {
		t.Errorf("registry first says %q, outcome first says %q, want both %q", got[0], got[1], wantLeftoverV1)
	}
}

// The failure that remained in the registry is no longer the generic "Failed to provision" sentence.
func TestTheLeftoverIsNotTheGenericFailureSentence(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
	got := s.m.status()
	if strings.Contains(got.Text, "Failed to provision") || strings.Contains(got.Text, cluster.MsgCancelLeftover) {
		t.Errorf("status() = %q: the derived sentence replaces the generic failure and its detail", got.Text)
	}
	if got.Level != components.LevelError || got.Activity {
		t.Errorf("status() = %+v, want an Error with no activity dot", got)
	}
	// The registry still remembers the failure with its fixed detail: it is :jobs' and the tab bar's.
	var remembered bool
	for _, f := range s.reg.Failures() {
		remembered = remembered || (f.Kind == jobs.KindProvision && f.Detail == cluster.MsgCancelLeftover)
	}
	if !remembered {
		t.Error("setup: the registry no longer remembers the failure")
	}
}
