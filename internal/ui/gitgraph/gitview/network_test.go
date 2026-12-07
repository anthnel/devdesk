package gitview

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/loopback"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-21 (DEVDESK-917): the failure of a network operation is named, and never blocks. F has its own
// tests (fetch_test.go) and Z has its own tests (push_test.go), so these tests run the machinery with test-only
// writes that do what the story's will: one Network command through the executor, with the Network
// descriptor of its Write, on real repositories and the real git, against real servers on the loopback.

// the sentences, written out: they are what the user reads
const (
	sentenceInteractionFetch = "Authentication needs interaction: run git fetch in a terminal once"
	sentenceSSHKey           = "SSH key not accepted — it may need a passphrase: load it into an agent"
)

// fetchWrite is the test's action: a fetch of the remote origin, as the fetch action of a story
// will start it. timeout is the limit its command runs under (zero is the profile's).
func fetchWrite(timeout time.Duration) Write {
	n := &Network{Op: gitnet.Fetch, Remote: "origin", Timeout: timeout}
	return Write{
		Op:      keymap.ActFetch,
		Network: n,
		Touched: RereadRefs | RereadCommits,
		Done:    "Fetched",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return gitexec.Run(ctx, n.NetworkSpec(gitexec.Spec{Repo: repo, Sub: "fetch", Revs: []string{"origin"}}))
		},
	}
}

// pushWrite is the same for a push of HEAD to a branch of the remote.
func pushWrite(timeout time.Duration) Write {
	n := &Network{Op: gitnet.Push, Remote: "origin", Timeout: timeout, Tail: (&pushOutcome{}).tail}
	return Write{
		Op:      keymap.ActPublish,
		Network: n,
		Touched: RereadRefs,
		Done:    "Pushed",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return gitexec.Run(ctx, n.NetworkSpec(gitexec.Spec{Repo: repo, Sub: "push", Revs: []string{"origin", "refs/heads/main:refs/heads/topic"}}))
		},
	}
}

// repoWithRemote is a repository whose remote origin is at url.
func repoWithRemote(t *testing.T, url string) *gitrepo.Repo {
	t.Helper()
	r := newRepo(t)
	r.SetConfig("remote.origin.url", url)
	r.SetConfig("remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	return r
}

// noProxy keeps a proxy of the machine out of the way of a server on the loopback.
func noProxy(t *testing.T) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
}

