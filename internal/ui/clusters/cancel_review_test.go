package clusters

import (
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64a2 (DEVDESK-988), review of the view: four states the first tests did not pin. A key reads what the
// screen SHOWED when it was pressed; the memory that waits for a return survives a read that was replaced or
// that failed, and goes at the first read that can say; the sentence of a creation that won the race does not
// promise a key that is greyed; what was kept about a clean-up goes with the cluster.

const wantWonTheRaceGrey = "Cluster 'dev' was created before the cancellation arrived — delete it once D is available"

// feedListed gives the model every list answer of a batch of messages, in order, and nothing else.
func feedListed(t *testing.T, m Model, msgs []tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		if listed, ok := msg.(ClustersListedMsg); ok {
			m = feed(t, m, listed)
		}
	}
	return m
}

// lists is the answer of dev to the next reads, beside aa and bb.
func lists(s scene, list ...cluster.Cluster) {
	s.fake.SetClusters(append([]cluster.Cluster{clusterOf("aa", 1, 0), clusterOf("bb", 1, 0)}, list...)...)
}

// ── (1) One key reads what was on screen, each line on its own ───────────────

func TestOneKeyReadsOnlyTheLineThatWasOnScreen(t *testing.T) {
	s := compensated(t)
	m, _ := afterDelay(t, s.m, s, devPartial())
	if got := m.status().Text; got != wantCameBack {
		t.Fatalf("setup: status() = %q", got)
	}
	// Another creation failed meanwhile: its failure comes first and takes the screen.
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Runs: s.reg.Snapshot(), Failures: []jobs.Failure{provisionFailure(99, "ci2", ctxName)}})
	if got := m.status().Text; got != wantedFailureText("ci2") {
		t.Fatalf("setup: status() = %q, want the failure in front of the return", got)
	}

	m, _ = press(t, m, "up")

	if got := m.status().Text; got != wantCameBack {
		t.Errorf("after one key status() = %q, want the return, which was never on screen, still said", got)
	}
	// The next key reads it: it was on screen when pressed.
	m, _ = press(t, m, "up")
	if saysCameBack(m) {
		t.Errorf("after a second key status() = %q, want the return read", m.status().Text)
	}
}

// ── (2) The memory of a compensation lives until a read that can say ─────────

func TestAReadThatWasReplacedBeforeItAnsweredDoesNotLoseTheReturn(t *testing.T) {
	s := compensated(t)
	lists(s, devPartial())
	m, cmd := step(t, clearMessage(t, s.m), delayedRead(t, s.msgs))
	delayed := testutil.Msgs(cmd) // the delayed read, not answered yet
	m, cmd = step(t, m, answerOf(s.fake, prereqOK()))
	later := testutil.Msgs(cmd) // a read of the user starts before it answers: the first one is stale

	m = feedListed(t, m, delayed)
	m = feedListed(t, m, later)

	if got := m.status().Text; got != wantCameBack {
		t.Errorf("status() = %q, want %q: the first read that answered after the delayed one says it", got, wantCameBack)
	}
}

func TestAFailedReadKeepsTheReturnForTheNextOne(t *testing.T) {
	s := compensated(t)
	lists(s, devPartial())
	s.fake.ListErr = errors.New("the tool did not answer")
	m, _ := received(t, clearMessage(t, s.m), delayedRead(t, s.msgs))
	if saysCameBack(m) {
		t.Fatalf("a read that failed said %q", m.status().Text)
	}
	if len(m.awaitingReturn) != 1 {
		t.Errorf("awaitingReturn = %v after a failed read, want the name kept", m.awaitingReturn)
	}

	s.fake.ListErr = nil
	m = listedBy(t, clearMessage(t, m), s.fake, prereqOK())

	if got := m.status().Text; got != wantCameBack {
		t.Errorf("status() = %q, want %q at the first read that worked", got, wantCameBack)
	}
}

func TestTheReturnIsSaidOnceAndThenForgotten(t *testing.T) {
	s := compensated(t)
	lists(s, devPartial())
	s.fake.ListErr = errors.New("the tool did not answer")
	m, _ := received(t, clearMessage(t, s.m), delayedRead(t, s.msgs))
	s.fake.ListErr = nil
	m = listedBy(t, clearMessage(t, m), s.fake, prereqOK())
	if got := m.status().Text; got != wantCameBack {
		t.Fatalf("setup: status() = %q", got)
	}
	if len(m.awaitingReturn) != 0 {
		t.Errorf("awaitingReturn = %v once it was said, want it empty", m.awaitingReturn)
	}

	m, _ = press(t, m, "up")
	m = listedBy(t, m, s.fake, prereqOK()) // dev is still there
	if saysCameBack(m) {
		t.Errorf("status() = %q: a second read said it again", m.status().Text)
	}
}

