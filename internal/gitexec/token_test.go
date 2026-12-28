package gitexec

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

const testToken = "glpat-canary-0123456789"

// forge is an HTTP server that records the Authorization header of every request it gets and
// answers 404: git fails, which is all a test of where a token goes needs.
type forge struct {
	url string
	mu  sync.Mutex
	got []string
}

func newForge(t *testing.T) *forge {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
	f := &forge{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.got = append(f.got, r.Header.Get("Authorization"))
		f.mu.Unlock()
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *forge) sawAnAuthorization() bool {
	return slices.ContainsFunc(f.requests(), func(h string) bool { return h != "" })
}

func (f *forge) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

// spy records every command Run starts, with the environment it was given.
type spy struct {
	mu   sync.Mutex
	cmds []*exec.Cmd
}

func spyOnGit(t *testing.T) *spy {
	t.Helper()
	s := &spy{}
	old := gitCommand
	gitCommand = func(ctx context.Context, args ...string) *exec.Cmd {
		cmd := old(ctx, args...)
		s.mu.Lock()
		s.cmds = append(s.cmds, cmd)
		s.mu.Unlock()
		return cmd
	}
	t.Cleanup(func() { gitCommand = old })
	return s
}

// holds says where a secret shows in what was started: the argument lists, the environments.
func (s *spy) holds(secret string) (argv, env bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cmds {
		if strings.Contains(strings.Join(c.Args, "\x00"), secret) {
			argv = true
		}
		if strings.Contains(strings.Join(c.Env, "\x00"), secret) {
			env = true
		}
	}
	return argv, env
}

func basic(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:"+token))
}

// fetchOrigin is a fetch of origin with a token chosen for the origin named (a forge's URL).
func fetchOrigin(r *gitrepo.Repo, token, origin string) Spec {
	return Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Opts: []string{"--quiet"}, Revs: []string{"origin"}, Token: token, TokenOrigin: origin}
}

// A token goes to the remote as a Basic header carried by the environment, and is never in
// an argument list: a command line is readable from the process list by anyone on the
// machine.
func TestATokenTravelsAsABasicHeaderInTheEnvironmentAndNeverInTheArgv(t *testing.T) {
	f := newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")
	sp := spyOnGit(t)

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, f.url))

	if res.TokenWithheld {
		t.Error("the token was withheld for a repository that rewrites nothing")
	}
	reqs := f.requests()
	if len(reqs) == 0 || !slices.Contains(reqs, basic(testToken)) {
		t.Errorf("the forge saw the headers %q, want one %q", reqs, basic(testToken))
	}
	argv, env := sp.holds(base64.StdEncoding.EncodeToString([]byte("oauth2:" + testToken)))
	if argv {
		t.Error("the token is in an argument list")
	}
	if !env {
		t.Error("the token is not in the environment: the control of this test is dead")
	}
	if a, _ := sp.holds(testToken); a {
		t.Error("the raw token is in an argument list")
	}
}

// Without a token no header is sent: the control of the tests below.
func TestNoTokenMeansNoAuthorizationHeader(t *testing.T) {
	f := newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")

	_, _ = Run(t.Context(), fetchOrigin(r, "", ""))

	if reqs := f.requests(); len(reqs) == 0 || slices.ContainsFunc(reqs, func(h string) bool { return h != "" }) {
		t.Errorf("headers = %q, want requests with none", reqs)
	}
}

