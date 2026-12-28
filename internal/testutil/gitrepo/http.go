package gitrepo

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// HTTPRemote serves a bare repository over smart HTTP with the git of the machine (`git http-backend`
// behind net/http/cgi), pushes accepted, and returns its URL. A push to it is a push to ANOTHER machine as
// far as git is concerned: no receiving repository runs on the pusher's side, which a local path or a
// file:// URL cannot say (git starts `git-receive-pack` on this machine for those, and the hooks of the
// repository that receives run here). It is what the view's push tests need, since the view refuses an
// address that is a folder of this machine. The server answers on the loopback and ends with the test; a
// test that pushes to it sets NO_PROXY itself (HTTPRemote does: a proxy of the machine would take the
// request). The test is skipped, with the reason, where the program is not there, and fails when CI is set.
func HTTPRemote(t testing.TB, bare *Repo) string {
	t.Helper()
	srv := httptest.NewServer(HTTPHandler(t, bare))
	t.Cleanup(srv.Close)
	return srv.URL + "/" + filepath.Base(bare.Root)
}

// HTTPHandler is the smart HTTP handler HTTPRemote serves, for a test that wraps it (to see the headers a
// request carried) or serves it behind a server of its own. The repository is at "/" + its base name. It
// skips or fails the test as HTTPRemote does, and sets NO_PROXY for the loopback the same way.
func HTTPHandler(t testing.TB, bare *Repo) http.Handler {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("git http-backend is served through a CGI handler that the harness does not run on Windows")
	}
	backend := filepath.Join(bare.Git("--exec-path"), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		// on a developer's machine a missing program skips the tests that need it, with the reason; in CI it
		// fails them, so that a runner without it cannot turn the whole suite of Z into green skips
		if os.Getenv("CI") != "" {
			t.Fatalf("git http-backend is not installed (%v), and the push tests of the git view need it", err)
		}
		t.Skipf("git http-backend is not installed: %v", err)
	}
	bare.SetConfig("http.receivepack", "true")
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
	handler := &cgi.Handler{
		Path: backend,
		Root: "/",
		Env:  append(bare.Env(), "GIT_PROJECT_ROOT="+filepath.Dir(bare.Root), "GIT_HTTP_EXPORT_ALL=1"),
		// the child needs a PATH to find git-upload-pack and git-receive-pack
		InheritEnv: []string{"PATH"},
	}
	return handler
}
