package gitgraph

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33a (DEVDESK-935, D243), step 8: the key that shows the output of the hooks of a commit is a read. Its one reason, `No hook
// output yet`, is a fixed sentence of the registry at Warn, taken from the key table like the others, and the action is declared
// with it and with no command (nothing is started by showing text the view already holds).

func TestTheRegistryHoldsTheReasonOfTheHookOutputKey(t *testing.T) {
	e, ok := Lookup(CodeNoHookOutput)
	if !ok {
		t.Fatalf("%q is not in the registry", CodeNoHookOutput)
	}
	if !e.Fixed() || e.Level != components.LevelWarning || e.Format != keymap.GitReasonNoHookOutput {
		t.Errorf("entry = fixed %v level %v format %q, want a fixed Warn %q", e.Fixed(), e.Level, e.Format, keymap.GitReasonNoHookOutput)
	}
	got := e.Sample()
	if got.Text != "No hook output yet" || got.Availability().Enabled() {
		t.Errorf("the reason reads %q, available %v", got.Text, got.Availability().Enabled())
	}
	if checked, ok := got.Checked(); !ok || checked != got {
		t.Errorf("the reason does not survive Checked: %+v %v", checked, ok)
	}
}

func TestTheHookOutputActionIsDeclaredAsAReadWithItsOneReason(t *testing.T) {
	codes, ok := ActionRefusals(keymap.ActHookOutput)
	if !ok {
		t.Fatalf("%q has no declaration of what it can meet", keymap.ActHookOutput)
	}
	if !slices.Equal(codes, []Code{CodeNoHookOutput}) {
		t.Errorf("it can meet %v, want only %s: showing a text writes nothing, so no platform, audit or lock reason applies", codes, CodeNoHookOutput)
	}
	if runs, writes := ActionRuns(keymap.ActHookOutput); writes || len(runs) != 0 {
		t.Errorf("it declares commands %v: it starts none", runs)
	}
}
