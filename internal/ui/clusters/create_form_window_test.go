package clusters

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), step 13 of the amended plan, the window (G9 restated, UX review R4, A6). The body
// is taller than an 80x24 terminal gives it, so the form shows a window of it that follows the focus and
// says, in text, what it hides. The contract the router relies on:
//
//   - a body that fits is returned whole, with no padding (the router fills the rest of the frame);
//   - a body that does not fit is returned as exactly `height` lines, where `height` is the height of the
//     last tea.WindowSizeMsg; a hint REPLACES a line of the window, it is never added to it;
//   - the hint of the top is "<IconArrowUp> Profile, Workers, Kubernetes, Routing and Name above" when the Name line is hidden above,
//     else "<IconArrowUp> More above"; the hint of the bottom is "<IconArrowDown> <n> warnings and Create
//     below" (also "1 warning and", "Create below") when the Warnings header is hidden below
//     and the checks are back, else "<IconArrowDown> More below"; both are indented by 2;
//   - below a height of 3 there is no hint, only a window that shows the line of the focus;
//   - a key other than pgup and pgdown leaves the focus in the window; pgup and pgdown scroll by one window
//     without moving the focus; enter on a field that is out of sight only brings it back (a barrier is
//     never crossed blind).

// longWarning is a warning of 100 characters: two lines at every width of these tests.
func longWarning(i int) cluster.Warning {
	text := fmt.Sprintf("Warning %d of the profile says something that has to wrap on to a second line of the form ", i)
	return cluster.Warning{Text: strings.TrimSpace(text + strings.Repeat("because ", 4))[:100]}
}

// windowed is the form of cfgCI at width x height, with the checks back (n warnings for the default
// profile) or not (checking).
func windowed(t *testing.T, width, height, warnings int, checking bool) Model {
	t.Helper()
	m, _ := ready(t, cfgCI())
	m = feed(t, m, testutil.Resize(width, height))
	m, cmd := formOpened(t, m)
	if checking {
		return m
	}
	msg := checksOf(t, cmd)
	var mine []cluster.Warning
	for i := range warnings {
		mine = append(mine, longWarning(i))
	}
	return feed(t, m, withWarnings(msg, mine, nil))
}

func resized(t *testing.T, m Model, width, height int) Model {
	t.Helper()
	return feed(t, m, testutil.Resize(width, height))
}

func upHint(l string) bool   { return strings.Contains(l, theme.IconArrowUp) }
func downHint(l string) bool { return strings.Contains(l, theme.IconArrowDown) }

func TestTheBodyScrollsToShowTheWarningsAndTheButton(t *testing.T) {
	m := windowed(t, 80, 11, 4, false)
	m = atButton(t, m)

	lines := bodyOf(m)
	if len(lines) != 11 {
		t.Fatalf("%d lines at height 11, want exactly 11 (a hint replaces a line, it never adds one)", len(lines))
	}
	if !strings.Contains(lines[10], "Create anyway") {
		t.Errorf("last line = %q, want the button: with the focus on it the window is at the bottom", lines[10])
	}
	if want := theme.IconArrowUp + " Profile, Workers, Kubernetes, Routing and Name above"; strings.TrimSpace(lines[0]) != want || !strings.HasPrefix(lines[0], "  ") {
		t.Errorf("first line = %q, want %q indented by 2", lines[0], want)
	}

	// Taller, the header of the warnings is in the window too.
	m = resized(t, m, 80, 16)
	if !strings.Contains(flat(m), theme.IconWarning+" Warnings (4)") {
		t.Errorf("at height 16 the window does not hold the header of the warnings:\n%s", bodyText(m))
	}
	if got := len(bodyOf(m)); got != 16 {
		t.Errorf("%d lines at height 16, want 16", got)
	}

	// pgup scrolls and the focus stays on the button.
	m = resized(t, m, 80, 11)
	before := bodyText(m)
	m, _ = press(t, m, "pgup")
	if bodyText(m) == before {
		t.Error("pgup did not scroll")
	}
	if strings.Contains(buttonLine(m), "Create anyway") {
		t.Error("the button is still in the last line after pgup: the window did not move")
	}
	for range 6 { // enough pages to be back at the bottom
		m, _ = press(t, m, "pgdown")
	}
	if !strings.Contains(buttonLine(m), "Create anyway") || focusIs(t, m) != "button" {
		t.Errorf("after pgup and pgdown the focus is %s, last line %q: scrolling must not move the focus", focusIs(t, m), buttonLine(m))
	}

	// The Name field is in the window when it has the focus.
	m = atName(t, resized(t, m, 80, 11))
	if _, ok := lineHolding(m, theme.IconCircleSmall+" Name"); !ok {
		t.Errorf("the Name line is not in the window when Name has the focus:\n%s", bodyText(m))
	}
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
	if _, ok := lineHolding(m, theme.IconCircleSmall+" Profile"); !ok {
		t.Errorf("the Profile line is not in the window when Profile has the focus:\n%s", bodyText(m))
	}
}