// answering is a server that answers every request with a status.
func answering(t *testing.T, status int, challenge string) string {
	t.Helper()
	noProxy(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if challenge != "" {
			w.Header().Set("WWW-Authenticate", challenge)
		}
		http.Error(w, "no", status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/repo.git"
}

// closedPort is a loopback port nothing listens on.
func closedPort(t *testing.T) int { t.Helper(); return loopback.ReservePort(t) }

// gone is a path that is no repository.
func gone(t *testing.T) string { return filepath.Join(t.TempDir(), "no-such-remote.git") }

// outcome is what a failed operation leaves, read from the places the user and the operator read.
type outcome struct {
	res    GitOpResultMsg
	footer string
	level  components.Level
	m      Model
	g      *rig
}

// failing runs the write on a view of the repository and returns what it said. It checks what must
// hold of every failure: it is a failure, said at Error by the registry, it frees the repository
// and the place, and the local graph is still there.
func failing(t *testing.T, r *gitrepo.Repo, w Write, after func(*testing.T, *Model)) outcome {
	t.Helper()
	m := openedWritable(t, r.Root)
	// what the test wants of the machine is set after the view was opened, which isolates HOME
	if after != nil {
		after(t, &m)
	}
	rowsBefore := len(m.graph.Items())
	g := newRig(t)
	m, res := g.run(m, w)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome = %v (%q, refusal %q)", res.Outcome, res.Detail, res.Refusal.Text)
	}
	if res.Refusal.Level != components.LevelError || g.level != components.LevelError {
		t.Errorf("the failure is not at Error: refusal %v, footer %v", res.Refusal.Level, g.level)
	}
	if g.footer != res.Detail || res.Detail != res.Refusal.Text {
		t.Errorf("footer %q, detail %q, refusal %q: one sentence expected", g.footer, res.Detail, res.Refusal.Text)
	}
	if m.Running() {
		t.Error("the operation still holds its place")
	}
	if got := jobs.HeldOn(g.reg.Snapshot(), r.Root); len(got) != 0 {
		t.Errorf("the registry still holds the repository: %+v", got)
	}
	if rowsBefore == 0 || len(m.graph.Items()) != rowsBefore {
		t.Errorf("the local graph changed: %d rows before, %d after", rowsBefore, len(m.graph.Items()))
	}
	return outcome{res: res, footer: g.footer, level: g.level, m: m, g: g}
}

// The failures the story names, each on a real repository against a real remote, with the sentence
// the user reads. They are named, in the registry's words, at Error; the repository and the place are
// freed; and the local graph is as it was.
func TestANetworkFailureIsNamed(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) (r *gitrepo.Repo, want string, after func(*testing.T, *Model))
		write func() Write
	}{
		{"a remote that is gone", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			return repoWithRemote(t, gone(t)), "Cannot reach origin: repository not found", nil
		}, func() Write { return fetchWrite(0) }},
		// a push is never given the file transport, so the remote that is gone is a server that does not have it
		{"a push to a remote that is gone", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			return repoWithRemote(t, answering(t, http.StatusNotFound, "")), "Nothing was pushed — Cannot reach origin: repository not found", nil
		}, func() Write { return pushWrite(0) }},
		{"nothing listens", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			noProxy(t)
			return repoWithRemote(t, fmt.Sprintf("http://127.0.0.1:%d/repo.git", closedPort(t))), "Cannot reach origin: could not connect", nil
		}, func() Write { return fetchWrite(0) }},
		{"a server that does not have the repository", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			return repoWithRemote(t, answering(t, http.StatusNotFound, "")), "Cannot reach origin: repository not found", nil
		}, func() Write { return fetchWrite(0) }},
		{"a server that wants a login and a terminal is not there", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			return repoWithRemote(t, answering(t, http.StatusUnauthorized, `Basic realm="x"`)), sentenceInteractionFetch, nil
		}, func() Write { return fetchWrite(0) }},
		{"the same, for a push", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			return repoWithRemote(t, answering(t, http.StatusUnauthorized, `Basic realm="x"`)), "Nothing was pushed — Authentication needs interaction: run git push in a terminal once", nil
		}, func() Write { return pushWrite(0) }},
		{"a user name in the URL and no password", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			url := strings.Replace(answering(t, http.StatusUnauthorized, `Basic realm="x"`), "http://", "http://someone@", 1)
			return repoWithRemote(t, url), sentenceInteractionFetch, nil
		}, func() Write { return fetchWrite(0) }},
		{"a failure no pattern knows keeps the first line of git's error", func(t *testing.T) (*gitrepo.Repo, string, func(*testing.T, *Model)) {
			url := answering(t, http.StatusForbidden, "")
			return repoWithRemote(t, url), "Authentication or network failure: unable to access '" + url + "/': The requested URL returned error: 403", nil
		}, func() Write { return fetchWrite(0) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, want, after := tc.setup(t)
			got := failing(t, r, tc.write(), after)
			if got.footer != want {
				t.Errorf("footer = %q\n want    %q", got.footer, want)
			}
		})
	}
}

// ssh is the transport of a remote that is an ssh URL, and git says what ssh says.
func TestAnSSHRemoteThatRefusesTheConnectionIsNamed(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh on this machine")
	}
	skipOnWindowsSSH(t)
	r := repoWithRemote(t, fmt.Sprintf("ssh://git@127.0.0.1:%d/repo.git", closedPort(t)))
	got := failing(t, r, fetchWrite(0), usingConfig("[core]\n\tsshCommand = ssh -F /dev/null -o UserKnownHostsFile=/dev/null\n"))
	if want := "Cannot reach origin: connection refused"; got.footer != want {
		t.Errorf("footer = %q, want %q", got.footer, want)
	}
}

