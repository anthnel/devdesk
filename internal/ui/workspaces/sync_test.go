package workspaces

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

const devdeskPath = "/tmp/workspaces/devdesk"

// ── The target ───────────────────────────────────────────────────────────────

// s follows ctrl+s's rule rather than inventing a selection mode: the repo
// under the cursor, or every repo nested under a plain directory.
func TestSyncTargetsTheRepositoryUnderTheCursor(t *testing.T) {
	m := loadedModel(t)
	m.table.SetCursor(0) // devdesk, a git repo

	m, cmd := step(t, m, testutil.Key(keymap.Fetch))

	wantRun(t, cmd, jobs.KindSync, devdeskPath)
}

func TestSyncOnAPlainDirectoryTakesEveryRepositoryUnderIt(t *testing.T) {
	m := loadedModel(t)
	m.table.SetCursor(2) // clients, two nested repos

	m, cmd := step(t, m, testutil.Key(keymap.Fetch))

	wantRun(t, cmd, jobs.KindSync, "/tmp/workspaces/clients/a", "/tmp/workspaces/clients/b")
}

func TestSyncDoesNothingWhereThereIsNoRepository(t *testing.T) {
	for _, tt := range []struct {
		name   string
		cursor int
		reason string
	}{
		{"a directory holding no repositories", 3, reasonNoScanTarget},
		{"a file", 4, reasonNotARepo},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := loadedModel(t)
			m.table.SetCursor(tt.cursor)

			// refused() checks both halves: the footer names the reason, and
			// no run was registered.
			refused(t, m, keymap.Fetch, tt.reason)
		})
	}
}

// ── Scan and sync are mutually exclusive ─────────────────────────────────────

// A scan reads the working tree while a fast-forward rewrites it. Each has to
// refuse while the other holds the repository, and both directions matter: only
// one of them was ever guarded before.
func TestAScanAndASyncNeverShareARepository(t *testing.T) {
	t.Run("sync refuses a repository being scanned", func(t *testing.T) {
		m := running(t, loadedModel(t), jobs.KindScan, devdeskPath)
		m.table.SetCursor(0)

		m, cmd := step(t, m, testutil.Key(keymap.Fetch))

		if run, started := startedRun(cmd); started {
			t.Errorf("a %s started on a repository already being scanned", run.Kind)
		}
		if m.footer.Text() != busyMessage || cmd == nil {
			t.Errorf("footer = %q with cmd == nil: %v", m.footer.Text(), cmd == nil)
		}
	})

	t.Run("scan refuses a repository being synced", func(t *testing.T) {
		m := running(t, loadedModel(t), jobs.KindSync, devdeskPath)
		m.table.SetCursor(0)

		m, cmd := step(t, m, testutil.Key(keymap.Scan))

		if m.footer.Text() != busyMessage || cmd == nil {
			t.Errorf("footer = %q with cmd == nil: %v", m.footer.Text(), cmd == nil)
		}
	})
}

// GG-11 (DEVDESK-915): a write of the git view is a run of the registry on the path of the
// repository, so F, which reads the registry for every kind, finds it. Unlike a scan or a sync, which
// F refuses with a footer message when pressed, a write of the git view greys the key (Rule 130) with
// the sentence the git view says for a second write, and nothing starts.
func TestSyncIsGreyedWhileTheGitViewWritesInTheRepository(t *testing.T) {
	m := running(t, loadedModel(t), jobs.KindGitWrite, devdeskPath)
	m.table.SetCursor(0)

	if a := m.actions().Sync; a.Enabled() || a.Reason != "An operation is already running on this repository" {
		t.Fatalf("Sync availability = %+v, want it greyed with the sentence of the git view", a)
	}
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Fetch) {
		t.Error("F is not greyed in the header")
	}
	next := refused(t, m, keymap.Fetch, "An operation is already running on this repository")
	if next.footer.Level() != sharedcomponents.LevelWarning {
		t.Errorf("the refusal is said at level %v, want Warn", next.footer.Level())
	}
}

