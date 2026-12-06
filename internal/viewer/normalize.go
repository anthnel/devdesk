package viewer

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Normalize turns raw bytes into text a viewport can hold.
//
// Both steps are needed, and the reasons come from the container logs pane this
// was moved out of: systemd and anything using a logging library emit coloured
// output, and some containers use \r to overwrite a progress bar in place.
// Either one corrupts the frame — an escape sequence is measured as its bytes
// rather than its width, and a carriage return sends the cursor back over
// content Bubble Tea believes it has drawn.
//
// It runs for *every* document, not just logs. A file can contain the same
// bytes, and a viewer that renders it faithfully renders it broken.
//
// The cost is stated rather than hidden: a JSON string holding a literal escape
// character loses it. That is a trade against a corrupted frame, and the frame
// wins.
func Normalize(data []byte) string {
	text := ansi.Strip(string(data))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "")
}

// Visible turns text whose content is the subject of the document into text a
// terminal can draw, without losing what was in it. A diff is the case: what it
// shows is what a repository holds, hostile or not, and a reviewer has to see an
// escape sequence, a bidirectional mark or a carriage return that is about to be
// committed, not have it removed (Normalize's choice, right for a log).
//
//   - an invalid UTF-8 byte becomes U+FFFD;
//   - a C0 control other than the line feed and the tab becomes its control
//     picture (ESC is ␛, CR is ␍, DEL is ␡), so an escape sequence reads as the
//     text it is and no longer starts one, and a line that ends in a carriage
//     return says so;
//   - any other control (the C1 range included), format (bidirectional marks,
//     zero-width characters, the byte-order mark) and line or paragraph
//     separator becomes `<U+XXXX>`: it is named and draws nothing.
//
// Unlike Normalize it never removes a run of text: stripping a sequence has to
// find where it ends, and an OSC with no terminator would take the rest of the
// document with it. Nothing is stripped here, so nothing is swallowed.
func Visible(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20:
			b.WriteRune('\u2400' + r)
		case r == 0x7f:
			b.WriteRune('\u2421')
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r):
			fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
