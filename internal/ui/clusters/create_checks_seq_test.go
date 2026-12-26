package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63a2 (DEVDESK-880), review finding 2 (security): the answer of the checks decides what the user is
// told before the button is live (a sensitive mount, an open port, an image that is not pinned). Its Seq
// restarted from 0 in every Model, so after the router rebuilt the views (a context switch, a saved
// configuration, a theme) a late answer of the old view, carrying Seq 1, was taken for the answer of the
// new view's first opening and replaced its warnings: a mount could pass with no Warn. An answer belongs to
// ONE opening of ONE form, whatever the model, and one that does not have an entry per profile of the form
// is not an answer to it.

// seqOf opens the form of a model, takes the Seq of the answer its Cmd carries and closes the form.
func seqOf(t *testing.T, m Model) (Model, int) {
	t.Helper()
	m, cmd := formOpened(t, m)
	seq := checksOf(t, cmd).Seq
	m, _ = press(t, m, "esc")
	if m.form != nil {
		t.Fatal("esc did not close the form")
	}
	return m, seq
}

func TestTwoOpeningsOfTheFormNeverShareASeq(t *testing.T) {
	seen := map[int]string{}
	take := func(label string, seq int) {
		t.Helper()
		if previous, dup := seen[seq]; dup {
			t.Errorf("%s was asked for with Seq %d, the Seq of %s: a late answer of one would be taken for the answer of the other", label, seq, previous)
		}
		seen[seq] = label
	}

	first, _ := ready(t, nil)
	var seq int
	first, seq = seqOf(t, first)
	take("the first opening of the first model", seq)
	_, seq = seqOf(t, first)
	take("the second opening of the first model", seq)

	// What the router does at a context switch, a saved configuration or a theme: New again.
	second, _ := ready(t, nil)
	second, seq = seqOf(t, second)
	take("the first opening of a rebuilt model", seq)
	_, seq = seqOf(t, second)
	take("the second opening of a rebuilt model", seq)

	third, _ := ready(t, nil)
	_, seq = seqOf(t, third)
	take("the first opening of a third model", seq)
}

func TestAnAnswerWithoutOneEntryPerProfileIsNotAnAnswer(t *testing.T) {
	cfg := configWith(profileNamed("ci", "control-plane")) // the default profile and this one: two entries
	for _, tc := range []struct {
		name     string
		warnings func(real [][][]cluster.Warning) [][][]cluster.Warning
	}{
		{"no entry at all", func([][][]cluster.Warning) [][][]cluster.Warning { return nil }},
		{"an empty list", func([][][]cluster.Warning) [][][]cluster.Warning { return [][][]cluster.Warning{} }},
		{"one entry short", func(real [][][]cluster.Warning) [][][]cluster.Warning { return real[:len(real)-1] }},
		{"one entry too many", func(real [][][]cluster.Warning) [][][]cluster.Warning { return append(real[:len(real):len(real)], nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := readyOn(t, cfg, formBackend())
			m, cmd := formOpened(t, m)
			real := checksOf(t, cmd)
			if len(real.Warnings) != 2 {
				t.Fatalf("setup: the real answer has %d entries, want 2", len(real.Warnings))
			}

			m = feed(t, m, ProfileChecksMsg{Seq: real.Seq, Warnings: tc.warnings(real.Warnings)})

			if m.form.checked() {
				t.Error("the form took an answer that does not cover its profiles: it would show 'No warnings' for a profile nobody checked")
			}
			if !strings.Contains(flat(m), msgCheckingLabel) {
				t.Errorf("the button no longer says it is checking:\n%s", bodyText(m))
			}
			if got := m.footerStatus(); got.Text != msgCheckingLabel {
				t.Errorf("the footer says %q, want %q until the real answer", got.Text, msgCheckingLabel)
			}

			// The answer that does cover them is still taken.
			m = feed(t, m, real)
			if !m.form.checked() {
				t.Error("the real answer was refused after a bad one")
			}
		})
	}
}
