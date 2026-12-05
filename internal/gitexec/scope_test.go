package gitexec

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The repository's configuration is not the user's. A credential helper of .git/config is
// not started, one of the user's own files is, and a helper defined for one URL in the
// user's file survives the empty value that clears the lists (criterion 5).
func TestNetworkStartsTheUsersCredentialHelperAndNotTheRepositorys(t *testing.T) {
	url := unauthorizedServer(t)
	hostURL := strings.TrimSuffix(url, "/repo.git")
	tests := map[string]func(global *gitrepo.Sentinel) string{
		"a global helper": func(g *gitrepo.Sentinel) string { return "[credential]\n\thelper = " + g.Script() + "\n" },
		"a helper of the user's for one URL": func(g *gitrepo.Sentinel) string {
			return "[credential \"" + hostURL + "\"]\n\thelper = " + g.Script() + "\n"
		},
	}
	for name, global := range tests {
		t.Run(name, func(t *testing.T) {
			local := gitrepo.NewSentinel(t)
			user := gitrepo.NewSentinel(t)
			useGlobalConfig(t, global(user))
			r := newRepo(t)
			r.AddConfig("credential.helper", local.Script())
			r.AddConfig("credential."+hostURL+".helper", local.Script())

			_, _ = Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "ls-remote", Revs: []string{url}})
			user.SentinelExists(t)
			local.NoSentinel(t)
		})
	}
}

// The user's helper is started by the Network profile alone.
func TestOnlyNetworkStartsTheUsersCredentialHelper(t *testing.T) {
	user := gitrepo.NewSentinel(t)
	useGlobalConfig(t, "[credential]\n\thelper = "+user.Script()+"\n")
	r := newRepo(t)
	for _, s := range []Spec{
		{Profile: Read, Sub: "status"},
		{Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}},
	} {
		s.Repo = r.Root
		mustRun(t, s)
	}
	user.NoSentinel(t)
}

// The ssh command the user chose is the transport, with BatchMode on it; the
// repository's is never started (criterion on transport).
func TestNetworkUsesTheUsersSSHCommandAndNotTheRepositorys(t *testing.T) {
	remote := "ssh://trap.invalid/repo.git"
	ls := func(r *gitrepo.Repo) {
		_, _ = Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "ls-remote", Revs: []string{remote}})
	}
	t.Run("the global configuration", func(t *testing.T) {
		local, user := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
		useGlobalConfig(t, "[core]\n\tsshCommand = "+user.Script()+"\n")
		r := newRepo(t)
		r.SetConfig("core.sshCommand", local.Script())
		ls(r)
		user.SentinelExists(t)
		local.NoSentinel(t)
		if calls := strings.Join(user.Calls(), "\n"); !strings.Contains(calls, "BatchMode=yes") {
			t.Errorf("the user's command ran without BatchMode: %s", calls)
		}
	})
	t.Run("the environment of the process wins over the global file", func(t *testing.T) {
		global, fromEnv, local := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
		useGlobalConfig(t, "[core]\n\tsshCommand = "+global.Script()+"\n")
		t.Setenv("GIT_SSH_COMMAND", fromEnv.Script())
		r := newRepo(t)
		r.SetConfig("core.sshCommand", local.Script())
		ls(r)
		fromEnv.SentinelExists(t)
		global.NoSentinel(t)
		local.NoSentinel(t)
	})
}

// A filter driver of the user's own configuration (git-lfs is one) is a program too, and a
// read does not start it; a write keeps it, since a switch or an add that skips git-lfs
// stores the wrong content (criterion on the filter drivers).
func TestReadSkipsTheUsersFilterDriversAndWriteLocalKeepsThem(t *testing.T) {
	driver := gitrepo.NewSentinel(t)
	useGlobalConfig(t, "[filter \"trapf\"]\n\tclean = "+driver.Script()+"\n\tsmudge = "+driver.Script()+"\n\trequired = true\n")
	r := newRepo(t)
	r.CommitFile(".gitattributes", "README.md filter=trapf\n", "route README through the driver")
	r.WriteFile("README.md", "edited\n")

	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}})
	if err != nil {
		t.Fatalf("a required driver whose program is switched off must not fail the read: %v\n%s", err, res.Stderr)
	}
	driver.NoSentinel(t)

	s := Spec{Repo: r.Root, Profile: WriteLocal, Sub: "add", Paths: []string{"README.md"}}
	_, _ = Run(t.Context(), s)
	driver.SentinelExists(t)
}

// A repository whose submodule is armed: the status of the superproject asks the submodule
// for its own status, and the settings of the profile follow the child process.
func TestTheSettingsReachTheProcessesGitStarts(t *testing.T) {
	sup := gitrepo.WithSubmodule(t)
	sub := sup.Submodules["libs/sub"]
	tr := sub.Arm(gitrepo.FSMonitor)
	sub.WriteFile("lib.txt", "dirty\n")

	sup.Try("status", "--porcelain") // the control: the child of a plain status asks the monitor
	tr.SentinelExists(t)
	tr.Reset()

	mustRun(t, Spec{Repo: sup.Root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}})
	tr.NoSentinel(t)
}

// A pager only starts on a terminal and a Run has none; the setting is still set against
// the day one is attached.
func TestAPagerOfTheRepositoryNeverStarts(t *testing.T) {
	r := newRepo(t)
	tr := r.Arm(gitrepo.CorePager)
	mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"-1"}})
	tr.NoSentinel(t)
}
