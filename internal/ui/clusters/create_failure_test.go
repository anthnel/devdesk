package clusters

import (
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a2 (DEVDESK-880), step 12b of the amended plan (UX review R15, R16, R18): the creation that took
// ninety seconds ended while the user was elsewhere, and a failure shown for 3 s is gone when they come
// back. The view says an unread failure again, derived on every render with no timer, until the next key.
//
//	Model.failuresSeen uint64, Model.jobsFed bool (Update only)
//	handleJobsChanged: at the FIRST ChangedMsg of the view (!jobsFed) failuresSeen = jobs.LatestFailureSeq(msg.Failures),
//	  so a view born after a failure does not repeat it (reinitializeViews builds a new one), then jobsFed = true
//	handleKeyMsg: every key outside the form, filter included, and the opening of the form: failuresSeen = LatestFailureSeq(m.failures)
//	failureLine() (components.Status, bool): the failure of m.failures with the highest Seq such that Kind == KindProvision,
//	  Context == m.jobsContext and Seq > failuresSeen -> {Text: components.FailureEvent(KindProvision, Display, Detail), Level: LevelError}
//	status() order: load of an empty table, engine, notice at Error, failureLine, operationLine, selected row, notice at Info

const dedicatedDetail = cluster.MsgPortTaken

func provisionFailure(seq uint64, name, contextName string) jobs.Failure {
	n := mustParse(name)
	return jobs.Failure{
		FailureKey: jobs.FailureKey{Kind: jobs.KindProvision, Target: n.JobTarget(), Context: contextName},
		Display:    n.JobDisplay(), Detail: dedicatedDetail, Seq: seq,
	}
}

func wantedFailureText(name string) string {
	return "Failed to provision cluster '" + name + "' — " + dedicatedDetail
}

// fed is a model that has seen the registry once, with nothing in it: a view that was there when the
// creation started.
func fed(t *testing.T, m Model) Model {
	t.Helper()
	return feed(t, m, jobs.ChangedMsg{Context: ctxName})
}

func TestAFailedCreationIsSaidAgainUntilAKey(t *testing.T) {
	m := fed(t, loaded(t))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})

	want := components.Status{Text: wantedFailureText("dev"), Level: components.LevelError}
	if st := m.status(); st.Text != want.Text || st.Level != want.Level || st.Activity {
		t.Fatalf("status() = %+v, want the fixed sentence of the failure at Error with no activity dot", st)
	}
	if got := footerLine(m); got != want.Text {
		t.Errorf("the footer says %q, want %q", got, want.Text)
	}

	// Nothing that is not a key of the user takes it away: not the animation, not the expiry of a timer.
	m = feed(t, m, jobs.FrameMsg{Blink: true})
	m = clearMessage(t, m)
	m = feed(t, m, testutil.Resize(100, 30))
	if st := m.status(); st.Text != want.Text {
		t.Errorf("after a frame, an expiry and a resize status() = %q, want the failure still said", st.Text)
	}
	// Derived: no timer is armed by showing it.
	if m.WantsBlink() {
		t.Error("WantsBlink() is true for a failure line: it has no activity dot")
	}

	m, _ = press(t, m, "down")
	if st := m.status(); strings.Contains(st.Text, "Failed to provision") {
		t.Errorf("after a key status() = %q, want the failure gone", st.Text)
	}

	// A new failure (a higher number) is said again, even for the same name.
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(8, "dev", ctxName)}})
	if st := m.status(); st.Text != want.Text {
		t.Errorf("a new failure is not said: status() = %q", st.Text)
	}
	// The same failure delivered again (a broadcast for another reason) is not new.
	m, _ = press(t, m, "down")
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(8, "dev", ctxName)}})
	if st := m.status(); strings.Contains(st.Text, "Failed to provision") {
		t.Errorf("a failure that was read is said again by a rebroadcast: %q", st.Text)
	}
}

// Any key counts, the filter included: a user who types is looking at the view.
func TestAnyKeyOfTheListReadsTheFailure(t *testing.T) {
	for _, key := range []string{"down", "up", "/", "right", "left", "ctrl+r", "."} {
		t.Run(key, func(t *testing.T) {
			m := fed(t, loaded(t, threeClusters()...))
			m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(3, "dev", ctxName)}})
			if !strings.Contains(m.status().Text, "Failed to provision") {
				t.Fatal("setup: the failure is not said")
			}
			m, _ = press(t, m, key)
			if strings.Contains(m.status().Text, "Failed to provision") {
				t.Errorf("after %q the failure is still said", key)
			}
		})
	}
}

// A view that is born after the failure (reinitializeViews rebuilds the views at a context switch) does not
// shout an old one: :jobs and the progress bar of the tab keep it.
func TestAViewBornAfterAFailureDoesNotRepeatIt(t *testing.T) {
	m := feed(t, loaded(t), jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})
	if strings.Contains(m.status().Text, "Failed to provision") {
		t.Errorf("status() = %q: the first registry a view sees is history", m.status().Text)
	}
	// Only the first one is history: a failure that arrives afterwards is news.
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName), provisionFailure(9, "ci", ctxName)}})
	if st := m.status(); st.Text != wantedFailureText("ci") {
		t.Errorf("status() = %q, want the failure that arrived after the first registry", st.Text)
	}
}

