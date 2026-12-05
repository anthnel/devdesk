package gitexec

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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

// The header is scoped to the origin: `http.<origin>/.extraHeader`, which git applies to the
// URLs that start with it. The test fetches a remote of the origin that redirects to another
// server (another port: another origin): the witness behind the redirect is never offered it.
func TestTheHeaderIsScopedToItsOriginAndFollowsNoRedirect(t *testing.T) {
	witness := newForge(t)
	redirector := &forge{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirector.mu.Lock()
		redirector.got = append(redirector.got, r.Header.Get("Authorization"))
		redirector.mu.Unlock()
		http.Redirect(w, r, witness.url+r.URL.RequestURI(), http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
	r := newRepo(t)
	r.SetConfig("remote.origin.url", srv.URL+"/repo.git")
	sp := spyOnGit(t)

	res, _ := Run(t.Context(), fetchOrigin(r, testToken, srv.URL))

	if res.TokenWithheld {
		t.Error("the token was withheld: the redirector is the origin it was chosen for")
	}
	if !slices.Contains(redirector.requests(), basic(testToken)) {
		t.Fatalf("the origin saw %q: the control is dead", redirector.requests())
	}
	if len(witness.requests()) == 0 {
		t.Fatal("the redirect was not followed: the test proves nothing")
	}
	t.Logf("redirect target saw %q", witness.requests())
	if witness.sawAnAuthorization() {
		t.Error("the server a redirect led to received the token")
	}
	var key string
	sp.mu.Lock()
	for _, c := range sp.cmds {
		for _, e := range c.Env {
			if strings.HasPrefix(e, "GIT_CONFIG_KEY_") && strings.HasSuffix(e, ".extraHeader") {
				key = strings.SplitN(e, "=", 2)[1]
			}
		}
	}
	sp.mu.Unlock()
	if want := "http." + srv.URL + "/.extraHeader"; key != want {
		t.Errorf("the setting is %q, want the scoped %q", key, want)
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