// An ssh server that takes no key says the same whether the key needs a passphrase it could not ask
// for or the server does not know it, and git says what ssh says: the sentence says "may". BatchMode
// is what keeps ssh from asking, and it comes from the executor, after the user's own command.
func TestAnSSHKeyThatIsNotAcceptedIsNamed(t *testing.T) {
	srv := startSSHServer(t)
	for name, key := range map[string]string{"a key with a passphrase and no agent": srv.Passphrase, "a key the server does not know": srv.Stranger} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SSH_AUTH_SOCK", "")
			r := repoWithRemote(t, srv.url())
			got := failing(t, r, fetchWrite(0), usingConfig("[core]\n\tsshCommand = "+srv.command(key)+"\n"))
			if got.footer != sentenceSSHKey {
				t.Errorf("footer = %q, want %q", got.footer, sentenceSSHKey)
			}
			for _, leak := range []string{"passphrase:", "Enter passphrase"} {
				if strings.Contains(got.res.Output, leak) {
					t.Errorf("ssh wrote a prompt: %q", got.res.Output)
				}
			}
		})
	}
}

// A credential helper of the user's that cannot answer (it is asked, it gives nothing) makes git ask
// in a terminal, which it has none of: the failure is the interaction one.
func TestAHelperThatCannotAnswerIsAnInteraction(t *testing.T) {
	helper := gitrepo.NewSentinel(t)
	r := repoWithRemote(t, answering(t, http.StatusUnauthorized, `Basic realm="x"`))
	got := failing(t, r, fetchWrite(0), usingConfig("[credential]\n\thelper = "+helper.Script()+"\n"))
	helper.SentinelExists(t)
	if got.footer != sentenceInteractionFetch {
		t.Errorf("footer = %q", got.footer)
	}
}

// A Windows program the user named as their helper, called from WSL, may have opened a window of its
// own: the sentence says so, for WSL and for a helper of the user's own files only, and says it
// the same everywhere else.
func TestAWindowsHelperUnderWSLIsSaidInTheMessage(t *testing.T) {
	const window = sentenceInteractionFetch + " — a Windows helper may have opened a window"
	under := func(kind wslenv.Kind) func(*testing.T, *Model) {
		return func(_ *testing.T, m *Model) { m.reads.platform = func() (string, wslenv.Kind) { return "linux", kind } }
	}
	wsl := under(wslenv.KindWSL2)
	tests := []struct {
		name     string
		global   string
		platform func(*testing.T, *Model)
		want     string
	}{
		{"a helper that is a Windows program, under WSL", "[credential]\n\thelper = \"/mnt/c/Program Files/Git/mingw64/bin/git-credential-manager.exe\"\n", wsl, window},
		{"the same under WSL1", "[credential]\n\thelper = /mnt/c/Git/git-credential-manager.exe get\n", under(wslenv.KindWSL1), window},
		{"the same on Linux", "[credential]\n\thelper = /mnt/c/Git/git-credential-manager.exe\n", nil, sentenceInteractionFetch},
		{"a helper that is not a Windows program, under WSL", "[credential]\n\thelper = store --file /nonexistent/credentials\n", wsl, sentenceInteractionFetch},
		{"no helper, under WSL", "", wsl, sentenceInteractionFetch},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := repoWithRemote(t, answering(t, http.StatusUnauthorized, `Basic realm="x"`))
			got := failing(t, r, fetchWrite(0), func(t *testing.T, m *Model) {
				useUserConfig(t, tc.global)
				if tc.platform != nil {
					tc.platform(t, m)
				}
			})
			if got.footer != tc.want {
				t.Errorf("footer = %q\n want    %q", got.footer, tc.want)
			}
		})
	}
}

// usingConfig is the machine of a test: content is the user's global configuration.
func usingConfig(content string) func(*testing.T, *Model) {
	return func(t *testing.T, _ *Model) { useUserConfig(t, content) }
}

// useUserConfig makes content the user's global configuration for the test.
func useUserConfig(t *testing.T, content string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(k, home)
	}
}

func skipOnWindowsSSH(t *testing.T) {
	t.Helper()
	writable(t)
}

