package imagepull

import (
	"errors"
	"regexp"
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
	reasonAt    = "An image reference can use @ only once, before a sha256 or sha512 digest"
	reasonLong  = "An image reference is too long"
)

// maxReferenceLen bounds a reference in bytes. The palette holds 50 runes, but an agent's
// request has no such limit, and the reference reaches the engine, cosign and `:jobs`.
const maxReferenceLen = 512

// digestSuffix is what may follow the one @ of a reference: algorithm, colon and the hex of a
// digest of that algorithm. Anything else after an @ (a `user:secret@registry/img`) is refused,
// as the credential it may hold would be written to logs, cosign's argv and `:jobs`.
var digestSuffix = regexp.MustCompile(`^(sha256:[0-9a-f]{64}|sha512:[0-9a-f]{128})$`)

// ValidateReference says whether ref may be handed to the engine's pull. It reads the shape of
// the string only, never the registry or the engine, and runs before any argv is built so a
// reference cannot be read as an option: it refuses an empty one, any space, control or
// format character (bidi marks, line separators, no-break space included), and one that starts
// with a dash, one that is too long, and an @ that is not the single one before a digest.
// Whether the image exists, and how its case is read, is the engine's to say.
//
// The error wraps ErrInvalidReference and its text is one of three fixed sentences, ready to
// show as they are.
func ValidateReference(ref string) error {
	switch {
	case strings.TrimSpace(ref) == "":
		return refusal(reasonEmpty)
	case len(ref) > maxReferenceLen:
		return refusal(reasonLong)
	case !utf8.ValidString(ref) || strings.IndexFunc(ref, notPlain) >= 0:
		return refusal(reasonSpace)
	case strings.HasPrefix(ref, "-"):
		return refusal(reasonDash)
	case !validDigestPart(ref):
		return refusal(reasonAt)
	}
	return nil
}

// validDigestPart accepts a reference with no @, or with one @ followed by a digest.
func validDigestPart(ref string) bool {
	_, digest, found := strings.Cut(ref, "@")
	return !found || digestSuffix.MatchString(digest)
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
