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

// OC-64a2 (DEVDESK-988), step C2 (plan D17, criterion 3): the compensating delete of a stopped creation failed,
// so something may be left. The sentence is DERIVED at every render from the failure the registry remembers
// (Detail == cluster.MsgCancelLeftover), the list in memory and the one availability of `D` (Rule 130): no
// timer, said again until a key, and always true of the state shown. Four variants, in this order:
//
//	V2  the kubeconfig is not safe (class kept from the outcome, or the file the list read)  -> cluster.KubeconfigUnsafeMessage
//	V1  a row of that name is listed and D is available for it                              -> press D to finish
//	V3  no row of that name and nothing global greys D                                      -> press ctrl+r, then D on it
//	V4  D is greyed for the row, or globally                                               -> delete it once D is available

func unsafeUndo() error {
	return cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, mustParse("dev"), "mode 0644 on the kubeconfig", nil)
}

// ── V1 ───────────────────────────────────────────────────────────────────────

func TestAFailedCompensationSaysPressDToFinishWhenDIsAvailable(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)

	st := s.m.status()
	if st.Text != wantLeftoverV1 {
		t.Fatalf("status() = %q, want the sentence of the criterion: %q", st.Text, wantLeftoverV1)
	}
	if st.Level != components.LevelError || st.Activity {
		t.Errorf("status() = %+v, want an Error with no activity dot: something may be left on the machine", st)
	}
	if got := footerLine(s.m); got != wantLeftoverV1 {
		t.Errorf("the footer says %q, want %q", got, wantLeftoverV1)
	}
	// The sentence tells the user to press D: D must be lit, on the row it is about.
	row, ok := s.m.table.Selected()
	if !ok || row.Cluster.Name != "dev" {
		t.Fatalf("the cursor is on %q, want the row the sentence is about", row.Cluster.Name)
	}
	if !testutil.ShortcutEnabled(s.m.GetShortcuts(), keymap.Delete) {
		t.Error("the sentence says press D and the header greys D")
	}
	if s.m.deleteAvailability().Reason != "" {
		t.Errorf("deleteAvailability() = %q, want D available", s.m.deleteAvailability().Reason)
	}
}

// ── V3 ───────────────────────────────────────────────────────────────────────

func TestAFailedCompensationWithNoRowSaysToReadAgain(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), nil, true)

	if containsName(namesOf(s.m), "dev") {
		t.Fatalf("setup: dev is listed: %q", namesOf(s.m))
	}
	st := s.m.status()
	if st.Text != wantLeftoverV3 {
		t.Fatalf("status() = %q, want %q", st.Text, wantLeftoverV3)
	}
	if st.Level != components.LevelError {
		t.Errorf("level = %v, want Error", st.Level)
	}
	if lineWidth(st.Text) > 80 {
		t.Errorf("the sentence is %d cells wide, over 80: the end would be cut", lineWidth(st.Text))
	}
	// It names ctrl+r: that key must act.
	if !testutil.ShortcutEnabled(s.m.GetShortcuts(), "ctrl+r") {
		t.Error("the sentence says press ctrl+r and the header does not offer it")
	}
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// ── V2 ───────────────────────────────────────────────────────────────────────

func TestACompensationRefusedForAnUnsafeKubeconfigSaysWhy(t *testing.T) {
	want := cluster.KubeconfigUnsafeMessage(mustParse("dev"))
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T)
		undo  error
		after []cluster.Cluster
	}{
		{"the class of the refusal, row listed", func(*testing.T) {}, unsafeUndo(), []cluster.Cluster{devPartial()}},
		{"the class of the refusal, no row", func(*testing.T) {}, unsafeUndo(), nil},
		{"the file the list read, row listed", func(t *testing.T) {
			useReadDedicated(t, func(string) (map[string]cluster.DedicatedFile, error) {
				return map[string]cluster.DedicatedFile{"dev": cluster.DedicatedOther}, nil
			})
		}, failedUndo(), []cluster.Cluster{devPartial()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			s := cancelledCreation(t, true, tc.undo, tc.after, true)

			st := s.m.status()
			if st.Text != want {
				t.Fatalf("status() = %q, want %q", st.Text, want)
			}
			if st.Level != components.LevelError {
				t.Errorf("level = %v, want Error", st.Level)
			}
			if strings.Contains(st.Text, "mode 0644") || strings.Contains(st.Text, "/") {
				t.Errorf("status() = %q: the cause or a path reached the footer", st.Text)
			}
		})
	}
}