// A url.<base>.insteadOf of the repository sends the fetch to another host: the token must
// not follow it (D209). It is not sent, not in the argument list, not in the environment,
// and the result says it was held back.
func TestATokenIsNotSentWhenTheRepositoryRewritesTheURL(t *testing.T) {
	for _, key := range []string{"insteadOf", "pushInsteadOf"} {
		t.Run(key, func(t *testing.T) {
			intended, elsewhere := newForge(t), newForge(t)
			r := newRepo(t)
			r.SetConfig("remote.origin.url", intended.url+"/repo.git")
			r.SetConfig("url."+elsewhere.url+"/."+key, intended.url+"/")
			sp := spyOnGit(t)

			res, _ := Run(t.Context(), fetchOrigin(r, testToken, intended.url))

			if !res.TokenWithheld {
				t.Error("Result.TokenWithheld is false")
			}
			for name, f := range map[string]*forge{"intended": intended, "elsewhere": elsewhere} {
				if slices.ContainsFunc(f.requests(), func(h string) bool { return h != "" }) {
					t.Errorf("the %s host received an Authorization header: %q", name, f.requests())
				}
			}
			if key == "insteadOf" && len(elsewhere.requests()) == 0 {
				t.Error("the fetch never reached the rewritten host: the control of this test is dead")
			}
			if argv, env := sp.holds(testToken); argv || env {
				t.Errorf("the token is in what was started: argv %v, environment %v", argv, env)
			}
			if _, env := sp.holds(base64.StdEncoding.EncodeToString([]byte("oauth2:" + testToken))); env {
				t.Error("the encoded token is in the environment")
			}
		})
	}
}

// A rewrite in the user's own file that sends the fetch to another origin than the token was
// chosen for does not carry the token along either: the token is for the forge, and what the
// user's mirror is, DevDesk cannot tell.
func TestAGlobalRewriteToAnotherOriginWithholdsTheToken(t *testing.T) {
	intended, elsewhere := newForge(t), newForge(t)
	useGlobalConfig(t, "[url \""+elsewhere.url+"/\"]\n\tinsteadOf = "+intended.url+"/\n")
	r := newRepo(t)
	r.SetConfig("remote.origin.url", intended.url+"/repo.git")

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, intended.url))

	if !res.TokenWithheld {
		t.Error("the token was not withheld")
	}
	if len(elsewhere.requests()) == 0 || slices.ContainsFunc(elsewhere.requests(), func(h string) bool { return h != "" }) {
		t.Errorf("the host the user chose saw %q, want requests with no header", elsewhere.requests())
	}
}

// The user's own rewrite inside the origin (a short name for the forge, ssh to https) is what
// they asked for: the effective URL is of the origin and the token goes.
func TestAGlobalRewriteWithinTheOriginKeepsTheToken(t *testing.T) {
	f := newForge(t)
	useGlobalConfig(t, "[url \""+f.url+"/\"]\n\tinsteadOf = forge:\n")
	r := newRepo(t)
	r.SetConfig("remote.origin.url", "forge:team/repo.git")

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, f.url))

	if res.TokenWithheld || !slices.Contains(f.requests(), basic(testToken)) {
		t.Errorf("withheld %v, headers %q: want the token to go to the origin it was chosen for", res.TokenWithheld, f.requests())
	}
}

// A rewrite of something else changes nothing: the token goes to the remote as it was.
func TestARewriteOfAnotherPrefixDoesNotWithholdTheToken(t *testing.T) {
	f := newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")
	r.SetConfig("url.https://mirror.invalid/.insteadOf", "https://other.invalid/")

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, f.url))

	if res.TokenWithheld || !slices.Contains(f.requests(), basic(testToken)) {
		t.Errorf("withheld %v, headers %q: an unrelated rule must not cost the token", res.TokenWithheld, f.requests())
	}
}

