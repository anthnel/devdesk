package containers

import (
	"bytes"
	"io"
	"log"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), decision Q2: when the engine refused the label field and the list was read
// without it (LabelsRead == false), the view cannot tell a node from another container. It does not
// grey anything (fail open) but every confirmation that destroys or acts on a lot says so, so the
// user checks the list before confirming; the journal says it once per change. A view with no
// recognizer asks no label, so it has nothing to say.

// unreadModel is the view with a recognizer whose last list was read WITHOUT the labels: no
// container carries one, whatever the cluster holds.
func unreadModel(t *testing.T, rows ...docker.Container) Model {
	t.Helper()
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	m := feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40})
	for i := range rows {
		rows[i].NodeLabel = ""
	}
	return allStates(t, feed(t, m, ContainersListMsg{Containers: rows, LabelsRead: false}))
}

// everyDestructiveConfirmation opens each confirmation the note belongs to and returns its text.
func everyDestructiveConfirmation(t *testing.T, shape engine.Shape, build func(t *testing.T, rows ...docker.Container) Model) map[string]string {
	t.Helper()
	out := map[string]string{}

	// D on one running container (a choice) and on one stopped container (a yes/no).
	installScopeWith(t, shape, psFull(append(protRows(), nodeShop()...)...))
	running := selectNamed(t, build(t, protRows()...), "alpha")
	next, _ := step(t, running, testutil.Key(keymap.Delete))
	out["D on a running container"] = openProse(t, next)
	stopped := selectNamed(t, build(t, protRows()...), "foxtrot")
	next, _ = step(t, stopped, testutil.Key(keymap.Delete))
	out["D on a stopped container"] = openProse(t, next)

	// P.
	out["P"] = openProse(t, preview(t, build(t, protRows()...)))

	// D and K on a selection.
	o := &scopeOutcome{}
	sel := marked(t, build(t, protRows()...), "alpha", "golf")
	out["D on a selection"] = openProse(t, o.pressDelete(t, sel))
	out["K on a selection"] = openProse(t, o.walkToConfirmation(t, sel, "Stop"))

	// D and K on a Compose project.
	proj := selectNamed(t, build(t, nodeShop()...), "api")
	d := o.pressDeleteKey(t, proj)
	out["D on a project"] = openProse(t, o.pickLabel(t, d, allLabel(4, scopeProject)))
	k := o.pressScopeKey(t, proj)
	out["K on a project"] = openProse(t, o.pickLabel(t, k, allLabel(4, scopeProject)))
	return out
}

func TestUnreadLabelsAreSaidInEveryDestructiveConfirmation(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for where, text := range everyDestructiveConfirmation(t, shape, unreadModel) {
			if !strings.Contains(text, wantLabelsUnreadNote) {
				t.Errorf("%s: the confirmation does not say %q:\n%s", where, wantLabelsUnreadNote, text)
			}
		}
	})
}

// The note is for a list whose labels were NOT read: with them read, a confirmation does not say it.
func TestReadLabelsSayNothingOfUnreadLabels(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		read := func(t *testing.T, rows ...docker.Container) Model { return protModel(t, rows...) }
		for where, text := range everyDestructiveConfirmation(t, shape, read) {
			if strings.Contains(text, "cannot be recognized") {
				t.Errorf("%s: a confirmation of a list whose labels were read says they were not:\n%s", where, text)
			}
		}
	})
}

// A view with no recognizer asks for no label and has nothing to be unsure of: no note, whatever the
// list says.
func TestNoBackendSaysNothingAboutLabels(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		none := func(t *testing.T, rows ...docker.Container) Model {
			t.Helper()
			testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
			m := feed(t, New(config.Default()), tea.WindowSizeMsg{Width: 200, Height: 40})
			return allStates(t, feed(t, m, ContainersListMsg{Containers: rows, LabelsRead: false}))
		}
		for where, text := range everyDestructiveConfirmation(t, shape, none) {
			if strings.Contains(text, "cannot be recognized") {
				t.Errorf("%s: a view with no recognizer says labels were not read:\n%s", where, text)
			}
		}
	})
}

// Nothing is greyed or refused because of the unread labels (fail open): D opens its confirmation.
func TestUnreadLabelsGreyNothing(t *testing.T) {
	m := selectNamed(t, unreadModel(t, protRows()...), "alpha")
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) || !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
		t.Errorf("D or K is greyed while the labels are unread (D: %q)", m.deletion().Reason)
	}
}

