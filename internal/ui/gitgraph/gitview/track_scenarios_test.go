package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The scenarios of the tracking of a remote branch (GG-30, DEVDESK-932), shared by the measured table
// (measured_track_test.go) and by the tests of the view: a repository whose remotes hold the branch the user wants to
// track, and the three commands of the write run through the executor the way the view starts them.

// publishBranch makes a commit on a throwaway branch, pushes the branch to the remote and deletes the local one: what
// is left is refs/remotes/<remote>/<name> at a commit of its own, and the tip is returned. The remote keeps the
// branch, so a second publish of the same name to another remote gives a different tip.
func publishBranch(t *testing.T, r *gitrepo.Repo, remote, name, file string) string {
	t.Helper()
	rawGit(t, r, "switch", "-q", "--create", "publishing")
	tip := r.CommitFile(file, name+" on "+remote+"\n", name+" on "+remote)
	rawGit(t, r, "push", "-q", remote, "publishing:refs/heads/"+name)
	rawGit(t, r, "switch", "-q", "main")
	rawGit(t, r, "branch", "-q", "-D", "publishing")
	return tip
}

// trackWorld is a repository whose remote origin holds feature-x at a commit main does not have.
func trackWorld(t *testing.T) (*gitrepo.Repo, string) {
	t.Helper()
	writable(t)
	r := gitrepo.WithRemotes(t)
	return r, publishBranch(t, r, "origin", "feature-x", "feature-x.txt")
}

// makeLocalBranch is the first command of a tracking, as the view starts it.
func makeLocalBranch(t *testing.T, r *gitrepo.Repo, name, tip string) (gitexec.Result, error) {
	t.Helper()
	return gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{name, tip}})
}

// setUpstreamOf is the second command of a tracking, as the view starts it.
func setUpstreamOf(t *testing.T, r *gitrepo.Repo, local, upstream string) (gitexec.Result, error) {
	t.Helper()
	return gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=" + upstream}, Revs: []string{local}})
}

// switchTo is the third command, the switch of GG-26a, as the view starts it.
func switchTo(t *testing.T, r *gitrepo.Repo, name string) (gitexec.Result, error) {
	t.Helper()
	return gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{name}})
}

// branchConfig is what the configuration holds about a local branch.
func branchConfig(r *gitrepo.Repo, name string) string {
	return r.Try("config", "--get-regexp", `^branch\.`+strings.ReplaceAll(name, ".", `\.`)+`\.`).Stdout
}

// upstreamOf is the upstream a local branch has, as `for-each-ref` says it: empty for none.
func upstreamOf(r *gitrepo.Repo, name string) string {
	return strings.TrimSpace(r.Git("for-each-ref", "--format=%(upstream)", "refs/heads/"+name))
}

// remoteTip is the commit a remote-tracking reference is at.
func remoteTip(t *testing.T, r *gitrepo.Repo, full string) string {
	t.Helper()
	return rawGit(t, r, "rev-parse", "--verify", full+"^{commit}")
}

