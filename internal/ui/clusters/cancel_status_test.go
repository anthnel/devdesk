package clusters

import (
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64a2 (DEVDESK-988), step C1 (plan D9, D22): the status line while a creation is being stopped, and what `D`
// says meanwhile. The registry copy says the run was asked to stop (Run.Cancelled, Run.CancelledAt) while its
// item still runs: the tool is being killed and what it made is being deleted. Nothing here is timed.

// ── The status line ──────────────────────────────────────────────────────────

func TestTheStatusLineSaysTheCreationIsBeingCancelledAndForHowLong(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cancelled time.Duration // when `K` was pressed, after the creation started
		now       time.Duration // the clock of the view, after the creation started
		want      string
	}{
		{"six seconds after the key", 30 * time.Second, 36 * time.Second, cancellingLine("dev", "6s")},
		{"the instant of the key", 30 * time.Second, 30 * time.Second, cancellingLine("dev", "0s")},
		{"over a minute", 5 * time.Second, 77 * time.Second, cancellingLine("dev", "1m12s")},
		{"a clock that went back", 30 * time.Second, 10 * time.Second, cancellingLine("dev", "0s")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, _ := cancelledRegistry(t, ctxName, "dev", tc.cancelled)
			useNow(t, startAt.Add(tc.now))
			m := feed(t, loaded(t), reg.changed(ctxName))

			st := m.status()
			if st.Text != tc.want {
				t.Fatalf("status() = %q, want %q", st.Text, tc.want)
			}
			if !st.Activity || st.Level != components.LevelInfo {
				t.Errorf("status() = %+v, want the activity dot at level Info: work is under way", st)
			}
			if got := footerLine(m); !strings.Contains(got, tc.want) {
				t.Errorf("the footer says %q, want %q", got, tc.want)
			}
			if !m.WantsBlink() {
				t.Error("WantsBlink() = false while the footer shows the activity dot: it would stay fixed")
			}
			if strings.Contains(st.Text, "Creating cluster") {
				t.Errorf("status() = %q: the creation is no longer being created", st.Text)
			}
		})
	}
}

// The time counts from the key, not from the start of the creation: that is what the user is waiting for.
func TestTheCancellingTimeCountsFromTheKey(t *testing.T) {
	reg, _ := cancelledRegistry(t, ctxName, "dev", 50*time.Second)
	useNow(t, startAt.Add(53*time.Second))
	m := feed(t, loaded(t), reg.changed(ctxName))
	if got := m.status().Text; strings.Contains(got, "53s") || !strings.Contains(got, "— 3s ·") {
		t.Errorf("status() = %q, want 3s since the key and not 53s since the start", got)
	}
}

// The line is derived: no timer, it moves with the clock at each frame, a key does not take it away.
func TestTheCancellingLineIsDerived(t *testing.T) {
	reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	useNow(t, startAt.Add(36*time.Second))
	m := feed(t, loaded(t, threeClusters()...), reg.changed(ctxName))
	if got := m.status().Text; got != cancellingLine("dev", "6s") {
		t.Fatalf("setup: status() = %q", got)
	}

	useNow(t, startAt.Add(38*time.Second))
	m, cmd := step(t, m, jobs.FrameMsg{Blink: true})
	if got := m.status().Text; got != cancellingLine("dev", "8s") {
		t.Errorf("after a frame status() = %q, want 8s with no key", got)
	}
	if cmd != nil {
		t.Error("the frame returned a Cmd: the view arms no timer of its own")
	}

	// A key of the user, an expiry and a resize take nothing away: it is a state, not a message.
	m, _ = press(t, m, "down")
	m = clearMessage(t, m)
	m = feed(t, m, testutil.Resize(100, 30))
	if got := m.status().Text; got != cancellingLine("dev", "8s") {
		t.Errorf("after a key, an expiry and a resize status() = %q, want the line still said", got)
	}
	if m.footer.IsSet() {
		t.Errorf("the footer holds the message %q: the line must not be a timed message", m.footer.Text())
	}
}