// ── V4 ───────────────────────────────────────────────────────────────────────

func TestAFailedCompensationWhenDIsGreyedSaysToWait(t *testing.T) {
	for _, tc := range []struct {
		name   string
		after  []cluster.Cluster
		greyIt func(t *testing.T, s scene) Model
	}{
		{"a deletion of it is queued, row listed", []cluster.Cluster{devPartial()}, func(t *testing.T, s scene) Model {
			s.reg.deletion(ctxName, "dev")
			return feed(t, s.m, s.reg.changed(ctxName))
		}},
		{"the cluster tool is not answered yet, row listed", []cluster.Cluster{devPartial()}, func(t *testing.T, s scene) Model {
			m := s.m
			m.backend, m.prereq = nil, nil
			return m
		}},
		{"nothing global allows D and there is no row", nil, func(t *testing.T, s scene) Model {
			m := s.m
			m.backend, m.prereq = nil, nil
			return m
		}},
		{"no row, and a deletion of it is queued", nil, func(t *testing.T, s scene) Model {
			s.reg.deletion(ctxName, "dev")
			return feed(t, s.m, s.reg.changed(ctxName))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := cancelledCreation(t, true, failedUndo(), tc.after, true)
			m := tc.greyIt(t, s)

			if m.deleteAvailabilityFor(mustExisting("dev")).Enabled() {
				t.Fatal("setup: D is available for dev")
			}
			if got := m.status().Text; got != wantLeftoverV4 {
				t.Errorf("status() = %q, want %q", got, wantLeftoverV4)
			}
		})
	}
}

// The sentence and `D` read the same availability: V1 if and only if D is lit for that cluster (Rule 130).
func TestTheLeftoverSentenceReadsTheSameAvailabilityAsD(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, s scene) Model
	}{
		{"nothing stands in the way", func(t *testing.T, s scene) Model { return s.m }},
		{"its deletion was queued by another view", func(t *testing.T, s scene) Model {
			s.reg.deletion("elsewhere", "dev")
			return feed(t, s.m, s.reg.changed(ctxName))
		}},
		{"this view is deleting it", func(t *testing.T, s scene) Model {
			m := s.m
			m.deleting = map[string]bool{"dev": true}
			return m
		}},
		{"this view is creating it", func(t *testing.T, s scene) Model {
			m := s.m
			m.inFlight = map[string]bool{"dev": true}
			return m
		}},
		{"the router has not answered", func(t *testing.T, s scene) Model {
			m := s.m
			m.prereq = nil
			return m
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
			m := tc.prep(t, s)

			avail := m.deleteAvailabilityFor(mustExisting("dev"))
			want := wantLeftoverV4
			if avail.Enabled() {
				want = wantLeftoverV1
			}
			if got := m.status().Text; got != want {
				t.Errorf("D reads %q, the sentence is %q, want %q", avail.Reason, got, want)
			}
		})
	}
}

// ── The engine first (E14) ───────────────────────────────────────────────────

func TestTheLeftoverWaitsBehindAnUnreachableEngine(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
	if s.m.status().Text != wantLeftoverV1 {
		t.Fatalf("setup: status() = %q", s.m.status().Text)
	}

	down := fakeBackend()
	down.ListErr = engineDownError(dockerUnreachable())
	m := listedBy(t, s.m, down, prereqOK())
	engineSentence := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()
	if got := m.status().Text; got != engineSentence {
		t.Fatalf("with the engine down status() = %q, want the engine's sentence %q", got, engineSentence)
	}

	// A key while the engine is what is on screen does not read the failure: it was never shown.
	m, _ = press(t, m, "down")
	if got := m.status().Text; got != engineSentence {
		t.Fatalf("after a key status() = %q, want the engine still said", got)
	}

	back := fakeBackend(devPartial())
	m = listedBy(t, m, back, prereqOK())
	if got := m.status().Text; got != wantLeftoverV1 {
		t.Errorf("with the engine back status() = %q, want the sentence that was waiting: %q", got, wantLeftoverV1)
	}
}

// ── No timer, said until a key ───────────────────────────────────────────────

