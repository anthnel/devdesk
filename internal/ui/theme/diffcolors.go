package theme

import (
	"fmt"
	"image/color"
	"math"

	"charm.land/lipgloss/v2"
)

// The backgrounds of a two-column diff (internal/diffview, shown by the viewer). An added line is
// tinted green and a removed line red, and the characters that changed inside each take the same hue
// more saturated: that is what an editor shows, and what a reader looks for. The hue is fixed by
// the diff, not borrowed from the theme's OK and error colours, which on several themes are not
// green and red (a pink error, a teal OK) and would give a violet removal. Text on all four is
// ColorText, held to 4.5:1 in every shipped theme (diffcolors_test.go).
//
// A tint is a background, so it is never the only carrier: the `+` and `-` of the line stay in the
// text, and an empty cell opposite an added or removed line is hatched.
const (
	// diffAddedHue and diffDeletedHue are the HSL hues, in degrees, of the tints.
	diffAddedHue   = 130.0
	diffDeletedHue = 0.0

	// The fallback, for a theme file that declares no diff colour of its own: the background's own
	// lightness moved a little away from the text (lighter on a dark theme, darker on a light one),
	// at a saturation that shows the hue. A shipped theme declares its four values, searched so that
	// the text keeps its contrast; the fallback is the same idea without the search.
	diffLineSat       = 0.40
	diffLineShift     = 0.07
	diffChangedSat    = 0.55
	diffChangedShift  = 0.13
	diffLightnessMid  = 0.5
	diffHueDegrees    = 360.0
	diffLightnessSpan = 1.0
)

// diffTint is a colour of the given HSL hue and saturation whose lightness is the background's moved
// by shift away from the text: up on a dark background, down on a light one. A background that is
// not a plain RGB value has no lightness to move and is returned unchanged.
func diffTint(bg color.Color, hue, sat, shift float64) color.Color {
	_, _, l, ok := hslOf(bg)
	if !ok {
		return bg
	}
	if l < diffLightnessMid {
		l += shift
	} else {
		l -= shift
	}
	return hslColor(hue, sat, math.Min(math.Max(l, 0), diffLightnessSpan))
}

// hslOf reads a colour as HSL: the hue in degrees, the saturation and the lightness from 0 to 1.
// ok is false for a colour with no fixed components.
func hslOf(c color.Color) (h, s, l float64, ok bool) {
	rgb, err := rgb8(c, "hsl")
	if err != nil {
		return 0, 0, 0, false
	}
	r, g, b := float64(rgb[0])/255, float64(rgb[1])/255, float64(rgb[2])/255
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return 0, 0, l, true
	}
	s = d / (1 - math.Abs(2*l-1))
	switch hi {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += diffHueDegrees
	}
	return h, s, l, true
}

// hslColor builds the colour of an HSL triple, from its hex form like every colour of a theme
// (Rule 119 keeps colour literals in colors.go).
func hslColor(h, s, l float64) color.Color {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch int(math.Mod(h, diffHueDegrees) / 60) {
	case 0:
		r, g, b = c, x, 0
	case 1:
		r, g, b = x, c, 0
	case 2:
		r, g, b = 0, c, x
	case 3:
		r, g, b = 0, x, c
	case 4:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	to8 := func(v float64) int { return int(math.Round((v + m) * 255)) }
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", to8(r), to8(g), to8(b)))
}
