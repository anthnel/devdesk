package viewer

import (
	"testing"
	"unicode/utf8"
)

// DEVDESK-1045 criterion 11: a diff that does not come from git is cut as the git view cuts its own.
func TestBoundDiffCutsOnAWholeLine(t *testing.T) {
	for _, tt := range []struct {
		name            string
		text            string
		bytes, maxLines int
		want            string
		lines           int
		cut             bool
	}{
		{"under both caps", "a\nb\n", 100, 10, "a\nb\n", 2, false},
		{"a last line with no line feed counts", "a\nb", 100, 10, "a\nb", 2, false},
		{"empty", "", 100, 10, "", 0, false},
		{"exactly at both caps", "a\nb\n", 4, 2, "a\nb\n", 2, false},
		{"over the lines", "a\nb\nc\n", 100, 2, "a\nb\n", 2, true},
		// as the git read does, the line cap counts line feeds: an unended last line does not trip it
		{"an unended line past the cap is kept", "a\nb\nc", 100, 2, "a\nb\nc", 3, false},
		{"over the bytes", "aaa\nbbb\nccc\n", 10, 10, "aaa\nbbb\n", 2, true},
		{"over both", "a\nb\nc\nd\n", 6, 2, "a\nb\n", 2, true},
		{"one long line is cut at a whole character", "éééé", 5, 10, "éé", 1, true},
		{"never inside an emoji", "ab😀cd", 4, 10, "ab", 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, lines, cut := BoundDiff(tt.text, tt.bytes, tt.maxLines)
			if got != tt.want || lines != tt.lines || cut != tt.cut {
				t.Errorf("BoundDiff = %q, %d, %v; want %q, %d, %v", got, lines, cut, tt.want, tt.lines, tt.cut)
			}
			if !utf8.ValidString(got) {
				t.Errorf("not valid UTF-8: %q", got)
			}
		})
	}
}
