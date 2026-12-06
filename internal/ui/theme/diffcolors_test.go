package theme

import (
	"image/color"
	"math"
	"testing"
)

// The backgrounds of a two-column diff. An added line is green and a removed line red, as in an
// editor; the characters that changed inside each are the same hue, more saturated. Text on them is
// ColorText, so it has to stay readable on all four, and each tint has to be seen against the surface
// under it: a tint nobody can see, or one that reads violet, is no tint, and the sign in the text is
// then the only thing left.

const (
	diffTextContrast = 4.5 // WCAG AA, normal text
	// The hue ranges, in HSL degrees: green, and red (which wraps through 0).
	greenFrom, greenTo = 90.0, 160.0
	redFrom, redTo     = 340.0, 20.0
	// The distances, CIE76: a tint from the surface under it, and an added tint from a removed one.
	diffMinDistance = 10.0
	// The chroma, CIE76 C*, below which a tint reads as grey.
	diffMinLineChroma, diffMinChangedChroma = 8.0, 14.0
)

// solarizedLight is the one theme with no headroom: its text is 4.9:1 on its own background, so a
// tint that keeps 4.5:1 is pale. Its floors are softer, and only its floors: the hue ranges and the
// distance between an added and a removed tint are the same as everywhere.
const solarizedLight = "solarized-light"

func tintsOf(added bool) (line, changed color.Color) {
	if added {
		return ColorDiffAdded, ColorDiffAddedChanged
	}
	return ColorDiffDeleted, ColorDiffDeletedChanged
}

func hueOf(t *testing.T, c color.Color) float64 {
	t.Helper()
	h, _, _, ok := hslOf(c)
	if !ok {
		t.Fatalf("%v has no hue", c)
	}
	return h
}

func chromaOf(t *testing.T, c color.Color) float64 {
	t.Helper()
	lab, err := hexToLab(c)
	if err != nil {
		t.Fatal(err)
	}
	return math.Hypot(lab[1], lab[2])
}

func inGreen(h float64) bool { return h >= greenFrom && h <= greenTo }
func inRed(h float64) bool   { return h >= redFrom || h <= redTo }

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
				t.Errorf("theme %s declares no %s: it would fall back to a tint of its background's lightness", name, key)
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

// An added line is green and a removed line red, on every theme: not the theme's own OK and error
// colours, which are a pink error on several of them and would give a violet removal.
func TestAddedTintsAreGreenAndRemovedTintsAreRedOnEveryTheme(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		for _, added := range []bool{true, false} {
			line, changed := tintsOf(added)
			for what, c := range map[string]color.Color{"line": line, "characters": changed} {
				h := hueOf(t, c)
				if added && !inGreen(h) || !added && !inRed(h) {
					t.Errorf("theme %s: the %s tint of an added=%v line is %s, hue %.0f", name, what, added, Hex(c), h)
				}
			}
		}
	})
}

func TestADiffTintShowsItsHueAndTheChangedCharactersShowItMore(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		minLine, minChanged := diffMinLineChroma, diffMinChangedChroma
		if name == solarizedLight {
			minLine, minChanged = 5.0, 8.0
		}
		for _, added := range []bool{true, false} {
			line, changed := tintsOf(added)
			cl, cc := chromaOf(t, line), chromaOf(t, changed)
			if cl < minLine || cc < minChanged {
				t.Errorf("theme %s (added=%v): chroma %.1f of the line %s and %.1f of the characters %s, want >= %.0f and >= %.0f",
					name, added, cl, Hex(line), cc, Hex(changed), minLine, minChanged)
			}
			if cc <= cl {
				t.Errorf("theme %s (added=%v): the changed characters (chroma %.1f) are no stronger than the line (%.1f)", name, added, cc, cl)
			}
			if d := math.Abs(hueOf(t, line) - hueOf(t, changed)); d > 8 {
				t.Errorf("theme %s (added=%v): the line and its characters are %.0f degrees of hue apart", name, added, d)
			}
		}
	})
}

func TestADiffTintIsToldFromTheSurfaceUnderItAndAddedFromRemoved(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		// the characters against their line: solarized light has no room for more than 3
		minChanged := diffMinDistance
		if name == solarizedLight {
			minChanged = 3.0
		}
		for _, p := range []struct {
			what        string
			under, tint color.Color
			min         float64
		}{
			{"added line on the background", ColorBackground, ColorDiffAdded, diffMinDistance},
			{"removed line on the background", ColorBackground, ColorDiffDeleted, diffMinDistance},
			{"added characters on the added line", ColorDiffAdded, ColorDiffAddedChanged, minChanged},
			{"removed characters on the removed line", ColorDiffDeleted, ColorDiffDeletedChanged, minChanged},
			{"added line against the removed line", ColorDiffDeleted, ColorDiffAdded, diffMinDistance},
			{"added characters against the removed characters", ColorDiffDeletedChanged, ColorDiffAddedChanged, diffMinDistance},
		} {
			d, err := ColorDistance(p.under, p.tint)
			if err != nil {
				t.Fatalf("theme %s: %s: %v", name, p.what, err)
			}
			if d < p.min {
				t.Errorf("theme %s: %s are %.1f apart (%s and %s), want >= %.1f",
					name, p.what, d, Hex(p.under), Hex(p.tint), p.min)
			}
		}
	})
}

// A theme written before the keys existed still draws a diff, green and red, in tints of its own
// background's lightness. Its text contrast is not promised (nothing searched it for that theme): the
// shipped themes declare theirs.
func TestAThemeWithoutDiffKeysFallsBackOnAGreenAndARedOfItsOwnLightness(t *testing.T) {
	for name, th := range shippedThemes(t) {
		clone := *th
		clone.DiffAdded, clone.DiffDeleted, clone.DiffAddedChanged, clone.DiffDeletedChanged = "", "", "", ""
		withTheme(t, &clone)
		for _, added := range []bool{true, false} {
			line, changed := tintsOf(added)
			for _, c := range []color.Color{line, changed} {
				if h := hueOf(t, c); added && !inGreen(h) || !added && !inRed(h) {
					t.Errorf("theme %s: the fallback %s (added=%v) has hue %.0f", name, Hex(c), added, h)
				}
			}
			if d, _ := ColorDistance(ColorBackground, line); d < diffMinDistance/2 {
				t.Errorf("theme %s: the fallback line %s is %.1f from the background", name, Hex(line), d)
			}
		}
		if d, _ := ColorDistance(ColorDiffAdded, ColorDiffDeleted); d < diffMinDistance {
			t.Errorf("theme %s: the fallback paints an added and a removed line %.1f apart", name, d)
		}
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

func TestHSLRoundTripsAndATintKeepsItsHue(t *testing.T) {
	for _, hue := range []float64{0, 60, 130, 200, 280, 330} {
		c := hslColor(hue, 0.5, 0.4)
		h, s, l, ok := hslOf(c)
		if !ok || math.Abs(h-hue) > 2 || math.Abs(s-0.5) > 0.02 || math.Abs(l-0.4) > 0.01 {
			t.Errorf("hsl(%v, .5, .4) = %s reads back as %.0f %.2f %.2f", hue, Hex(c), h, s, l)
		}
	}
	if got := diffTint(ColorBackground, 130, 0.4, 0.07); got == nil || !inGreen(hueOf(t, got)) {
		t.Errorf("a tint of hue 130 reads %v", got)
	}
}
