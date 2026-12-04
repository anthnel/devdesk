package containers

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), criterion 2: `D` is greyed on a node of a local cluster, pressing it says
// why at level Warn and asks the engine nothing. One availability (Rule 130) is read by the header
// and by the handler. Whatever carries the label is a node: a container whose image sets the label
// gets the same protection (an accepted risk), and one that only looks like a node (its name, its
// image) gets none.

// nodeStateRows is one node of the cluster `dev` for every state a row can be in (the states of
// the K fixtures), so the refusal is proven independent of the state.
func nodeStateRows() []docker.Container {
	var out []docker.Container
	for _, r := range kRows {
		c := dockerContainer(r)
		c.NodeLabel = "dev"
		out = append(out, c)
	}
	return out
}

func TestDeleteIsGreyedOnANode(t *testing.T) {
	m := selectNamed(t, protModel(t), "bravo")
	if !testutil.HasShortcut(m.GetShortcuts(), keymap.Delete) {
		t.Fatal("D is not advertised on a node: an entry is greyed out, never removed (Rule 130)")
	}
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
		t.Error("D is not greyed on a node of the cluster dev")
	}
	if got := m.deletion().Reason; got != wantNodeRefusal("dev") {
		t.Errorf("deletion().Reason = %q, want %q", got, wantNodeRefusal("dev"))
	}

	m = selectNamed(t, m, "alpha")
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) {
		t.Error("D is greyed on a container that is not a node")
	}
}

// Every state of a node refuses, with the same sentence: the state decides nothing here.
func TestDeleteIsGreyedOnANodeInEveryState(t *testing.T) {
	m := protModel(t, nodeStateRows()...)
	for _, r := range kRows {
		t.Run(r.state, func(t *testing.T) {
			m := selectNamed(t, m, r.name)
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
				t.Errorf("D is not greyed on a %s node", r.state)
			}
			if got, want := m.deletion().Reason, wantNodeRefusal("dev"); got != want {
				t.Errorf("deletion().Reason = %q, want %q", got, want)
			}
		})
	}
}

// Pressing D on a node: Warn with its timer, no modal, no marked scope, the engine asked nothing.
func TestDeleteOnANodeSaysWhyAndAsksNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := selectNamed(t, protModel(t), "bravo")

		got := press(t, m, keymap.Delete)

		footerIsExactly(t, got.model, sharedcomponents.LevelWarning, wantNodeRefusal("dev"))
		if !got.hasTimer {
			t.Error("the refusal has no timer: it would never disappear")
		}
		if got.acted || anyModalOpen(got.model) || got.model.deleteTarget != nil {
			t.Errorf("D on a node started something (acted %v, modal %v, target %v)", got.acted, anyModalOpen(got.model), got.model.deleteTarget)
		}
		if calls := fake.Invocations(); len(calls) != 0 {
			t.Errorf("D on a node reached the engine: %v", calls)
		}
	})
}

// No greyed key answers in silence, on a node of any state (OC-31, for the new cause).
func TestNoGreyedDeleteOnANodeAnswersInSilence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := protModel(t, nodeStateRows()...)
		for _, r := range kRows {
			t.Run(r.state, func(t *testing.T) {
				got := press(t, selectNamed(t, m, r.name), keymap.Delete)
				if got.footer == "" || got.level != sharedcomponents.LevelWarning || !got.hasTimer {
					t.Errorf("D on a %s node: footer %q (%v), timer %v, want a Warn that expires", r.state, got.footer, got.level, got.hasTimer)
				}
				if got.acted {
					t.Errorf("D on a %s node did something", r.state)
				}
			})
		}
		if calls := fake.Invocations(); len(calls) != 0 {
			t.Errorf("the engine was asked %v", calls)
		}
	})
}

// Rule 130: ONE computation. The header's grey, the handler's refusal and the sentence agree for
// every row, and the keys of the header are the same set on a node and on another container.
func TestTheHeaderAndTheHandlerReadOneDeleteAvailability(t *testing.T) {
	m := protModel(t)
	wantKeys := testutil.ShortcutKeys(selectNamed(t, m, "alpha").GetShortcuts())
	for _, r := range protRows() {
		t.Run(r.Name, func(t *testing.T) {
			m := selectNamed(t, m, r.Name)
			a := m.deletion()
			if isNode := r.NodeLabel != ""; isNode == a.Enabled() {
				t.Errorf("%s: node = %v but D enabled = %v", r.Name, isNode, a.Enabled())
			}
			if grey := testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete); grey != !a.Enabled() {
				t.Errorf("the header greys D = %v, the availability is enabled = %v", grey, a.Enabled())
			}
			got := press(t, m, keymap.Delete)
			if a.Enabled() {
				if got.footer == a.Reason && got.footer != "" {
					t.Errorf("an enabled D said %q", got.footer)
				}
				if !anyModalOpen(got.model) {
					t.Errorf("D is lit on %s and opened no modal; footer = %q", r.Name, got.footer)
				}
			} else if got.footer != a.Reason {
				t.Errorf("the handler said %q, the header's reason is %q", got.footer, a.Reason)
			}
			if keys := testutil.ShortcutKeys(m.GetShortcuts()); !equalNames(keys, wantKeys) {
				t.Errorf("shortcut keys = %v, want the same set %v on every row", keys, wantKeys)
			}
		})
	}
}

