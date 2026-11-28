package ociresources

import (
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-34 (DEVDESK-832), WCAG 4.1.3, on `:oci`: a `D` that removed an image, a volume or a
// network ends with `Deleted '<name>'` in the footer at level Info, when the engine answers
// (the same line as the containers view, internal/ui/containers/success_info_test.go).
//
//	1. a successful `D` says exactly `Deleted '<name>'`, at level Info, with ONE expiry timer;
//	2. a `D` that did not remove (refused, already gone) keeps the sentences of OC-22, 25 and
//	   27 and never says `Deleted`;
//	3. the line comes with the answer, not with the Yes;
//	4. the name goes through components.Printable.
//
// What the code does today (and what these tests fail on): handleImageAction,
// handleVolumeAction and handleNetworkAction end a success with `m.footer.Clear()`: silence.
//
// Decisions the tests hold:
//
//   - the name is the target FROZEN when the confirmation opened: for an image its label
//     (`repository:tag`, or the short ID of an untagged one), for a volume its name, for a
//     network its name; never the row under the cursor at the answer;
//   - `P` keeps the grammar of OC-27 (`Removed N images`, prune_bilan_test.go); `create` and
//     `pull` answers are not in the story's list and are left as they are;
//   - the line survives the three list reloads that follow (every list handler clears the
//     footer unless a removal's bilan is on it) and leaves with its own timer;
//   - a Warn or an Error on screen wins over the success (Rule 128);
//   - a name that is empty after Printable gives PROPOSED wording: `Deleted the <type>`.
//
// The engine is the test binary answering as docker or podman (fakecli, strict), on both
// engines (eachEngine). No test here calls t.Parallel (the seams are global).

// deletedTab is one tab where `D` removes ONE item: how to reach the row, the argv that
// removes it, the line the answer ends with, and a reload that moves the cursor.
type deletedTab struct {
	name    string
	noun    string
	model   func(*testing.T) Model
	pick    func(*testing.T, Model) Model
	argv    []string
	want    string
	shift   func(*testing.T, Model) Model
	shifted func(Model) bool
	gone    func(engine.Shape) fakecli.Reply
}

func deletedTabs() []deletedTab {
	return []deletedTab{
		{
			name: "image", noun: "image", model: usageImagesModel,
			pick: func(t *testing.T, m Model) Model { return selectImageID(t, m, imgFree) },
			argv: []string{"rmi", imgFree}, want: "Deleted 'cache:v2'",
			shift: func(t *testing.T, m Model) Model {
				return feed(t, m, ImagesListMsg{Images: append([]docker.Image{{ID: "aaaaaaaaaaaa", Repository: "aaa", Tag: "1"}}, usageImages()...)})
			},
			shifted: func(m Model) bool { img := m.getSelectedImage(); return img != nil && img.ID != imgFree },
			gone:    func(s engine.Shape) fakecli.Reply { return goneImage(s, imgFree) },
		},
		{
			name: "volume", noun: "volume", model: usageVolumesModel,
			pick: func(t *testing.T, m Model) Model { return selectVolumeName(t, m, "spare") },
			argv: []string{"volume", "rm", "spare"}, want: "Deleted 'spare'",
			shift: func(t *testing.T, m Model) Model {
				return feed(t, m, VolumesListMsg{Volumes: append([]docker.Volume{{Name: "aaa", Driver: "local"}}, usageVolumes()...)})
			},
			shifted: func(m Model) bool { v := m.getSelectedVolume(); return v != nil && v.Name != "spare" },
			gone:    func(s engine.Shape) fakecli.Reply { return goneVolume(s, "spare") },
		},
		{
			name: "network", noun: "network", model: usageNetworksModel,
			pick: func(t *testing.T, m Model) Model { return selectNetworkName(t, m, "lonely") },
			argv: []string{"network", "rm", netLonely}, want: "Deleted 'lonely'",
			shift: func(t *testing.T, m Model) Model {
				return feed(t, m, NetworksListMsg{Networks: append([]docker.Network{{ID: "aaaaaaaaaaa1", Name: "aaa", Driver: "bridge", Scope: "local"}}, usageNetworks()...)})
			},
			shifted: func(m Model) bool { n := m.getSelectedNetwork(); return n != nil && n.ID != netLonely },
		},
	}
}

// pendingOCI is what the view shows between the Yes and the engine's answer (a snapshot: the
// busy marks of the tables are shared by every copy of the model).
type pendingOCI struct {
	footerSet  bool
	footerText string
	rendered   string
}

// footerTimers are the IDs of the footer expiries among msgs.
func footerTimers(msgs []tea.Msg) []uint64 {
	var ids []uint64
	for _, msg := range msgs {
		if c, ok := msg.(sharedcomponents.ClearFooterMsg); ok {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// deleteStarted installs the fake engine (the usage machine, and the answer reply for the
// tab's argv), reads the snapshot, opens the confirmation on the tab's row, optionally lets a
// reload move the cursor, answers Yes and returns what the view showed while the engine worked
// and the engine command.
func deleteStarted(t *testing.T, shape engine.Shape, tab deletedTab, reply fakecli.Reply, shift bool) (Model, pendingOCI, tea.Cmd) {
	t.Helper()
	engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(reply, tab.argv...))
	m := tab.pick(t, withUsage(t, tab.model(t)))
	m, _ = step(t, m, testutil.Key(keymap.Delete))
	if m.confirmModal == nil {
		t.Fatalf("D opened no confirmation on a free %s; footer = %q", tab.name, m.footer.Text())
	}
	if shift {
		m = tab.shift(t, m)
		if !tab.shifted(m) {
			t.Fatalf("setup: the cursor still points at the %s, the list did not shift it", tab.name)
		}
	}
	m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
	return m, pendingOCI{m.footer.IsSet(), m.footer.Text(), m.RenderFooter(180)}, cmd
}

// answeredOCI hands the one answer of a removal to Update and returns the model and what
// Update returned, run to its end: the footer's expiry, the reloads, the usage read.
func answeredOCI(t *testing.T, m Model, cmd tea.Cmd) (Model, []tea.Msg) {
	t.Helper()
	var answer tea.Msg
	for _, msg := range testutil.Msgs(cmd) {
		switch msg.(type) {
		case ImageActionMsg, VolumeActionMsg, NetworkActionMsg:
			if answer != nil {
				t.Fatalf("the command produced two answers: %T and %T", answer, msg)
			}
			answer = msg
		}
	}
	if answer == nil {
		t.Fatal("the command produced no ImageActionMsg, VolumeActionMsg or NetworkActionMsg")
	}
	m, next := step(t, m, answer)
	return m, testutil.Msgs(next)
}

// wantDeleted fails unless the footer holds exactly text at level Info, set once: ONE expiry
// among what Update returned, and it is the one of this message.
func wantDeleted(t *testing.T, m Model, after []tea.Msg, text string) {
	t.Helper()
	footerIsExactly(t, m, sharedcomponents.LevelInfo, text)
	if ids := footerTimers(after); len(ids) != 1 || ids[0] != m.footer.ID() {
		t.Errorf("footer timers = %v, want exactly one, for the message %d (Rule 128: one call, one timer)", ids, m.footer.ID())
	}
}

// drawsOnlyText reports whether s holds no control, format or line-separator character.
func drawsOnlyText(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return false
		}
	}
	return true
}

// ── Criteria 1 and 3 ─────────────────────────────────────────────────────────

// D on a free image, volume or network: nothing in the footer while the engine works, then the
// answer ends with `Deleted '<name>'` at level Info, with one timer, and the engine was asked
// one bare argv. The name is the frozen target's, also when a reload moved the cursor.
func TestADeleteThatRemovedSomethingEndsWithDeletedAndItsName(t *testing.T) {
	for _, tab := range deletedTabs() {
		for _, shifted := range []bool{false, true} {
			name := tab.name
			if shifted {
				name += ", the cursor moved while the confirmation was open"
			}
			t.Run(name, func(t *testing.T) {
				eachEngine(t, func(t *testing.T, shape engine.Shape) {
					m, wait, cmd := deleteStarted(t, shape, tab, fakecli.Reply{}, shifted)

					if wait.footerSet {
						t.Errorf("footer = %q before the engine answered, want no message yet (criterion 3)", wait.footerText)
					}
					if strings.Contains(wait.rendered, tab.want) {
						t.Errorf("rendered footer = %q says %q before the engine answered", wait.rendered, tab.want)
					}
					after, next := answeredOCI(t, m, cmd)

					wantDeleted(t, after, next, tab.want)
				})
			})
		}
	}
}

// Every list reloads after a removal, and each reload clears the footer unless a removal's
// bilan is on it: the line has to outlive the three, and leaves only with its own expiry.
func TestTheDeletedLineSurvivesTheReloadsAndLeavesWithItsOwnTimer(t *testing.T) {
	for _, tab := range deletedTabs() {
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				m, _, cmd := deleteStarted(t, shape, tab, fakecli.Reply{}, false)
				m, _ = answeredOCI(t, m, cmd)
				footerIsExactly(t, m, sharedcomponents.LevelInfo, tab.want)

				m = feed(t, m,
					ImagesListMsg{Images: usageImages()},
					NetworksListMsg{Networks: usageNetworks()},
					VolumesListMsg{Volumes: usageVolumes()},
				)
				footerIsExactly(t, m, sharedcomponents.LevelInfo, tab.want)

				m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID() + 1000})
				footerIsExactly(t, m, sharedcomponents.LevelInfo, tab.want)

				m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})
				if m.footer.IsSet() {
					t.Errorf("footer = %q after its own expiry, want it gone", m.footer.Text())
				}
			})
		})
	}
}

