package gitexec

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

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

func fetchOrigin(r *gitrepo.Repo, token string) Spec {
	return Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Opts: []string{"--quiet"}, Revs: []string{"origin"}, Token: token}
}

// A token goes to the remote as a Basic header carried by the environment, and is never in
// an argument list: a command line is readable from the process list by anyone on the
// machine.
func TestATokenTravelsAsABasicHeaderInTheEnvironmentAndNeverInTheArgv(t *testing.T) {
	f := newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")
	sp := spyOnGit(t)

	res, _ := Run(t.Context(), fetchOrigin(r, testToken))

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

	_, _ = Run(t.Context(), fetchOrigin(r, ""))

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

			res, _ := Run(t.Context(), fetchOrigin(r, testToken))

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

// The same rule in the user's own file is the user's choice, and the token goes where they
// sent the fetch.
func TestAGlobalRewriteDoesNotWithholdTheToken(t *testing.T) {
	intended, elsewhere := newForge(t), newForge(t)
	useGlobalConfig(t, "[url \""+elsewhere.url+"/\"]\n\tinsteadOf = "+intended.url+"/\n")
	r := newRepo(t)
	r.SetConfig("remote.origin.url", intended.url+"/repo.git")

	res, _ := Run(t.Context(), fetchOrigin(r, testToken))

	if res.TokenWithheld {
		t.Error("the token was withheld for a rewrite of the user's own configuration")
	}
	if !slices.Contains(elsewhere.requests(), basic(testToken)) {
		t.Errorf("the host the user chose saw %q, want the header", elsewhere.requests())
	}
}

// A rewrite of something else changes nothing: the token goes to the remote as it was.
func TestARewriteOfAnotherPrefixDoesNotWithholdTheToken(t *testing.T) {
	f := newForge(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")
	r.SetConfig("url.https://mirror.invalid/.insteadOf", "https://other.invalid/")

	res, _ := Run(t.Context(), fetchOrigin(r, testToken))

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
		_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: p, Sub: map[Profile]string{Read: "status", WriteLocal: "merge", Commit: "commit"}[p], Token: testToken})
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
