package gitview

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// redirectingForgeFor serves the repository at served behind a forge that answers its URL without `.git` with
// a 301 to the one with it, on the same origin, as a forge does. It returns the forge's origin and the URL that
// is redirected.
func redirectingForgeFor(t *testing.T, served string) (origin, short string) {
	t.Helper()
	target, err := url.Parse(served)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host})
	full := target.Path
	bare := strings.TrimSuffix(full, ".git") + "/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, bare); ok {
			http.Redirect(w, r, full+"/"+rest+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		r.Header.Del("Authorization")
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, srv.URL + strings.TrimSuffix(bare, "/")
}

// DEVDESK-1031: a token never follows a redirect, so F of a remote the forge redirects fails; the view says what
// to do, by the remote's name, at Error, and neither the token nor the URL reaches a surface. The control: the
// same F with no forge token follows the redirect and fast-forwards.
func TestFSaysTheForgeRedirectedTheRemote(t *testing.T) {
	t.Run("control: no token", func(t *testing.T) {
		work, _, served := tokenWorld(t)
		_, short := redirectingForgeFor(t, served)
		work.SetConfig("remote.origin.url", short)
		p := pressF(t, openedWritable(t, work.Root))
		if _, res := p.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("F without a token through the redirect: %v, footer %q (%q)", res.Outcome, p.g.footer, res.LogText())
		}
	})

	work, _, served := tokenWorld(t)
	origin, short := redirectingForgeFor(t, served)
	work.SetConfig("remote.origin.url", short)
	m := openedWritable(t, work.Root)
	logs := canary.CaptureLog(t, "log")
	m = m.WithForgeToken(secretsWith(t, origin), origin)

	p := pressF(t, m)
	_, res := p.finish(t)

	want := gitgraph.ForgeRedirected("origin")
	if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeForgeRedirected {
		t.Fatalf("outcome %v, refusal %q, footer %q (%q)", res.Outcome, res.Refusal.Code, p.g.footer, res.LogText())
	}
	if p.g.footer != want.Text || p.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want %q at Error", p.g.footer, p.g.level, want.Text)
	}
	if strings.Contains(p.g.footer, "http") {
		t.Errorf("the footer names a URL: %q", p.g.footer)
	}
	canary.AssertAbsent(t, logs,
		canary.Static("footer", p.g.footer), canary.Static("status", p.status), canary.Static("detail", res.Detail),
		canary.Static("log text", res.LogText()), canary.Static("output", res.Output), canary.Static("refusal", res.Refusal.Text))
}
