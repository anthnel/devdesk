package logredact_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/logredact"
)

func TestMaxBytes(t *testing.T) {
	if logredact.MaxBytes != 200 {
		t.Fatalf("MaxBytes = %d, want 200", logredact.MaxBytes)
	}
}

func TestLine(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"plain text is kept", "no such host", "no such host"},
		{"a URL keeps its scheme and host", "x https://u:p@h:1/p?q#f y", "x https://***@h:1/p y"},
		{"a C0 character, NUL and DEL are dropped", "a\x1b[31mb\x00c\x7fd", "a[31mbcd"},
		{"a C1 character (CSI) is dropped", "a\u009bb", "ab"},
		{"bidirectional marks are dropped", "a\u202eb\u2066c\u2069d", "abcd"},
		{"surrounding space is trimmed", "  x  ", "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logredact.Line(tt.in); got != tt.want {
				t.Errorf("Line(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestLineBoundsTheLength(t *testing.T) {
	t.Run("300 ASCII bytes are cut to 200", func(t *testing.T) {
		got := logredact.Line(strings.Repeat("a", 300))
		if got != strings.Repeat("a", logredact.MaxBytes) {
			t.Errorf("len = %d, want %d of 'a'", len(got), logredact.MaxBytes)
		}
	})
	t.Run("the cut falls on a rune boundary", func(t *testing.T) {
		in := strings.Repeat("a", 199) + "€" + "tail" // the euro sign spans bytes 199 to 201
		got := logredact.Line(in)
		if !utf8.ValidString(got) {
			t.Errorf("Line cut a rune in two: %q", got)
		}
		if len(got) > logredact.MaxBytes || got != strings.Repeat("a", 199) {
			t.Errorf("Line = %d bytes %q, want the 199 'a' alone", len(got), got)
		}
	})
	t.Run("the URL is redacted before the cut", func(t *testing.T) {
		// Cut first, the 200 bytes would end inside "supersecretpassword"; redacted first, the whole
		// userinfo is gone and the line (after redaction) is cut at the end only.
		in := strings.Repeat("a", 170) + " https://u:supersecretpassword@host/path"
		got := logredact.Line(in)
		if strings.Contains(got, "super") || strings.Contains(got, "u:") || strings.Contains(got, "secret") {
			t.Errorf("a cut left a piece of the credentials: %q", got)
		}
		if want := strings.Repeat("a", 170) + " https://***@host/path"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
		if len(got) > logredact.MaxBytes {
			t.Errorf("len = %d, want at most %d", len(got), logredact.MaxBytes)
		}
	})
}

func TestURLs(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"no URL", "nothing to see", "nothing to see"},
		{"userinfo, query and fragment go", "dial https://u:p@h:1/p?q#f", "dial https://***@h:1/p"},
		{"two URLs", "a http://h1/x?y=1 b ftp://u@h2/z", "a http://h1/x b ftp://***@h2/z"},
		{"a password holding a slash goes too", "https://u:p/w@h/x", "https://***@h/x"},
		{"invisible characters are left alone", "a\x1bb https://h/x", "a\x1bb https://h/x"},
		{"a long text is not cut", strings.Repeat("a", 300), strings.Repeat("a", 300)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logredact.URLs(tt.in); got != tt.want {
				t.Errorf("URLs(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