// ── Criterion 2 ──────────────────────────────────────────────────────────────

// A D that removed nothing never says `Deleted`: the refusal nobody explained (Error) and the
// item already gone (Info) keep the sentences of OC-27, and the engine's words stay out.
// (Green today by design: it holds the criterion for the change that adds the success line.)
func TestADeleteThatRemovedNothingNeverSaysDeleted(t *testing.T) {
	unknown := fakecli.Reply{Exit: 1, Stderr: "Error response from daemon: " + canary.Value + " exploded at https://u:" + canary.Value + "@registry.example\n"}
	for _, tab := range deletedTabs() {
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				t.Run("an unexplained refusal", func(t *testing.T) {
					m, _, cmd := deleteStarted(t, shape, tab, unknown, false)
					after, _ := answeredOCI(t, m, cmd)

					footerIsExactly(t, after, sharedcomponents.LevelError, "1 "+tab.noun+" could not be removed (see logs)")
					canary.AssertAbsent(t, canary.Text("footer message", func() string { return after.footer.Text() }))
				})
				if tab.gone != nil {
					t.Run("already gone", func(t *testing.T) {
						m, _, cmd := deleteStarted(t, shape, tab, tab.gone(shape), false)
						after, _ := answeredOCI(t, m, cmd)

						footerIsExactly(t, after, sharedcomponents.LevelInfo, "1 "+tab.noun+" already gone")
					})
				}
			})
		})
	}
}