// Greyed for what the write holds and no more: the next repository, a directory of repositories of which one is
// free (F syncs that one and skips the other, as it does for a busy one), and the same repository once the write
// ended.
func TestSyncIsGreyedOnlyForTheRepositoriesTheGitViewHolds(t *testing.T) {
	t.Run("another repository", func(t *testing.T) {
		m := running(t, loadedModel(t), jobs.KindGitWrite, devdeskPath)
		m.table.SetCursor(1) // clean-repo
		if a := m.actions().Sync; !a.Enabled() {
			t.Errorf("F is greyed on a repository the write does not hold: %+v", a)
		}
	})
	t.Run("a directory of which one repository is held", func(t *testing.T) {
		m := running(t, loadedModel(t), jobs.KindGitWrite, "/tmp/workspaces/clients/a")
		m.table.SetCursor(2) // clients
		if a := m.actions().Sync; !a.Enabled() {
			t.Errorf("F is greyed on a directory with a free repository: %+v", a)
		}
	})
	t.Run("a directory of which every repository is held", func(t *testing.T) {
		m := running(t, loadedModel(t), jobs.KindGitWrite, "/tmp/workspaces/clients/a", "/tmp/workspaces/clients/b")
		m.table.SetCursor(2)
		if a := m.actions().Sync; a.Enabled() {
			t.Error("F is lit on a directory whose every repository a write holds")
		}
	})
	t.Run("the write ended", func(t *testing.T) {
		m := withJobs(t, loadedModel(t), settledRun(jobs.KindGitWrite, jobs.ItemDone, "", devdeskPath))
		m.table.SetCursor(0)
		if a := m.actions().Sync; !a.Enabled() {
			t.Errorf("F is greyed after the write ended: %+v", a)
		}
	})
}

// ctrl+a purges before it rescans. A repository being synced must be left out
// of the purge too, or its counts are blanked with nothing on the way to
// replace them.
func TestScanAllLeavesASyncingRepositorysCacheAlone(t *testing.T) {
	m := running(t, scannedModel(t), jobs.KindSync, devdeskPath)

	m, _ = step(t, m, testutil.Key(keymap.ScanAll))

	if _, ok := m.scanCache[devdeskPath]; !ok {
		t.Error("the syncing repository's cached counts were purged")
	}
}

// ── What the row shows ───────────────────────────────────────────────────────

func TestASyncingRowSpinsInTheGitStatusColumn(t *testing.T) {
	m := running(t, loadedModel(t), jobs.KindSync, devdeskPath)

	row := m.table.Items()[0]
	if !strings.Contains(row.GitStatus, "syncing") {
		t.Errorf("Git Status = %q, want the sync marker", row.GitStatus)
	}
	// Rule 122: a table cell carries no escape sequences.
	if strings.Contains(row.GitStatus, "\x1b") {
		t.Errorf("Git Status carries ANSI: %q", row.GitStatus)
	}
}

// The counts are the whole point (D35): they came from a tracking ref nothing
// had moved, and a finished sync is the moment they become true.
func TestAFinishedSyncReplacesTheRowsGitCounts(t *testing.T) {
	m := feed(t, loadedModel(t), WorkspaceSyncStartingMsg{RepoPath: devdeskPath})

	m = feed(t, m, WorkspaceSyncCompleteMsg{
		RepoPath: devdeskPath,
		Outcome:  git.SyncUpdated,
		Behind:   4,
		Status: Entry{
			IsGitRepo: true, GitBranch: "main",
			GitRemote: "anthnel/devdesk", GitRemoteURL: "https://github.com/anthnel/devdesk",
			GitModified: 0, GitUntracked: 0, GitUnpushed: 3, GitUnpulled: 0,
		},
	})

	entry := m.table.Items()[0].Entry
	if entry.GitModified != 0 || entry.GitUnpulled != 0 {
		t.Errorf("the row still shows the state before the sync: %+v", entry)
	}
	if entry.GitUnpushed != 3 {
		t.Errorf("GitUnpushed = %d, want the re-read value", entry.GitUnpushed)
	}
	if entry.Name != "devdesk" || entry.ModTime.IsZero() {
		t.Errorf("the listing's own fields were overwritten: %+v", entry)
	}
	if m.syncing(devdeskPath) {
		t.Error("the row still reads as syncing")
	}
}

// A repository that was navigated away from mid-sync has no row to refresh. The
// batch still settles — the run is about the batch, not about what is on screen.
func TestACompletionForARowThatIsGoneStillCounts(t *testing.T) {
	gone := "/tmp/workspaces/vanished"
	m := running(t, loadedModel(t), jobs.KindSync, gone)

	m = withJobs(t, m, settledRun(jobs.KindSync, jobs.ItemDone, syncDetailUpdated, gone))
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: gone, Outcome: git.SyncUpdated})

	if got := m.footer.Text(); !strings.Contains(got, "1 repository updated") {
		t.Errorf("footer = %q, want the batch summed up", got)
	}
}