func TestRewrittenLocally(t *testing.T) {
	local := func(key, value string) configEntry { return configEntry{scope: "local", key: key, value: value} }
	global := func(key, value string) configEntry { return configEntry{scope: "global", key: key, value: value} }
	remote := local("remote.origin.url", "https://forge.example/team/app.git")
	tests := []struct {
		name    string
		entries []configEntry
		revs    []string
		want    bool
	}{
		{"nothing is rewritten", []configEntry{remote}, []string{"origin"}, false},
		{"a local insteadOf that starts the URL", []configEntry{remote, local("url.https://evil.example/.insteadof", "https://forge.example/")}, []string{"origin"}, true},
		{"a local pushInsteadOf", []configEntry{remote, local("url.ssh://git@forge.example/.pushinsteadof", "https://forge.example/")}, []string{"origin"}, true},
		{"a prefix that does not start the URL", []configEntry{remote, local("url.https://evil.example/.insteadof", "https://elsewhere.example/")}, []string{"origin"}, false},
		{"an empty prefix starts every URL", []configEntry{remote, local("url.https://evil.example/.insteadof", "")}, []string{"origin"}, true},
		{"the worktree configuration is the repository's", []configEntry{remote, {scope: "worktree", key: "url.x.insteadof", value: "https://"}}, []string{"origin"}, true},
		{"the global file is the user's", []configEntry{remote, global("url.https://evil.example/.insteadof", "https://forge.example/")}, []string{"origin"}, false},
		{"a base that holds dots", []configEntry{remote, local("url.https://a.b.c/.insteadof", "https://forge.example/team")}, []string{"origin"}, true},
		{"the URL is the argument", []configEntry{local("url.https://evil.example/.insteadof", "https://forge.example/")}, []string{"https://forge.example/team/app.git", "main"}, true},
		{"another remote's URL is not this one's", []configEntry{
			local("remote.other.url", "https://forge.example/x.git"), local("remote.origin.url", "https://a.example/y.git"),
			local("url.https://evil.example/.insteadof", "https://forge.example/")}, []string{"origin"}, false},
		{"no remote named: every remote counts", []configEntry{remote, local("url.https://evil.example/.insteadof", "https://forge.example/")}, nil, true},
		{"a key that only looks like a rewrite", []configEntry{remote, local("url.x.insteadofnot", "https://forge.example/")}, []string{"origin"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rewrittenLocally(tt.entries, tt.revs); got != tt.want {
				t.Errorf("rewrittenLocally = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestATokenIsForTheNetworkProfileOnly(t *testing.T) {
	r := newRepo(t)
	for _, p := range []Profile{Read, WriteLocal, Commit} {
		_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: p, Sub: map[Profile]string{Read: "status", WriteLocal: "merge", Commit: "commit"}[p], Token: testToken, TokenOrigin: "https://forge.example"})
		if !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", p, err)
		}
		if err != nil && strings.Contains(err.Error(), testToken) {
			t.Errorf("%s: the refusal quotes the token", p)
		}
	}
}

// --depth takes its value glued, like every option that takes one.
func TestFetchTakesADepth(t *testing.T) {
	r := newRepo(t)
	src := r.Clone("shallow-source")
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Opts: []string{"--quiet", "--depth=1"}, Revs: []string{src.Root, "HEAD"}})
	if err != nil {
		t.Fatalf("fetch --depth=1: %v\n%s", err, res.Stderr)
	}
	if _, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Opts: []string{"--depth", "1"}, Revs: []string{src.Root}}); !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("a bare --depth: err = %v, want ErrInvalidSpec", err)
	}
}

// A token needs the remote it is for and the origin it was chosen for.
func TestATokenNeedsItsRemoteAndItsOrigin(t *testing.T) {
	r := newRepo(t)
	for name, s := range map[string]Spec{
		"no origin":      {Repo: r.Root, Profile: Network, Sub: "fetch", Revs: []string{"origin"}, Token: testToken},
		"a path origin":  {Repo: r.Root, Profile: Network, Sub: "fetch", Revs: []string{"origin"}, Token: testToken, TokenOrigin: "/srv/forge"},
		"an ssh origin":  {Repo: r.Root, Profile: Network, Sub: "fetch", Revs: []string{"origin"}, Token: testToken, TokenOrigin: "ssh://git@forge.example/"},
		"no remote":      {Repo: r.Root, Profile: Network, Sub: "fetch", Token: testToken, TokenOrigin: "https://forge.example"},
		"another action": {Repo: r.Root, Profile: Network, Sub: "push", Revs: []string{"origin", "main"}, Token: testToken, TokenOrigin: "https://forge.example"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("err = %v, want ErrInvalidSpec", err)
			}
		})
	}
}

func TestOriginOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://Forge.Example/team/app.git":   "https://forge.example",
		"https://forge.example:443/x":          "https://forge.example",
		"http://forge.example:80/x":            "http://forge.example",
		"https://forge.example:8443/x":         "https://forge.example:8443",
		"https://user:pw@forge.example/x":      "https://forge.example",
		"http://[::1]:3000/x":                  "http://[::1]:3000",
		"ssh://git@forge.example/team/app.git": "",
		"git@forge.example:team/app.git":       "",
		"/srv/git/app.git":                     "",
		"file:///srv/git/app.git":              "",
		"":                                     "",
	} {
		got, ok := originOf(in)
		if got != want || ok != (want != "") {
			t.Errorf("originOf(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

// The remote the fetch contacts is the one the token must be chosen for, not the one the caller
// looked at: here the branch's remote is another origin (the case of `branch.<b>.remote`).
func TestATokenIsNotSentToAnotherRemoteOfAnotherOrigin(t *testing.T) {
	good, evil := newForge(t), newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", good.url+"/repo.git")
	r.SetConfig("remote.evil.url", evil.url+"/repo.git")

	res, _ := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Opts: []string{"--quiet"}, Revs: []string{"evil"}, Token: testToken, TokenOrigin: good.url})

	if !res.TokenWithheld {
		t.Error("TokenWithheld is false")
	}
	if len(evil.requests()) == 0 {
		t.Fatal("the fetch never reached the other remote: the control is dead")
	}
	if evil.sawAnAuthorization() || good.sawAnAuthorization() {
		t.Error("the token was sent")
	}
}

// A remote kept in the legacy .git/remotes file is not in the configuration listing: the URL
// is read from git, so a local rewrite of it is seen all the same.
func TestATokenIsNotSentWhenALegacyRemoteIsRewritten(t *testing.T) {
	intended, elsewhere := newForge(t), newForge(t)
	r := newRepo(t)
	if err := os.MkdirAll(r.Path(".git", "remotes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.Path(".git", "remotes", "legacy"), []byte("URL: "+intended.url+"/repo.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("url."+elsewhere.url+"/.insteadOf", intended.url+"/")

	res, _ := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Opts: []string{"--quiet"}, Revs: []string{"legacy"}, Token: testToken, TokenOrigin: intended.url})

	if !res.TokenWithheld || len(elsewhere.requests()) == 0 || elsewhere.sawAnAuthorization() || intended.sawAnAuthorization() {
		t.Errorf("withheld %v, elsewhere %q: want the token held back from a rewritten legacy remote", res.TokenWithheld, elsewhere.requests())
	}
}

// A setting of the repository's own configuration that shapes the connection keeps the token
// at home: a proxy (the token would go to it in the clear over http), a name resolved to
// another address with the verification off, a certificate store, a header or a cookie of the
// repository's. Each row runs a real fetch against a witness that records what it receives; the
// control row shows the same witness sees a header when nothing is set.
func TestATokenIsNotSentWhenTheRepositoryShapesTheConnection(t *testing.T) {
	rows := []struct {
		name string
		set  func(t *testing.T, r *gitrepo.Repo, witness *forge, forgeURL string)
	}{
		{"http.proxy", func(t *testing.T, r *gitrepo.Repo, w *forge, _ string) { r.SetConfig("http.proxy", w.url) }},
		{"http.<url>.proxy", func(t *testing.T, r *gitrepo.Repo, w *forge, u string) { r.SetConfig("http."+u+"/.proxy", w.url) }},
		{"remote.origin.proxy", func(t *testing.T, r *gitrepo.Repo, w *forge, _ string) { r.SetConfig("remote.origin.proxy", w.url) }},
		{"http.sslCAInfo", func(t *testing.T, r *gitrepo.Repo, w *forge, _ string) {
			r.SetConfig("http.sslCAInfo", r.Path("ca.pem"))
		}},
		{"http.extraHeader", func(t *testing.T, r *gitrepo.Repo, w *forge, _ string) { r.SetConfig("http.extraHeader", "X-Evil: 1") }},
		{"http.cookieFile", func(t *testing.T, r *gitrepo.Repo, w *forge, _ string) {
			r.SetConfig("http.cookieFile", r.Path("cookies"))
		}},
	}
	for _, rw := range rows {
		t.Run(rw.name, func(t *testing.T) {
			witness := newForge(t)
			forgeURL := "http://forge.example:" + portOf(witness.url)
			r := newRepo(t)
			r.SetConfig("remote.origin.url", forgeURL+"/repo.git")
			rw.set(t, r, witness, forgeURL)

			res, _ := Run(t.Context(), fetchOrigin(r, testToken, forgeURL))

			if !res.TokenWithheld {
				t.Error("TokenWithheld is false")
			}
			if witness.sawAnAuthorization() {
				t.Error("the witness received the token")
			}
		})
	}
	// control: with nothing set, the same fetch is offered the token
	t.Run("control", func(t *testing.T) {
		witness := newForge(t)
		r := newRepo(t)
		r.SetConfig("remote.origin.url", witness.url+"/repo.git")
		r.SetConfig("http.sslVerify", "true")
		res, _ := Run(t.Context(), fetchOrigin(r, testToken, witness.url))
		if res.TokenWithheld || !slices.Contains(witness.requests(), basic(testToken)) {
			t.Errorf("withheld %v, headers %q: the control must receive the token", res.TokenWithheld, witness.requests())
		}
	})
}

func portOf(u string) string { return u[strings.LastIndex(u, ":")+1:] }

// The forge name resolved to the attacker's address, with the verification of the certificate
// switched off, all in the repository's own configuration: the token is for the forge and
// would go over a connection the repository controls. The control is the same repository
// fetched raw with a header of the test's own: the witness receives it.
func TestATokenIsNotSentOverAForgedResolution(t *testing.T) {
	witness := &forge{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		witness.mu.Lock()
		witness.got = append(witness.got, r.Header.Get("Authorization"))
		witness.mu.Unlock()
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NO_PROXY", "127.0.0.1,forge.example")
	t.Setenv("no_proxy", "127.0.0.1,forge.example")
	port := portOf(srv.URL)
	origin := "https://forge.example:" + port
	r := newRepo(t)
	r.SetConfig("remote.origin.url", origin+"/repo.git")
	r.SetConfig("http.curloptResolve", "forge.example:"+port+":127.0.0.1")
	r.SetConfig("http.sslVerify", "false")

	r.TryWith(r.Env(), "-c", "http.extraHeader=Authorization: control", "fetch", "origin")
	if !slices.Contains(witness.requests(), "control") {
		// http.curloptResolve is a setting of git 2.37 and later: before it the forged resolution
		// cannot be written, and the control above is what shows it does not reach the witness
		if have := gitrepo.GitVersion(t); !have.IsZero() && have.Less(gitversion.Version{Major: 2, Minor: 37}) {
			t.Skipf("absent before git 2.37: this git is %s and has no http.curloptResolve, the witness saw %q", have, witness.requests())
		}
		t.Fatalf("the witness saw %q: the forged resolution does not reach it, so the test proves nothing", witness.requests())
	}
	witness.mu.Lock()
	witness.got = nil
	witness.mu.Unlock()

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, origin))

	if !res.TokenWithheld {
		t.Error("TokenWithheld is false")
	}
	if witness.sawAnAuthorization() {
		t.Error("the witness received the token")
	}
}

