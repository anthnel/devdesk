package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-47 (DEVDESK-858) criterion 5: on a terminal of 24 lines the launch form, which
// now has twice the fields, is still usable: every stop of the ↑↓ walk shows where
// the focus is, and the Launch button at the bottom can be reached and is on screen
// when it has the focus.
//
// At 80x24 the router leaves the view 11 lines (8 of header, the title line, the
// bottom border, 2 of footer; measured on the current code). The router's viewport
// does not scroll with the focus, so a form that draws more than that is cut at the
// bottom and its last fields can never be seen: the form must show a window that
// follows the focus, or group its sections so that they fit. Which one is the
// coder's choice; this test reads the screen only, and names no field and no layout.
//
// The test is red on the current code, before any new field: the form is already
// about 40 lines tall.

// launchBody returns the rows between the viewport's top border and its bottom border.
func launchBody(t *testing.T, a *App) []string {
	t.Helper()
	lines := strings.Split(ansi.Strip(a.Render()), "\n")
	top, bottom := -1, -1
	for i, l := range lines {
		switch {
		case top < 0 && strings.HasPrefix(l, "┌") && strings.Contains(l, "Launch Container"):
			top = i
		case top >= 0 && strings.HasPrefix(l, "└"):
			bottom = i
		}
	}
	if top < 0 || bottom < 0 {
		t.Fatalf("the launch form is not framed on screen:\n%s", strings.Join(lines, "\n"))
	}
	return lines[top+1 : bottom]
}

func hasFocusMarker(body []string) bool {
	for _, l := range body {
		if strings.Contains(strings.TrimLeft(strings.Trim(l, "│ "), " "), theme.IconCircleSmall+" ") {
			return true
		}
	}
	return false
}

func hasLaunchButton(body []string) bool {
	for _, l := range body {
		if strings.Contains(l, "Launch") {
			return true
		}
	}
	return false
}

func openLaunchFormAt24Lines(t *testing.T) *App {
	t.Helper()
	a := ociRouter(t)
	a.width, a.height = 80, 24
	a.resize(80, 24)
	a.Update(ociresources.ImageExposedPortsMsg{ImageName: "nginx:1.27", Ports: []string{"80/tcp"}})
	return a
}

// From the first field, ↑ wraps to the Launch button: it must be on screen.
func TestTheLaunchButtonIsReachableAndVisibleOnA24LineTerminal(t *testing.T) {
	a := openLaunchFormAt24Lines(t)

	feedKey(t, a, testutil.Key("up"))

	body := launchBody(t, a)
	if !hasLaunchButton(body) {
		t.Errorf("the Launch button is not on screen when it has the focus (80x24):\n%s", strings.Join(body, "\n"))
	}
}

// Every stop of a whole turn of ↓ shows its focus: a row with the marker, or, on the
// button, the button itself. A stop whose row is cut off leaves the user typing blind.
func TestEveryStopOfTheLaunchFormShowsItsFocusOnA24LineTerminal(t *testing.T) {
	a := openLaunchFormAt24Lines(t)

	first := strings.Join(launchBody(t, a), "\n")
	stops := 0
	for i := 0; i < 80; i++ {
		body := launchBody(t, a)
		if !hasFocusMarker(body) && !hasLaunchButton(body) {
			t.Fatalf("stop %d: no row of the form carries the focus marker and the button is not shown (80x24):\n%s",
				i, strings.Join(body, "\n"))
		}
		feedKey(t, a, testutil.Key("down"))
		stops++
		if strings.Join(launchBody(t, a), "\n") == first {
			break
		}
	}
	if stops < 8 {
		t.Errorf("a whole turn of ↓ took %d stops, want at least the 12 stops of the current form plus the new ones", stops)
	}
}
