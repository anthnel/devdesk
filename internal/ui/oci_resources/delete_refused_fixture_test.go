package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823), criterion 5, on `:oci`: the state changed between the precondition
// and the call (the snapshot said nobody uses the item, a container uses it now), the
// engine refuses, and the footer says the FIXED sentence of the bilan (the one grammar
// of OC-27, components.RemovalSummary, shared with P) that the engine's recorded stderr
// classifies to, never a fragment of that stderr:
//
//   - `1 <type> could not be removed (in use)` at level Warning, for the recorded refusals
//     images/rmi-used, volumes/rm-used and networks/rm-used of the four recorded
//     configurations (`1 image could not be removed (in use)`, `1 network ...`);
//   - a text nobody knows: `1 <type> could not be removed (see logs)` at level Error, none
//     of its words;
//   - already gone: `1 <type> already gone` at level Info.
//
// All three go through FooterMessage.Removal of docker.SingleRemoval; the sentence is
// the OC-27 grammar for the three kinds.
//
// The usage is the snapshot of usageMachine: imgFree, spare and lonely are free in it, so
// `D` opens the confirmation and Yes runs the argv, which the fake answers with the
// fixture. The engine is the test binary answering as docker or podman (fakecli, strict).

type refusedTab struct {
	name, campaign, scenario string
	noun                     string // the type as the bilan names it, singular
	model                    func(*testing.T) Model
	pick                     func(*testing.T, Model) Model
	argv                     []string
	gone                     func(engine.Shape) fakecli.Reply
}

func refusedTabs() []refusedTab {
	return []refusedTab{
		{"image", "images", "rmi-used", "image", usageImagesModel,
			func(t *testing.T, m Model) Model { return selectImageID(t, m, imgFree) },
			[]string{"rmi", imgFree}, func(s engine.Shape) fakecli.Reply { return goneImage(s, imgFree) }},
		{"volume", "volumes", "rm-used", "volume", usageVolumesModel,
			func(t *testing.T, m Model) Model { return selectVolumeName(t, m, "spare") },
			[]string{"volume", "rm", "spare"}, func(s engine.Shape) fakecli.Reply { return goneVolume(s, "spare") }},
		// The network has no gone reply here: the "not found" wordings of `network rm` are
		// not versioned fixtures (DEVDESK-949) and this test does not guess one.
		{"network", "networks", "rm-used", "network", usageNetworksModel,
			func(t *testing.T, m Model) Model { return selectNetworkName(t, m, "lonely") },
			[]string{"network", "rm", netLonely}, nil},
	}
}

// deleteAnswered installs the fake engine (the usage machine, and reply for argv), reads
// the snapshot, opens the confirmation on the picked row, answers Yes and returns the view.
func deleteAnswered(t *testing.T, shape engine.Shape, tab refusedTab, reply fakecli.Reply) Model {
	t.Helper()
	engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(reply, tab.argv...))
	m := tab.pick(t, withUsage(t, tab.model(t)))
	m, _ = step(t, m, testutil.Key(keymap.Delete))
	if m.confirmModal == nil {
		t.Fatalf("D opened no confirmation on a free %s; footer = %q", tab.name, m.footer.Text())
	}
	return confirmYes(t, m)
}

func TestARefusedDeleteSaysTheFixedSentenceOfEveryRecordedRefusal(t *testing.T) {
	for _, tab := range refusedTabs() {
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				for name, refusal := range recorded(t, tab.campaign, tab.scenario, enginefixture.Tool(shape.Name)) {
					t.Run(name, func(t *testing.T) {
						m := deleteAnswered(t, shape, tab, refusal)

						footerIs(t, m, sharedcomponents.LevelWarning)
						want := "1 " + tab.noun + " could not be removed (in use)"
						if got := m.footer.Text(); got != want {
							t.Errorf("footer = %q, want %q", got, want)
						}
					})
				}
			})
		})
	}
}

// A text nobody knows stays an Error with the generic words; the engine's words, its
// URL and what rides in it never reach the footer.
func TestAnUnexplainedRefusalShowsNoEngineText(t *testing.T) {
	unknown := fakecli.Reply{Exit: 1, Stderr: "Error response from daemon: " + canary.Value + " exploded at https://u:" + canary.Value + "@registry.example\n"}
	for _, tab := range refusedTabs() {
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				m := deleteAnswered(t, shape, tab, unknown)

				footerIs(t, m, sharedcomponents.LevelError)
				want := "1 " + tab.noun + " could not be removed (see logs)"
				if got := m.footer.Text(); got != want {
					t.Errorf("footer = %q, want %q", got, want)
				}
				canary.AssertAbsent(t,
					canary.Text("footer message", func() string { return m.footer.Text() }),
					canary.Text("rendered footer", func() string { return m.RenderFooter(180) }),
				)
			})
		})
	}
}

// Somebody else removed it first: information, not a failure.
func TestADeleteOfSomethingAlreadyGoneIsInformation(t *testing.T) {
	for _, tab := range refusedTabs() {
		if tab.gone == nil {
			continue
		}
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				m := deleteAnswered(t, shape, tab, tab.gone(shape))

				footerIs(t, m, sharedcomponents.LevelInfo)
				want := "1 " + tab.noun + " already gone"
				if got := m.footer.Text(); got != want {
					t.Errorf("footer = %q, want %q", got, want)
				}
			})
		})
	}
}