// A URL with credentials is masked in every error the user or the operator can read: the footer, the
// detail, the output, the log, the line the registry keeps, whatever the failure and whatever the
// shape of the URL.
func TestACredentialInTheRemoteURLIsInNoErrorSurface(t *testing.T) {
	noProxy(t)
	port := closedPort(t)
	forms := map[string]string{
		"a password":  fmt.Sprintf("http://user:%s@127.0.0.1:%d/repo.git", canary.Value, port),
		"a token":     fmt.Sprintf("http://%s@127.0.0.1:%d/repo.git", canary.Value, port),
		"in a path":   gone(t),
		"a 401 login": strings.Replace(answering(t, http.StatusUnauthorized, `Basic realm="x"`), "http://", "http://user:"+canary.Value+"@", 1),
		"a 403":       strings.Replace(answering(t, http.StatusForbidden, ""), "http://", "http://user:"+canary.Value+"@", 1),
	}
	for name, url := range forms {
		t.Run(name, func(t *testing.T) {
			logs := canary.CaptureLog(t, "log")
			r := repoWithRemote(t, url)
			var surfaces canary.Surfaces
			if strings.Contains(url, canary.Value) {
				canary.AssertPresent(t, canary.Static("the remote URL", url))
			}
			for _, w := range []Write{fetchWrite(0), pushWrite(0)} {
				got := failing(t, r, w, nil)
				surfaces = append(surfaces[:0], logs,
					canary.Static("footer", got.footer),
					canary.Static("detail", got.res.Detail),
					canary.Static("refusal", got.res.Refusal.Text),
					canary.Static("output", got.res.Output),
					canary.Static("log text", got.res.LogText()),
					canary.Static("registry detail", got.res.Transition().Detail),
					canary.Static("screen", screen(got.m)),
				)
				for _, run := range got.g.reg.Snapshot() {
					for _, it := range run.Items {
						surfaces.Add(canary.Static("registry item", it.Detail))
					}
				}
				surfaces.AssertAbsent(t)
			}
		})
	}
}

// A server that accepts the connection and never answers is stopped at the time limit, git and what
// it started end with it (the server sees the connection close), the sentence says how long, and the
// repository is free again.
func TestAnOperationThatOutlastsItsLimitIsNamedAndEnded(t *testing.T) {
	writable(t)
	srv := newStallServer(t)
	r := repoWithRemote(t, srv.url())
	got := failing(t, r, fetchWrite(700*time.Millisecond), nil)
	if want := "Fetch timed out after 1 s"; got.footer != want {
		t.Errorf("footer = %q, want %q", got.footer, want)
	}
	srv.assertClosed(t)
	if !errors.Is(got.res.cause, gitexec.ErrTimeout) {
		t.Errorf("the log keeps no timeout: %v", got.res.cause)
	}
	// the repository is free for the next write
	m := got.m
	if _, f, busy := got.g.begin(m, branchWrite("next")); f == nil {
		t.Errorf("the repository is not free after a timeout: %v, %q", busy, footerNow(m))
	}
}

// The limit the sentence states is the one the command ran under: the profile's, when the story gives
// none.
func TestTheTimeoutSentenceStatesTheLimitItRanUnder(t *testing.T) {
	if got := (Network{Op: gitnet.Fetch}).seconds(); got != int(gitexec.DefaultTimeout(gitexec.Network)/time.Second) {
		t.Errorf("default seconds = %d", got)
	}
	for _, tc := range []struct {
		d    time.Duration
		want int
	}{{0, 300}, {time.Second, 1}, {1499 * time.Millisecond, 1}, {1500 * time.Millisecond, 2}, {10 * time.Millisecond, 1}, {90 * time.Second, 90}} {
		if got := (Network{Op: gitnet.Push, Timeout: tc.d}).seconds(); got != tc.want {
			t.Errorf("seconds(%v) = %d, want %d", tc.d, got, tc.want)
		}
	}
	spec := (Network{Timeout: 7 * time.Second}).NetworkSpec(gitexec.Spec{Sub: "fetch"})
	if spec.Profile != gitexec.Network || spec.Timeout != 7*time.Second {
		t.Errorf("NetworkSpec = %+v", spec)
	}
}