// The wording stays within the 80 columns of a modal.
func TestTheUnreadLabelsNoteFitsTheModal(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScopeWith(t, shape, psFull(protRows()...))
		m := selectNamed(t, unreadModel(t, protRows()...), "foxtrot")
		next, _ := step(t, m, testutil.Key(keymap.Delete))
		if !strings.Contains(openProse(t, next), wantLabelsUnreadNote) {
			t.Fatalf("setup: the confirmation does not carry the note:\n%s", openModalText(t, next))
		}
		screenWidthOK(t, "confirmation", openModalText(t, next))
	})
}

// ── The journal says it once per change ─────────────────────────────────────

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return &buf
}

func TestUnreadLabelsAreLoggedOnceUntilTheyAreReadAgain(t *testing.T) {
	buf := captureLog(t)
	m := feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40})
	read := ContainersListMsg{Containers: []docker.Container{nodeCtr("a1", "n1", "running", "zz-canary-cluster")}, LabelsRead: true}
	unread := ContainersListMsg{Containers: []docker.Container{nodeCtr("a1", "n1", "running", "")}}
	count := func() int { return strings.Count(buf.String(), "labels unread") }

	m = feed(t, m, read)
	if count() != 0 {
		t.Fatalf("a list whose labels were read logged: %q", buf.String())
	}
	m = feed(t, m, unread, unread, unread)
	if n := count(); n != 1 {
		t.Errorf("three lists without the labels logged %d times, want once", n)
	}
	m = feed(t, m, read)
	if n := count(); n != 1 {
		t.Errorf("reading the labels again logged: %d lines", n)
	}
	feed(t, m, unread, unread)
	if n := count(); n != 2 {
		t.Errorf("losing the labels a second time logged %d lines in all, want 2", n)
	}
	if strings.Contains(buf.String(), "zz-canary-cluster") {
		t.Errorf("the journal holds the value of a label: %q", buf.String())
	}
}

// A view with no recognizer never logs it: it asked for nothing.
func TestNoRecognizerLogsNothingOfLabels(t *testing.T) {
	buf := captureLog(t)
	m := feed(t, New(config.Default()), tea.WindowSizeMsg{Width: 200, Height: 40})
	feed(t, m, ContainersListMsg{Containers: []docker.Container{nodeCtr("a1", "n1", "running", "")}}, ContainersListMsg{})
	if strings.Contains(buf.String(), "labels unread") {
		t.Errorf("a view that asked for no label logged %q", buf.String())
	}
}

// End to end through the engine: the refusal of the ninth field is what turns the note on, and the
// next list that answers it turns the note off.
func TestARefusedLabelFieldTurnsTheNoteOnAndTheNextAnswerTurnsItOff(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		refusal := 1
		if shape.Name == engine.Podman {
			refusal = 125
		}
		nine := psAll(shape.Templates.PS + ninthField(shape, nodeKey))
		seven := psAll("{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}")
		fakecli.Install(t, fakecli.Scenario{
			// HAND-WRITTEN, NOT RECORDED: a Go template's own words.
			{Tool: shape.Binary, Args: nine, Reply: fakecli.Reply{Stderr: "Error: template: :1:140: executing \"\" at <.Label>: can't evaluate field Label\n", Exit: refusal}},
			{Tool: shape.Binary, Args: seven, Reply: fakecli.Reply{Stdout: "e500000000000000\tweb\tbusybox\texited\tExited (0) 5 min ago\t2026-08-01 10:00:00 +0200 CEST\t\n"}},
		}, shape.Binary)
		list, _ := fetchContainers(nodeKey)().(ContainersListMsg)
		m := feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40})
		m = allStates(t, feed(t, m, list))

		next, _ := step(t, selectNamed(t, m, "web"), testutil.Key(keymap.Delete))
		if text := openProse(t, next); !strings.Contains(text, wantLabelsUnreadNote) {
			t.Errorf("after the refusal of the label field the confirmation says:\n%s", text)
		}

		m = feed(t, m, ContainersListMsg{Containers: []docker.Container{nodeCtr("e50000000000", "web", "exited", "")}, LabelsRead: true})
		next, _ = step(t, selectNamed(t, m, "web"), testutil.Key(keymap.Delete))
		if text := openProse(t, next); strings.Contains(text, "cannot be recognized") {
			t.Errorf("after the labels were read again the confirmation still says:\n%s", text)
		}
	})
}
