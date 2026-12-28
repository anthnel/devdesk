// Package sameorigin keeps an HTTP client that carries a credential on the
// origin it was configured for (DEVDESK-1075).
//
// net/http drops Authorization when a redirect changes host, but not when it
// changes port or scheme, and it forwards a custom header such as GitLab's
// PRIVATE-TOKEN anywhere. It also repeats a redirected write as a GET, whose
// success reads as the success of the write.
package sameorigin

import (
	"errors"
	"net"
	"net/http"
	"net/url"

	"github.com/anthnel/devdesk/internal/netproxy"
)

// maxRedirects is the net/http default, which setting CheckRedirect drops.
const maxRedirects = 10

// LowerASCII lowers A-Z only, the case folding of a host name. Unicode case
// mapping would turn another host into an ASCII one: U+0130 lowers to i.
func LowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// Origin is the scheme, host and port of u, with the scheme's default port
// made explicit. It reports false for anything that is not an http or https
// URL with a host.
func Origin(u *url.URL) (string, bool) {
	scheme := LowerASCII(u.Scheme)
	port := u.Port()
	switch {
	case scheme != "http" && scheme != "https", u.Hostname() == "":
		return "", false
	case port != "":
	case scheme == "http":
		port = "80"
	default:
		port = "443"
	}
	return scheme + "://" + net.JoinHostPort(LowerASCII(u.Hostname()), port), true
}

// Same reports whether a and b have one origin.
func Same(a, b *url.URL) bool {
	first, ok := Origin(a)
	second, ok2 := Origin(b)
	return ok && ok2 && first == second
}

// RefusedError is a redirect that was not followed. It names no address: a
// Location may carry a secret.
type RefusedError struct {
	// Change is true for a write redirected on its own origin, which would have
	// been repeated as a GET.
	Change bool
}

func (e *RefusedError) Error() string {
	if e.Change {
		return "refusing to repeat a redirected write as a read"
	}
	return "refusing redirect to another origin"
}

// isWrite reports whether a method changes something on the server.
func isWrite(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// Guard refuses, on the answer, a redirect that must not be followed. It works
// below http.Client, so it also holds for a client whose CheckRedirect an SDK
// replaced.
type Guard struct {
	Next http.RoundTripper
}

// RoundTrip passes every answer through but a refused redirect.
func (g *Guard) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := g.Next.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	if refused := refusal(req, resp); refused != nil {
		_ = resp.Body.Close()
		return nil, refused
	}
	return resp, nil
}

// refusal judges one answer, nil when it may be passed on.
func refusal(req *http.Request, resp *http.Response) error {
	var repeatedAsRead bool
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
		repeatedAsRead = true
	case http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return nil
	}
	location := resp.Header.Get("Location")
	if location == "" {
		return nil
	}
	target, err := req.URL.Parse(location)
	if err != nil || !Same(req.URL, target) {
		return &RefusedError{}
	}
	if repeatedAsRead && isWrite(req.Method) {
		return &RefusedError{Change: true}
	}
	return nil
}

// NewClient is an HTTP client that follows the proxy environment and stays on
// the origin of each request.
func NewClient() *http.Client {
	return &http.Client{
		Transport:     &Guard{Next: netproxy.NewTransport(nil)},
		CheckRedirect: checkRedirect,
	}
}

// checkRedirect is the backstop of Guard: the same rule, against the first
// request.
func checkRedirect(req *http.Request, via []*http.Request) error {
	first := via[0]
	if !Same(first.URL, req.URL) {
		return &RefusedError{}
	}
	if isWrite(first.Method) && req.Method != first.Method {
		return &RefusedError{Change: true}
	}
	if len(via) >= maxRedirects {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}
