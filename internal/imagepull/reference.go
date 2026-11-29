package imagepull

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrInvalidReference is what every refused reference wraps.
var ErrInvalidReference = errors.New("invalid image reference")

// The sentence of each class of refusal. They are fixed and never carry the value: a
// reference typed by hand or sent by an agent may hold an escape sequence, and the sentence
// reaches a footer, a log line and an MCP client as it is (Rules 128, 129).
const (
	reasonEmpty = "An image reference cannot be empty"
	reasonSpace = "An image reference cannot contain spaces or control characters"
	reasonDash  = "An image reference cannot start with a dash"
)

// ValidateReference says whether ref may be handed to the engine's pull. It reads the shape of
// the string only, never the registry or the engine, and runs before any argv is built so a
// reference cannot be read as an option: it refuses an empty one, any space, control or
// format character (bidi marks, line separators, no-break space included), and one that starts
// with a dash. Whether the image exists, and how its case is read, is the engine's to say.
//
// The error wraps ErrInvalidReference and its text is one of three fixed sentences, ready to
// show as they are.
func ValidateReference(ref string) error {
	switch {
	case strings.TrimSpace(ref) == "":
		return refusal(reasonEmpty)
	case !utf8.ValidString(ref) || strings.IndexFunc(ref, notPlain) >= 0:
		return refusal(reasonSpace)
	case strings.HasPrefix(ref, "-"):
		return refusal(reasonDash)
	}
	return nil
}

// notPlain is a rune a reference may not hold: any space, and whatever is not printable
// (controls, format characters such as bidi overrides, unassigned code points).
func notPlain(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }

// refusedReference is an error whose text is the fixed sentence alone, so a footer or an MCP
// client can show Error() as it is, and which still is ErrInvalidReference.
type refusedReference string

func (e refusedReference) Error() string { return string(e) }
func (e refusedReference) Unwrap() error { return ErrInvalidReference }

func refusal(reason string) error { return refusedReference(reason) }
