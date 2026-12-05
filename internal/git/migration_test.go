package git

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// What the migration onto the executor changed for the user of `F`, the status and the clone
// (GX-5, DEVDESK-906, D209): nothing the repository's own configuration or hooks name runs.
// Each test arms a repository, shows with a raw git (the control) that the trap fires, and then
// that the code under test leaves it silent while still doing what it is for.

// hookedPair is a working copy one commit behind its upstream, with a hook of the repository
// that writes the sentinel.
func hookedPair(t *testing.T, hook string, prog *gitrepo.Sentinel) (upstream, working *gitrepo.Repo) {
	t.Helper()
	upstream, working = clonePair(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	working.WriteHook(hook, prog.ScriptText())
	return upstream, working
}

// The hooks of the repository no longer run on `F`: not the post-merge of git-lfs, which
// DEVDESK-753 had kept on purpose, and not the reference-transaction a fetch and a merge both
// reach. The decision is the user's (D209, 2026-11-26): the fast-forward still happens.
func TestSyncRunsNoHookOfTheRepository(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	for _, hook := range []string{"post-merge", "reference-transaction"} {
		t.Run(hook, func(t *testing.T) {
			control := gitrepo.NewSentinel(t)
			_, raw := hookedPair(t, hook, control)
			raw.Git("fetch", "--quiet")
			raw.Git("merge", "--ff-only", "--quiet", "@{u}")
			control.SentinelExists(t)

			prog := gitrepo.NewSentinel(t)
			_, working := hookedPair(t, hook, prog)
			result, err := Sync(working.Root, SyncOptions{})
			if err != nil || result.Outcome != SyncUpdated {
				t.Fatalf("Sync = %v, %v (reason %q); want SyncUpdated", result.Outcome, err, result.Reason)
			}
			if _, err := os.Stat(working.Path("second.txt")); err != nil {
				t.Errorf("the fast-forward did not bring the file: %v", err)
			}
			prog.NoSentinel(t)
		})
	}
}

// The programs the configuration names: the transport's (`remote.origin.uploadpack`, which a
// fetch starts on the remote's side of a local path), the file system monitor and a hook that a
// status reaches, both through the dirty check that comes before the fast-forward.
func TestSyncRunsNoProgramTheRepositoryConfigurationNames(t *testing.T) {
	skip.OnWindows(t, "the programs are POSIX shell scripts")
	t.Run("remote.origin.uploadpack", func(t *testing.T) {
		control := gitrepo.NewSentinel(t)
		_, raw := clonePair(t)
		raw.SetConfig("remote.origin.uploadpack", control.Script())
		raw.Try("fetch", "origin")
		control.SentinelExists(t)

		prog := gitrepo.NewSentinel(t)
		upstream, working := clonePair(t)
		upstream.CommitFile("second.txt", "two\n", "add second.txt")
		working.SetConfig("remote.origin.uploadpack", prog.Script())
		result, err := Sync(working.Root, SyncOptions{})
		if err != nil || result.Outcome != SyncUpdated {
			t.Fatalf("Sync = %v, %v (reason %q); want SyncUpdated", result.Outcome, err, result.Reason)
		}
		prog.NoSentinel(t)
	})
	for _, v := range []gitrepo.Vector{gitrepo.FSMonitor, gitrepo.HookPostIndexChange} {
		t.Run(string(v), func(t *testing.T) {
			_, rawWorking := clonePair(t)
			control := rawWorking.Arm(v)
			control.Fire()
			control.SentinelExists(t)

			upstream, working := clonePair(t)
			upstream.CommitFile("second.txt", "two\n", "add second.txt")
			tr := working.Arm(v)
			result, err := Sync(working.Root, SyncOptions{})
			if err != nil || result.Outcome != SyncUpdated {
				t.Fatalf("Sync = %v, %v (reason %q); want SyncUpdated", result.Outcome, err, result.Reason)
			}
			tr.NoSentinel(t)
		})
	}
}

// DevDesk started from a hook or an alias of git has GIT_DIR in its environment (finding C4):
// the status and the sync act on the repository they were asked about, never on that one.
func TestAStatusAndASyncActOnTheRepositoryAskedAboutWhenGitDirIsSet(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	other := gitrepo.New(t)
	other.WriteFile("only-there.txt", "x\n")
	t.Setenv("GIT_DIR", other.GitDir)
	t.Setenv("GIT_WORK_TREE", other.Root)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other.GitDir, "index"))

	status, err := ReadStatus(working.Root)
	if err != nil || status.Untracked != 0 || status.Remote != upstream.Root {
		t.Fatalf("ReadStatus = %+v, %v; want the working copy's own (remote %q, nothing untracked)", status, err, upstream.Root)
	}
	result, err := Sync(working.Root, SyncOptions{})
	if err != nil || result.Outcome != SyncUpdated {
		t.Fatalf("Sync = %v, %v (reason %q); want SyncUpdated", result.Outcome, err, result.Reason)
	}
	if _, err := os.Stat(working.Path("second.txt")); err != nil {
		t.Errorf("the working copy did not move: %v", err)
	}
	if _, err := os.Stat(other.Path("second.txt")); err == nil {
		t.Error("the repository GIT_DIR names moved")
	}
}

