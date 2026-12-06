package theme

import "image/color"

// All color variables are populated by ApplyTheme(DefaultTheme()) in init().
// DefaultTheme() in manager.go is the single source of truth for hex values.

// Status colors
var (
	ColorOK    color.Color
	ColorError color.Color
	ColorWarn  color.Color
)

// UI colors (populated by ApplyTheme from DefaultTheme)
var (
	ColorPrimary   color.Color
	ColorSecondary color.Color
	ColorBorder    color.Color
	// ColorText, ColorDim, ColorSubTitleFg, ColorWarn, ColorFooterWarn and
	// ColorFooterError are the text colours held to 4.5:1 on the surface they are
	// painted on, on every shipped theme (text_contrast_test.go, DEVDESK-764).
	ColorText       color.Color
	ColorDim        color.Color
	ColorHighlight  color.Color
	ColorWhite      color.Color
	ColorBlack      color.Color
	ColorBackground color.Color
)

// Component-specific colors (populated by ApplyTheme, fallback to semantic colors)
var (
	ColorTitleFg    color.Color
	ColorAppTitleFg color.Color
	ColorSubTitleFg color.Color

	ColorButtonFg         color.Color
	ColorButtonBg         color.Color
	ColorButtonInactiveFg color.Color
	ColorButtonInactiveBg color.Color
	// The label of the unfocused danger and success buttons, on ColorButtonInactiveBg
	// (DEVDESK-774, D183).
	ColorButtonDangerFg  color.Color
	ColorButtonSuccessFg color.Color

	ColorTabActiveFg   color.Color
	ColorTabActiveBg   color.Color
	ColorTabInactiveFg color.Color
	ColorTabInactiveBg color.Color

	ColorTableHeaderFg color.Color

	// ColorTableLineSelected is the background a datatable's plain "normal"
	// selected row paints per cell (§3.72) — DefaultTableStyles' s.Selected,
	// and render.go's cellStyle/runStyle selected branches (preserveColumnColors).
	// It is its own key, not an alias of ColorSeverityLow, so a theme can tune the
	// selection independently of the severity palette.
	ColorTableLineSelected color.Color

	ColorCmdLineFg         color.Color
	ColorCmdLineBg         color.Color
	ColorCmdLineInactiveFg color.Color

	ColorViewportBorder color.Color

	// ColorChartBg is the surface a chart is drawn on: one shade lighter than
	// the app background, so the frame reserved for the graph is visible.
	ColorChartBg color.Color

	ColorHeaderKey color.Color

	// Syntax colors, for the viewer's highlighted text and tree.
	//
	// Every one of them is an alias of a colour the theme already declares, so
	// no theme file gains a key and all six get a coherent palette for free. A
	// theme that wants to separate them later declares its own, exactly as the
	// severity colours already allow.
	//
	// Log levels are deliberately absent: StatusErrorStyle, StatusWarningStyle
	// and DimStyle already mean error, warn and debug, and a third name for one
	// colour is how a palette stops being one.
	// Strong, emphasis and strikethrough are absent, and the absence is the
	// same decision: they are text *attributes*, so they are carried by
	// lipgloss's Bold, Italic and Strikethrough over the ordinary text colour.
	// A bold word is bold in every theme, which a hue is not.
	ColorSyntaxKey     color.Color
	ColorSyntaxString  color.Color
	ColorSyntaxNumber  color.Color
	ColorSyntaxLiteral color.Color
	ColorSyntaxKeyword color.Color
	ColorSyntaxPunct   color.Color
	ColorSyntaxTag     color.Color
	ColorSyntaxAttr    color.Color
	ColorSyntaxComment color.Color
	ColorSyntaxHeading color.Color

	// The added and removed lines of a diff. The `+` and `-` already say which,
	// so these two are never the only carrier. They are aliases of the palette's
	// OK and error colours assigned in ApplyTheme and have no theme key of their
	// own: they follow color_ok and color_error, and the contrast test holds them
	// to the text ratio on the background in every shipped theme.
	ColorSyntaxInserted color.Color
	ColorSyntaxDeleted  color.Color

	// A search occurrence, in reverse video like a selected row: it is the most
	// urgent thing on the screen while a search is running, so it takes
	// precedence over the syntax class or the log level underneath it.
	ColorSearchMatch   color.Color
	ColorSearchMatchFg color.Color

	// Footer message colors, one per level (Rule 128).
	//
	// Aliases assigned in ApplyTheme, like the syntax colours above: no theme
	// file gains a key, and the three follow whatever palette is applied.
	//
	// They point at the **severity** colours rather than at ColorError/ColorWarn.
	// The default theme makes each pair identical, so the choice is invisible
	// today; it stops being invisible in a theme that separates them, and the
	// intent is that a footer error reads like a CRITICAL finding and a warning
	// like a MEDIUM one — same alphabet everywhere in the application.
	//
	// Info is deliberately ColorText, the application's ordinary text colour:
	// ColorHighlight carried it before and is a yellow one notch from the
	// warning's orange, which made the two levels indistinguishable.
	ColorFooterInfo  color.Color
	ColorFooterWarn  color.Color
	ColorFooterError color.Color

	// ColorInvalidField colours the wavy underline of an invalid form field
	// (DEVDESK-292). Closed alias of ColorFooterError assigned in ApplyTheme,
	// no theme key.
	ColorInvalidField color.Color

	// Activity colours: the state colours of the first-column activity
	// indicator (DEVDESK-137). Closed aliases assigned in ApplyTheme, no theme
	// file gains a key (D4): Running = ColorSecondary, Neutral = ColorText
	// (never ColorDim), Suspended = ColorFooterWarn, Failed = ColorFooterError.
	ColorActivityRunning   color.Color
	ColorActivityNeutral   color.Color
	ColorActivitySuspended color.Color
	ColorActivityFailed    color.Color

	// ColorUpdateAvailable is the arrow that says a newer image exists (§3.88).
	//
	// An alias assigned in ApplyTheme: no theme file gains a key. It is the
	// structural blue the headers use rather than a severity colour — an update
	// is news, not a finding, and a table already coloured by CVE counts must
	// not read one as another.
	ColorUpdateAvailable color.Color

	// ColorShortcutDisabled is the key of a header shortcut that exists in this
	// mode but does not apply right now (Rule 130).
	//
	// An alias assigned in ApplyTheme like the three above: no theme file gains
	// a key. It aliases ColorDim, which is also the description's colour — so a
	// disabled line reads as one uniform grey, and what separates it from an
	// available one is the key losing its hue and its weight. A theme wanting a
	// third grey declares it here without touching a single caller.
	ColorShortcutDisabled color.Color

	// ColorPaletteBorder is the border and prompt glyph of the command palette
	// overlay. A closed alias of ColorPrimary assigned in ApplyTheme: no theme
	// file gains a key, so a user theme cannot break the 3:1 border contrast
	// unseen.
	ColorPaletteBorder color.Color

	// Icon colours, one per role rather than one per glyph (iconcolors.go).
	//
	// A glyph is a value, not a name: a table keyed on U+F0849 says nothing about
	// what it is for, and the next reader cannot tell a wrong entry from a right
	// one. A role can be argued about, which is the whole point of a palette.
	//
	// They follow the severity block's shape rather than the syntax block's: a
	// theme file may override each of them, because these are the one part of the
	// palette a user is likely to have an opinion about — an icon is the first
	// thing seen on a row.
	ColorIconNamespace   color.Color
	ColorIconRepository  color.Color
	ColorIconVisPublic   color.Color
	ColorIconVisInternal color.Color
	ColorIconVisPrivate  color.Color
	ColorIconDirectory   color.Color
	ColorIconFile        color.Color
	ColorIconImage       color.Color
	ColorIconContainer   color.Color

	// Token-mix bar colours, one per role (tokencolors.go). Overridable from a
	// theme file; a theme without the keys falls back to the structural palette.
	ColorTokenInput      color.Color
	ColorTokenOutput     color.Color
	ColorTokenCacheWrite color.Color
	ColorTokenCacheRead  color.Color

	// Lane colours of the commit graph, one per lane identity modulo
	// LaneColorCount (lanes.go). Overridable from a theme file (lane_1 to
	// lane_8); a theme without the keys falls back to the semantic palette.
	ColorLanes [LaneColorCount]color.Color

	// Backgrounds of a two-column diff (diffcolors.go): an added line, a removed line, and the
	// characters that changed inside each. Overridable from a theme file (diff_added,
	// diff_deleted, diff_added_changed, diff_deleted_changed); a theme without the keys gets a green
	// and a red tint of its background's lightness (diffcolors.go).
	ColorDiffAdded          color.Color
	ColorDiffDeleted        color.Color
	ColorDiffAddedChanged   color.Color
	ColorDiffDeletedChanged color.Color

	// Severity colors (background + foreground pairs)
	//
	// A badge's text is ColorBackground on every level (D181), so the badge
	// background is held to 4.5:1 on the background: it is also the pair a badge
	// reads as under the cursor. ColorSeverityLow falls back to ColorDim, and
	// ColorSeverityLowFg to ColorBackground, when a theme omits the keys; the
	// shipped dark themes set severity_low to their color_dim.
	ColorSeverityCritical   color.Color
	ColorSeverityCriticalFg color.Color
	ColorSeverityHigh       color.Color
	ColorSeverityHighFg     color.Color
	ColorSeverityMedium     color.Color
	ColorSeverityMediumFg   color.Color
	ColorSeverityLow        color.Color
	ColorSeverityLowFg      color.Color
	ColorSeverityInfo       color.Color
	ColorSeverityInfoFg     color.Color
)

// init populates all color variables from DefaultTheme.
// DefaultTheme() is the single source of truth for color hex values.
func init() {
	ApplyTheme(DefaultTheme())
}
