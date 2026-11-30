// Package logredact makes one line of a tool's text fit for a log: the userinfo of a URL
// replaced by ***@ and its query and fragment dropped (the host and the path stay), control
// and bidi characters dropped, a bounded length. It is the
// one redaction shared by internal/docker and internal/cluster.
package logredact

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxBytes is the longest line Line returns.
const MaxBytes = 200

// urlPattern finds the URLs of a line: a scheme, "://", then everything up to a
// space, a quote or a bracket.
var urlPattern = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://[^\s"'<>()\[\]{}]*`)

// redactURL keeps the scheme, the host and the path of an URL and drops what may carry a
// secret: the whole userinfo (up to the LAST "@", so a password holding "/" or "@"
// goes too; the name is replaced as well) and the query and fragment. It cuts by
// hand rather than through url.Parse because a log line is not always a valid URL
// ("tcp://h:2375." with its full stop, a password with "/") and a failed parse
// must not leave the text as it was.
func redactURL(raw string) string {
	trimmed := strings.TrimRight(raw, ".,;:!")
	suffix := raw[len(trimmed):]
	scheme, rest, _ := strings.Cut(trimmed, "://")
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = "***@" + rest[i+1:]
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	return scheme + "://" + rest + suffix
}

// isInvisible reports a character a log line must not carry: a control character
// (C0, DEL and C1, so U+009B CSI too) or a bidirectional mark that could reorder
// what a terminal shows.
func isInvisible(r rune) bool {
	return unicode.IsControl(r) ||
		(r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// URLs redacts every URL of s with redactURL (userinfo replaced by ***@, query and fragment
// dropped, host and path kept), nothing else changed.
func URLs(s string) string {
	return urlPattern.ReplaceAllStringFunc(s, redactURL)
}

// Line makes one line of a tool's text fit for the log: URLs redacted by URLs,
// invisible characters dropped, at most MaxBytes cut on a rune boundary. The
// redaction comes before the cut so that a cut never leaves half a secret.
func Line(s string) string {
	s = URLs(s)
	s = strings.Map(func(r rune) rune {
		if isInvisible(r) {
			return -1
		}
		return r
	}, s)
	if len(s) > MaxBytes {
		s = s[:MaxBytes]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return strings.TrimSpace(s)
}