// forge records the Authorization header of every request and answers 404.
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
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.got, func(h string) bool { return h != "" })
}

func (f *forge) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

// The token of the forge goes to the forge: and it is withheld when the repository's own
// configuration sends the fetch somewhere else (D209).
func TestSyncOffersTheTokenToTheRemoteAndWithholdsItWhenTheURLIsRewritten(t *testing.T) {
	t.Run("the remote as it is", func(t *testing.T) {
		f := newForge(t)
		r := gitrepo.New(t)
		r.SetConfig("remote.origin.url", f.url+"/repo.git")
		tokenURL := f.url
		_, _ = Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: tokenURL})
		if !f.sawAnAuthorization() {
			t.Error("the forge never saw the token: the control of the next test is dead")
		}
	})
	t.Run("rewritten by the repository", func(t *testing.T) {
		intended, elsewhere := newForge(t), newForge(t)
		r := gitrepo.New(t)
		r.SetConfig("remote.origin.url", intended.url+"/repo.git")
		r.SetConfig("url."+elsewhere.url+"/.insteadOf", intended.url+"/")
		tokenURL := intended.url

		result, err := Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: tokenURL})

		if err == nil {
			t.Error("a fetch of a forge that answers 404 succeeded")
		}
		if !result.TokenWithheld {
			t.Error("SyncResult.TokenWithheld is false")
		}
		if elsewhere.requests() == 0 {
			t.Error("the fetch never reached the rewritten host: the control is dead")
		}
		if intended.sawAnAuthorization() || elsewhere.sawAnAuthorization() {
			t.Error("the token was sent although the repository rewrites the URL of its remote")
		}
	})
}

// A hook a template of the user's put in every new repository does not run during the checkout
// of a clone. The raw clone is the control.
func TestCloneRunsNoTemplateHook(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	prog := gitrepo.NewSentinel(t)
	templates := filepath.Join(t.TempDir(), "templates")
	if err := os.MkdirAll(filepath.Join(templates, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templates, "hooks", "post-checkout"), []byte(prog.ScriptText()), 0o755); err != nil {
		t.Fatal(err)
	}
	useGlobalGitConfig(t, "[init]\n\ttemplateDir = "+filepath.ToSlash(templates)+"\n")
	source := gitrepo.New(t)

	if res := source.TryWith(rawEnv(t), "clone", "--quiet", "--", source.Root, filepath.Join(t.TempDir(), "raw")); res.Err != nil {
		t.Fatalf("the control clone failed: %v\n%s", res.Err, res.Stderr)
	}
	prog.SentinelExists(t)
	prog.Reset()

	if err := Clone(source.Root, cloneTarget(t), CloneOptions{}); err != nil {
		t.Fatalf("Clone: %v", err)
	}
	prog.NoSentinel(t)
}

