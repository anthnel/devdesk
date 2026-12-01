package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-63a1 (DEVDESK-880): one bounded exception to Rule 130 is decided by the plan (step 14): before the
// router has answered at all, `N` is greyed with reasonDetecting, since the form needs the capabilities
// and the backend of that answer and "not knowing" is here the absence of its data, for at most the 10 s
// of a detection. OC-63a2 lights `N` once nothing blocks (create_form_availability_test.go).

// A creation in progress does not change what N says: an operation in progress is not a reason to
// grey a key (Rule 130), and N targets no name.
func TestACreationInProgressDoesNotChangeN(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	m := loaded(t)
	before := m.createAvailability()

	m = feed(t, m, reg.changed(ctxName))

	if got := m.createAvailability(); got != before {
		t.Errorf("createAvailability = %+v with a creation running, was %+v", got, before)
	}
}

func TestNBeforeTheFirstAnswerSaysTheToolIsBeingDetected(t *testing.T) {
	if reasonDetecting != "The cluster tool is still being detected" {
		t.Fatalf("reasonDetecting = %q", reasonDetecting)
	}
	m := newModel(t)
	if got := m.createAvailability().Reason; got != reasonDetecting {
		t.Errorf("before any answer N says %q, want %q", got, reasonDetecting)
	}
	if got := m.availability().Create; got != m.createAvailability() {
		t.Errorf("availability().Create = %+v differs from createAvailability() = %+v", got, m.createAvailability())
	}
	next, _ := press(t, m, "N")
	if next.footer.Text() != reasonDetecting || next.footer.Level() != components.LevelWarning {
		t.Errorf("pressing N says %q at %v, want %q at Warn", next.footer.Text(), next.footer.Level(), reasonDetecting)
	}

	// An answer with no backend and nothing that blocks is still no data for a creation.
	noBackend := feed(t, newModel(t), shared.ClusterPrerequisitesMsg{State: &shared.ClusterState{Prerequisites: prereqOK()}})
	if got := noBackend.createAvailability().Reason; got != reasonDetecting {
		t.Errorf("an answer with no backend: N says %q, want %q", got, reasonDetecting)
	}

	// The first answer replaces it.
	answered := feed(t, m, answerOf(fakeBackend(), prereqOK()))
	if got := answered.createAvailability().Reason; got == reasonDetecting {
		t.Error("the sentence of the detection outlives the answer")
	}
}

// What blocks is said by its own sentence once the answer is in, as OC-61a decided.
func TestABlockingAnswerReplacesTheDetectingSentence(t *testing.T) {
	m := feed(t, newModel(t), answerOf(fakeBackend(), prereqOn(cluster.PlatformDarwin)))
	if got := m.createAvailability().Reason; got != cluster.ReasonPlatform {
		t.Errorf("N says %q, want %q", got, cluster.ReasonPlatform)
	}
}