// What is cut first at a narrow width is the end: the name, the time and the fact stay (R15).
func TestTheCancellingLineKeepsItsLeadAtEightyColumns(t *testing.T) {
	lastAt80 := func(m Model) string {
		lines := strings.Split(strings.TrimRight(stripped(m.RenderFooter(80)), "\n"), "\n")
		return strings.TrimSpace(lines[len(lines)-1])
	}
	useNow(t, startAt.Add(36*time.Second))

	// A name that fits: the whole name and the time stay, and the end is what is cut.
	name := strings.Repeat("n", 30)
	reg, _ := cancelledRegistry(t, ctxName, name, 30*time.Second)
	last := lastAt80(feed(t, loaded(t), reg.changed(ctxName)))
	if !strings.Contains(last, "Cancelling the creation of cluster '"+name+"' — 6s") {
		t.Errorf("footer at 80 columns = %q, want the fact, the whole name and the time", last)
	}
	if w := lineWidth(last); w > 80 {
		t.Errorf("the footer line is %d cells wide, over 80", w)
	}

	// The longest name the view shows: the fact is whole and first, only the end of the sentence goes.
	long := strings.Repeat("n", 40)
	reg, _ = cancelledRegistry(t, ctxName, long, 30*time.Second)
	last = lastAt80(feed(t, loaded(t), reg.changed(ctxName)))
	if !strings.Contains(last, "Cancelling the creation of cluster '"+name) {
		t.Errorf("footer at 80 columns = %q, want the fact and the start of the name", last)
	}
	if w := lineWidth(last); w > 80 {
		t.Errorf("the footer line is %d cells wide, over 80", w)
	}

	// With a short name nothing at all is cut at 80 columns.
	reg, _ = cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	if last := lastAt80(feed(t, loaded(t), reg.changed(ctxName))); !strings.Contains(last, cancellingLine("dev", "6s")) {
		t.Errorf("footer at 80 columns = %q, want the whole line for a short name", last)
	}
}

// Another operation that waits is counted AFTER the fact: the name, the time and the fact stay in front.
func TestAnotherOperationWaitingIsCountedAfterTheCancellingFact(t *testing.T) {
	reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	reg.provision(ctxName, "ci2") // queued behind the one being stopped
	useNow(t, startAt.Add(36*time.Second))
	m := feed(t, loaded(t), reg.changed(ctxName))

	got := m.status().Text
	base := cancellingLine("dev", "6s")
	if !strings.HasPrefix(got, base) {
		t.Fatalf("status() = %q, want it to start with %q", got, base)
	}
	if rest := got[len(base):]; !strings.HasPrefix(rest, " · 1 more waiting") {
		t.Errorf("after the fact the line says %q, want ' · 1 more waiting' right behind it", rest)
	}
}

// What is not being stopped keeps the sentences it had.
func TestOnlyACreationThatWasAskedToStopSaysCancelling(t *testing.T) {
	useNow(t, startAt.Add(36*time.Second))
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) *registryAt
		want  string // a prefix; "" means no operation line at all
	}{
		{"a creation that runs", func(t *testing.T) *registryAt {
			reg := newRegistryAt(startAt)
			reg.start(reg.provision(ctxName, "dev"), "dev")
			return reg
		}, "Creating cluster 'dev' — 36s"},
		{"a creation that waits", func(t *testing.T) *registryAt {
			reg := newRegistryAt(startAt)
			reg.provision(ctxName, "dev")
			return reg
		}, "Waiting to create cluster 'dev'"},
		{"a queued creation that was stopped: nothing was started, nothing to stop", func(t *testing.T) *registryAt {
			reg := newRegistryAt(startAt)
			id := reg.provision(ctxName, "dev")
			reg.clock = startAt.Add(30 * time.Second)
			if !reg.Cancel(id) {
				t.Fatal("setup: the registry refused to cancel a queued creation")
			}
			return reg
		}, ""},
		{"a creation of another context", func(t *testing.T) *registryAt {
			reg, _ := cancelledRegistry(t, "elsewhere", "dev", 30*time.Second)
			return reg
		}, ""},
		{"a deletion that runs", func(t *testing.T) *registryAt {
			reg := newRegistryAt(startAt)
			reg.startDeleted(reg.deletion(ctxName, "dev"), "dev")
			return reg
		}, "Deleting cluster 'dev' — 36s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := feed(t, loaded(t), tc.build(t).changed(ctxName))
			line, ok := m.operationLine()
			if tc.want == "" {
				if ok {
					t.Errorf("operationLine = %q, want none", line.Text)
				}
				return
			}
			if !ok || !strings.HasPrefix(line.Text, tc.want) {
				t.Errorf("operationLine = %q (shown %v), want it to start with %q", line.Text, ok, tc.want)
			}
			if strings.Contains(line.Text, "Cancelling") {
				t.Errorf("operationLine = %q: this operation was not asked to stop", line.Text)
			}
		})
	}
}

