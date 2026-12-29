package viewer

import (
	"strings"
	"unicode/utf8"
)

// BoundDiff cuts the text of a diff at maxBytes and maxLines, on a whole line (a text with no line feed
// is cut at the last whole character), and counts the lines it kept. cut says something was dropped.
// It is the cut the git view's reads make (gitread), for a diff that does not come from git.
func BoundDiff(text string, maxBytes, maxLines int) (out string, lines int, cut bool) {
	out = text
	if len(out) > maxBytes {
		out, cut = wholeLines(out[:maxBytes]), true
	}
	if strings.Count(out, "\n") > maxLines {
		cut = true
		end := 0
		for range maxLines {
			end += strings.IndexByte(out[end:], '\n') + 1
		}
		out = out[:end]
	}
	lines = strings.Count(out, "\n")
	if out != "" && !strings.HasSuffix(out, "\n") {
		lines++
	}
	return out, lines, cut
}

// wholeLines drops what follows the last line feed of a text that was cut.
func wholeLines(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[:i+1]
	}
	for len(s) > 0 {
		if r, size := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || size != 1 {
			break
		}
		s = s[:len(s)-1] // half a character, or a byte that was never one
	}
	return s
}