// ── The footer ───────────────────────────────────────────────────────────────

// The progress line is derived from the snapshot every frame; the summary is a
// footer message posted when the batch settles. Rule 128 draws the line: a
// batch outlives the three seconds a message gets, so progress cannot be one —
// and an outcome is an event, which is exactly what a message is for.
func TestTheFooterCountsASyncWhileItRunsAndSumsItUpAfter(t *testing.T) {
	targets := []string{devdeskPath, "/tmp/workspaces/clean-repo", "/tmp/workspaces/clients/a"}

	run := jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "default", "~/work", targets...)
	run.Items[0].State = jobs.ItemDone
	run.Items[0].Detail = syncDetailUpdated
	run.Items[1].State = jobs.ItemRunning
	m := withJobs(t, loadedModel(t), run)

	if got := m.RenderFooter(160); !strings.Contains(got, "Syncing — 1/3") {
		t.Errorf("the footer does not show the progress:\n%s", got)
	}

	run.Items[1].State = jobs.ItemDone
	run.Items[2].State = jobs.ItemSkipped
	run.Items[2].Detail = "uncommitted changes"
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{
		RepoPath: "/tmp/workspaces/clients/a",
		Outcome:  git.SyncSkipped, Reason: "uncommitted changes",
	})

	footer := m.RenderFooter(160)
	for _, want := range []string{"1 repository updated", "1 up to date", "1 skipped", "a: uncommitted changes"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the summary is missing %q:\n%s", want, footer)
		}
	}
}

// A tag the remote rewrote is moved silently by git and has no reflog, so the
// summary is where the user learns it happened — whatever the outcome was.
func TestTheSummaryNamesATagTheSyncMoved(t *testing.T) {
	targets := []string{devdeskPath, "/tmp/workspaces/clean-repo"}
	run := jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "default", "~/work", targets...)
	run.Items[0].State = jobs.ItemRunning
	run.Items[1].State = jobs.ItemRunning
	m := withJobs(t, loadedModel(t), run)

	run.Items[0].State = jobs.ItemDone
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: devdeskPath, MovedTags: []string{"v1.2", "v1.3"}})
	run.Items[1].State = jobs.ItemDone
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: "/tmp/workspaces/clean-repo", MovedTags: []string{"v2"}})

	if footer := m.RenderFooter(160); !strings.Contains(footer, "3 tags moved (devdesk: v1.2)") {
		t.Errorf("the summary does not name the moved tags:\n%s", footer)
	}
	if m.syncMovedTags != 0 {
		t.Errorf("syncMovedTags = %d after the summary, want it reset for the next run", m.syncMovedTags)
	}
}

// A forge token held back is not an outcome of the sync, so the summary says it on its own and at
// the Warn level (Rule 128): the user would otherwise see only an authentication failure. The phrase
// is fixed: no remote, path or host in it.
func TestTheSummarySaysWhenTheForgeTokenWasNotSent(t *testing.T) {
	targets := []string{devdeskPath, "/tmp/workspaces/clean-repo"}
	run := jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "default", "~/work", targets...)
	run.Items[0].State = jobs.ItemRunning
	run.Items[1].State = jobs.ItemRunning
	m := withJobs(t, loadedModel(t), run)

	run.Items[0].State = jobs.ItemDone
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: devdeskPath, TokenWithheld: true})
	run.Items[1].State = jobs.ItemDone
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: "/tmp/workspaces/clean-repo", TokenWithheld: true})

	footer := m.RenderFooter(160)
	if !strings.Contains(footer, "2 repositories fetched without the forge token — check logs") {
		t.Errorf("the summary does not say the token was held back:\n%s", footer)
	}
	if m.footer.Level() != sharedcomponents.LevelWarning {
		t.Errorf("level = %v, want Warn", m.footer.Level())
	}
	for _, leak := range []string{devdeskPath, "clean-repo", "github", "gitlab"} {
		if idx := strings.Index(footer, "without the forge token"); idx >= 0 && strings.Contains(footer[idx:], leak) {
			t.Errorf("the phrase names %q", leak)
		}
	}
	if m.syncTokenWithheld != 0 {
		t.Errorf("syncTokenWithheld = %d after the summary, want it reset for the next run", m.syncTokenWithheld)
	}
}

