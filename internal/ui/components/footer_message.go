package components

import (
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// FooterMessage is the one line of state every view shows below its viewport
// (Rules 124, 128). It owns both the text and the three-second timer, which is
// what makes it a component rather than a rendering helper: eight views each
// carried their own pair of fields, their own clear message and their own
// lipgloss block, and that is how the errors ended up left-aligned everywhere
// while the notices were centred — nobody ever centred the error branch.
//
// Usage, from Update() only (Rule 110):
//
//	case SomethingFailedMsg:
//	    return m, m.footer.Error("Failed to load — check logs")
//
//	default:
//	    if m.footer.Handle(msg) {
//	        return m, nil
//	    }
//
// And from View(), which stays read-only:
//
//	m.footer.View(width, components.Status{Text: m.actionLine()})

// FooterMsgDuration is how long a timed message stays on screen (Rule 128).
//
// It is an exported var rather than a const because tea.Tick really sleeps, and
// a test that inspects a Cmd carrying this timer — testutil.Msgs runs the whole
// batch — pays the full three seconds per assertion. internal/ui/testutil
// shortens it from its init, so every view test package gets that for free; the
// production value is what this file states and what
// TestAMessageGetsThreeSeconds pins.
var FooterMsgDuration = 3 * time.Second

// Level is a footer message's severity. It decides the colour and nothing else.
//
// The three are defined by what happened, not by how it feels:
//
//	LevelError   — an operation failed, or the system refused it.
//	LevelWarning — the action cannot be honoured as asked, but nothing failed:
//	               a precondition is unmet, or it is already running.
//	LevelInfo    — a neutral fact, or an operation that succeeded.
type Level int

const (
	LevelInfo Level = iota
	LevelWarning
	LevelError
)

// Style returns the style a level renders in.
func (l Level) Style() lipgloss.Style {
	switch l {
	case LevelError:
		return theme.FooterErrorStyle
	case LevelWarning:
		return theme.FooterWarnStyle
	default:
		return theme.FooterInfoStyle
	}
}

// Status is what a view derives on every frame: a progress line, a hint, or a
// table loading its rows. It carries no timer — a batch outlives the three
// seconds a message gets, which is why the sync and prune lines were rendered
// from state rather than assigned to footerInfo in the first place.
//
// It is a parameter of View rather than a field of FooterMessage because it is
// derived, not stored: containers' action line comes from BusyLabels(), which
// changes with no event to push it on.
type Status struct {
	Text string
	// Detail is what the selected row says about itself (RowStatusLine); Text
	// then becomes the batch progress after it. A detail with a glyph drops the
	// activity dot: the row's own dot already moves.
	Detail RowDetail
	// Activity prepends the Running activity dot (● / ○, following SetBlinkPhase)
	// — work is in progress. A detail with a glyph drops it for the same reason.
	Activity bool
	// Level colours the line, and the zero value is LevelInfo, so a status that
	// says nothing about it renders exactly as it always did.
	//
	// A derived state can be a failure as legitimately as it can be progress:
	// "Docker unreachable" is not an event that happened once, it is what is
	// true right now, and a message would expire after three seconds — which is
	// D47 in one field. It needs the colour of an error and the lifetime of a
	// state, and only Status can give it both.
	Level Level
}

// footerMsgSeq numbers messages so a timer can name the one it was started for.
var footerMsgSeq atomic.Uint64

// ClearFooterMsg expires the message identified by ID.
//
// The ID is what makes the type safe to share across packages. Two things would
// otherwise go wrong: a timer started by one view could clear the message of
// whichever view is active when it lands, and — the bug that was already
// present in all eight local implementations — a message set at t+2.9s was
// wiped at t+3s by its predecessor's timer.
type ClearFooterMsg struct{ ID uint64 }

// PostFooterMsg puts a message in whichever footer is on screen.
//
// It exists for the router, which has none of its own: RenderFooter is the
// active view's (internal/app/view.go), and the one thing the router has to say
// — that the MCP server did not start (§3.61) — belongs on screen at startup,
// not in a log. Every view already offers unhandled messages to Handle, so a
// broadcast lands wherever the user is without any view knowing what it is
// about.
//
// It carries its own ID because the timer is the sender's: PostFooter builds
// both, so the rule that a message set without its timer never clears holds
// here too (Rule 128).
//
// **It lands only where a view holds a FooterMessage.** A view without one
// receives the broadcast and ignores it. internal/ui/forge/auth now holds a
// FooterMessage, so the message reaches it like any other view.
type PostFooterMsg struct {
	ID    uint64
	Level Level
	Text  string
}

// PostFooter builds the broadcast and the timer that expires it.
//
// For the router. A view has its own footer and calls Info, Warn or Error on
// it — going through here would be a second way to do what a field already
// does, and the message would be adopted by whatever view is active rather than
// by the one that meant it.
func PostFooter(level Level, text string) tea.Cmd {
	if text == "" {
		return nil
	}
	id := footerMsgSeq.Add(1)
	return tea.Batch(
		func() tea.Msg { return PostFooterMsg{ID: id, Level: level, Text: text} },
		tea.Tick(FooterMsgDuration, func(time.Time) tea.Msg { return ClearFooterMsg{ID: id} }),
	)
}

// FooterMessage holds the current message, its level and its identity.
type FooterMessage struct {
	text     string
	level    Level
	id       uint64
	blinkOff bool
	// removal is true while the message is the bilan of a removal (Removal): a list
	// refresh must not wipe it before it is read (ClearUnlessRemoval).
	removal bool
	// success is true while the message is the line an action that worked ended with
	// (Succeeded, OC-34): protected from a list refresh like the bilan, and like it
	// replaced by the next message set.
	success bool
}

// Info, Warn and Error set the message and return its expiry timer. Call them
// from Update() and return the Cmd — a message set without its timer never
// clears (Rule 128).
func (f *FooterMessage) Info(text string) tea.Cmd  { return f.set(text, LevelInfo) }
func (f *FooterMessage) Warn(text string) tea.Cmd  { return f.set(text, LevelWarning) }
func (f *FooterMessage) Error(text string) tea.Cmd { return f.set(text, LevelError) }

// Hint sets a one-off tip at level Info and returns its expiry timer. It is protected from the
// list refresh like the line of an action that worked (ClearUnlessRemoval): a tip that the next
// two-second refresh wipes is not read. Replaced by the next message set, but it never replaces
// a Warning or an Error still on screen (Rule 128): then it sets nothing and returns nil, so the
// caller knows the tip was not shown.
func (f *FooterMessage) Hint(text string) tea.Cmd {
	if f.text != "" && f.level != LevelInfo {
		return nil
	}
	cmd := f.Info(text)
	f.success = text != ""
	return cmd
}

func (f *FooterMessage) set(text string, level Level) tea.Cmd {
	if text == "" {
		f.Clear()
		return nil
	}
	f.text = text
	f.level = level
	f.removal = false
	f.success = false
	f.id = footerMsgSeq.Add(1)

	id := f.id
	return tea.Tick(FooterMsgDuration, func(time.Time) tea.Msg {
		return ClearFooterMsg{ID: id}
	})
}

// Clear removes the message now, without waiting for its timer.
func (f *FooterMessage) Clear() {
	f.text = ""
	f.level = LevelInfo
	f.removal = false
	f.success = false
	f.id = 0
}

// ClearUnlessRemoval is Clear for the handlers of a list that reloads: they drop the
// error of the previous load, not the bilan of a removal, which would otherwise
// vanish with the first refresh after it (OC-22), nor the line a successful action
// ended with, which the list asked for in the same batch would wipe within
// milliseconds (OC-34). Both leave with their own timer.
func (f *FooterMessage) ClearUnlessRemoval() {
	if !f.removal && !f.success {
		f.Clear()
	}
}

// Handle consumes what the component owns and reports whether it did: a
// ClearFooterMsg addressed to the current message, and a PostFooterMsg from the
// router. A stale expiry is dropped, and so is one belonging to another view:
// both leave the message on screen for the time it was given.
func (f *FooterMessage) Handle(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case PostFooterMsg:
		// Adopted whole, ID included: the timer that will expire it was built
		// with that ID by the sender, and re-numbering it here would leave a
		// message nothing ever clears.
		f.text = msg.Text
		f.level = msg.Level
		f.removal = false
		f.success = false
		f.id = msg.ID
		return true

	case ClearFooterMsg:
		if f.id == 0 || msg.ID != f.id {
			return false
		}
		f.Clear()
		return true
	}
	return false
}