// esc ends a stalled operation cleanly: its processes end, the view stays responsive, the result that
// comes back says Cancelled (never a failure of the network), and the place and the repository are
// freed.
func TestEscEndsAStalledOperationCleanly(t *testing.T) {
	writable(t)
	srv := newStallServer(t)
	r := repoWithRemote(t, srv.url())
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, f, _ := g.begin(m, fetchWrite(0))
	if f == nil {
		t.Fatalf("the write did not start: %q", footerNow(m))
	}
	done := make(chan GitOpResultMsg, 1)
	go func() { done <- f.work().(GitOpResultMsg) }()
	srv.waitForConnection(t)

	m, _ = press(t, m, "esc")
	if footerNow(m) != noteCancelling || !m.Running() {
		t.Fatalf("after esc: footer %q, running %v", footerNow(m), m.Running())
	}
	var res GitOpResultMsg
	select {
	case res = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the operation did not end after esc")
	}
	m = g.settle(m, res)
	if res.Outcome != OutcomeCancelled || g.footer != DetailCancelled {
		t.Errorf("outcome %v, footer %q", res.Outcome, g.footer)
	}
	srv.assertClosed(t)
	if m.Running() || len(jobs.HeldOn(g.reg.Snapshot(), r.Root)) != 0 {
		t.Error("the place or the repository is still held")
	}
	// a result of that operation arriving a second time (or one of another) is dropped
	m2, cmd := feed(t, m, res)
	if cmd != nil && len(msgsOf(cmd)) != 0 {
		t.Errorf("a late duplicate of the result was acted on: %v", msgsOf(cmd))
	}
	if footerNow(m2) != footerNow(m) {
		t.Errorf("a late result changed the footer to %q", footerNow(m2))
	}
}

// A failure that is not a network one (the executor refused the command, git printed too much, a
// signal ended it) keeps the generic sentence: nothing of git's words is said as a network failure.
func TestAFailureThatIsNotTheNetworkKeepsItsOwnSentence(t *testing.T) {
	n := &Network{Op: gitnet.Fetch, Remote: "origin"}
	w := Write{Op: keymap.ActFetch, Network: n}
	for name, err := range map[string]error{
		"a refused spec":  gitexec.ErrInvalidSpec,
		"too much output": gitexec.ErrOutputTooLarge,
		"a signal":        &gitexec.ExitError{Sub: "fetch", Code: -1, Signal: "killed"},
		"a cancellation":  context.Canceled,
		"a plain error":   errors.New("boom"),
	} {
		if _, ok := networkFailure(1, "/r", w, gitexec.Result{Stderr: "fatal: could not read Username for 'http://h': terminal prompts disabled"}, err, gitReads); ok {
			t.Errorf("%s was named as a network failure", name)
		}
	}
	if _, ok := networkFailure(1, "/r", Write{Op: keymap.ActStage}, gitexec.Result{}, &gitexec.ExitError{Sub: "add", Code: 1}, gitReads); ok {
		t.Error("a write that talks to no remote was named as a network failure")
	}
	if _, ok := networkFailure(1, "/r", Write{Network: &Network{Op: "pull"}}, gitexec.Result{}, &gitexec.ExitError{Sub: "pull", Code: 1}, gitReads); ok {
		t.Error("an operation that is neither a fetch nor a push was named")
	}
}

// stallServer accepts connections and never answers. It tells the test when a client connected and
// when every connection it accepted was closed by the client, which is how a test sees that the
// processes of a command are gone.
type stallServer struct {
	ln       net.Listener
	accepted atomic.Int32
	closed   atomic.Int32
}

func newStallServer(t *testing.T) *stallServer {
	t.Helper()
	noProxy(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &stallServer{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.accepted.Add(1)
			go func() {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 4096)
				for {
					if _, err := c.Read(buf); err != nil {
						s.closed.Add(1)
						return
					}
				}
			}()
		}
	}()
	return s
}

func (s *stallServer) url() string { return "http://" + s.ln.Addr().String() + "/repo.git" }

func (s *stallServer) waitForConnection(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for s.accepted.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("git never connected to the server")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// assertClosed fails unless git connected and every connection it made is closed: the process that
// held it is gone.
func (s *stallServer) assertClosed(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if a, c := s.accepted.Load(), s.closed.Load(); a > 0 && a == c {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d connections accepted and %d closed: a process of the command is still there", s.accepted.Load(), s.closed.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
