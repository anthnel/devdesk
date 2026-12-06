package gitnet

import (
	"regexp"
	"testing"
	"unicode"
	"unicode/utf8"
)

// canaryInUserinfo finds a planted secret between "scheme://" and "@" in what the fallback shows: the
// place the user information of a URL is, in the characters logredact reads as one (a quote or a
// bracket ends a URL). The canary may be anywhere else (a scheme, a word), which
// is no credential; only the line is judged, whatever the text was.
var canaryInUserinfo = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>()\[\]{}@]*C4NARY_SECRET[^\s"'<>()\[\]{}@]*@`)

// FuzzClassify holds what no text may break: it never panics, the class is one of the closed list,
// a reason belongs to the class that has one, and the line of the fallback is non-empty, valid
// UTF-8, bounded, free of what a terminal acts on, and free of a credential planted in a URL of
// the text.
func FuzzClassify(f *testing.F) {
	for _, tc := range measured {
		f.Add(tc.stderr, false)
	}
	f.Add("fatal: unable to access 'https://user:C4NARY_SECRET@h/x': oops\n", false)
	f.Add("\x1b[2Kfatal: https://C4NARY_SECRET@h/\r", true)
	f.Add("ssh: connect to host \xff port 1: Connection refused", false)
	f.Fuzz(func(t *testing.T, text string, timedOut bool) {
		got := Classify(Input{Stderr: text, TimedOut: timedOut})
		switch got.Class {
		case ClassCannotReach:
			if got.Reason < ReasonResolve || got.Reason > ReasonNotFound || got.Reason.Text() == "" {
				t.Fatalf("reason %d of a class that has one", got.Reason)
			}
			if got.Line != "" {
				t.Fatalf("a recognized failure carries a line: %q", got.Line)
			}
		case ClassSSHKey, ClassInteraction, ClassTimeout:
			if got.Reason != ReasonNone || got.Line != "" {
				t.Fatalf("a class with no reason carries one: %+v", got)
			}
		case ClassOther:
			if got.Reason != ReasonNone {
				t.Fatalf("the fallback carries a reason: %+v", got)
			}
			if got.Line == "" || len(got.Line) > MaxLine || !utf8.ValidString(got.Line) {
				t.Fatalf("the line is empty, long or not UTF-8: %q", got.Line)
			}
			for _, r := range got.Line {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					t.Fatalf("the line holds %U: %q", r, got.Line)
				}
			}
			if canaryInUserinfo.MatchString(got.Line) {
				t.Fatalf("a credential survived: %q", got.Line)
			}
		default:
			t.Fatalf("class %d is not in the closed list", got.Class)
		}
		if timedOut && got.Class != ClassTimeout {
			t.Fatalf("a timeout was classified %v", got.Class)
		}
	})
}
