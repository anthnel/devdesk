package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
)

// OC-63a2 (DEVDESK-880), review finding 5 (decision of the orchestrator): a key of the user acknowledges
// the failure of a creation only when the failure was ON SCREEN. When the state of the engine, a notice at
// Error or the load of an empty table is what status() says, the user did not read the failure: the key
// must not take it away, and it is said as soon as nothing stands in front of it.

func TestAKeyDoesNotReadAFailureThatTheEngineStateHides(t *testing.T) {
	fake := fakeBackend()
	fake.ListErr = engineDownError(dockerUnreachable())
	m := fed(t, listedBy(t, newModel(t), fake, prereqOK()))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})
	if st := m.status(); strings.Contains(st.Text, "Failed to provision") || st.Text == "" {
		t.Fatalf("setup: status() = %q, want the engine's sentence in front of the failure", st.Text)
	}

	m, _ = press(t, m, "down")

	fake.ListErr = nil
	m = listedBy(t, m, fake, prereqOK())
	if st := m.status(); st.Text != wantedFailureText("dev") {
		t.Errorf("status() = %q once the engine is back, want the failure the key did not read", st.Text)
	}
}

func TestAKeyDoesNotReadAFailureThatANoticeAtErrorHides(t *testing.T) {
	m := fed(t, loadedWith(t, newModel(t), prereqWithDetectError(errToolSilent), threeClusters()...))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})
	if st := m.status(); st.Text != cluster.NoticeToolUnanswered {
		t.Fatalf("setup: status() = %q, want the notice at Error in front of the failure", st.Text)
	}

	m, _ = press(t, m, "down")

	m = feed(t, m, answerOf(fakeBackend(), prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: threeClusters()})
	if st := m.status(); st.Text != wantedFailureText("dev") {
		t.Errorf("status() = %q once the tool answers, want the failure the key did not read", st.Text)
	}
}

func TestAKeyDoesNotReadAFailureThatTheLoadOfAnEmptyTableHides(t *testing.T) {
	m := fed(t, newModel(t)) // nothing listed yet
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})
	if st := m.status(); st.Text != "Loading clusters..." {
		t.Fatalf("setup: status() = %q, want the load in front of the failure", st.Text)
	}

	m, _ = press(t, m, "down")

	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: threeClusters()})
	if st := m.status(); st.Text != wantedFailureText("dev") {
		t.Errorf("status() = %q once the list is there, want the failure the key did not read", st.Text)
	}
}

// R18, plan E: a creation of context A that fails while the user is in context B is not said again in A.
// Only `:jobs` keeps it (the registry and the progress bar of the tab do). That is wanted: the view of B
// shows nothing of it, and a view of A built afterwards sees it as history.
func TestAFailureOfAnotherContextIsNotSaid(t *testing.T) {
	dev := mustParse("dev")
	failure := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil)

	// The user is in context B when the creation of context A fails.
	m := fed(t, loadedOn(t, fakeBackend()))
	m = feed(t, m, jobs.ChangedMsg{Context: "context-b"})
	m, _ = step(t, m, ClusterCreatedMsg{Name: dev, Err: failure, Context: "context-a"})
	m = feed(t, m, jobs.ChangedMsg{Context: "context-b", Failures: []jobs.Failure{provisionFailure(7, "dev", "context-a")}})

	if st := m.status(); strings.Contains(st.Text, "Failed to provision") {
		t.Errorf("status() = %q: the view of context-b says the failure of context-a", st.Text)
	}
	if m.footer.IsSet() {
		t.Errorf("the footer of context-b holds %q for a creation of context-a", m.footer.Text())
	}

	// Back in context A the views were built again: the registry's first broadcast is history.
	again := feed(t, loadedOn(t, fakeBackend()), jobs.ChangedMsg{Context: "context-a", Failures: []jobs.Failure{provisionFailure(7, "dev", "context-a")}})
	if st := again.status(); strings.Contains(st.Text, "Failed to provision") {
		t.Errorf("status() = %q: a view born after the failure says it again", st.Text)
	}
}