func TestTheMemoryEndsWhenTheNameIsNotThereOrNothingCanBeRead(t *testing.T) {
	t.Run("a read that works and does not list it", func(t *testing.T) {
		s := compensated(t)
		lists(s)
		m, _ := received(t, clearMessage(t, s.m), delayedRead(t, s.msgs))
		if len(m.awaitingReturn) != 0 {
			t.Errorf("awaitingReturn = %v, want it empty: the name is not there", m.awaitingReturn)
		}
	})
	t.Run("the prerequisites block before it answered", func(t *testing.T) {
		s := compensated(t)
		lists(s, devPartial())
		m, _ := step(t, clearMessage(t, s.m), delayedRead(t, s.msgs)) // the delayed read is under way
		m = feed(t, m, answerOf(s.fake, prereqOn(cluster.PlatformDarwin)))
		if len(m.awaitingReturn) != 0 {
			t.Errorf("awaitingReturn = %v, want it empty: nothing can be read any more", m.awaitingReturn)
		}
		m = listedBy(t, m, s.fake, prereqOK())
		if saysCameBack(m) {
			t.Errorf("status() = %q: a read after the block said a return nobody was waiting for", m.status().Text)
		}
	})
}

// ── (3) A creation that won the race promises D only when D is lit ───────────

func TestACreationThatWonTheRaceDoesNotPromiseAGreyedD(t *testing.T) {
	succeeded := ClusterCreatedMsg{Name: mustParse("dev"), Context: ctxName, Started: true}
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, m Model, fake interface{ SetClusters(...cluster.Cluster) }) Model
		want string
	}{
		{"D is lit", func(t *testing.T, m Model, _ interface{ SetClusters(...cluster.Cluster) }) Model { return m }, wantWonTheRace},
		{"this view is deleting it", func(t *testing.T, m Model, _ interface{ SetClusters(...cluster.Cluster) }) Model {
			m.deleting = map[string]bool{"dev": true}
			return m
		}, wantWonTheRaceGrey},
		{"the engine cannot be asked", func(t *testing.T, m Model, _ interface{ SetClusters(...cluster.Cluster) }) Model {
			down := fakeBackend()
			down.ListErr = engineDownError(dockerUnreachable())
			return listedBy(t, m, down, prereqOK())
		}, wantWonTheRaceGrey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fakeBackend(clusterOf("dev", 1, 0))
			m := fed(t, loadedOn(t, fake))
			reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
			m = feed(t, m, reg.changed(ctxName))
			m = tc.prep(t, m, fake)

			m, _ = received(t, m, succeeded)

			if got := m.footer.Text(); got != tc.want {
				t.Errorf("footer = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── (4) What was kept about a clean-up goes with the cluster ─────────────────

func TestWhatWasKeptAboutAFailedCleanUpGoesWhenTheClusterIsNotListed(t *testing.T) {
	t.Run("a list that works and does not hold it", func(t *testing.T) {
		s := cancelledCreation(t, true, unsafeUndo(), []cluster.Cluster{devPartial()}, true)
		if got := s.m.status().Text; got != cluster.KubeconfigUnsafeMessage(mustParse("dev")) {
			t.Fatalf("setup: status() = %q", got)
		}
		lists(s)
		m := listedBy(t, s.m, s.fake, prereqOK())

		if _, kept := m.leftoverClass["dev"]; kept {
			t.Errorf("leftoverClass = %v, want the class of a cluster that is gone dropped", m.leftoverClass)
		}
		if got := m.status().Text; got != wantLeftoverV3 {
			t.Errorf("status() = %q, want %q: nothing says the kubeconfig is unsafe any more", got, wantLeftoverV3)
		}
	})
	t.Run("a list that still holds it keeps it", func(t *testing.T) {
		s := cancelledCreation(t, true, unsafeUndo(), []cluster.Cluster{devPartial()}, true)
		m := listedBy(t, s.m, s.fake, prereqOK())
		if got := m.status().Text; got != cluster.KubeconfigUnsafeMessage(mustParse("dev")) {
			t.Errorf("status() = %q, want the sentence kept while the cluster is listed", got)
		}
	})
	t.Run("a read that failed is no list", func(t *testing.T) {
		s := cancelledCreation(t, true, unsafeUndo(), []cluster.Cluster{devPartial()}, true)
		s.fake.ListErr = errors.New("the tool did not answer")
		m := listedBy(t, s.m, s.fake, prereqOK())
		if _, kept := m.leftoverClass["dev"]; !kept {
			t.Error("a failed read dropped the class: it says nothing about the clusters")
		}
	})
}
