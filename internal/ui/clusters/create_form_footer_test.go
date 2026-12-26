package clusters

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), step 13 of the amended plan: the button, the footer of the form and what the form
// says without colour (UX review R9, R11, A3, A5, A7). The footer of the form is derived on every render
// with no timer (Rule 128); a timed message of the form, when there is one, is drawn before it by
// FooterMessage.View, so this file reads footerStatus() and not the message.

// withChecks opens the form of two profiles (the default and ci) at a window that shows it whole and
// delivers n warnings for the default profile, or none of the answer when checking.
func withChecks(t *testing.T, n int, checking bool) Model {
	t.Helper()
	return windowed(t, 120, 100, n, checking)
}

func TestTheButtonSaysTheProfileIsBeingChecked(t *testing.T) {
	m := withChecks(t, 0, true)
	if l := buttonLine(m); !strings.Contains(l, "Checking the profile...") || strings.Contains(l, "Create") {
		t.Errorf("button = %q, want the label Checking the profile... and neither Create nor Create anyway", l)
	}
	if !strings.Contains(m.Render(), theme.RenderButton("Checking the profile...", false, "disabled")) {
		t.Error("the button is not drawn in the disabled style while the checks are out")
	}

	for _, tc := range []struct {
		warnings int
		want     string
		other    string
	}{{0, "Create", "anyway"}, {1, "Create anyway", ""}, {3, "Create anyway", ""}} {
		m = withChecks(t, tc.warnings, false)
		l := buttonLine(m)
		if !strings.Contains(l, tc.want) || strings.Contains(l, "Checking") || (tc.other != "" && strings.Contains(l, tc.other)) {
			t.Errorf("%d warnings: button = %q, want %q", tc.warnings, l, tc.want)
		}
		if !strings.Contains(m.Render(), theme.RenderButton(tc.want, false, "primary")) {
			t.Errorf("%d warnings: the button is not the live one", tc.warnings)
		}
	}
}

func TestTheFooterGivesTheWarningCountWhenTheButtonHasTheFocus(t *testing.T) {
	refused := func(t *testing.T) Model { // a name that is refused, the button focused
		m := withChecks(t, 2, false)
		m = atName(t, m)
		m = retyped(t, m, "A")
		m = atButton(t, m)
		m, _, _ = submitted(t, m)
		return m
	}
	for _, tc := range []struct {
		name  string
		model func(*testing.T) Model
		want  components.Status
		blink bool
	}{
		{"the checks are out", func(t *testing.T) Model { return atButton(t, withChecks(t, 0, true)) },
			components.Status{Text: "Checking the profile...", Activity: true}, true},
		{"two warnings", func(t *testing.T) Model { return atButton(t, withChecks(t, 2, false)) },
			components.Status{Text: "Create anyway — 2 warnings above", Level: components.LevelInfo}, false},
		{"one warning", func(t *testing.T) Model { return atButton(t, withChecks(t, 1, false)) },
			components.Status{Text: "Create anyway — 1 warning above", Level: components.LevelInfo}, false},
		{"no warning", func(t *testing.T) Model { return atButton(t, withChecks(t, 0, false)) },
			components.Status{Text: "Create — no warnings", Level: components.LevelInfo}, false},
		{"the focus is on Name", func(t *testing.T) Model { return atName(t, withChecks(t, 2, false)) }, components.Status{}, false},
		{"the focus is on Profile", func(t *testing.T) Model { return pressEach(t, withChecks(t, 2, false), "up", "up", "up", "up") }, components.Status{}, false},
		{"a name that was refused, the button still focused", refused,
			components.Status{Text: cluster.ReasonNameStart, Level: components.LevelError}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.model(t)
			st := m.footerStatus()
			if st.Text != tc.want.Text || st.Level != tc.want.Level || st.Activity != tc.want.Activity {
				t.Errorf("footerStatus() = %+v, want %+v", st, tc.want)
			}
			if got := footerLine(m); !strings.Contains(got, tc.want.Text) {
				t.Errorf("the rendered footer is %q, want %q", got, tc.want.Text)
			}
			if got := m.WantsBlink(); got != tc.blink {
				t.Errorf("WantsBlink() = %v, want %v: the dot must blink exactly when the footer shows one", got, tc.blink)
			}
		})
	}
}

// A footer that is derived is the same on every render, and a timer expiring does not remove it.
func TestTheFooterOfTheFormIsDerivedAndNeverExpires(t *testing.T) {
	m := atButton(t, withChecks(t, 2, false))
	before := footerLine(m)
	m = clearMessage(t, m)
	m = feed(t, m, components.ClearFooterMsg{ID: m.footer.ID() + 1})
	if got := footerLine(m); got != before || before == "" {
		t.Errorf("footer = %q after an expiry, was %q", got, before)
	}
}