// ── Rule 128 ─────────────────────────────────────────────────────────────────

// A Warn already on screen (the refusal of a `P`, say) is not replaced by a success that
// arrives before the user read it, and the success arms no timer for that slot.
func TestAWarningOnScreenWinsOverADeletedLine(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		inUse := docker.RemovalReport{{Target: imgNginx, Status: docker.RemovalRefused, Reason: docker.ReasonInUse}}
		answers := map[string]tea.Msg{
			"image":   ImageActionMsg{Action: "remove", ID: imgFree, Name: "cache:v2"},
			"volume":  VolumeActionMsg{Action: "remove", Name: "spare"},
			"network": NetworkActionMsg{Action: "remove", ID: netLonely},
		}
		for name, answer := range answers {
			t.Run(name, func(t *testing.T) {
				m := feed(t, loadedModel(t), PruneCompleteMsg{Report: inUse})
				footerIsExactly(t, m, sharedcomponents.LevelWarning, "1 image could not be removed (in use)")
				held := m.footer.ID()

				m, next := step(t, m, answer)

				footerIsExactly(t, m, sharedcomponents.LevelWarning, "1 image could not be removed (in use)")
				for _, id := range footerTimers(testutil.Msgs(next)) {
					if id != held {
						t.Errorf("the success armed a timer for %d, which is not on screen (%d)", id, held)
					}
				}
			})
		}
	})
}

