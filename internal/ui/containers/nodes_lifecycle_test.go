package containers

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), decision Q1: `K` on a node of a local cluster still offers every action of its
// state (the user's machine, and Kill has its own second confirmation); what changes is the words.
// The modal of OC-29 and the second confirmation of Kill say the container is a node of a cluster,
// so the user knows what stopping it does.

func nodeRowNamed(name, state, label string) docker.Container {
	c := docker.Container{ID: "a100000000000000", Name: name, Image: "busybox", State: state, NodeLabel: label}
	return c
}

// K on a running node offers the actions of a running container, unchanged, and names the cluster.
func TestTheLifecycleModalOfANodeNamesTheCluster(t *testing.T) {
	for _, tt := range []struct {
		state string
		want  []string
	}{
		{"running", []string{"Stop", "Restart", "Pause", killLabel}},
		{"exited", []string{"Start", "Restart"}},
		{"created", []string{"Start"}},
	} {
		t.Run(tt.state, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape)
				m := selectNamed(t, protModel(t, nodeRowNamed("dev-control-plane", tt.state, "dev")), "dev-control-plane")

				m, _ = pressKey(t, m)

				if got := modalOffers(m); !slices.Equal(got, tt.want) {
					t.Fatalf("the modal offers %q, want the actions of a %s container, unchanged: %q", got, tt.state, tt.want)
				}
				if want := wantNodeSentence("dev-control-plane", "dev"); !strings.Contains(modalProse(t, m), want) {
					t.Errorf("the modal does not say %q:\n%s", want, modalText(t, m))
				}
				screenWidthOK(t, "modal", modalText(t, m))
				if calls := fake.Invocations(); len(calls) != 0 {
					t.Errorf("K reached the engine: %v", calls)
				}
			})
		})
	}
}

// A container that is not a node, whatever it looks like, gets the modal of OC-29 as it was.
func TestTheLifecycleModalOfAContainerThatIsNotANodeIsUnchanged(t *testing.T) {
	lookalike := nodeRowNamed("dev-control-plane", "running", "")
	lookalike.Image = "kindest/node:v1.31.0"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		m := selectNamed(t, protModel(t, lookalike), "dev-control-plane")

		m, _ = pressKey(t, m)

		if text := modalProse(t, m); strings.Contains(text, "node") {
			t.Errorf("the modal of a container that is not a node says it is one:\n%s", text)
		}
	})
}

// Stop on a node is not refused: the engine is asked `stop <id>`, exactly as for any container.
func TestStopOnANodeStillRuns(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := nodeRowNamed("dev-control-plane", "running", "dev")
		fake := installEngine(t, shape, verbOK("stop", row.ID))
		m := selectNamed(t, protModel(t, row), "dev-control-plane")
		m, _ = pressKey(t, m)

		m, cmd := pickInModal(t, m, "Stop")
		msgs := actionMessages(cmd)

		wantJournal(t, fake, []string{"stop", row.ID})
		if len(msgs) != 1 {
			t.Fatalf("Stop produced %d ContainerActionMsg, want 1", len(msgs))
		}
		_ = m
	})
}

// The second confirmation of Kill keeps its words and adds the node's: the user kills the process of
// a node knowingly.
func TestTheKillConfirmationOfANodeNamesTheCluster(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := nodeRowNamed("dev-control-plane", "running", "dev")
		fake := installEngine(t, shape)
		m := selectNamed(t, protModel(t, row), "dev-control-plane")

		m, _ = openKillConfirmation(t, m)

		text := prose(openModalText(t, m))
		if want := wantNodeSentence("dev-control-plane", "dev"); !strings.Contains(text, want) {
			t.Errorf("the Kill confirmation does not say %q:\n%s", want, text)
		}
		if !strings.Contains(text, "no time to stop cleanly") {
			t.Errorf("the Kill confirmation lost its own warning:\n%s", text)
		}
		if calls := fake.Invocations(); len(calls) != 0 {
			t.Errorf("opening the confirmation reached the engine: %v", calls)
		}
	})
}

// Kill still runs after its two confirmations, on a node as on any container: `kill <id>`, bare.
func TestKillOnANodeStillRunsAfterTheSecondConfirmation(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := nodeRowNamed("dev-control-plane", "running", "dev")
		fake := installEngine(t, shape, verbOK("kill", row.ID))
		m := selectNamed(t, protModel(t, row), "dev-control-plane")
		m, _ = openKillConfirmation(t, m)

		_, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
		actionMessages(cmd)

		wantJournal(t, fake, []string{"kill", row.ID})
	})
}

// A container that is not a node has the Kill confirmation it had.
func TestTheKillConfirmationOfAContainerThatIsNotANodeIsUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		m := selectNamed(t, protModel(t, nodeRowNamed("web", "running", "")), "web")
		m, _ = openKillConfirmation(t, m)
		if text := prose(openModalText(t, m)); strings.Contains(text, "node") {
			t.Errorf("the Kill confirmation of an ordinary container mentions a node:\n%s", text)
		}
	})
}

// The cluster is the container's own text: printable, within the cells it is given, in both modals.
func TestTheClusterNameOfANodeModalIsDrawnPrintable(t *testing.T) {
	quoted := regexp.MustCompile(`is a node of cluster '([^']*)'`)
	for name, label := range map[string]string{
		"an escape sequence": "ev\x1b[31mil\x1b[0m",
		"a bidi mark":        "dev\u202eprod",
		"a line feed":        "dev\nprod",
		"300 bytes":          strings.Repeat("x", 300),
		"wide runes":         strings.Repeat("集", 40),
	} {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				installEngine(t, shape)
				m := selectNamed(t, protModel(t, nodeRowNamed("n1", "running", label)), "n1")

				first, _ := pressKey(t, m)
				second, _ := openKillConfirmation(t, m)

				for where, text := range map[string]string{"the K modal": openModalText(t, first), "the Kill confirmation": openModalText(t, second)} {
					flat := prose(text)
					wantClean(t, where, flat)
					match := quoted.FindStringSubmatch(flat)
					if match == nil {
						t.Errorf("%s does not say the container is a node:\n%s", where, text)
						continue
					}
					if w := ansi.StringWidth(match[1]); w == 0 || w > 20 {
						t.Errorf("%s draws the cluster %d cells wide (%q), want 1 to 20", where, w, match[1])
					}
					if where == "the K modal" {
						screenWidthOK(t, where, text) // the sentence of OC-30 itself is one long line
					}
				}
			})
		})
	}
}

// K is advertised and lit on a node (the header's keys do not move), as it was.
func TestKIsLitOnANode(t *testing.T) {
	m := selectNamed(t, protModel(t), "bravo")
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
		t.Errorf("K is greyed on a node (reason %q)", m.lifecycle().Reason)
	}
}