// A failure is a failure, not a skip: the difference is whether the repository
// is in the state its owner left it in, or whether DevDesk could not find out.
func TestAFailedSyncIsNamedAndPointsAtTheLog(t *testing.T) {
	m := running(t, loadedModel(t), jobs.KindSync, devdeskPath)

	m = withJobs(t, m, settledRun(jobs.KindSync, jobs.ItemFailed, "sync failed — check logs", devdeskPath))
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: devdeskPath, Error: errors.New("fatal: could not read from remote")})

	footer := m.RenderFooter(160)
	if !strings.Contains(footer, "1 failed") || !strings.Contains(footer, "devdesk") {
		t.Errorf("the failure is not named in the footer:\n%s", footer)
	}
	if strings.Contains(footer, "skipped") {
		t.Error("a failure was counted as a skip")
	}
}

// The executor does not run on a git older than the minimum: a sync that meets one says so, once,
// at Warn and in a fixed sentence (D216), instead of "failed — check logs" with the cause in the log.
func TestASyncOnAGitBelowTheMinimumSaysSo(t *testing.T) {
	old := gitexec.ErrGitTooOld{Have: gitversion.Version{Major: 2, Minor: 30, Patch: 2}}
	targets := []string{devdeskPath, "/tmp/workspaces/clean-repo"}
	run := jobs.NewRun(jobs.KindSync, command.ViewWorkspaces, "default", "~/work", targets...)
	run.Items[0].State = jobs.ItemRunning
	run.Items[1].State = jobs.ItemRunning
	m := withJobs(t, loadedModel(t), run)

	run.Items[0].State = jobs.ItemFailed
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: devdeskPath, Error: old})
	run.Items[1].State = jobs.ItemFailed
	m = withJobs(t, m, run)
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: "/tmp/workspaces/clean-repo", Error: old})

	footer := m.RenderFooter(160)
	if !strings.Contains(footer, "Git 2.30.2 is too old to sync: DevDesk needs 2.32 or later") {
		t.Errorf("the footer does not say the git is too old:\n%s", footer)
	}
	if m.footer.Level() != sharedcomponents.LevelWarning {
		t.Errorf("level = %v, want Warn", m.footer.Level())
	}
	if m.syncGitRefusal != "" {
		t.Errorf("syncGitRefusal = %q after the summary, want it reset for the next run", m.syncGitRefusal)
	}

	// a single repository, the failure not settled by a run of the registry
	m = running(t, loadedModel(t), jobs.KindSync, devdeskPath)
	m = withJobs(t, m, settledRun(jobs.KindSync, jobs.ItemFailed, "sync failed — check logs", devdeskPath))
	m = feed(t, m, WorkspaceSyncCompleteMsg{RepoPath: devdeskPath, Error: gitexec.ErrGitVersionUnreadable})
	if got := m.RenderFooter(160); !strings.Contains(got, "Cannot read the git version — DevDesk needs 2.32 or later to sync") {
		t.Errorf("the footer does not say the version cannot be read:\n%s", got)
	}
}

// D9: a footer that cannot tell the truth in detail says so rather than showing
// the part it recognises. Work started elsewhere is the case that matters —
// this view has no way to name a batch it did not launch.
func TestTheFooterDegradesForWorkItDoesNotOwn(t *testing.T) {
	fromElsewhere := jobs.NewRun(jobs.KindScan, command.ViewSecurity, "default", "images", devdeskPath)
	fromElsewhere.Items[0].State = jobs.ItemRunning
	m := withJobs(t, loadedModel(t), fromElsewhere)

	if got := m.RenderFooter(160); !strings.Contains(got, ":jobs for details") {
		t.Errorf("the footer claims to describe work it does not own:\n%s", got)
	}
}

// Two kinds launched here still get their own counters: it is one line, and it
// can carry both without guessing.
func TestTheFooterCarriesTwoKindsAtOnce(t *testing.T) {
	m := withJobs(t, loadedModel(t),
		runningRun(jobs.KindScan, devdeskPath),
		runningRun(jobs.KindSync, "/tmp/workspaces/clean-repo"),
	)

	footer := m.RenderFooter(160)
	for _, want := range []string{"Scanning — 0/1", "Syncing — 0/1"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer is missing %q:\n%s", want, footer)
		}
	}
}

