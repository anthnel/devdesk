package theme

import (
	"image/color"
	"testing"
)

// The lane colours of the commit graph. Colour is never what says which lane is which (the shape
// of the stroke does), so these hold the two things a colour has to do: be seen on both surfaces a
// graph cell is drawn on, and be told from its neighbours.

const (
	laneMinContrast = 3.0  // WCAG non-text contrast
	laneMinDistance = 20.0 // CIE76 delta E, as the token colours
)

func laneColors() []color.Color {
	out := make([]color.Color, LaneColorCount)
	for i := range out {
		out[i] = LaneColor(uint32(i + 1))
	}
	return out
}

func TestEveryShippedThemeDeclaresItsEightLaneColours(t *testing.T) {
	for name, th := range shippedThemes(t) {
		for i, hex := range th.laneKeys() {
			if hex == "" {
				t.Errorf("theme %s declares no lane_%d: it would fall back to the palette", name, i+1)
			}
		}
	}
}

func TestLaneColorsReachNonTextContrastOnTheBackgroundAndTheSelectedRow(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		for i, c := range laneColors() {
			for _, bg := range []struct {
				what string
				c    color.Color
			}{{"background", ColorBackground}, {"selected row", ColorTableLineSelected}} {
				r, err := ContrastRatio(c, bg.c)
				if err != nil {
					t.Fatalf("theme %s: lane %d %q on %s %q: %v", name, i+1, c, bg.what, bg.c, err)
				}
				if r < laneMinContrast {
					t.Errorf("theme %s: lane %d %s on %s %s is %.2f:1, want >= %.1f:1",
						name, i+1, Hex(c), bg.what, Hex(bg.c), r, laneMinContrast)
				}
			}
		}
	})
}

func TestLaneColorsAreToldApartOnEveryTheme(t *testing.T) {
	eachShippedTheme(t, func(t *testing.T, name string) {
		colors := laneColors()
		for i := range colors {
			for j := i + 1; j < len(colors); j++ {
				d, err := ColorDistance(colors[i], colors[j])
				if err != nil {
					t.Fatalf("theme %s: lane %d vs %d: %v", name, i+1, j+1, err)
				}
				if d < laneMinDistance {
					t.Errorf("theme %s: lane %d %s and lane %d %s are %.1f apart, want >= %.0f",
						name, i+1, Hex(colors[i]), j+1, Hex(colors[j]), d, laneMinDistance)
				}
			}
		}
	})
}

func TestALaneKeepsItsColourAndTheNinthLaneReusesTheFirst(t *testing.T) {
	for lane := uint32(1); lane <= 3*LaneColorCount; lane++ {
		if LaneColor(lane) != LaneColor(lane+LaneColorCount) {
			t.Errorf("lane %d and lane %d differ: the palette is not cyclic", lane, lane+LaneColorCount)
		}
		if LaneColor(lane) != ColorLanes[(lane-1)%LaneColorCount] {
			t.Errorf("lane %d does not take slot %d", lane, (lane-1)%LaneColorCount)
		}
	}
	if LaneColor(0) != ColorDim {
		t.Errorf("no lane is %s, want the dim colour %s", Hex(LaneColor(0)), Hex(ColorDim))
	}
	if got := LaneStyle(5).GetForeground(); got != LaneColor(5) {
		t.Errorf("LaneStyle(5) paints %v, want %v", got, LaneColor(5))
	}
}

// A theme written before the keys existed still draws a graph, in the colours of its own palette.
func TestAThemeWithoutLaneKeysFallsBackOnThePalette(t *testing.T) {
	th := DefaultTheme()
	th.Lane1, th.Lane2, th.Lane3, th.Lane4, th.Lane5, th.Lane6, th.Lane7, th.Lane8 = "", "", "", "", "", "", "", ""
	withTheme(t, th)
	want := []color.Color{ColorSecondary, ColorOK, ColorPrimary, ColorHighlight, ColorWarn, ColorError, ColorText, ColorDim}
	for i, c := range laneColors() {
		if c != want[i] {
			t.Errorf("lane %d falls back on %s, want %s", i+1, Hex(c), Hex(want[i]))
		}
	}
}

func TestALaneColourOfAThemeFileIsUsed(t *testing.T) {
	th := DefaultTheme()
	th.Lane3 = "#123456"
	withTheme(t, th)
	if got := Hex(LaneColor(3)); got != "#123456" {
		t.Errorf("lane 3 = %s, want #123456", got)
	}
}
