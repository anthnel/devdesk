package jobsview

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// runStateStyle colours the State word of a run with the colour of its dot, so
// the row has one colour source (Rule 125). Done is neutral, not green.
func runStateStyle(state jobs.RunState) lipgloss.Style {
	return indicator.Style(sharedcomponents.RunIndicator(state))
}

// itemStateStyle is the same for one target.
func itemStateStyle(state jobs.ItemState) lipgloss.Style {
	return indicator.Style(sharedcomponents.ItemIndicator(state))
}

// The words the State column says beyond the state of the run (OC-64). They are display: the state
// of the run, its order and its counts are unchanged.
const (
	runStateStopping = "stopping"
	runStatePartial  = "cancelled, partial"

	// runStatePartialWidth is the width of the longest of them, which the State column may grow to.
	runStatePartialWidth = len(runStatePartial)
)

// runStateText is the State cell of a run: "stopping" while a run that was asked to stop has not
// settled, "cancelled, partial" for a cancelled creation whose clean-up failed (what it made may
// still be there), else the state itself. Text, so it reads without colour.
func runStateText(r jobs.Run) string {
	switch {
	case r.Leftover():
		return runStatePartial
	case r.Cancelled() && !r.Finished():
		return runStateStopping
	}
	return string(r.State())
}

// runStateCellStyle colours the State cell. A partial run takes the colour of the Failed indicator
// where it reads as text on the table background and on the selected row (WCAG 1.4.3), and the text
// colour where it does not: the colour repeats the words and never carries the meaning alone.
func runStateCellStyle(r jobs.Run) lipgloss.Style {
	if !r.Leftover() {
		return runStateStyle(r.State())
	}
	failed := indicator.Style(indicator.Failed)
	if readsAsText(failed.GetForeground()) {
		return failed
	}
	return lipgloss.NewStyle().Foreground(theme.ColorText)
}

// textContrast is the ratio WCAG 1.4.3 asks of text.
const textContrast = 4.5

// readsAsText reports whether fg reaches the text ratio on both surfaces a State cell sits on.
func readsAsText(fg color.Color) bool {
	for _, bg := range []color.Color{theme.ColorBackground, theme.ColorTableLineSelected} {
		if ratio, err := theme.ContrastRatio(fg, bg); err != nil || ratio < textContrast {
			return false
		}
	}
	return true
}
