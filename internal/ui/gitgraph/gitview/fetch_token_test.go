package gitview

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/credentials"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// F of the view and F of `ws` are one sync (GG-22), so they get the forge token by one rule (DEVDESK-1030): the
// token stored for the forge of the context goes to a remote on the forge's host, read in the Cmd, and the sync
// still withholds it from a remote the repository's own configuration rewrites (D209).

// recordingForge is a smart HTTP server in front of a served repository that records the Authorization header of
// every request and, when it asks for one, answers 401 to a request whose Basic password is not the token.
type recordingForge struct {
	url     string // the origin, which is the forge URL of the context
	repoURL string // the URL of the repository behind it
	mu      sync.Mutex
	got     []string
}

// newRecordingForge serves the repository at served (a URL of gitrepo.HTTPRemote) behind a recording proxy.
func newRecordingForge(t *testing.T, served string, requireToken bool) *recordingForge {
	t.Helper()
	target, err := url.Parse(served)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host})
	f := &recordingForge{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.got = append(f.got, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if _, pass, ok := r.BasicAuth(); requireToken && (!ok || pass != canary.Value) {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			http.Error(w, "HTTP Basic: Access denied", http.StatusUnauthorized)
			return
		}
		r.Header.Del("Authorization")
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	f.repoURL = srv.URL + target.Path
	return f
}

func (f *recordingForge) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

func (f *recordingForge) sawAnAuthorization() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.got {
		if h != "" {
			return true
		}
	}
	return false
}

// countingSecrets is a secret store holding the token of one forge, that counts its reads.
type countingSecrets struct {
	credentials.Storage
	mu    sync.Mutex
	reads int
}

func (s *countingSecrets) Load(key string) (string, error) {
	s.mu.Lock()
	s.reads++
	s.mu.Unlock()
	return s.Storage.Load(key)
}

func (s *countingSecrets) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func secretsWith(t *testing.T, forgeURL string) *countingSecrets {
	t.Helper()
	store := credentials.NewMemoryStorage()
	if err := store.Save(forgeURL, canary.Value); err != nil {
		t.Fatal(err)
	}
	return &countingSecrets{Storage: store}
}

// tokenWorld is a clone whose remote is served over smart HTTP, with one commit the clone lacks: the URL the
// harness serves the repository at is returned for the test to put a forge in front of.
func tokenWorld(t *testing.T) (work, remote *gitrepo.Repo, served string) {
	t.Helper()
	work, remote = httpWorld(t)
	served = strings.TrimSpace(work.Git("config", "--get", "remote.origin.url"))
	other := remote.Clone("other")
	other.CommitFile("theirs.txt", "t\n", "theirs")
	other.Git("push", "origin", "main")
	return work, remote, served
}

// The reproduction of DEVDESK-1030: the forge asks for the token, F of `ws` sends it, and F of the view did not
// (git: "Authentication failed"). The view sends it, and the token reaches no surface of the view.
func TestFOffersTheForgeTokenToTheForgeAsFOfWsDoes(t *testing.T) {
	work, remote, served := tokenWorld(t)
	forge := newRecordingForge(t, served, true)
	work.SetConfig("remote.origin.url", forge.repoURL)
	m := openedWritable(t, work.Root)
	logs := canary.CaptureLog(t, "log")
	secrets := secretsWith(t, forge.url)
	m = m.WithForgeToken(secrets, forge.url)

	p := pressF(t, m)
	_, res := p.finish(t)

	if res.Outcome != OutcomeDone || p.g.footer != "Fast-forwarded main: 1 commit" || p.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, p.g.footer, p.g.level, res.LogText())
	}
	if !forge.sawAnAuthorization() {
		t.Error("the forge never saw the token")
	}
	if work.Head() != strings.TrimSpace(remote.Git("rev-parse", "main")) {
		t.Error("the branch was not fast-forwarded")
	}
	if n := secrets.count(); n != 1 {
		t.Errorf("the store was read %d times, want once", n)
	}
	canary.AssertAbsent(t, logs,
		canary.Static("footer", p.g.footer), canary.Static("status", p.status), canary.Static("detail", res.Detail),
		canary.Static("log text", res.LogText()), canary.Static("output", res.Output), canary.Static("refusal", res.Refusal.Text))
}

