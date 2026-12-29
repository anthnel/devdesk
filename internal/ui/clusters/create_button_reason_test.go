package clusters

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// DEVDESK-1094, step 3: a greyed Create says why, in a dim note under the button, in addition to the footer;
// with the focus on it, the button stays in the window.

// buttonAt is the index of the line of the button in a rendered body, -1 when it is out of the window. The
// button is recognized by its rendering, so a footer sentence or a hint that says "Create" is not taken.
func buttonAt(rendered []string) int {
	return slices.IndexFunc(rendered, func(l string) bool {
		for _, label := range []string{"Create", "Create anyway", msgCheckingLabel} {
			for _, focused := range []bool{false, true} {
				for _, variant := range []string{"primary", "disabled"} {
					if strings.Contains(l, theme.RenderButton(label, focused, variant)) {
						return true
					}
				}
			}
		}
		return false
	})
}

// underButton is the lines after the button, raw.
func underButton(t *testing.T, m Model) []string {
	t.Helper()
	lines := strings.Split(m.Render(), "\n")
	i := buttonAt(lines)
	if i < 0 {
		t.Fatalf("the button is not on screen:\n%s", bodyText(m))
	}
	return lines[i+1:]
}

// wantReasonUnderButton checks that what follows the button is the reason, whole, in the dim tone.
func wantReasonUnderButton(t *testing.T, m Model, reason string) {
	t.Helper()
	dim := foregroundOf(lipgloss.NewStyle().Foreground(theme.ColorDim))
	var words []string
	for _, l := range underButton(t, m) {
		text := stripped(l)
		if upHint(text) || downHint(text) || strings.TrimSpace(text) == "" {
			continue
		}
		if !strings.Contains(l, dim) {
			t.Errorf("a line of the reason is not dim: %q", text)
		}
		words = append(words, strings.Fields(text)...)
	}
	if got, want := strings.Join(words, " "), strings.Join(strings.Fields(reason), " "); got != want {
		t.Errorf("under the button: %q, want the reason %q:\n%s", got, want, bodyText(m))
	}
}

func wantNothingUnderButton(t *testing.T, m Model) {
	t.Helper()
	for _, l := range underButton(t, m) {
		if text := strings.TrimSpace(stripped(l)); text != "" {
			t.Errorf("a line follows the button: %q", text)
		}
	}
}

func TestAnInvalidPortIsSaidUnderTheButton(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = setPort(t, withGateway(t, m), "HTTP port", "0")
	reason := "HTTP port: " + cluster.ReasonRoutingPort

	// The note is there wherever the focus is: it says why the button is greyed.
	wantReasonUnderButton(t, m, reason)

	m, _ = press(t, focusOn(t, m, "Name"), "down")
	wantReasonUnderButton(t, m, reason)
	if got := m.footerStatus().Text; got != reason {
		t.Errorf("footer = %q, want it to keep the reason %q", got, reason)
	}

	m = setPort(t, m, "HTTP port", "18080")
	wantNothingUnderButton(t, m)
}

func TestARefusalOfTheProfileIsSaidUnderTheButton(t *testing.T) {
	useLane(t)
	useRegistryDirs(t, map[string]cluster.RegistryDirState{corpDir: cluster.RegistryDirMissing})
	fake := formBackend()
	fake.Caps = kubeCaps()
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true, Tool: fake.ToolResult})
	m := readyWith(t, configWith(registryProfile("mirror", corp(corpDir))), fake, prereq)
	m = feed(t, m, testutil.Resize(120, 100))
	m = atButton(t, pressEach(t, openedChecked(t, m), "right"))

	wantReasonUnderButton(t, m, cluster.ReasonRegistryDirMissing)
	if got := m.footerStatus().Text; got != cluster.ReasonRegistryDirMissing {
		t.Errorf("footer = %q, want it to keep the reason", got)
	}
}

func TestNothingFollowsAButtonThatIsNotGreyedByARefusal(t *testing.T) {
	for _, tc := range []struct {
		name     string
		warnings int
		checking bool
	}{
		{"available", 0, false},
		{"available with warnings", 2, false},
		{"the checks are out", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantNothingUnderButton(t, atButton(t, withChecks(t, tc.warnings, tc.checking)))
		})
	}
	t.Run("the checks are out and a port is invalid", func(t *testing.T) {
		m, _ := routingModel(t, config.Default(), cluster.HostFacts{})
		m, _ = formOpened(t, m)
		m = setPort(t, withGateway(t, m), "HTTP port", "0")
		wantNothingUnderButton(t, m)
	})
}

// greyedWithWarnings is the form with Gateway API, warnings warnings and an invalid HTTP port, the focus on
// Create, in a window that shows it whole.
func greyedWithWarnings(t *testing.T, width, warnings int) Model {
	t.Helper()
	m, _ := routingModel(t, config.Default(), cluster.HostFacts{})
	m = resized(t, m, width, 200)
	m, cmd := formOpened(t, m)
	var mine []cluster.Warning
	for i := range warnings {
		mine = append(mine, longWarning(i))
	}
	m = feed(t, m, withWarnings(checksOf(t, cmd), mine))
	m = setPort(t, withGateway(t, m), "HTTP port", "0")
	m, _ = press(t, focusOn(t, m, "Name"), "down")
	return m
}

func TestAGreyedButtonItsReasonAndTheNearestWarningFitAnOrdinaryTerminal(t *testing.T) {
	reason := "HTTP port: " + cluster.ReasonRoutingPort
	for _, width := range []int{80, 44} { // at 44 the reason wraps
		t.Run(fmt.Sprintf("width %d", width), func(t *testing.T) {
			full := greyedWithWarnings(t, width, 4)
			lines := bodyOf(full)
			button := buttonAt(strings.Split(full.Render(), "\n"))
			if button < 2 {
				t.Fatalf("setup: the button is at %d", button)
			}
			lastWarning := lines[button-2] // then a blank line, then the button

			m := resized(t, full, width, 24)
			m = pressEach(t, m, "down")

			wantReasonUnderButton(t, m, reason)
			if _, ok := lineHolding(m, lastWarning); !ok {
				t.Errorf("the last line of the warnings %q is not in the window:\n%s", lastWarning, bodyText(m))
			}
			if got := bodyOf(m); len(got) != 24 || downHint(got[len(got)-1]) {
				t.Errorf("want 24 lines and nothing hidden below:\n%s", bodyText(m))
			}
		})
	}
}

// At every height the focused button is in the window, even when the lines of the reason are more than the
// window can hold under it; and enter after a scroll only brings it back.
func TestTheFocusedGreyedButtonIsInTheWindowAtEveryHeight(t *testing.T) {
	for _, width := range []int{80, 44} {
		full := greyedWithWarnings(t, width, 4)
		for height := 1; height <= 25; height++ {
			m := pressEach(t, resized(t, full, width, height), "down")
			if buttonAt(strings.Split(m.Render(), "\n")) < 0 {
				t.Errorf("width %d, height %d: the focus is on the button and it is not in the window:\n%s", width, height, bodyText(m))
			}
		}
	}

	m := pressEach(t, resized(t, greyedWithWarnings(t, 80, 4), 80, 11), "down")
	for range 6 {
		m, _ = press(t, m, "pgup")
	}
	if buttonAt(strings.Split(m.Render(), "\n")) >= 0 {
		t.Fatal("setup: the button is still in sight after six pgup")
	}
	m, _, started := submitted(t, m)
	if started || m.form == nil {
		t.Fatal("a greyed Create started something or closed the form")
	}
	wantReasonUnderButton(t, m, "HTTP port: "+cluster.ReasonRoutingPort)
}
