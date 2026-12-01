package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a2 (DEVDESK-880), step 14 of the amended plan: `N` is lit when nothing blocks. The table of OC-61a
// stays (availability_test.go: platform, no tool, backend, engine, not yet detected); these are the rows that
// used to say "not available yet" and the key that opens the form. One computation, read by the header and
// by the handler (Rule 130), which this file asserts by never recomputing the answer.

func TestNOpensTheFormWhenNothingBlocks(t *testing.T) {
	m, _ := ready(t, config.Default())

	if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) || !testutil.HasShortcut(m.GetShortcuts(), keymap.New) {
		t.Fatalf("N is greyed or missing in the header: %v", m.GetShortcuts())
	}
	if got := m.createAvailability(); !got.Enabled() {
		t.Fatalf("createAvailability() = %q, want it available", got.Reason)
	}
	if got := m.availability().Create; got != m.createAvailability() {
		t.Errorf("availability().Create = %+v differs from createAvailability() = %+v", got, m.createAvailability())
	}

	next, cmd := press(t, m, keymap.New)

	if next.form == nil {
		t.Fatal("N did not open the form")
	}
	for _, msg := range quickMsgs(cmd) {
		if _, started := msg.(jobs.StartMsg); started {
			t.Error("N started a creation: the confirmation is the button of the form")
		}
	}
	if got := next.footer.Text(); got != "" {
		t.Errorf("opening the form said %q", got)
	}
}

// The tool that did not answer and the version that was not tested do not block (OC-61a, D14): the form opens,
// and what is known is said (the header, the notice).
func TestNIsLitForAToolThatDidNotAnswerAndForAnUntestedVersion(t *testing.T) {
	for name, p := range map[string]cluster.Prerequisites{
		"a tool that did not answer": prereqWithDetectError(cluster.NewError(cluster.ClassUnknown, cluster.OpDetect, cluster.Name{}, "", nil)),
		"a version that was not tested": cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: formCaps(), Detected: true,
			Tool: cluster.Tool{Path: toolPath, Version: untestedVersion}}),
	} {
		t.Run(name, func(t *testing.T) {
			m := readyWith(t, config.Default(), formBackend(), p)
			if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
				t.Error("N is greyed")
			}
			if next, _ := press(t, m, keymap.New); next.form == nil {
				t.Errorf("N did not open the form (footer %q)", next.footer.Text())
			}
		})
	}
}

// A backend that declares no creation keeps the sentence: it is what is left of "not offered".
func TestNIsGreyedForABackendThatDoesNotCreate(t *testing.T) {
	caps := formCaps()
	caps.Operations = []cluster.Operation{cluster.OpDetect, cluster.OpList}
	fake := clustertest.New()
	fake.Caps = caps
	p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: caps, Detected: true, Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
	m := readyWith(t, config.Default(), fake, p)

	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
		t.Error("N is lit for a backend that cannot create")
	}
	next, _ := press(t, m, keymap.New)
	if got := next.footer.Text(); got != cluster.ReasonCreateNotOffered || next.form != nil {
		t.Errorf("footer = %q, form open %v, want the sentence and no form", got, next.form != nil)
	}
}

// The keys of the list do not change when the form opens or closes: the form replaces them and says so
// (Rule 130 covers the state of a key, not a mode, and the form has its own three).
func TestTheShortcutKeysOfTheListDoNotChange(t *testing.T) {
	m, _ := ready(t, config.Default(), rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
	before := testutil.ShortcutKeys(m.GetShortcuts())

	m = openedChecked(t, m)
	m, _ = press(t, m, "esc")

	if after := testutil.ShortcutKeys(m.GetShortcuts()); len(after) != len(before) {
		t.Errorf("keys %v after the form, were %v", after, before)
	}
	for i, k := range testutil.ShortcutKeys(m.GetShortcuts()) {
		if k != before[i] {
			t.Errorf("key %d is %q after the form, was %q", i, k, before[i])
		}
	}
}

// While the form is open the keys of the list are not the form's: D and Y are text in Name.
func TestTheListKeysAreTextInTheForm(t *testing.T) {
	m, _ := ready(t, config.Default(), rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
	m = openedChecked(t, m)
	m = retyped(t, m, "")
	m = typeText(t, m, "DY")
	if got := nameValue(t, m); got != "DY" {
		t.Errorf("Name = %q, want DY: D and Y are keys of the list and text of the form", got)
	}
	if got := m.footer.Text(); got != "" {
		t.Errorf("a key of the list refused itself inside the form: %q", got)
	}
}