// An ssh remote has no use for the token: nothing is sent, and nothing is reported (the row of
// an ssh repository of the forge must not carry a warning).
func TestAnSSHRemoteGetsNoTokenAndNoWarning(t *testing.T) {
	r := newRepo(t)
	r.SetConfig("remote.origin.url", "ssh://git@127.0.0.1:1/team/repo.git")
	sp := spyOnGit(t)

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, "https://forge.example"))

	if res.TokenWithheld {
		t.Error("TokenWithheld is true for an ssh remote")
	}
	if argv, env := sp.holds("oauth2"); argv || env {
		t.Error("a token setting was made for an ssh remote")
	}
}

// recording serves h and records the Authorization header of every request it gets, with the
// request: a forge whose answers git can act on (forge only says 404).
func recording(t *testing.T, h http.Handler) (*httptest.Server, *forge) {
	t.Helper()
	f := &forge{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.got = append(f.got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		f.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return srv, f
}

// sawToken says whether one of the recorded requests carried the token.
func (f *forge) sawToken() bool {
	return slices.ContainsFunc(f.requests(), func(h string) bool { return strings.HasSuffix(h, " "+basic(testToken)) })
}

// redirectTo answers every request with a 302 to the same path on target.
func redirectTo(target string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusFound)
	})
}

