package viewer

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/viewer"
)

// diffStyleKey is what decides the style of a segment of the two-column layout. It is comparable, so
// a style is built once per kind of segment and reused for every row of the frame.
type diffStyleKey struct {
	role    diffview.Role
	gutter  bool
	changed bool
	match   bool
}

// diffStyle is the style of one segment. The background is set on every style (Rule 115).
//
// A removed or an added line takes a tint of the background, and the characters that changed inside
// it a stronger one: the text on both is the ordinary text colour, which the themes hold to 4.5:1 on
// every one of them. The `+` and `-` stay in the text, so the tint is never the only carrier. With
// the colouring off (`c`) the tints go and only the signs and the hatch are left, the way the
// unified text loses its green and red. A search occurrence overrides everything, as it does in one
// column.
func diffStyle(k diffStyleKey, highlight bool) lipgloss.Style {
	base := lipgloss.NewStyle().Background(theme.ColorBackground).Foreground(theme.ColorText)
	if k.match {
		return matchStyle()
	}
	switch k.role {
	case diffview.RoleAdded:
		return tinted(base, highlight, theme.ColorDiffAdded, theme.ColorDiffAddedChanged, k)
	case diffview.RoleDeleted:
		return tinted(base, highlight, theme.ColorDiffDeleted, theme.ColorDiffDeletedChanged, k)
	case diffview.RoleContext:
		if k.gutter {
			return base.Foreground(theme.ColorDim)
		}
		return base
	case diffview.RoleNote:
		return base.Foreground(theme.ColorDim).Italic(true)
	case diffview.RoleHatch, diffview.RoleSep:
		return base.Foreground(theme.ColorViewportBorder)
	case diffview.RoleFile:
		return syntaxStyle(viewer.ClassHeading)
	case diffview.RoleHunk:
		return syntaxStyle(viewer.ClassKeyword)
	case diffview.RoleMeta:
		return base.Foreground(theme.ColorDim)
	}
	return base
}

// tinted is the style of a line that was added or removed: the line's tint, the stronger one for
// the characters that changed. Without the colouring it is the plain style.
func tinted(base lipgloss.Style, highlight bool, line, changed color.Color, k diffStyleKey) lipgloss.Style {
	switch {
	case !highlight:
		return base
	case k.changed && !k.gutter:
		return base.Background(changed)
	}
	return base.Background(line)
}

// styledRun is what a style puts before and after a run of plain text: the escape sequences, taken
// from the style once by rendering a single character.
type styledRun struct{ pre, post string }

func newStyledRun(style lipgloss.Style) styledRun {
	const probe = "x"
	rendered := style.Render(probe)
	before, after, _ := strings.Cut(rendered, probe)
	return styledRun{pre: before, post: after}
}