// ── `D` while the creation is being stopped ──────────────────────────────────

// beingCancelledScenes are the registries that read "the creation of dev is being stopped" for `D`.
func beingCancelledScenes(t *testing.T) map[string]*registryAt {
	t.Helper()
	here, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	elsewhere, _ := cancelledRegistry(t, "elsewhere", "dev", 30*time.Second)
	return map[string]*registryAt{
		"this context": here,
		"its creation runs in another context: the cluster lives on the engine": elsewhere,
	}
}

func TestDIsGreyedWhileTheCreationIsBeingCancelled(t *testing.T) {
	for name, reg := range beingCancelledScenes(t) {
		t.Run(name, func(t *testing.T) {
			m, fake := onDev(t, reg)

			if got := m.deleteAvailability().Reason; got != wantBeingCancelled {
				t.Fatalf("deleteAvailability() = %q, want %q", got, wantBeingCancelled)
			}
			if got := m.availability().Delete.Reason; got != wantBeingCancelled {
				t.Errorf("availability().Delete = %q: two computations of one question (Rule 130)", got)
			}
			if got := m.deleteAvailabilityFor(mustExisting("dev")).Reason; got != wantBeingCancelled {
				t.Errorf("deleteAvailabilityFor(dev) = %q, want %q: the confirmation reads this one on its frozen target", got, wantBeingCancelled)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
				t.Error("the header does not grey D while the creation is being stopped")
			}

			next, cmd := press(t, m, keymap.Delete)
			quickMsgs(cmd)
			if next.footer.Text() != wantBeingCancelled || next.footer.Level() != components.LevelWarning {
				t.Errorf("D says %q at level %v, want %q at Warn", next.footer.Text(), next.footer.Level(), wantBeingCancelled)
			}
			if next.deleteModal != nil || next.deleteTarget != nil {
				t.Error("a greyed D opened the confirmation")
			}
			noDeletionReached(t, fake)
		})
	}
}

// The sentence is its own: neither "still being created" (it is not, any more) nor the deletion's.
func TestTheCancellingReasonIsNotTheCreationReason(t *testing.T) {
	if wantBeingCancelled == reasonBeingCreated || wantBeingCancelled == reasonBeingDeleted {
		t.Fatal("setup: the reasons must differ")
	}
	reg := newRegistryAt(startAt)
	reg.start(reg.provision(ctxName, "dev"), "dev")
	m, _ := onDev(t, reg)
	if got := m.deleteAvailability().Reason; got != reasonBeingCreated {
		t.Errorf("a creation that was not asked to stop says %q, want the unchanged %q", got, reasonBeingCreated)
	}
}

