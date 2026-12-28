package sameorigin_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/sameorigin"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

func TestSame(t *testing.T) {
	tests := []struct {
		name, a, b string
		want       bool
	}{
		{"path, query and fragment are ignored", "http://h.test/a?x=1#f", "http://h.test/b", true},
		{"userinfo is ignored", "https://u:p@h.test/", "https://h.test/", true},
		{"default http port", "http://h.test", "http://h.test:80", true},
		{"default https port", "https://h.test:443", "https://h.test", true},
		{"scheme case", "HTTPS://h.test", "https://h.test", true},
		{"host case", "https://H.Test", "https://h.test", true},
		{"ipv6", "http://[::1]:8080/a", "http://[::1]:8080/b", true},
		{"ipv6 case", "https://[FE80::A]", "https://[fe80::a]:443", true},

		{"scheme change", "https://h.test", "http://h.test", false},
		{"scheme change on one port", "http://h.test:8443", "https://h.test:8443", false},
		{"other host", "https://h.test", "https://other.test", false},
		{"subdomain", "https://h.test", "https://api.h.test", false},
		{"trailing dot", "https://h.test.", "https://h.test", false},
		// Only A-Z fold: each of these names another host.
		{"dotted capital I", "https://g\u0130tlab.test", "https://gitlab.test", false},
		{"dotted capital I, escaped", "https://g%C4%B0tlab.test", "https://gitlab.test", false},
		{"kelvin sign", "https://\u212A.test", "https://k.test", false},
		{"other port", "http://h.test:8080", "http://h.test:8081", false},
		{"explicit non default port", "https://h.test", "https://h.test:8443", false},
		{"the other scheme's default port", "http://h.test", "http://h.test:443", false},
		{"port written with a leading zero", "https://h.test", "https://h.test:0443", false},
		{"other ipv6", "http://[::1]", "http://[::2]", false},
		{"unsupported scheme, even identical", "ftp://h.test", "ftp://h.test", false},
		{"no scheme", "//h.test/a", "//h.test/a", false},
		{"no host", "http:///a", "http:///a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := mustURL(t, tt.a), mustURL(t, tt.b)
			if got := sameorigin.Same(a, b); got != tt.want {
				t.Errorf("Same(%s, %s) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
			if got := sameorigin.Same(b, a); got != tt.want {
				t.Errorf("Same(%s, %s) = %v, want %v", tt.b, tt.a, got, tt.want)
			}
		})
	}
}

func TestOrigin(t *testing.T) {
	first, ok := sameorigin.Origin(mustURL(t, "HTTPS://u:p@H.Test/a?q=1"))
	second, ok2 := sameorigin.Origin(mustURL(t, "https://h.test:443/b"))
	if !ok || !ok2 || first != second {
		t.Errorf("Origin of one origin written twice = (%q, %v) and (%q, %v)", first, ok, second, ok2)
	}
	other, ok := sameorigin.Origin(mustURL(t, "https://h.test:8443"))
	if !ok || other == first {
		t.Errorf("Origin of another port = (%q, %v), want one different from %q", other, ok, first)
	}
	for _, raw := range []string{"ftp://h.test", "/relative", "http:///a"} {
		if got, ok := sameorigin.Origin(mustURL(t, raw)); ok {
			t.Errorf("Origin(%s) = (%q, true), want false", raw, got)
		}
	}
}

func TestRefusedErrorSaysNoAddress(t *testing.T) {
	for _, change := range []bool{false, true} {
		var err error = &sameorigin.RefusedError{Change: change}
		if msg := err.Error(); msg == "" || strings.Contains(msg, "://") {
			t.Errorf("RefusedError{Change: %v}.Error() = %q, want a fixed sentence with no URL", change, msg)
		}
		var target *sameorigin.RefusedError
		if !errors.As(err, &target) {
			t.Errorf("errors.As does not find *RefusedError")
		}
	}
}
