package cluster_test

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

func TestSteps(t *testing.T) {
	want := []struct {
		step cluster.Step
		text string
	}{
		{cluster.StepPreparingImage, "Preparing node image"},
		{cluster.StepStartingControlPlane, "Starting control plane"},
		{cluster.StepInstallingNetwork, "Installing network"},
		{cluster.StepWaiting, "Waiting for the cluster"},
	}
	got := cluster.Steps()
	if len(got) != len(want) {
		t.Fatalf("Steps() = %v, want %d steps", got, len(want))
	}
	seen := map[string]bool{}
	for i, w := range want {
		if got[i] != w.step {
			t.Errorf("Steps()[%d] = %d, want %d (in order)", i, got[i], w.step)
		}
		if text := w.step.String(); text != w.text {
			t.Errorf("Step(%d).String() = %q, want %q", w.step, text, w.text)
		}
		if seen[w.text] {
			t.Errorf("text %q is used twice", w.text)
		}
		seen[w.text] = true
	}
	if !slices.IsSorted(got) {
		t.Errorf("Steps() = %v, want increasing values", got)
	}
}

func TestAnUnknownStepHasNoText(t *testing.T) {
	for _, s := range []cluster.Step{0, -1, 99} {
		if text := s.String(); text != "" {
			t.Errorf("Step(%d).String() = %q, want empty", s, text)
		}
	}
}