// The order of the reasons: what blocks the machine first, then this one before the creation's and the deletion's.
func TestTheCancellingReasonComesAfterWhatBlocksAndBeforeTheOthers(t *testing.T) {
	darwin := prereqOn(cluster.PlatformDarwin)
	engineSentence := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()
	cancelling := func(t *testing.T) *registryAt {
		reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
		return reg
	}
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) Model
		want  string
	}{
		{"what blocks beats it", func(t *testing.T) Model {
			m, _ := onDev(t, cancelling(t))
			m.prereq = &darwin
			return m
		}, cluster.ReasonPlatform},
		{"the engine beats it", func(t *testing.T) Model {
			m, _ := onDev(t, cancelling(t))
			m.engineDown.Observe(engineDownError(dockerUnreachable()))
			return m
		}, engineSentence},
		{"it beats the creation this view just started", func(t *testing.T) Model {
			m, _ := onDev(t, cancelling(t))
			m.inFlight = map[string]bool{"dev": true} // what a creation started by this view holds before the registry hears of it
			return m
		}, wantBeingCancelled},
		{"it beats a deletion that waits", func(t *testing.T) Model {
			reg := cancelling(t)
			reg.deletion(ctxName, "dev")
			m, _ := onDev(t, reg)
			return m
		}, wantBeingCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.build(t).deleteAvailability().Reason; got != tc.want {
				t.Errorf("deleteAvailability() = %q, want %q", got, tc.want)
			}
		})
	}
}

// It is about THIS cluster: another one's creation being stopped does not grey D on dev, and a run that
// ended, or was stopped before it started, holds nothing.
func TestOnlyTheClusterBeingCancelledIsGreyed(t *testing.T) {
	t.Run("another cluster is being stopped", func(t *testing.T) {
		reg, _ := cancelledRegistry(t, ctxName, "ci2", 30*time.Second)
		m, _ := onDev(t, reg)
		if got := m.deleteAvailability().Reason; got != "" {
			t.Errorf("deleteAvailability() = %q, want D available on dev", got)
		}
	})
	t.Run("a queued creation that was stopped", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		id := reg.provision(ctxName, "dev")
		reg.clock = startAt.Add(time.Second)
		reg.Cancel(id)
		m, _ := onDev(t, reg)
		if got := m.deleteAvailability().Reason; got != "" {
			t.Errorf("deleteAvailability() = %q, want D available: nothing was started", got)
		}
	})
	t.Run("the stop ended", func(t *testing.T) {
		reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
		created := ClusterCreatedMsg{
			Name: mustParse("dev"), Context: ctxName, Err: interrupted("dev"), Started: true, Undone: true,
		}
		if !reg.Apply(created.Transition()) {
			t.Fatal("setup: the registry did not take the outcome")
		}
		m, _ := onDev(t, reg)
		if got := m.deleteAvailability().Reason; got != "" {
			t.Errorf("deleteAvailability() = %q, want D available once the stop ended", got)
		}
	})
}

// R7: a confirmation opened before `K` and answered after it is refused with the same reason.
func TestAConfirmedDeletionIsRefusedWhileTheCreationIsBeingCancelled(t *testing.T) {
	useLane(t)
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")

	reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName))
	if m.deleteModal == nil {
		t.Fatal("setup: the confirmation closed by itself: the target is frozen, the refusal comes with the answer")
	}

	m = typeText(t, m, "dev")
	m, after := answering(t, m, "enter", "enter")
	if hasMsg[jobs.StartMsg](after) {
		t.Error("a deletion was registered while the creation is being stopped")
	}
	if m.deleteModal != nil || m.deleteTarget != nil {
		t.Error("the confirmation is still open")
	}
	if got := m.footer.Text(); got != wantBeingCancelled || m.footer.Level() != components.LevelWarning {
		t.Errorf("the footer says %q at level %v, want %q at Warn", got, m.footer.Level(), wantBeingCancelled)
	}
	noDeletionReached(t, fake)
}

// startDeletion (a deletion started by another path than the key) refuses with the same sentence.
func TestStartingADeletionWhileTheCreationIsBeingCancelledIsRefused(t *testing.T) {
	useLane(t)
	reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	m, fake := onDev(t, reg)

	next, cmd := m.startDeletion(confirmedDeletionFor(t, fake, "dev"))
	got := next.(Model)
	if _, ok := testutil.MsgOf[jobs.StartMsg](cmd); ok {
		t.Error("a deletion was registered")
	}
	if got.footer.Text() != wantBeingCancelled {
		t.Errorf("the footer says %q, want %q", got.footer.Text(), wantBeingCancelled)
	}
	noDeletionReached(t, fake)
}