// rawEnv is the environment of the process as the test left it, without the GIT_ variables the
// isolation of the package uses: what a user's shell would give git.
func rawEnv(t *testing.T) []string {
	t.Helper()
	var env []string
	for _, e := range os.Environ() {
		if len(e) < 4 || e[:4] != "GIT_" {
			env = append(env, e)
		}
	}
	return append(env, "LC_ALL=C")
}

// A path typed relative to the working directory (a scan target can be) is the repository it
// names: the executor takes absolute paths, this package makes them.
func TestARelativePathIsTheRepositoryItNames(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	t.Chdir(working.Root)

	if status, err := ReadStatus("."); err != nil || status.Branch != "main" || !status.HasUpstream {
		t.Errorf("ReadStatus(\".\") = %+v, %v", status, err)
	}
	if url, err := RemoteURL("."); err != nil || url != upstream.Root {
		t.Errorf("RemoteURL(\".\") = %q, %v", url, err)
	}
	if result, err := Sync(".", SyncOptions{}); err != nil || result.Outcome != SyncUpdated {
		t.Errorf("Sync(\".\") = %v, %v", result.Outcome, err)
	}
	if _, err := ArchiveLocal(t.Context(), ".", "", "", 0); err != nil {
		t.Errorf("ArchiveLocal(\".\"): %v", err)
	}
}

// The branch a sync fetches pulls from the remote the branch names, which is not always the
// `origin` the caller chose the token for (D209, review of GX-5): a repository whose
// `branch.<b>.remote` is another host must not be sent the token.
func TestSyncDoesNotSendTheTokenToTheRemoteTheBranchNames(t *testing.T) {
	good, evil := newForge(t), newForge(t)
	r := gitrepo.New(t)
	r.SetConfig("remote.origin.url", good.url+"/repo.git")
	r.SetConfig("remote.evil.url", evil.url+"/repo.git")
	r.SetConfig("branch.main.remote", "evil")

	result, err := Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: good.url})

	if err == nil {
		t.Error("a fetch of a forge that answers 404 succeeded")
	}
	if evil.requests() == 0 {
		t.Fatal("the fetch never reached the branch's remote: the control is dead")
	}
	if evil.sawAnAuthorization() || good.sawAnAuthorization() {
		t.Error("the token was sent")
	}
	if !result.TokenWithheld {
		t.Error("SyncResult.TokenWithheld is false")
	}
}

// A setting of the repository that shapes the connection keeps the token at home: a proxy takes
// the request (and the header with it, in the clear over http).
func TestSyncDoesNotSendTheTokenThroughAProxyTheRepositoryNames(t *testing.T) {
	proxy := newForge(t)
	r := gitrepo.New(t)
	r.SetConfig("remote.origin.url", "http://forge.example/repo.git")
	r.SetConfig("http.proxy", proxy.url)

	result, _ := Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: "http://forge.example"})

	if proxy.requests() == 0 {
		t.Fatal("the fetch never went through the proxy: the control is dead")
	}
	if proxy.sawAnAuthorization() {
		t.Error("the proxy received the token")
	}
	if !result.TokenWithheld {
		t.Error("SyncResult.TokenWithheld is false")
	}
}

// An ssh remote of the forge gets no token and no warning: the row of a repository cloned over
// ssh must not say the token was held back.
func TestSyncOfAnSSHRemoteReportsNoWithheldToken(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("remote.origin.url", "ssh://git@127.0.0.1:1/team/repo.git")
	result, _ := Sync(r.Root, SyncOptions{Token: "glpat-canary", TokenURL: "https://forge.example"})
	if result.TokenWithheld {
		t.Error("TokenWithheld is true for an ssh remote")
	}
}

// A token with no forge it was chosen for is no token.
func TestATokenWithoutItsForgeIsNotSent(t *testing.T) {
	f := newForge(t)
	r := gitrepo.New(t)
	r.SetConfig("remote.origin.url", f.url+"/repo.git")
	_, _ = Sync(r.Root, SyncOptions{Token: "glpat-canary"})
	if f.requests() == 0 || f.sawAnAuthorization() {
		t.Errorf("requests %d, authorization %v: want a fetch with no header", f.requests(), f.sawAnAuthorization())
	}
}