func TestTheBodyShowsAHintWhenItScrolls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		warnings int
		checking bool
		want     string
	}{
		{"four warnings", 4, false, theme.IconArrowDown + " 4 warnings and Create below"},
		{"two warnings", 2, false, theme.IconArrowDown + " 2 warnings and Create below"},
		{"one warning", 1, false, theme.IconArrowDown + " 1 warning and Create below"},
		{"no warning", 0, false, theme.IconArrowDown + " Create below"},
		{"the checks are not back", 0, true, theme.IconArrowDown + " More below"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := windowed(t, 80, 11, tc.warnings, tc.checking)
			m = atName(t, m)
			lines := bodyOf(m)
			if len(lines) != 11 {
				t.Fatalf("%d lines, want 11", len(lines))
			}
			if got := lines[10]; strings.TrimSpace(got) != tc.want || !strings.HasPrefix(got, "  ") {
				t.Errorf("last line = %q, want %q indented by 2", got, tc.want)
			}
			if upHint(lines[0]) {
				t.Errorf("first line = %q: nothing is hidden above when the focus is on Name and the window is at the top", lines[0])
			}
		})
	}

	t.Run("a body that fits has no hint and no padding", func(t *testing.T) {
		m := windowed(t, 120, 40, 0, false)
		for _, l := range bodyOf(m) {
			if upHint(l) || downHint(l) {
				t.Errorf("a hint on a body that fits: %q", l)
			}
		}
		if got := len(bodyOf(m)); got >= 40 {
			t.Errorf("%d lines at height 40: a body that fits is returned whole, not padded", got)
		}
	})
	t.Run("the hints are words and the theme's icons", func(t *testing.T) {
		m := windowed(t, 80, 11, 4, false)
		m = atButton(t, m)
		for _, l := range bodyOf(m) {
			if strings.ContainsAny(l, "↑↓") {
				t.Errorf("a hint uses the arrow characters of the key names (↑↓): %q", l)
			}
		}
	})
}

func TestEnterOnAButtonOutOfSightOnlyBringsItBack(t *testing.T) {
	m := windowed(t, 80, 11, 4, false)
	m = atButton(t, m)
	for range 6 {
		m, _ = press(t, m, "pgup")
	}
	if strings.Contains(buttonLine(m), "Create anyway") {
		t.Fatal("setup: the button is still in sight after six pgup")
	}

	m, _, started := submitted(t, m)

	if started {
		t.Fatal("enter created a cluster while the button was out of sight: a barrier is never crossed blind")
	}
	if !strings.Contains(buttonLine(m), "Create anyway") {
		t.Errorf("last line = %q, want the button brought back into the window", buttonLine(m))
	}
	if m.form == nil {
		t.Fatal("the form closed")
	}
	if _, _, started = submitted(t, m); !started {
		t.Error("the second enter, on the button in sight, did not create")
	}
}

// A6: for every size, every number of warnings and every stop, the line of the focus is in the window and
// the hints say the truth.
func TestTheWindowShowsTheFocusAndItsHints(t *testing.T) {
	for _, width := range []int{80, 120, 200} {
		for _, warnings := range []int{0, 1, 4} {
			for _, checking := range []bool{false, true} {
				base := windowed(t, width, 500, warnings, checking)
				for _, stop := range []string{"profile", "workers", "kubernetes", "routing", "name", "button"} {
					at := pressEach(t, base, "up", "up", "up", "up", "up", "up", "up", "up")
					at = downTo(t, at, stop)
					full := bodyOf(resizedKeepingFocus(t, at, width, 500, stop))
					nameAt := slices.IndexFunc(full, func(l string) bool { return strings.Contains(l, "Name "+theme.IconChevronRight) })
					headerAt := slices.IndexFunc(full, func(l string) bool {
						return strings.Contains(l, "Warnings (") || strings.Contains(l, "Checking the profile...")
					})
					if headerAt < 0 && warnings == 0 { // no section: its place is the button's
						headerAt = len(full) - 1
					}
					if nameAt < 0 || headerAt < 0 {
						t.Fatalf("setup: no Name line (%d) or header of the warnings (%d) in the full body:\n%s", nameAt, headerAt, strings.Join(full, "\n"))
					}
					for height := 1; height <= 25; height++ {
						label := fmt.Sprintf("width %d, %d warnings, checking %v, focus %s, height %d", width, warnings, checking, stop, height)
						checkWindow(t, label, resizedKeepingFocus(t, at, width, height, stop), full, nameAt, headerAt, height, stop, warnings, checking)
					}
				}
			}
		}
	}
}

// resizedKeepingFocus is a resize followed by a key that leaves the focus where it is, so the window is set
// the way a user's last key sets it (pgup and pgdown are the only keys that do not follow the focus).
func resizedKeepingFocus(t *testing.T, m Model, width, height int, stop string) Model {
	t.Helper()
	m = feed(t, m, testutil.Resize(width, height))
	switch stop {
	case "profile":
		m, _ = press(t, m, "up")
	case "workers", "kubernetes", "routing", "name":
		m = pressEach(t, m, "down", "up")
	default:
		m, _ = press(t, m, "down")
	}
	return m
}