// A container that only looks like a node is not one; a container that carries the label is, whatever
// its name and image say.
func TestDeleteStaysLitOnAContainerOfTheSameNameWithoutTheLabel(t *testing.T) {
	lookalike := protCtr("d4d4d4d4d4d4", "dev-control-plane", "exited", "", "")
	lookalike.Image = "kindest/node:v1.31.0"
	cuckoo := protCtr("e5e5e5e5e5e5", "web", "exited", "", "dev") // an image that sets the label
	cuckoo.Image = "nginx:1.27"
	m := protModel(t, lookalike, cuckoo)

	if !testutil.ShortcutEnabled(selectNamed(t, m, "dev-control-plane").GetShortcuts(), keymap.Delete) {
		t.Error("D is greyed on a container that only has the name and the image of a node")
	}
	got := press(t, selectNamed(t, m, "dev-control-plane"), keymap.Delete)
	if !anyModalOpen(got.model) {
		t.Errorf("D on a lookalike opened no confirmation; footer = %q", got.footer)
	}

	// The accepted risk, written: the label alone makes a node.
	if !testutil.ShortcutDisabled(selectNamed(t, m, "web").GetShortcuts(), keymap.Delete) {
		t.Error("D is lit on a container that carries the node label: the protection reads the label and nothing else")
	}
}

// A view with no recognizer protects nothing: the label is only text.
func TestDeleteStaysLitWhenTheViewHasNoRecognizer(t *testing.T) {
	m := New(config.Default())
	m = feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 40}, ContainersListMsg{Containers: protRows(), LabelsRead: true})
	m = selectNamed(t, allStates(t, m), "bravo")
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) {
		t.Error("D is greyed with no recognizer")
	}
}

// A node that also belongs to a Compose project: D says the node refusal, it opens no scope modal.
func TestDeleteOnANodeWithAComposeProjectOpensNoScope(t *testing.T) {
	node := protCtr("a1a1a1a1a1a1", "api", "running", "shop", "dev")
	peer := protCtr("b2b2b2b2b2b2", "web", "running", "shop", "")
	m := selectNamed(t, protModel(t, node, peer), "api")

	got := press(t, m, keymap.Delete)

	footerIsExactly(t, got.model, sharedcomponents.LevelWarning, wantNodeRefusal("dev"))
	if anyModalOpen(got.model) || got.model.projectScope != nil {
		t.Errorf("D on a node of a project opened a scope: modal %v, scope %v", anyModalOpen(got.model), got.model.projectScope)
	}
}

// The refusal must fit an 80-column footer with its end, the part that tells where to go, whole.
// The name of the cluster is the container's own text: it is drawn printable and is the part that
// is cut.
func TestTheNodeRefusalFitsAnEightyColumnFooter(t *testing.T) {
	long := strings.Repeat("abcdefghij", 5)[:49]
	m := selectNamed(t, protModel(t, protCtr("a1a1a1a1a1a1", "n1", "running", "", long)), "n1")

	got := press(t, m, keymap.Delete)

	text := got.footer
	if w := ansi.StringWidth(text); w > 78 {
		t.Errorf("the refusal is %d cells wide (%q), want at most 78", w, text)
	}
	if !strings.HasPrefix(text, "Node of cluster '") || !strings.HasSuffix(text, wantNodeTail) {
		t.Errorf("refusal = %q, want the fact first and %q last", text, wantNodeTail)
	}
	if !strings.Contains(text, "…") {
		t.Errorf("refusal = %q, want the 49-cell name cut with an ellipsis", text)
	}
	if line := footerLine(got.model, 80); !strings.HasSuffix(line, "delete the cluster from :clusters") {
		t.Errorf("the 80-column footer = %q, want it to end with where to go", line)
	}
}

// The name of the cluster is engine text: escape sequences, bidi marks and line feeds never reach
// the footer, and the line stays within 78 cells whatever the label holds.
func TestTheNodeRefusalDrawsAHostileClusterNamePrintable(t *testing.T) {
	for name, label := range map[string]string{
		"an escape sequence": "ev\x1b[31mil\x1b[0m",
		"a bidi mark":        "dev\u202eprod",
		"a line feed":        "dev\nprod",
		"wide runes":         strings.Repeat("集", 40),
		"300 bytes":          strings.Repeat("x", 300),
	} {
		t.Run(name, func(t *testing.T) {
			m := selectNamed(t, protModel(t, protCtr("a1a1a1a1a1a1", "n1", "running", "", label)), "n1")
			text := press(t, m, keymap.Delete).footer
			wantClean(t, "the refusal", text)
			if w := ansi.StringWidth(text); w > 78 || !strings.HasSuffix(text, wantNodeTail) {
				t.Errorf("refusal = %q (%d cells), want at most 78 cells and the tail kept", text, w)
			}
		})
	}
}