func TestOnlyAProvisionFailureOfThisContextIsSaid(t *testing.T) {
	scan := provisionFailure(5, "dev", ctxName)
	scan.Kind = jobs.KindScan
	for _, tc := range []struct {
		name string
		f    jobs.Failure
		want bool
	}{
		{"this context", provisionFailure(5, "dev", ctxName), true},
		{"another context", provisionFailure(5, "dev", "other"), false},
		{"another kind", scan, false},
		{"already seen", provisionFailure(0, "dev", ctxName), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fed(t, loaded(t))
			m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{tc.f}})
			if got := strings.Contains(m.status().Text, "Failed to provision"); got != tc.want {
				t.Errorf("status() = %q, said = %v, want %v", m.status().Text, got, tc.want)
			}
		})
	}
	t.Run("the highest number wins", func(t *testing.T) {
		m := fed(t, loaded(t))
		m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(4, "old", ctxName), provisionFailure(9, "new", ctxName), provisionFailure(6, "mid", ctxName)}})
		if st := m.status(); st.Text != wantedFailureText("new") {
			t.Errorf("status() = %q, want the latest failure", st.Text)
		}
	})
}

// The failure of a name that then succeeded is gone from the registry (a done of the same key clears it):
// the line goes with it.
func TestASuccessOfTheSameNameEndsTheFailureLine(t *testing.T) {
	m := fed(t, loaded(t))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName})
	if st := m.status(); strings.Contains(st.Text, "Failed to provision") {
		t.Errorf("status() = %q after the registry forgot the failure", st.Text)
	}
}

func TestTheFailureLineComesBeforeTheCreationLine(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "ci2"), "ci2")
	useNow(t, startAt.Add(time.Second))
	m := fed(t, loaded(t, threeClusters()...))
	changed := reg.changed(ctxName)
	changed.Failures = []jobs.Failure{provisionFailure(7, "dev", ctxName)}
	m = feed(t, m, changed)

	if st := m.status(); st.Text != wantedFailureText("dev") {
		t.Fatalf("status() = %q, want the unread failure before the progress of another creation (Rule 128)", st.Text)
	}
	m, _ = press(t, m, "down")
	if st := m.status(); !strings.HasPrefix(st.Text, "Creating cluster 'ci2'") {
		t.Errorf("after a key status() = %q, want the creation line", st.Text)
	}
}

// A notice at Error and an engine that cannot be asked are about the machine, and come first.
func TestWhatBlocksIsSaidBeforeAFailure(t *testing.T) {
	failures := []jobs.Failure{provisionFailure(7, "dev", ctxName)}

	m := fed(t, loadedWith(t, newModel(t), prereqWithDetectError(errToolSilent), threeClusters()...))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: failures})
	if st := m.status(); st.Text != cluster.NoticeToolUnanswered {
		t.Errorf("status() = %q, want the notice at Error before the failure", st.Text)
	}

	fake := fakeBackend()
	fake.ListErr = engineDownError(dockerUnreachable())
	m = fed(t, listedBy(t, newModel(t), fake, prereqOK()))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: failures})
	if st := m.status(); st.Text == wantedFailureText("dev") || st.Text == "" {
		t.Errorf("status() = %q, want the sentence of the engine before the failure", st.Text)
	}
}

// R16: the duration moves without a key. The router keeps its 500 ms chain while a creation is unfinished,
// even in static motion, and sends a FrameMsg; Bubble Tea calls View again; the line reads the clock.
func TestTheCreationDurationMovesWithoutAKey(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	m := feed(t, loaded(t), reg.changed(ctxName))

	useNow(t, startAt.Add(70*time.Second))
	if got := footerLine(m); !strings.Contains(got, "Creating cluster 'dev' — 1m10s") {
		t.Fatalf("footer = %q, want 1m10s", got)
	}

	useNow(t, startAt.Add(72*time.Second))
	m, cmd := step(t, m, jobs.FrameMsg{Blink: false})
	if got := footerLine(m); !strings.Contains(got, "Creating cluster 'dev' — 1m12s") {
		t.Errorf("footer = %q after a frame and no key, want 1m12s", got)
	}
	if cmd != nil {
		t.Error("the frame returned a Cmd: the view arms no timer of its own, the router owns the chain")
	}
	if !m.WantsBlink() {
		t.Error("WantsBlink() = false while a creation runs: the dot would stay fixed")
	}
}

// The line is cut at the END: at 80 columns the name and the time stay, the hint goes (R15).
func TestAnEightyColumnFooterCutsTheHintAndNotTheNameOrTheTime(t *testing.T) {
	long := strings.Repeat("n", 40)
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, long), long)
	useNow(t, startAt.Add(72*time.Second))
	m := feed(t, loaded(t), reg.changed(ctxName))

	lines := strings.Split(strings.TrimRight(stripped(m.RenderFooter(80)), "\n"), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if !strings.Contains(last, "'"+long+"' — 1m12s") {
		t.Errorf("footer at 80 columns = %q, want the name and the time", last)
	}
	if strings.Contains(last, "see :jobs") {
		t.Errorf("footer at 80 columns = %q: the hint is what is cut, and it fit", last)
	}
	if w := lineWidth(last); w > 80 {
		t.Errorf("the footer line is %d cells wide, over 80", w)
	}
}