func checkWindow(t *testing.T, label string, m Model, full []string, nameAt, headerAt, height int, stop string, warnings int, checking bool) {
	t.Helper()
	got := bodyOf(m)
	if len(full) <= height {
		if !slices.Equal(got, full) {
			t.Errorf("%s: a body that fits (%d lines) was not returned whole:\n%s", label, len(full), strings.Join(got, "\n"))
		}
		return
	}
	if len(got) != height {
		t.Errorf("%s: %d lines, want exactly %d", label, len(got), height)
		return
	}
	if height < 3 {
		for _, l := range got {
			if upHint(l) || downHint(l) {
				t.Errorf("%s: a hint under a height of 3: %q", label, l)
			}
		}
	}
	// The focus is in the window, and it is no hint.
	var focusLine string
	switch stop {
	case "profile":
		focusLine = theme.IconCircleSmall + " Profile"
	case "workers":
		focusLine = theme.IconCircleSmall + " Workers"
	case "kubernetes":
		focusLine = theme.IconCircleSmall + " Kubernetes"
	case "routing":
		focusLine = theme.IconCircleSmall + " Routing"
	case "name":
		focusLine = theme.IconCircleSmall + " Name"
	}
	if focusLine != "" {
		found := false
		for _, l := range got {
			found = found || (strings.Contains(l, focusLine) && !upHint(l) && !downHint(l))
		}
		if !found {
			t.Errorf("%s: the line of the focus (%q) is not in the window:\n%s", label, focusLine, strings.Join(got, "\n"))
		}
	} else if l := got[len(got)-1]; !strings.Contains(l, "Create") && !strings.Contains(l, "Checking the profile...") || downHint(l) {
		t.Errorf("%s: the focus is on the button and the last line is %q", label, l)
	}

	if height < 3 {
		return
	}
	// The hints say the truth: find where the content of the window sits in the whole body.
	content := got
	up, down := upHint(got[0]), downHint(got[len(got)-1])
	if up {
		content = content[1:]
	}
	if down {
		content = content[:len(content)-1]
	}
	var starts []int
	for s := 0; s+len(content) <= len(full); s++ {
		if slices.Equal(full[s:s+len(content)], content) {
			starts = append(starts, s)
		}
	}
	if len(starts) == 0 {
		t.Errorf("%s: the content of the window is not a run of the body:\n%s", label, strings.Join(got, "\n"))
		return
	}
	anyAbove, anyAtTop := slices.ContainsFunc(starts, func(s int) bool { return s > 0 }), slices.Contains(starts, 0)
	if up && !anyAbove {
		t.Errorf("%s: a hint above while the window is at the top", label)
	}
	if !up && !anyAtTop {
		t.Errorf("%s: content is hidden above and nothing says so:\n%s", label, strings.Join(got, "\n"))
	}
	hiddenBelow := func(s int) bool { return s+len(content) < len(full) }
	if down && !slices.ContainsFunc(starts, hiddenBelow) {
		t.Errorf("%s: a hint below while the window is at the bottom", label)
	}
	if !down && !slices.ContainsFunc(starts, func(s int) bool { return !hiddenBelow(s) }) {
		t.Errorf("%s: content is hidden below and nothing says so", label)
	}
	if stop == "button" && down {
		t.Errorf("%s: the focus is on the button and the window is not at the bottom", label)
	}
	if up {
		got0 := strings.TrimSpace(got[0])
		if !slices.ContainsFunc(starts, func(s int) bool {
			want := theme.IconArrowUp + " More above"
			if nameAt < s {
				want = theme.IconArrowUp + " Profile, Workers, Kubernetes, Routing and Name above"
			}
			return got0 == want
		}) {
			t.Errorf("%s: first line = %q: it must say the Name line is above when it is, and More above when it is not", label, got0)
		}
	}
	if down {
		hint := strings.TrimSpace(got[len(got)-1])
		headerBelow := !slices.ContainsFunc(starts, func(s int) bool { return headerAt < s+len(content) })
		if headerBelow {
			var want string
			switch {
			case checking:
				want = theme.IconArrowDown + " More below"
			case warnings == 0:
				want = theme.IconArrowDown + " Create below"
			case warnings == 1:
				want = theme.IconArrowDown + " 1 warning and Create below"
			default:
				want = theme.IconArrowDown + fmt.Sprintf(" %d warnings and Create below", warnings)
			}
			if hint != want {
				t.Errorf("%s: last line = %q, want %q", label, hint, want)
			}
		} else if hint != theme.IconArrowDown+" More below" {
			t.Errorf("%s: last line = %q, want More below (the header of the warnings is in the window)", label, hint)
		}
	}
}