// readGitStatus is what a completion carries back, and the reason a refused
// sync is still worth something: it runs against a real repository, after the
// fetch, whatever the sync decided to do.
func TestReadGitStatusReturnsTheGitFieldsAndNothingElse(t *testing.T) {
	repo := gitRepoFixture(t)

	status := readGitStatus(repo)

	if !status.IsGitRepo {
		t.Fatal("the repository was not detected as one")
	}
	if status.GitBranch != "main" {
		t.Errorf("GitBranch = %q, want main", status.GitBranch)
	}
	if status.GitRemote != "group/project" {
		t.Errorf("GitRemote = %q, want the path without the host", status.GitRemote)
	}
	// The listing owns these; a sync had no reason to look at them, and
	// applyGitStatus must not be handed values to overwrite a row with.
	if status.Name != "" || !status.ModTime.IsZero() {
		t.Errorf("readGitStatus filled fields that belong to the listing: %+v", status)
	}
}

// gitRepoFixture builds a repository with a remote and one commit.
func gitRepoFixture(t *testing.T) string {
	t.Helper()
	r := gitrepo.Empty(t)
	r.Git("remote", "add", "origin", "git@gitlab.com:group/project.git")
	r.CommitFile("README.md", "# x\n", "initial")
	return r.Root
}

// ── The credential ───────────────────────────────────────────────────────────

// The workspaces view holds whatever the user has cloned. A personal access
// token authenticates one host, and offering DevDesk's GitLab credential to
// anything else hands it to a third party over the wire.
func TestTheTokenGoesToTheConfiguredGitLabHostAndNowhereElse(t *testing.T) {
	load := func() string { return "glpat-secret" }

	tests := []struct {
		name      string
		remote    string
		gitlabURL string
		want      string
	}{
		{"the configured host over https", "https://gitlab.example.com/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"the configured host over ssh", "git@gitlab.example.com:g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"the configured host with a port", "https://gitlab.example.com:8443/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"a different case", "https://GitLab.Example.COM/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"another forge", "https://github.com/anthnel/devdesk.git", "https://gitlab.example.com", ""},
		{"a host that merely ends the same way", "https://evil-gitlab.example.com.attacker.net/g/p.git", "https://gitlab.example.com", ""},
		{"a local path with no host at all", "/srv/git/bare.git", "https://gitlab.example.com", ""},
		{"no GitLab configured", "https://gitlab.example.com/g/p.git", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tokenForRemote(tt.remote, tt.gitlabURL, load); got != tt.want {
				t.Errorf("tokenForRemote(%q, %q) = %q, want %q", tt.remote, tt.gitlabURL, got, tt.want)
			}
		})
	}
}

// countingStore records how often the secret store is read.
type countingStore struct {
	token string
	reads int
}

func (s *countingStore) Save(string, string) error { return nil }
func (s *countingStore) Delete(string) error       { return nil }
func (s *countingStore) Load(string) (string, error) {
	s.reads++
	return s.token, nil
}

// The keyring is not free, and a batch of a dozen repositories must not read it
// a dozen times — the same reason the clone pipeline loads its token once.
func TestTheSyncTokenIsReadFromTheStoreOnlyOnce(t *testing.T) {
	store := &countingStore{token: "glpat-secret"}
	load := tokenLoader(store, "https://gitlab.example.com")

	for range 5 {
		if got := load(); got != "glpat-secret" {
			t.Fatalf("load() = %q, want the stored token", got)
		}
	}

	if store.reads != 1 {
		t.Errorf("the store was read %d times, want once for the whole batch", store.reads)
	}
}

// A foreign remote must not even reach the loader: no read, no token.
func TestAForeignRemoteNeverTouchesTheSecretStore(t *testing.T) {
	store := &countingStore{token: "glpat-secret"}
	load := tokenLoader(store, "https://gitlab.example.com")

	if got := tokenForRemote("https://github.com/anthnel/devdesk.git", "https://gitlab.example.com", load); got != "" {
		t.Errorf("tokenForRemote() = %q for a foreign remote", got)
	}
	if store.reads != 0 {
		t.Errorf("the store was read %d times for a remote the token is not for", store.reads)
	}
}

func TestTokenLoaderWithoutAStoreAnswersEmpty(t *testing.T) {
	if got := tokenLoader(nil, "https://gitlab.example.com")(); got != "" {
		t.Errorf("tokenLoader(nil, …) = %q, want no token", got)
	}
}
