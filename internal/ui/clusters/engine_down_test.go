package clusters

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), step 62a.3, V15 and OC-61a criterion 6: an engine that cannot be asked at all
// (absent, stopped, refusing access) is a STATE of the view, like :containers (OC-24, DEVDESK-822): the
// table is emptied (Rule 139), the sentence is the footer's, derived, at level Error, with no timer;
// `N` is greyed with that very sentence; a list that succeeds ends it. The backend wraps the
// *docker.UnavailableError of the engine layer in a *cluster.Error of ClassEngineUnavailable, so the view
// finds it through errors.As.

func TestAnEngineThatCannotBeAskedEmptiesTheTable(t *testing.T) {
	for _, tc := range []struct {
		name        string
		unavailable *docker.UnavailableError
	}{
		{"docker, daemon stopped", &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker}},
		{"podman, service stopped", &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Podman}},
		{"docker, access refused", &docker.UnavailableError{Reason: docker.EnginePermissionDenied, Engine: engine.Docker}},
		{"podman, access refused", &docker.UnavailableError{Reason: docker.EnginePermissionDenied, Engine: engine.Podman}},
		{"docker, not installed", &docker.UnavailableError{Reason: docker.EngineNotFound, Engine: engine.Docker}},
		{"podman, not installed", &docker.UnavailableError{Reason: docker.EngineNotFound, Engine: engine.Podman}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sentence := tc.unavailable.UserMessage()
			if sentence == "" {
				t.Fatal("the engine layer has no sentence for this class: the test proves nothing")
			}
			fake := fakeBackend(threeClusters()[0].Cluster, threeClusters()[1].Cluster)
			m := listedBy(t, newModel(t), fake, prereqOK())
			if len(m.table.Items()) != 2 {
				t.Fatalf("setup: %d rows, want 2", len(m.table.Items()))
			}

			// ctrl+r: the engine stopped since. The error goes through the Cmd, as a backend returns it.
			fake.ListErr = engineDownError(tc.unavailable)
			m = listedBy(t, m, fake, prereqOK())

			if got := len(m.table.Items()); got != 0 {
				t.Errorf("%d rows are left: a table that cannot be filled is empty (Rule 139), not stale", got)
			}
			if !strings.Contains(plainRender(m), "Name") {
				t.Error("the body is not the table any more")
			}
			if got := footerLine(m); !strings.Contains(got, sentence) {
				t.Errorf("the footer says %q, want the sentence of the engine layer %q", got, sentence)
			}
			if st := m.status(); st.Level != components.LevelError || st.Activity {
				t.Errorf("status = level %v, Activity %v, want Error with no dot (a state, not work)", st.Level, st.Activity)
			}
			if m.footer.IsSet() {
				t.Errorf("a footer message was posted (%q): the state is derived, a message would expire after 3 s", m.footer.Text())
			}
			if m.WantsBlink() {
				t.Error("the dot blinks while the state is shown")
			}
			if m.listing {
				t.Error("listing is still true after the answer")
			}

			// N is greyed with the same sentence, word for word, in the header and at the press.
			if !testutil.ShortcutDisabled(m.GetShortcuts(), "N") {
				t.Error("N is not greyed")
			}
			if got := m.createAvailability().Reason; got != sentence {
				t.Errorf("createAvailability() = %q, want %q", got, sentence)
			}
			if next, _ := press(t, m, "N"); next.footer.Text() != sentence {
				t.Errorf("pressing N says %q, want %q", next.footer.Text(), sentence)
			}

			// The engine comes back: a list that succeeds ends the state, with the rows.
			fake.ListErr = nil
			m = listedBy(t, m, fake, prereqOK())
			if m.engineDown.Active() {
				t.Errorf("the engine is still held down: %q", m.engineDown.Text())
			}
			if got := len(m.table.Items()); got != 2 {
				t.Errorf("%d rows after the engine came back, want 2", got)
			}
			if got := m.createAvailability().Reason; got != cluster.ReasonCreateNotOffered {
				t.Errorf("N says %q once the engine is back, want %q", got, cluster.ReasonCreateNotOffered)
			}
		})
	}
}

// The state is held until a list succeeds: a failure that is not the engine's does not end it, and does
// not start it.
func TestOnlyAListThatSucceedsEndsTheEngineState(t *testing.T) {
	m, _ := withEngineDown(dockerUnreachable())(t)
	sentence := m.engineDown.Text()

	toolFailure := cluster.NewError(cluster.ClassToolNotFound, cluster.OpList, cluster.Name{}, "", nil)
	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: toolFailure})
	if m.engineDown.Text() != sentence {
		t.Errorf("a failure of another kind ended the engine state: %q", m.engineDown.Text())
	}

	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: errors.New("plain error")})
	if m.engineDown.Text() != sentence {
		t.Errorf("an error with no class ended the engine state: %q", m.engineDown.Text())
	}
}

// A classified failure that is not an unavailable engine is not the engine's state, whatever it says.
func TestAnErrorThatIsNotAnUnavailableEngineIsNoEngineState(t *testing.T) {
	m := loaded(t, threeClusters()...)
	for _, err := range []error{
		cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "cannot connect", nil), // no *docker.UnavailableError inside
		cluster.NewError(cluster.ClassEngineNotSupported, cluster.OpList, cluster.Name{}, "", nil),
		errors.New("docker: not found"),
	} {
		next := feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: err})
		if next.engineDown.Active() {
			t.Errorf("%v made the engine state active (%q)", err, next.engineDown.Text())
		}
		if len(next.table.Items()) != 3 {
			t.Errorf("%v emptied the table", err)
		}
	}
}
