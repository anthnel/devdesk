package git

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// redirectingForge serves a real repository (git http-backend) at "/repo.git" and answers "/repo/..." with a
// 301 to it, as a forge does for a URL without `.git` or a renamed project. It returns the forge's origin and
// the URL that is redirected.
func redirectingForge(t *testing.T) (origin, redirectedURL string) {
	t.Helper()
	bare := gitrepo.Bare(t)
	backend := gitrepo.HTTPHandler(t, bare)
	name := filepath.Base(bare.Root)
	short := "/" + strings.TrimSuffix(name, ".git") + "/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, short); ok {
			http.Redirect(w, r, "/"+name+"/"+rest+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, srv.URL + strings.TrimSuffix(short, "/")
}

// assertRedirected holds the error of a command the forge redirected while it carried the token: it says so
// (ForgeRedirected, errors.Is ErrForgeRedirected), and its text is the fixed cause, never git's line, which
// names the URL.
func assertRedirected(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("the command with the token followed the redirect")
	}
	if !ForgeRedirected(err) {
		t.Fatalf("ForgeRedirected(%v) is false", err)
	}
	if strings.Contains(err.Error(), "http") || strings.Contains(err.Error(), "glpat") {
		t.Errorf("the error names a URL or the token: %q", err)
	}
}

// F of ws and of the git view: a sync whose fetch carried the token and that the forge redirected fails with
// the fixed cause; without a token git follows the redirect and the sync works (the control).
func TestASyncTheForgeRedirectsSaysSo(t *testing.T) {
	origin, url := redirectingForge(t)
	r := gitrepo.New(t)
	r.SetConfig("remote.origin.url", url)

	if _, err := Sync(r.Root, SyncOptions{}); err != nil {
		t.Fatalf("the sync without a token through the redirect failed (%v): the control is dead", err)
	}
	result, err := Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: origin})
	assertRedirected(t, err)
	if result.TokenWithheld {
		t.Error("the token was withheld: the remote is of the forge's origin")
	}
	if err.Error() != RedirectedCause {
		t.Errorf("the error reads %q, want %q", err, RedirectedCause)
	}
}

// The explorer's clone pipeline.
func TestACloneTheForgeRedirectsSaysSo(t *testing.T) {
	_, url := redirectingForge(t)
	if err := Clone(url, cloneTarget(t), CloneOptions{}); err != nil {
		t.Fatalf("the clone without a token through the redirect failed (%v): the control is dead", err)
	}
	err := Clone(url, cloneTarget(t), CloneOptions{Token: "glpat-canary"})
	assertRedirected(t, err)
}

// The template fetch over git.
func TestARemoteArchiveTheForgeRedirectsSaysSo(t *testing.T) {
	gitrepo.ScratchTemp(t)
	_, url := redirectingForge(t)
	if _, err := ArchiveRemote(context.Background(), url, "", "", "", 1<<20); err != nil {
		t.Fatalf("the archive without a token through the redirect failed (%v): the control is dead", err)
	}
	_, err := ArchiveRemote(context.Background(), url, "", "", "glpat-canary", 1<<20)
	assertRedirected(t, err)
}

// A failure that is not a redirect is not said as one, with the token sent: a forge that answers 404.
func TestAFailureThatIsNotARedirectIsNotSaidAsOne(t *testing.T) {
	f := newForge(t)
	r := gitrepo.New(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")
	_, err := Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: f.url})
	if err == nil {
		t.Fatal("a fetch of a forge that answers 404 succeeded")
	}
	if !f.sawAnAuthorization() {
		t.Fatal("the forge never saw the token: the test proves nothing")
	}
	if ForgeRedirected(err) {
		t.Errorf("a 404 is said as a redirect: %v", err)
	}
}