// ── Criterion 4 ──────────────────────────────────────────────────────────────

// A hostile name is drawn the way the rest of the view draws one: the terminal sequence is
// stripped, the other control, format and line-separator characters become `?`.
func TestTheNameInADeletedLineGoesThroughPrintable(t *testing.T) {
	hostile := []struct{ name, shown string }{
		{"web\x1b[31m", "web"},
		{"we\nb", "we?b"},
		{"a\u202eb", "a?b"},
	}
	answers := map[string]func(name string) tea.Msg{
		"image":  func(name string) tea.Msg { return ImageActionMsg{Action: "remove", ID: imgFree, Name: name} },
		"volume": func(name string) tea.Msg { return VolumeActionMsg{Action: "remove", Name: name} },
	}
	for kind, answer := range answers {
		t.Run(kind, func(t *testing.T) {
			for _, h := range hostile {
				m := feed(t, loadedModel(t), answer(h.name))

				footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted '"+h.shown+"'")
				if !drawsOnlyText(m.footer.Text()) {
					t.Errorf("name %q: footer = %q holds a character that is not text", h.name, m.footer.Text())
				}
			}
		})
	}
}

// End to end for a network, whose answer carries no name today: the name of the frozen target
// is filtered, and one that nothing survives gives the generic sentence. PROPOSED wording:
// `Deleted the network`.
func TestAHostileNetworkNameEndsWithItsPrintableName(t *testing.T) {
	const hostileID = "f9f9f9f9f9f9"
	cases := []struct{ name, want string }{
		{"lonely\x1b[31m", "Deleted 'lonely'"},
		{"\x1b[31m", "Deleted the network"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(fakecli.Reply{}, "network", "rm", hostileID))
				nets := append(usageNetworks(), docker.Network{ID: hostileID, Name: c.name, Driver: "bridge", Scope: "local"})
				m := feed(t, newTestModel(t), NetworksListMsg{Networks: nets}, testutil.Key("tab"))
				m = selectNetworkName(t, withUsage(t, m), c.name)
				m, _ = step(t, m, testutil.Key(keymap.Delete))
				m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})

				after, next := answeredOCI(t, m, cmd)

				wantDeleted(t, after, next, c.want)
			})
		})
	}
}

// A name that Printable leaves empty is not quoted as ”.
func TestAnEmptyNameInADeletedLineGivesTheGenericSentence(t *testing.T) {
	cases := map[string]struct {
		msg  tea.Msg
		want string
	}{
		"image":  {ImageActionMsg{Action: "remove", ID: imgFree, Name: "\x1b[31m"}, "Deleted the image"},
		"volume": {VolumeActionMsg{Action: "remove", Name: "\x1b[31m"}, "Deleted the volume"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m := feed(t, loadedModel(t), c.msg)

			footerIsExactly(t, m, sharedcomponents.LevelInfo, c.want)
		})
	}
}