// Pressing F reads no secret: the store is read in the Cmd of the write, never in Update (Rule 110).
func TestPressingFReadsNoSecretInUpdate(t *testing.T) {
	work, _, served := tokenWorld(t)
	forge := newRecordingForge(t, served, true)
	work.SetConfig("remote.origin.url", forge.repoURL)
	m := openedWritable(t, work.Root)
	secrets := secretsWith(t, forge.url)
	m = m.WithForgeToken(secrets, forge.url)

	p := pressF(t, m)
	if n := secrets.count(); n != 0 {
		t.Fatalf("pressing F read the store %d times before its Cmd ran", n)
	}
	p.finish(t)
}

// The repository rewrites the URL of its remote to another host: the sync withholds the token (D209), the host it
// was sent to sees none, and the view says so at Warn in front of its sentence, as the footer of `ws` does.
func TestFWithholdsTheTokenFromARemoteTheRepositoryRewritesAndSaysSo(t *testing.T) {
	work, _, served := tokenWorld(t)
	forge := newRecordingForge(t, served, true)
	elsewhere := newRecordingForge(t, served, false)
	work.SetConfig("remote.origin.url", forge.repoURL)
	work.SetConfig("url."+elsewhere.url+"/.insteadOf", forge.url+"/")
	m := openedWritable(t, work.Root)
	logs := canary.CaptureLog(t, "log")
	m = m.WithForgeToken(secretsWith(t, forge.url), forge.url)

	p := pressF(t, m)
	_, res := p.finish(t)

	if elsewhere.requests() == 0 {
		t.Fatal("the fetch never reached the rewritten host: the control is dead")
	}
	if forge.sawAnAuthorization() || elsewhere.sawAnAuthorization() {
		t.Error("the token was sent although the repository rewrites the URL of its remote")
	}
	want := withheldTokenNote + "Fast-forwarded main: 1 commit"
	if res.Outcome != OutcomeDone || p.g.footer != want || p.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v, want %q at Warn (%q)", res.Outcome, p.g.footer, p.g.level, want, res.LogText())
	}
	if parts, _ := logs.Read(); len(parts) == 0 || !strings.Contains(parts[0].Text, "the forge token was not sent") {
		t.Error("the log does not say the token was withheld")
	}
	canary.AssertAbsent(t, logs, canary.Static("footer", p.g.footer), canary.Static("log text", res.LogText()))
}

// A remote on another host than the forge's: the store is not even read and nothing is said, as in `ws`.
func TestFOfARemoteOffTheForgeReadsNoSecretAndSaysNothing(t *testing.T) {
	work, _, served := tokenWorld(t)
	other := newRecordingForge(t, served, false)
	work.SetConfig("remote.origin.url", other.repoURL)
	m := openedWritable(t, work.Root)
	secrets := secretsWith(t, "https://forge.example")
	m = m.WithForgeToken(secrets, "https://forge.example")

	p := pressF(t, m)
	_, res := p.finish(t)

	if res.Outcome != OutcomeDone || p.g.footer != "Fast-forwarded main: 1 commit" || p.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, p.g.footer, p.g.level, res.LogText())
	}
	if n := secrets.count(); n != 0 || other.sawAnAuthorization() {
		t.Errorf("store read %d times, authorization sent %v: want neither", n, other.sawAnAuthorization())
	}
}

// An ssh remote on the forge's host gets no token and no word about one: the token only travels over http(s), so
// the secret store is never read, and the failure (nothing answers) is named as any network failure.
func TestFOfAnSSHRemoteSaysNothingAboutTheToken(t *testing.T) {
	work, _, _ := tokenWorld(t)
	work.SetConfig("remote.origin.url", "ssh://git@127.0.0.1:1/team/repo.git")
	m := openedWritable(t, work.Root)
	logs := canary.CaptureLog(t, "log")
	secrets := secretsWith(t, "https://127.0.0.1")
	m = m.WithForgeToken(secrets, "https://127.0.0.1")

	p := pressF(t, m)
	_, res := p.finish(t)

	if n := secrets.count(); n != 0 {
		t.Errorf("the store was read %d times for an ssh remote on the forge's host, want never", n)
	}
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.LogText())
	}
	if strings.Contains(p.g.footer, "forge token") {
		t.Errorf("the footer speaks of the token for an ssh remote: %q", p.g.footer)
	}
	canary.AssertAbsent(t, logs, canary.Static("footer", p.g.footer), canary.Static("log text", res.LogText()))
}
