package sameorigin_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/sameorigin"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type closeSpy struct {
	io.Reader
	closed bool
}

func (c *closeSpy) Close() error { c.closed = true; return nil }

// roundTrip sends one request through a Guard whose next transport answers
// status with the given Location ("" means no header).
func roundTrip(t *testing.T, method, target string, status int, location string) (*http.Response, *http.Response, *closeSpy, error) {
	t.Helper()
	body := &closeSpy{Reader: strings.NewReader("x")}
	answer := &http.Response{StatusCode: status, Header: http.Header{}, Body: body}
	if location != "" {
		answer.Header.Set("Location", location)
	}
	guard := &sameorigin.Guard{Next: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return answer, nil
	})}
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := guard.RoundTrip(req)
	return resp, answer, body, err
}

func TestGuardRefuses(t *testing.T) {
	type tc struct {
		name, method, location string
		status                 int
		// wantChange is nil where the story does not say.
		wantChange *bool
	}
	yes, no := true, false
	var tests []tc
	for _, status := range []int{301, 302, 303, 307, 308} {
		s := http.StatusText(status)
		tests = append(tests,
			tc{"GET to another host " + s, "GET", "https://other.test/a", status, &no},
			tc{"POST to another host " + s, "POST", "https://other.test/a", status, nil},
		)
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, status := range []int{301, 302, 303} {
			tests = append(tests, tc{method + " replayed as GET " + http.StatusText(status), method, "/moved", status, &yes})
		}
	}
	tests = append(tests,
		tc{"scheme downgrade", "GET", "http://forge.test/a", 302, &no},
		tc{"other port", "GET", "https://forge.test:8443/a", 302, &no},
		tc{"protocol relative to another host", "GET", "//other.test/a", 302, &no},
		tc{"trailing dot", "GET", "https://forge.test./a", 302, &no},
		tc{"unsupported scheme", "GET", "ftp://forge.test/a", 302, &no},
		tc{"unreadable location", "GET", "http://[::1", 302, nil},
		tc{"unreadable escape", "GET", "/%zz", 302, nil},
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, _, body, err := roundTrip(t, tt.method, "https://forge.test/api/x", tt.status, tt.location)
			var refused *sameorigin.RefusedError
			if !errors.As(err, &refused) {
				t.Fatalf("err = %v, want *RefusedError", err)
			}
			if resp != nil {
				t.Errorf("response = %v, want nil", resp.StatusCode)
			}
			if !body.closed {
				t.Errorf("the body of the refused answer was not closed")
			}
			if tt.wantChange != nil && refused.Change != *tt.wantChange {
				t.Errorf("Change = %v, want %v", refused.Change, *tt.wantChange)
			}
		})
	}
}

// A host that only Unicode case mapping turns into the forge's is another one.
func TestGuardRefusesALookAlikeHost(t *testing.T) {
	for _, location := range []string{"http://g%C4%B0tlab.example.com/x", "http://g\u0130tlab.example.com/x"} {
		_, _, _, err := roundTrip(t, "GET", "http://gitlab.example.com/api", 302, location)
		var refused *sameorigin.RefusedError
		if !errors.As(err, &refused) {
			t.Errorf("Location %s: err = %v, want *RefusedError", location, err)
		}
	}
}

func TestGuardPasses(t *testing.T) {
	tests := []struct {
		name, method, location string
		status                 int
	}{
		{"200", "GET", "", 200},
		{"201 with a foreign Location is not a redirect", "POST", "https://other.test/a", 201},
		{"3xx without Location", "GET", "", 302},
		{"write 3xx without Location", "DELETE", "", 301},
		{"GET 301 same origin", "GET", "/moved", 301},
		{"HEAD 302 same origin", "HEAD", "/moved", 302},
		{"relative path", "GET", "moved", 302},
		{"query only", "GET", "?page=2", 302},
		{"absolute with the default port", "GET", "https://FORGE.test:443/a", 302},
		{"POST 307 same origin", "POST", "/moved", 307},
		{"POST 308 same origin", "POST", "https://forge.test/moved", 308},
		{"DELETE 307 same origin", "DELETE", "/moved", 307},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, answer, body, err := roundTrip(t, tt.method, "https://forge.test/api/x", tt.status, tt.location)
			if err != nil {
				t.Fatalf("err = %v, want none", err)
			}
			if resp != answer {
				t.Errorf("the answer was not passed as it is")
			}
			if body.closed {
				t.Errorf("the body of a passed answer was closed")
			}
		})
	}
}

func TestGuardKeepsTheTransportError(t *testing.T) {
	boom := errors.New("boom")
	guard := &sameorigin.Guard{Next: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, boom })}
	req, err := http.NewRequest("GET", "https://forge.test", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if _, err := guard.RoundTrip(req); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the transport's", err)
	}
}

func TestNewClientWiring(t *testing.T) {
	client := sameorigin.NewClient()
	guard, ok := client.Transport.(*sameorigin.Guard)
	if !ok {
		t.Fatalf("Transport = %T, want *sameorigin.Guard", client.Transport)
	}
	if transport, ok := guard.Next.(*http.Transport); !ok || transport.Proxy == nil {
		t.Errorf("Guard.Next = %T, want the netproxy transport", guard.Next)
	}
	if client.CheckRedirect == nil {
		t.Fatal("CheckRedirect is nil")
	}
	first, _ := http.NewRequest("GET", "https://forge.test/a", nil)
	foreign, _ := http.NewRequest("GET", "https://other.test/a", nil)
	same, _ := http.NewRequest("GET", "https://forge.test/b", nil)

	var refused *sameorigin.RefusedError
	// The rule is applied against the first request, not the latest one.
	if err := client.CheckRedirect(foreign, []*http.Request{first, foreign}); !errors.As(err, &refused) {
		t.Errorf("CheckRedirect to another origin = %v, want *RefusedError", err)
	}
	if err := client.CheckRedirect(same, []*http.Request{first}); err != nil {
		t.Errorf("CheckRedirect on the same origin = %v, want nil", err)
	}
}

// Setting CheckRedirect drops net/http's own limit of 10, so a loop on one
// origin must still end.
func TestNewClientStillStopsARedirectLoop(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 30 {
			http.Redirect(w, r, "/again", http.StatusFound)
		}
	}))
	t.Cleanup(srv.Close)

	resp, err := sameorigin.NewClient().Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Errorf("a redirect loop ended without an error")
	}
	if n := hits.Load(); n > 10 {
		t.Errorf("the server was asked %d times, want at most 10", n)
	}
}

func TestNewClientNeverReachesAnotherOrigin(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	t.Cleanup(other.Close)
	first := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	t.Cleanup(first.Close)

	resp, err := sameorigin.NewClient().Get(first.URL)
	if err == nil {
		_ = resp.Body.Close()
	}
	var refused *sameorigin.RefusedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want *RefusedError", err)
	}
	if reached.Load() != 0 {
		t.Errorf("the other origin was reached")
	}
}