// SetBlinkPhase sets the phase the activity dot renders with. Read at render;
// nothing is rebuilt. Without a call the dot is steady on.
func (f *FooterMessage) SetBlinkPhase(on bool) { f.blinkOff = !on }

// IsSet reports whether a message is currently displayed.
func (f *FooterMessage) IsSet() bool { return f.text != "" }

// Text and Level report what is displayed. They exist for tests and for the
// netdiag header, which picks the active tab's message.
func (f *FooterMessage) Text() string { return f.text }
func (f *FooterMessage) Level() Level { return f.level }

// ID identifies the message currently displayed, 0 when there is none. It is
// what the timer names, and it lets a test in another package build the expiry
// this message will receive — running the real Cmd sleeps for three seconds,
// which is a long time to pay per assertion.
func (f *FooterMessage) ID() uint64 { return f.id }

// View renders the footer's line of text, always at the full width and always
// centred — including when it is empty, because Rule 124 budgets a line for it
// whatever it holds.
//
// Precedence: error, warning, info, then the derived status. A failure the user
// has not read yet matters more than the progress of what is still running.
func (f *FooterMessage) View(width int, status Status) string {
	if width <= 0 {
		return ""
	}

	// A timed message wins over the derived status: a failure the user has not
	// read yet matters more than the progress of what is still running.
	//
	// Truncation is not cosmetic — a line wider than the viewport wraps onto a
	// second one, and the router budgeted exactly one (Rule 124). Everything
	// below it would shift by a line.
	if f.text != "" {
		return centerLine(f.level.Style().Render(theme.TruncateWidth(f.text, width)), width)
	}
	if status.Text == "" && status.Detail.IsZero() {
		return theme.EmptyLineBg(width)
	}

	dot, budget, dotExtra := "", width, 0
	if status.Activity && status.Detail.Glyph == "" {
		// Same glyph and colour as the row dots (indicator.Style), on the app
		// background (Rule 115). ● and ○ are one column wide and share a width,
		// so the phase never shifts the text.
		glyph := indicator.Glyph(indicator.Running, !f.blinkOff)
		dot = indicator.Style(indicator.Running).Background(theme.ColorBackground).Render(glyph) + theme.Bg(" ")
		dotExtra = max(theme.StringWidth(glyph)-lipgloss.Width(glyph), 0)
		budget -= theme.StringWidth(glyph) + 1
	}
	if budget <= 0 {
		return theme.EmptyLineBg(width)
	}
	if !status.Detail.IsZero() {
		line := RowStatusLine(status.Detail, status.Text, budget)
		// centerLine pads by lipgloss.Width, which ignores East Asian ambiguous
		// width; shrink its target by the difference so the line is exactly
		// `width` columns for runewidth too.
		extra := theme.StringWidth(line) - lipgloss.Width(line)
		return centerLine(dot+status.Level.Style().Render(line), width-max(extra, 0)-dotExtra)
	}
	return centerLine(dot+status.Level.Style().Render(theme.TruncateWidth(status.Text, budget)), width-dotExtra)
}

// centerLine centres already-styled content on a line filled with the app
// background. lipgloss does not inherit a background (Rule 115), so the padding
// either side has to carry one of its own.
func centerLine(content string, width int) string {
	return lipgloss.NewStyle().
		Background(theme.ColorBackground).
		Width(width).
		Align(lipgloss.Center).
		Render(content)
}