func TestTheLeftoverErrorIsNotTimed(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
	m := s.m
	if m.footer.IsSet() {
		t.Fatalf("the footer holds %q: nothing timed may carry the sentence", m.footer.Text())
	}
	for _, msg := range s.msgs {
		if _, ok := msg.(components.ClearFooterMsg); ok {
			t.Error("the outcome armed a footer timer")
		}
	}

	// Nothing that is not a key of the user takes it away: not the animation, not an expiry, not a resize.
	m = feed(t, m, jobs.FrameMsg{Blink: true})
	m = clearMessage(t, m)
	m = feed(t, m, testutil.Resize(100, 30))
	if got := m.status().Text; got != wantLeftoverV1 {
		t.Errorf("after a frame, an expiry and a resize status() = %q, want the sentence still said", got)
	}
	if m.WantsBlink() {
		t.Error("WantsBlink() is true for a derived Error: it has no activity dot")
	}

	// A key reads it, and a rebroadcast of the same registry does not say it again.
	m, _ = press(t, m, "down")
	if got := m.status().Text; got == wantLeftoverV1 {
		t.Error("after a key the sentence is still said")
	}
	m = feed(t, m, s.reg.changed(ctxName))
	if got := m.status().Text; got == wantLeftoverV1 {
		t.Error("a rebroadcast of the registry said the sentence again")
	}
}

// The line comes with the cursor on the row it is about, once.
func TestTheCursorGoesToTheLeftoverRow(t *testing.T) {
	s := cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true)
	if row, ok := s.m.table.Selected(); !ok || row.Cluster.Name != "dev" {
		t.Fatalf("the cursor is on %q after the list came back, want dev", row.Cluster.Name)
	}

	// Later reads leave the cursor where the user put it.
	m, _ := press(t, s.m, "up")
	m, _ = press(t, m, "up")
	m = listedBy(t, m, s.fake, prereqOK())
	if row, _ := m.table.Selected(); row.Cluster.Name == "dev" {
		t.Errorf("after a later read the cursor is on %q, want it to stay where the user put it", row.Cluster.Name)
	}
}

// A deletion that worked ends the sentence: nothing is left.
func TestDeletingTheLeftoverClearsTheSentence(t *testing.T) {
	s := cancelledCreation(t, true, unsafeUndo(), []cluster.Cluster{devPartial()}, true)
	if got := s.m.status().Text; got != cluster.KubeconfigUnsafeMessage(mustParse("dev")) {
		t.Fatalf("setup: status() = %q", got)
	}

	id := s.reg.deletion(ctxName, "dev")
	s.reg.startDeleted(id, "dev")
	s.reg.finishDeleted(id, "dev", jobs.ItemDone, "")
	s.reg.Forget(mustParse("dev").JobTarget(), ctxName) // what the router does for a deletion that worked
	s.fake.SetClusters(clusterOf("aa", 1, 0), clusterOf("bb", 1, 0))

	m, _ := received(t, s.m, ClusterDeletedMsg{Name: mustParse("dev"), Context: ctxName})
	m = feed(t, m, s.reg.changed(ctxName))

	for _, said := range []string{wantLeftoverV1, wantLeftoverV3, wantLeftoverV4, cluster.KubeconfigUnsafeMessage(mustParse("dev"))} {
		if got := m.status().Text; got == said {
			t.Errorf("status() = %q after the cluster was deleted: nothing is left", got)
		}
	}
	if strings.Contains(m.status().Text, "partially deleted") {
		t.Errorf("status() = %q after the cluster was deleted", m.status().Text)
	}
}

// ── The same words whatever the platform of the user (G10) ──────────────────

func TestNoTextOfTheCancellationNamesTheTool(t *testing.T) {
	var texts []string
	add := func(s scene) { texts = append(texts, s.m.status().Text, footerLine(s.m), s.m.footer.Text()) }

	add(cancelledCreation(t, true, failedUndo(), []cluster.Cluster{devPartial()}, true))
	add(cancelledCreation(t, true, failedUndo(), nil, true))
	add(cancelledCreation(t, true, unsafeUndo(), nil, true))
	add(cancelledCreation(t, true, nil, nil, true))

	reg, _ := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	useNow(t, startAt.Add(36*time.Second))
	m := feed(t, loaded(t, threeClusters()...), reg.changed(ctxName))
	texts = append(texts, m.status().Text, footerLine(m))
	d, _ := press(t, onDevModel(t, reg), keymap.Delete)
	texts = append(texts, d.footer.Text(), wantBeingCancelled, wantCancelledBilan, wantLeftoverV1, wantLeftoverV3, wantLeftoverV4,
		wantCameBack, wantCameBackGrey, wantWonTheRace)

	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("a text of the cancellation names the tool: %q", text)
		}
	}
}

func onDevModel(t *testing.T, reg *registryAt) Model {
	t.Helper()
	m, _ := onDev(t, reg)
	return m
}
