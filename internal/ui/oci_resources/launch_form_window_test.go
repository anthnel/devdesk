package ociresources

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-47 (DEVDESK-858) criterion 5, at the unit level: a form taller than the height
// the router gives it shows a window that follows the focus, at any height and with
// or without the preview column (width 120 is two columns, 80 is one).

func windowForm(width, height int) *LaunchForm {
	f := NewLaunchForm("api:v1", []string{"80/tcp", "443/tcp"}, []docker.Network{{Name: "bridge"}}, width)
	f.SetHeight(height)
	return f
}

// focusIsShown reports whether the view shows the focused row, or the Launch button
// when the button has the focus (it carries no marker).
func focusIsShown(f *LaunchForm) bool {
	lines := strings.Split(ansi.Strip(f.View()), "\n")
	if f.focusedField == f.fieldSubmit() {
		for _, l := range lines {
			if strings.Contains(l, "Launch") {
				return true
			}
		}
		return false
	}
	_, ok := focusedRow(f)
	return ok
}

func TestTheWindowFollowsTheFocusAtEveryStopWhateverTheHeightAndWidth(t *testing.T) {
	for _, width := range []int{80, 120} {
		for _, height := range []int{1, 2, 5, 11, 40} {
			f := windowForm(width, height)
			stops := f.fieldSubmit() + 1
			for _, key := range []string{"down", "up"} {
				for i := range stops + 1 { // one stop more than a turn: the wrap
					if !focusIsShown(f) {
						t.Fatalf("width %d height %d, stop %d going %s (field %d): the focus is not on screen:\n%s",
							width, height, i, key, f.focusedField, ansi.Strip(f.View()))
					}
					if n := len(strings.Split(f.View(), "\n")); n > height {
						t.Fatalf("width %d height %d: the view has %d lines, want at most the height", width, height, n)
					}
					f.Update(testutil.Key(key))
				}
			}
		}
	}
}

// Height 0 draws the whole form, as before the window existed: every field, the button.
func TestAFormWithoutAHeightIsDrawnWhole(t *testing.T) {
	f := windowForm(80, 0)

	view := ansi.Strip(f.View())

	for _, want := range append([]string{"Name", "Environment", "Additional ports", "Options", "Launch"}, limitsLabels...) {
		if !strings.Contains(view, want) {
			t.Errorf("the whole form does not show %q:\n%s", want, view)
		}
	}
}

// A height that holds the whole form shows it whole too, wherever the focus is.
func TestAFormThatFitsItsHeightIsNeverCut(t *testing.T) {
	f := windowForm(80, 200)
	f.Update(testutil.Key("up")) // the Launch button

	view := ansi.Strip(f.View())

	if !strings.Contains(view, "Environment") || !strings.Contains(view, "Launch") {
		t.Errorf("a form that fits was cut:\n%s", view)
	}
}

// ── A cache entry is judged before the input's sanitizer sees it ─────────────

// The cache file is the user's to edit. The text input quietly drops an escape and
// turns a newline into a space, which would make an invalid value look valid; a value
// outside its grammar leaves the field empty instead.
func TestACachedValueOutsideItsGrammarLeavesTheFieldEmpty(t *testing.T) {
	tests := []struct {
		name  string
		entry cache.LaunchOptionsEntry
	}{
		{"memory with an escape", cache.LaunchOptionsEntry{Memory: "512m\x1b"}},
		{"memory with a newline", cache.LaunchOptionsEntry{Memory: "512m\n"}},
		{"memory out of grammar", cache.LaunchOptionsEntry{Memory: "512M"}},
		{"cpus with a newline", cache.LaunchOptionsEntry{CPUs: "1\n5"}},
		{"cpus zero", cache.LaunchOptionsEntry{CPUs: "0"}},
		{"working dir with an escape", cache.LaunchOptionsEntry{WorkDir: "/app\x1b[0m"}},
		{"working dir with a bidirectional override", cache.LaunchOptionsEntry{WorkDir: "/a\u202eb"}},
		{"working dir with a zero-width space", cache.LaunchOptionsEntry{WorkDir: "/a\u200bb"}},
		{"working dir that is relative", cache.LaunchOptionsEntry{WorkDir: "app"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLimitsForm()
			f.ApplyCached(tt.entry)

			opts, ok := submitOpts(f)

			if !ok {
				t.Fatalf("the form is refused for a value it dropped: %+v", footerStatus(f))
			}
			if opts.Memory != "" || opts.CPUs != "" || opts.WorkDir != "" {
				t.Errorf("Opts = {memory %q, cpus %q, workdir %q}, want the invalid field left empty", opts.Memory, opts.CPUs, opts.WorkDir)
			}
		})
	}
}

func TestACachedValueInsideItsGrammarComesBack(t *testing.T) {
	f := newLimitsForm()
	f.ApplyCached(cache.LaunchOptionsEntry{Memory: "512m", CPUs: "1.5", WorkDir: "/opt/my app"})

	opts := limitsOpts(t, f)

	if opts.Memory != "512m" || opts.CPUs != "1.5" || opts.WorkDir != "/opt/my app" {
		t.Errorf("Opts = {memory %q, cpus %q, workdir %q}, want the cached values", opts.Memory, opts.CPUs, opts.WorkDir)
	}
}