// trackScenarios are the scenarios of the measured table, one function a row, each run through the executor on a fresh
// repository. The folders a text names are returned so the table can write `<path>`.
func trackScenarios() map[string]func(t *testing.T) replayedTrack {
	feature := "feature-x"
	after := func(t *testing.T, r *gitrepo.Repo, name string, res gitexec.Result, err error, folders ...string) replayedTrack {
		t.Helper()
		return replayedTrack{res: res, err: err, folders: folders, config: strings.TrimSpace(branchConfig(r, name)), upstream: upstreamOf(r, name)}
	}
	ambiguous := func(t *testing.T) (*gitrepo.Repo, string) {
		t.Helper()
		r, tip := trackWorld(t)
		rawGit(t, r, "remote", "add", "evil", r.Remotes["second"].Root)
		rawGit(t, r, "config", "--add", "remote.evil.fetch", "+refs/heads/*:refs/remotes/origin/*")
		return r, tip
	}
	setOn := func(t *testing.T, r *gitrepo.Repo, tip, upstream string) replayedTrack {
		t.Helper()
		if _, err := makeLocalBranch(t, r, feature, tip); err != nil {
			t.Fatalf("the first command: %v", err)
		}
		res, err := setUpstreamOf(t, r, feature, upstream)
		return after(t, r, feature, res, err)
	}
	return map[string]func(t *testing.T) replayedTrack{
		"branch-no-track": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			res, err := makeLocalBranch(t, r, feature, tip)
			return after(t, r, feature, res, err)
		},
		"branch-no-track-exists": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			if _, err := makeLocalBranch(t, r, feature, tip); err != nil {
				t.Fatal(err)
			}
			res, err := makeLocalBranch(t, r, feature, tip)
			return after(t, r, feature, res, err)
		},
		"set-upstream-ok": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			return setOn(t, r, tip, "refs/remotes/origin/feature-x")
		},
		"set-upstream-slash": func(t *testing.T) replayedTrack {
			r, _ := trackWorld(t)
			tip := publishBranch(t, r, "origin", "feat/x", "fx.txt")
			if _, err := makeLocalBranch(t, r, "feat/x", tip); err != nil {
				t.Fatal(err)
			}
			res, err := setUpstreamOf(t, r, "feat/x", "refs/remotes/origin/feat/x")
			return after(t, r, "feat/x", res, err)
		},
		"set-upstream-second-remote": func(t *testing.T) replayedTrack {
			r, _ := trackWorld(t)
			tip := publishBranch(t, r, "second", "feature-x", "feature-x2.txt")
			return setOn(t, r, tip, "refs/remotes/second/feature-x")
		},
		"set-upstream-autosetuprebase": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			rawGit(t, r, "config", "branch.autoSetupRebase", "always")
			return setOn(t, r, tip, "refs/remotes/origin/feature-x")
		},
		"set-upstream-ambiguous": func(t *testing.T) replayedTrack {
			r, tip := ambiguous(t)
			return setOn(t, r, tip, "refs/remotes/origin/feature-x")
		},
		"set-upstream-unmapped": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			rawGit(t, r, "update-ref", "refs/remotes/other/thing", tip)
			if _, err := makeLocalBranch(t, r, "thing", tip); err != nil {
				t.Fatal(err)
			}
			res, err := setUpstreamOf(t, r, "thing", "refs/remotes/other/thing")
			return after(t, r, "thing", res, err)
		},
		"set-upstream-negative": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			rawGit(t, r, "config", "--add", "remote.origin.fetch", "^refs/heads/feature-x")
			return setOn(t, r, tip, "refs/remotes/origin/feature-x")
		},
		"set-upstream-remote-section-removed": func(t *testing.T) replayedTrack {
			r, _ := trackWorld(t)
			tip := publishBranch(t, r, "second", "feature-x", "feature-x2.txt")
			rawGit(t, r, "config", "--remove-section", "remote.second")
			return setOn(t, r, tip, "refs/remotes/second/feature-x")
		},
		"set-upstream-gone": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			return setOn(t, r, tip, "refs/remotes/origin/gone")
		},
		"set-upstream-no-branch": func(t *testing.T) replayedTrack {
			r, _ := trackWorld(t)
			res, err := setUpstreamOf(t, r, "nope", "refs/remotes/origin/feature-x")
			return after(t, r, "nope", res, err)
		},
		"set-upstream-config-lock": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			if _, err := makeLocalBranch(t, r, feature, tip); err != nil {
				t.Fatal(err)
			}
			lockAt(t, r, "config.lock")
			res, err := setUpstreamOf(t, r, feature, "refs/remotes/origin/feature-x")
			return after(t, r, feature, res, err, r.GitDir)
		},
		"switch-after-the-upstream": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			if got := setOn(t, r, tip, "refs/remotes/origin/feature-x"); got.err != nil {
				t.Fatalf("the second command: %v", got.err)
			}
			res, err := switchTo(t, r, feature)
			return after(t, r, feature, res, err)
		},
		"switch-overwrite-after-the-upstream": func(t *testing.T) replayedTrack {
			r, tip := trackWorld(t)
			if got := setOn(t, r, tip, "refs/remotes/origin/feature-x"); got.err != nil {
				t.Fatalf("the second command: %v", got.err)
			}
			r.WriteFile("feature-x.txt", "mine\n")
			res, err := switchTo(t, r, feature)
			return after(t, r, feature, res, err)
		},
		"raw-switch-create-track-ambiguous": func(t *testing.T) replayedTrack {
			r, _ := ambiguous(t)
			out := r.TryWith(identityEnv(r), "switch", "--create=feature-x", "--track=direct", "--no-guess", "--no-overwrite-ignore", "--end-of-options", "refs/remotes/origin/feature-x")
			if head(r) != "refs/heads/main" || strings.TrimSpace(r.Git("status", "--porcelain")) != "A  feature-x.txt" || !branchExists(r, feature) {
				t.Errorf("the raw command left HEAD %q, status %q, branch %v: the danger the design rests on is not shown",
					head(r), r.Git("status", "--porcelain"), branchExists(r, feature))
			}
			var err error = out.Err
			if out.Err != nil {
				err = &gitexec.ExitError{Sub: "switch", Code: 128}
			}
			return replayedTrack{res: gitexec.Result{Stdout: out.Stdout, Stderr: out.Stderr}, err: err}
		},
	}
}
