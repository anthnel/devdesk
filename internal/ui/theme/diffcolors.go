package theme

import (
	"fmt"
	"image/color"
	"math"

	"charm.land/lipgloss/v2"
)

// The backgrounds of a two-column diff (internal/diffview, shown by the viewer). A line that was
// added or removed takes a tint of the OK or the error colour over the application background, and
// the characters that changed inside it take a stronger one. Text on them is ColorText, which is
// held to 4.5:1 on all four in every shipped theme (diffcolors_test.go).
//
// A tint is a background, so it is never the only carrier: the `+` and `-` of the line stay in the
// text, and an empty cell opposite an added or removed line is hatched.
const (
	// diffLineBlend and diffChangedBlend are how far the fallback tints go from the background
	// towards the OK and error colours, for a theme file that declares no diff colour of its own.
	diffLineBlend    = 0.14
	diffChangedBlend = 0.28
)

// blend returns the colour t of the way from base to over. A colour that is not a plain RGB value
// (an ANSI index, no colour) has no fixed components to mix: base is returned unchanged.
func blend(base, over color.Color, t float64) color.Color {
	b, err := rgb8(base, "blend")
	if err != nil {
		return base
	}
	o, err := rgb8(over, "blend")
	if err != nil {
		return base
	}
	mix := func(from, to uint8) uint8 {
		return uint8(math.Round(float64(from) + (float64(to)-float64(from))*t))
	}
	// Built from its hex form, like every colour of a theme: Rule 119 keeps colour literals in colors.go.
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", mix(b[0], o[0]), mix(b[1], o[1]), mix(b[2], o[2])))
}
