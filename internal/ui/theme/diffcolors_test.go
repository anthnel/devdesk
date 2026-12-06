package theme

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
)

// The backgrounds of a two-column diff. Text on them is ColorText, so what has to hold is that it
// stays readable on all four, and that each is told from the surface under it: a tint nobody can
// see is no tint, and the sign in the text is then the only thing left.

const (
	diffTextContrast = 4.5 // WCAG AA, normal text
	// diffMinDistance is the least CIE76 distance between a tint and the surface under it. Solarized
	// light has no headroom: its text is 4.9:1 on its own background, so a tint that keeps 4.5:1 is at
	// most 3.5 away. The other themes are at 7 or more.
	diffMinDistance = 3.0
)

func diffBackgrounds() []struct {
	what string
	c    color.Color
} {
	return []struct {
		what string
		c    color.Color
	}{
		{"added line", ColorDiffAdded},
		{"removed line", ColorDiffDeleted},
		{"added characters", ColorDiffAddedChanged},
		{"removed characters", ColorDiffDeletedChanged},
	}
}

func TestEveryShippedThemeDeclaresItsFourDiffColours(t *testing.T) {
	for name, th := range shippedThemes(t) {
		for key, hex := range map[string]string{
			"diff_added": th.DiffAdded, "diff_deleted": th.DiffDeleted,
			"diff_added_changed": th.DiffAddedChanged, "diff_deleted_changed": th.DiffDeletedChanged,
		} {
			if hex == "" {
				t.Errorf("theme %s declares no %s: it would fall back to a tint of its background", name, key)
			}
		}
	}
}

func TestTextReachesItsContrastOnEveryDiffBackgroundOfEveryTheme(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		for _, bg := range diffBackgrounds() {
			r, err := ContrastRatio(ColorText, bg.c)
			if err != nil {
				t.Fatalf("theme %s: %s %q: %v", name, bg.what, bg.c, err)
			}
			if r < diffTextContrast {
				t.Errorf("theme %s: text %s on the %s %s is %.2f:1, want >= %.1f:1",
					name, Hex(ColorText), bg.what, Hex(bg.c), r, diffTextContrast)
			}
		}
	})
}

func TestADiffBackgroundIsToldFromTheSurfaceUnderIt(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		for _, p := range []struct {
			what        string
			under, tint color.Color
		}{
			{"added line on the background", ColorBackground, ColorDiffAdded},
			{"removed line on the background", ColorBackground, ColorDiffDeleted},
			{"added characters on the added line", ColorDiffAdded, ColorDiffAddedChanged},
			{"removed characters on the removed line", ColorDiffDeleted, ColorDiffDeletedChanged},
			{"added line against the removed line", ColorDiffDeleted, ColorDiffAdded},
		} {
			d, err := ColorDistance(p.under, p.tint)
			if err != nil {
				t.Fatalf("theme %s: %s: %v", name, p.what, err)
			}
			if d < diffMinDistance {
				t.Errorf("theme %s: %s are %.1f apart (%s and %s), want >= %.1f",
					name, p.what, d, Hex(p.under), Hex(p.tint), diffMinDistance)
			}
		}
	})
}

// A theme written before the keys existed still draws a diff, in tints of its own palette.
func TestAThemeWithoutDiffKeysFallsBackOnATintOfItsBackground(t *testing.T) {
	th := DefaultTheme()
	th.DiffAdded, th.DiffDeleted, th.DiffAddedChanged, th.DiffDeletedChanged = "", "", "", ""
	withTheme(t, th)
	for _, bg := range diffBackgrounds() {
		if d, _ := ColorDistance(ColorBackground, bg.c); d < diffMinDistance {
			t.Errorf("the fallback %s %s is %.1f from the background", bg.what, Hex(bg.c), d)
		}
	}
	if ColorDiffAdded == ColorDiffDeleted {
		t.Error("the fallback paints an added and a removed line alike")
	}
}

func TestADiffColourOfAThemeFileIsUsed(t *testing.T) {
	th := DefaultTheme()
	th.DiffAdded = "#123456"
	withTheme(t, th)
	if got := Hex(ColorDiffAdded); got != "#123456" {
		t.Errorf("added line = %s, want #123456", got)
	}
}

func TestBlendGoesFromTheBaseToTheOtherColour(t *testing.T) {
	base, over := lipgloss.Color("#000000"), lipgloss.Color("#c86432")
	for _, tc := range []struct {
		at   float64
		want string
	}{{0, "#000000"}, {1, "#c86432"}, {0.5, "#643219"}} {
		if got := Hex(blend(base, over, tc.at)); got != tc.want {
			t.Errorf("blend at %.1f = %s, want %s", tc.at, got, tc.want)
		}
	}
	if got := blend(lipgloss.NoColor{}, over, 0.5); got != (lipgloss.NoColor{}) {
		t.Errorf("a colour with no components was mixed: %v", got)
	}
}