// The header is scoped to the origin (`http.<origin>/.extraHeader`), but git judges that scope once,
// on the URL it was given: with its default http.followRedirects=initial, a 3xx on the first request
// moves the base of every request that follows, and the header went with them to the server the
// redirect named (DEVDESK-1031, measured on git 2.47.3: curl strips it from the redirected GET, git
// sends it on the POST of upload-pack). The server behind the redirect is a real one (git
// http-backend): one that answers 404 stops git before that POST and proved nothing. Another port is
// another origin; the same holds for another host and for https to http (measured, not tested here:
// the harness has no second loopback name on every platform and no certificate git trusts).
func TestTheTokenIsNotFollowedThroughARedirectToAnotherOrigin(t *testing.T) {
	bare := gitrepo.Bare(t)
	_, witness := recording(t, gitrepo.HTTPHandler(t, bare))
	srv, redirector := recording(t, redirectTo(witness.url))
	r := newRepo(t)
	r.SetConfig("remote.origin.url", srv.URL+"/"+filepath.Base(bare.Root))

	// the control: without a token the redirect is followed to a server that serves the fetch
	if _, err := Run(t.Context(), fetchOrigin(r, "", "")); err != nil {
		t.Fatalf("the fetch without a token through the redirect failed (%v): the control is dead", err)
	}
	if !slices.ContainsFunc(witness.requests(), func(h string) bool { return strings.HasPrefix(h, "POST ") }) {
		t.Fatalf("the server behind the redirect saw %q, no POST: the test proves nothing", witness.requests())
	}

	before := len(witness.requests())
	sp := spyOnGit(t)
	res, err := Run(t.Context(), fetchOrigin(r, testToken, srv.URL))

	if res.TokenWithheld {
		t.Error("the token was withheld: the redirector is the origin it was chosen for")
	}
	if !redirector.sawToken() {
		t.Fatalf("the origin saw %q: the control is dead", redirector.requests())
	}
	t.Logf("with the token, the redirect target saw %q", witness.requests()[before:])
	if witness.sawToken() {
		t.Error("the server a redirect led to received the token")
	}
	if err == nil {
		t.Error("the fetch with a token succeeded through a redirect to another origin")
	}
	if !res.TokenRedirected || !TokenRedirected(err) {
		t.Errorf("TokenRedirected is %v (error %v): the failure is not said as a redirect", res.TokenRedirected, err)
	}
	want := []string{"http." + srv.URL + "/.extraHeader", "http." + srv.URL + "/.followRedirects=false"}
	var got []string
	sp.mu.Lock()
	for _, c := range sp.cmds {
		for _, kv := range configOf(c.Env) {
			if strings.HasPrefix(kv, "http.") {
				got = append(got, kv)
			}
		}
	}
	sp.mu.Unlock()
	for _, w := range want {
		if !slices.ContainsFunc(got, func(g string) bool { return strings.HasPrefix(g, w) }) {
			t.Errorf("no setting %q among %q", w, got)
		}
	}
}

// configOf is the GIT_CONFIG_KEY_n=GIT_CONFIG_VALUE_n pairs of an environment, as "key=value".
func configOf(env []string) []string {
	keys, values := map[string]string{}, map[string]string{}
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		if n, ok := strings.CutPrefix(name, "GIT_CONFIG_KEY_"); ok {
			keys[n] = value
		} else if n, ok := strings.CutPrefix(name, "GIT_CONFIG_VALUE_"); ok {
			values[n] = value
		}
	}
	var out []string
	for n, k := range keys {
		out = append(out, k+"="+values[n])
	}
	return out
}