// A3: everything the form says is said in words. Without a colour, the text alone carries the count of the
// warnings, the position among the profiles, the state of the checks, the error and the count at the button.
func TestTheFormSaysEverythingWithoutColour(t *testing.T) {
	cfg := configWith(profileNamed("ci", "control-plane"), profileNamed("big", "control-plane"))
	m, _ := ready(t, cfg)
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)

	before := stripped(m.Render()) + "\n" + stripped(m.RenderFooter(120))
	if !strings.Contains(before, "Checking the profile...") || !strings.Contains(before, "(1 of 3)") {
		t.Errorf("before the checks the text lacks the state of the checks or the position:\n%s", before)
	}

	msg := checksOf(t, cmd)
	msg = withWarnings(msg, []cluster.Warning{longWarning(0), longWarning(1)}, nil, nil)
	m = feed(t, m, msg)
	m = atButton(t, m)
	text := stripped(m.Render()) + "\n" + stripped(m.RenderFooter(120))
	for _, want := range []string{theme.IconWarning + " Warnings (2)", "(1 of 3)", "Create anyway — 2 warnings above", "Create anyway"} {
		if !strings.Contains(text, want) {
			t.Errorf("the form does not say %q in words:\n%s", want, text)
		}
	}

	// An invalid field is said in the footer and not only underlined.
	m = atName(t, m)
	m = retyped(t, m, "A")
	m = atButton(t, m)
	m, _, _ = submitted(t, m)
	if got := stripped(m.RenderFooter(120)); !strings.Contains(got, cluster.ReasonNameStart) {
		t.Errorf("the footer does not say why the name is refused: %q", got)
	}
}

// A5: the order of reading is the visual order is the order of the focus.
func TestTheLinesComeInFocusOrder(t *testing.T) {
	m := withChecks(t, 2, false)
	lines := bodyOf(m)
	indexOf := func(sub string) int {
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i
			}
		}
		t.Fatalf("no line holds %q:\n%s", sub, strings.Join(lines, "\n"))
		return -1
	}
	profile, name := indexOf("Profile "+theme.IconSelect), indexOf("Name "+theme.IconChevronRight)
	if workers := indexOf("Workers " + theme.IconSelect); workers <= profile || workers >= name {
		t.Errorf("Workers is at line %d, want it between Profile (%d) and Name (%d)", workers, profile, name)
	}
	block, warnings, button := indexOf("What will be created"), indexOf("Warnings (2)"), len(lines)-1
	if profile >= name || name >= block || block >= warnings || warnings >= button {
		t.Errorf("lines are in the order Profile %d, Name %d, What will be created %d, Warnings %d, button %d: the count of the warnings comes before them, the button after", profile, name, block, warnings, button)
	}
	if !strings.Contains(lines[button], "Create anyway") {
		t.Errorf("last line = %q, want the button", lines[button])
	}
	// First line: Rule 131, a blank line above the form.
	if strings.TrimSpace(lines[0]) != "" {
		t.Errorf("first line = %q, want it blank (Rule 131)", lines[0])
	}
}

// A1/A3: the warnings carry the warning colour AND an icon AND a count, never the colour alone, and the
// colour is the one the theme measured (ColorFooterWarn, TestEveryTextColourReachesItsContrastOnEveryTheme).
func TestTheWarningsAreDrawnInTheWarningColourWithAnIcon(t *testing.T) {
	m := withChecks(t, 2, false)
	warnInk := foregroundOf(lipgloss.NewStyle().Foreground(theme.ColorFooterWarn))
	dimInk := foregroundOf(lipgloss.NewStyle().Foreground(theme.ColorDim))
	if warnInk == "" || dimInk == "" || warnInk == dimInk {
		t.Fatalf("setup: the inks are %q and %q", warnInk, dimInk)
	}
	lines := strings.Split(m.Render(), "\n")
	header := -1
	for i, l := range lines {
		if strings.Contains(stripped(l), "Warnings (2)") {
			header = i
		}
	}
	if header < 0 {
		t.Fatal("no header of the warnings")
	}
	checked := 0
	for i := header; i < len(lines) && strings.TrimSpace(stripped(lines[i])) != ""; i++ {
		plain := stripped(lines[i])
		if !strings.Contains(lines[i], warnInk) {
			t.Errorf("a line of the warnings is not in the warning colour: %q", plain)
		}
		first := i == header || strings.HasPrefix(plain, "  "+theme.IconWarning+" ")
		if first && !strings.Contains(plain, theme.IconWarning) {
			t.Errorf("a warning starts with no icon: %q", plain)
		}
		checked++
	}
	if checked < 5 { // the header and two warnings of two lines
		t.Errorf("only %d lines of warnings were checked", checked)
	}
}

// G10 net: no text the form writes names the cluster tool: the body, the hints, the footer in every
// state, the shortcuts and the help. The path of the tool is data and is chosen neutral here.
func TestNoTextOfTheFormNamesTheTool(t *testing.T) {
	word := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)
	var surfaces []string
	add := func(m Model) {
		surfaces = append(surfaces, bodyText(m), stripped(m.RenderFooter(80)), stripped(m.RenderFooter(200)), m.GetTitle(), m.footerStatus().Text)
		for _, s := range m.GetShortcuts() {
			surfaces = append(surfaces, s.Key+" "+s.Description)
		}
	}
	for _, size := range [][2]int{{80, 24}, {120, 100}, {200, 50}} {
		for _, warnings := range []int{0, 2} {
			for _, checking := range []bool{false, true} {
				m := windowed(t, size[0], size[1], warnings, checking)
				add(m)
				add(atName(t, m))
				add(atButton(t, m))
			}
		}
	}
	refused := withChecks(t, 1, false)
	refused = retyped(t, atName(t, refused), "A")
	refused, _, _ = submitted(t, atButton(t, refused))
	add(refused)

	help := withChecks(t, 0, false).GetHelpContent()
	surfaces = append(surfaces, help.Title, help.Description)
	for _, kb := range help.KeyBindings {
		surfaces = append(surfaces, kb.Key, kb.Description)
	}
	for _, s := range help.Sections {
		surfaces = append(surfaces, s.Title, s.Body)
	}

	for _, s := range surfaces {
		if word.MatchString(s) {
			t.Errorf("a text of the form names the cluster tool: %q", s)
		}
	}
}