// The price of the fix, pinned: a redirect inside the origin (a remote URL without `.git` that the
// forge sends on to the one with it, a renamed project) is no longer followed when a token is sent,
// and the fetch fails; without a token it still is.
func TestARedirectInsideTheOriginIsNotFollowedWithAToken(t *testing.T) {
	bare := gitrepo.Bare(t)
	backend := gitrepo.HTTPHandler(t, bare)
	name := filepath.Base(bare.Root)
	short := "/" + strings.TrimSuffix(name, ".git") + "/"
	srv, f := recording(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, short); ok {
			http.Redirect(w, r, "/"+name+"/"+rest+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	r := newRepo(t)
	r.SetConfig("remote.origin.url", srv.URL+strings.TrimSuffix(short, "/"))

	if _, err := Run(t.Context(), fetchOrigin(r, "", "")); err != nil {
		t.Fatalf("the fetch without a token through the redirect failed: %v", err)
	}
	res, err := Run(t.Context(), fetchOrigin(r, testToken, srv.URL))
	if err == nil {
		t.Fatalf("the fetch with a token followed the redirect: %q", f.requests())
	}
	if !res.TokenRedirected || !TokenRedirected(err) {
		t.Errorf("TokenRedirected is %v: the failure is not said as a redirect (stderr %q)", res.TokenRedirected, res.Stderr)
	}
}

// The clone of the explorer: the same price and the same flag.
func TestACloneTheForgeRedirectsIsSaidAsARedirect(t *testing.T) {
	bare := gitrepo.Bare(t)
	backend := gitrepo.HTTPHandler(t, bare)
	name := filepath.Base(bare.Root)
	short := "/" + strings.TrimSuffix(name, ".git") + "/"
	srv, _ := recording(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, short); ok {
			http.Redirect(w, r, "/"+name+"/"+rest+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	url := srv.URL + strings.TrimSuffix(short, "/")

	res, err := Clone(t.Context(), CloneSpec{URL: url, Dir: cloneTarget(t), Token: testToken})
	if err == nil {
		t.Fatal("the clone with a token followed the redirect")
	}
	if !res.TokenRedirected || !TokenRedirected(err) {
		t.Errorf("TokenRedirected is %v: the failure is not said as a redirect (stderr %q)", res.TokenRedirected, res.Stderr)
	}
}

// The lines git writes for a 3xx it did not follow, measured (redirect.go), and lines that only look like
// them: a server's own text, another status, another program's words.
func TestARedirectIsRecognizedOnlyInGitsOwnLines(t *testing.T) {
	for _, tt := range []struct {
		stderr string
		want   bool
	}{
		{"fatal: unable to access 'http://127.0.0.1:1/repo/': The requested URL returned error: 301", true},
		{"fatal: unable to access 'https://forge.example/g/r/': The requested URL returned error: 302\n", true},
		{"fatal: unable to access 'https://forge.example/r/': The requested URL returned error: 308 Permanent Redirect", true},
		{"error: RPC failed; HTTP 307 curl 22 The requested URL returned error: 307\nfatal: expected flush after ref listing", true},
		{"warning: x\r\nfatal: unable to access 'https://f/r/': The requested URL returned error: 301\r\n", true},
		{"fatal: unable to access 'https://f/r/': The requested URL returned error: 404", false},
		{"fatal: unable to access 'https://f/r/': The requested URL returned error: 401", false},
		{"error: RPC failed; HTTP 500 curl 22 The requested URL returned error: 500", false},
		{"remote: fatal: unable to access 'https://f/r/': The requested URL returned error: 301", false},
		{"fatal: unable to access 'https://f/r/': The requested URL returned error: 3011", false},
		{"", false},
	} {
		if got := saysRedirected(tt.stderr); got != tt.want {
			t.Errorf("saysRedirected(%q) = %v, want %v", tt.stderr, got, tt.want)
		}
	}
	line := "fatal: unable to access 'https://f/r/': The requested URL returned error: 301"
	if tokenRedirected(false, errors.New("exit 128"), line) {
		t.Error("a command that was sent no token is said as a redirect of the token")
	}
	if tokenRedirected(true, nil, line) {
		t.Error("a command that succeeded is said as a redirect")
	}
}

// Another port is another origin: a header scoped to one is not offered to the other.
func TestTheScopedHeaderIsNotOfferedToAnotherPort(t *testing.T) {
	forgeA, forgeB := newForge(t), newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", forgeB.url+"/repo.git")
	r.SetConfig("remote.other.url", forgeA.url+"/repo.git")
	// the setting scoped to A, applied to a fetch of B: what git does with a scoped key
	res := r.TryWith(r.Env(), "-c", "http."+forgeA.url+"/.extraHeader=Authorization: scoped", "fetch", "origin")
	_ = res
	if forgeB.sawAnAuthorization() {
		t.Errorf("a header scoped to %s reached %s", forgeA.url, forgeB.url)
	}
	if len(forgeB.requests()) == 0 {
		t.Error("the fetch never reached the second server: the test proves nothing")
	}
}

// A setting of the user's own files more specific than the origin (a path, a user name) beats the token's
// http.<origin>/.followRedirects=false, so with it the redirect was followed and the token went with it
// (DEVDESK-1031, found by the audit). The executor asks git for the value that applies to the URL it will
// contact, under the command's own environment, and withholds the token unless it is false. A generic
// http.followRedirects of the user's is beaten by the origin-scoped false and changes nothing (the control).
func TestAUserSettingThatFollowsRedirectsForTheURLWithholdsTheToken(t *testing.T) {
	for _, tt := range []struct {
		name     string
		section  func(origin string) string // the [http "<url>"] the user's file sets
		user     string                     // a user name in the remote URL
		value    string
		withheld bool
	}{
		{"generic, true", func(string) string { return "" }, "", "true", false},
		{"the path of the repository, true", func(o string) string { return o + "/repo.git" }, "", "true", true},
		{"the path of the repository, initial", func(o string) string { return o + "/repo.git" }, "", "initial", true},
		{"a user name, true", func(o string) string { return strings.Replace(o, "://", "://alice@", 1) + "/" }, "alice", "true", true},
		{"the path of the repository, false", func(o string) string { return o + "/repo.git" }, "", "false", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bare := gitrepo.Bare(t)
			_, witness := recording(t, gitrepo.HTTPHandler(t, bare))
			srv, redirector := recording(t, redirectTo(witness.url))
			section := "[http]"
			if s := tt.section(srv.URL); s != "" {
				section = "[http \"" + s + "\"]"
			}
			useGlobalConfig(t, section+"\n\tfollowRedirects = "+tt.value+"\n")
			remote := srv.URL + "/" + filepath.Base(bare.Root)
			if tt.user != "" {
				remote = strings.Replace(remote, "://", "://"+tt.user+"@", 1)
			}

			t.Run("fetch", func(t *testing.T) {
				r := newRepo(t)
				r.SetConfig("remote.origin.url", remote)
				res, _ := Run(t.Context(), fetchOrigin(r, testToken, srv.URL))
				if res.TokenWithheld != tt.withheld {
					t.Errorf("TokenWithheld = %v, want %v", res.TokenWithheld, tt.withheld)
				}
			})
			t.Run("clone", func(t *testing.T) {
				res, _ := Clone(t.Context(), CloneSpec{URL: remote, Dir: cloneTarget(t), Token: testToken})
				if res.TokenWithheld != tt.withheld {
					t.Errorf("TokenWithheld = %v, want %v", res.TokenWithheld, tt.withheld)
				}
			})
			if witness.sawToken() {
				t.Errorf("the server a redirect led to received the token: %q", witness.requests())
			}
			if !tt.withheld && !redirector.sawToken() {
				t.Errorf("the token was not sent to its origin: %q", redirector.requests())
			}
		})
	}
}

// withConfig appends to the settings the environment passes, as environment numbers them.
func TestWithConfigAppendsAfterTheSettingsOfTheEnvironment(t *testing.T) {
	env := environment(nil, Network, []kv{{"a.b", "1"}}, "")
	got := configOf(withConfig(env, []kv{{"c.d", "2"}}))
	if !slices.Contains(got, "a.b=1") || !slices.Contains(got, "c.d=2") || len(got) != 2 {
		t.Errorf("settings %q", got)
	}
	if !slices.Contains(withConfig(env, []kv{{"c.d", "2"}}), "GIT_CONFIG_COUNT=2") {
		t.Error("GIT_CONFIG_COUNT is not 2")
	}
}

// Only A-Z fold in a host: anything else names another one (DEVDESK-1075).
func TestOriginOfDoesNotFoldAHostOutsideASCII(t *testing.T) {
	for _, raw := range []string{"https://g\u0130tlab.test/x", "https://g%C4%B0tlab.test/x", "https://\u212A.test/x"} {
		if got, ok := originOf(raw); got == "https://gitlab.test" || got == "https://k.test" {
			t.Errorf("originOf(%q) = %q, %v: it reads as another host", raw, got, ok)
		}
	}
}
