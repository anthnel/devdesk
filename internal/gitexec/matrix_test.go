package gitexec

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// One row is one execution vector reached by one command of one profile. The test arms
// two identical repositories: on the first the raw git command of the row runs the
// sentinel (the positive control: without it a silent sentinel could mean a dead trap,
// or a command that never reaches the vector); on the second Run takes the same command
// through its profile, and the sentinel must stay silent (wantFires false) or must run
// (wantFires true: the profile keeps this vector on purpose).
type row struct {
	name    string
	vector  gitrepo.Vector
	arm     []gitrepo.ArmOption
	profile Profile
	spec    func(t *testing.T, r *gitrepo.Repo, tr *gitrepo.Trap) Spec
	// setup adds to an armed repository what the command needs besides the trap.
	setup func(t *testing.T, r *gitrepo.Repo, tr *gitrepo.Trap)
	// dropEnv names variables the harness sets that the raw control must not carry.
	dropEnv   []string
	wantFires bool
	// mayFail says the command is allowed to fail (a remote that does not exist): the
	// others must succeed, or a silent sentinel could mean the executor refused to start.
	mayFail bool
	// wantRefused says the executor must refuse the Spec (ErrInvalidSpec) before it starts
	// anything, while the raw command still reaches the vector.
	wantRefused bool
	// submodule arms the vector in the submodule of a repository and runs the command on
	// the repository that holds it.
	submodule bool
	// since is the release that added what the command reads (a format atom, not the vector's
	// key: that is Vector.Since). On an older git the raw command cannot reach the vector, which
	// the row shows (the sentinel stays silent) before it skips, so a trap that never worked
	// cannot hide behind the skip; from that release on the control is required as ever.
	since gitversion.Version
}

func at(r *gitrepo.Repo, p Profile, sub string, opts ...string) Spec {
	return Spec{Repo: r.Root, Profile: p, Sub: sub, Opts: opts}
}

func armed(t *testing.T, rw row) (*gitrepo.Repo, *gitrepo.Trap) {
	t.Helper()
	var r, target *gitrepo.Repo
	if rw.submodule {
		r = gitrepo.WithSubmodule(t)
		target = r.Submodules["libs/sub"]
	} else {
		r = gitrepo.New(t)
		target = r
	}
	tr := target.Arm(rw.vector, rw.arm...)
	if rw.setup != nil {
		rw.setup(t, target, tr)
		tr.Reset() // setup may use raw git, which fires what is armed: the row starts clean
	}
	return r, tr
}

func (rw row) check(t *testing.T) {
	t.Helper()
	if have := gitrepo.GitVersion(t); !rw.since.IsZero() && !have.IsZero() && have.Less(rw.since) {
		r, tr := armed(t, rw)
		s := rw.spec(t, r, tr)
		r.TryWith(r.EnvWithout(rw.dropEnv...), callerArgs(s)...)
		tr.NoSentinel(t)
		t.Skipf("absent before git %s: this git is %s and cannot read what the command asks, so the vector is out of reach (shown: the raw command runs nothing)", rw.since.MajorMinor(), have)
	}
	// Run does not inherit GIT_AUTHOR_* and GIT_COMMITTER_*, so a commit needs its identity
	// from the configuration, as it does for a user; a machine that can guess one (a host
	// with a domain) must not be the only one where the test passes.
	useGlobalConfig(t, "[user]\n\tname = DevDesk Test\n\temail = devdesk-test@example.invalid\n")
	// the control: the raw command fires the trap
	cr, ctr := armed(t, rw)
	cres := rw.spec(t, cr, ctr)
	ctr.NoSentinel(t)
	cr.TryWith(cr.EnvWithout(rw.dropEnv...), callerArgs(cres)...) // it may fail: the sentinel is no upload-pack
	ctr.SentinelExists(t)

	// the command under test
	r, tr := armed(t, rw)
	s := rw.spec(t, r, tr)
	res, err := Run(context.Background(), s)
	if rw.wantRefused {
		if !errors.Is(err, ErrInvalidSpec) {
			t.Fatalf("err = %v, want ErrInvalidSpec", err)
		}
		tr.NoSentinel(t)
		return
	}
	if err != nil && !rw.mayFail {
		t.Fatalf("Run failed, so a silent sentinel proves nothing: %v\n%s", err, res.Stderr)
	}
	var exit *ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("Run did not start the command: %v", err)
	}
	if rw.wantFires {
		tr.SentinelExists(t)
	} else {
		tr.NoSentinel(t)
	}
}

func TestProfilesNeutraliseTheVectorsTheyMean(t *testing.T) {
	for _, rw := range rows() {
		t.Run(rw.name, rw.check)
	}
}

func rows() []row {
	pushTo := func(remote string) func(*testing.T, *gitrepo.Repo, *gitrepo.Trap) Spec {
		return func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, Network, "push")
			s.Revs = []string{remote, "refs/heads/main:refs/heads/trap-out"}
			return s
		}
	}
	lsRemote := func(url func(*testing.T, *gitrepo.Trap) string) func(*testing.T, *gitrepo.Repo, *gitrepo.Trap) Spec {
		return func(t *testing.T, r *gitrepo.Repo, tr *gitrepo.Trap) Spec {
			s := at(r, Network, "ls-remote")
			s.Revs = []string{url(t, tr)}
			return s
		}
	}
	status := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec { return at(r, Read, "status", "--porcelain") }
	diffs := func(sub string, revs ...string) func(*testing.T, *gitrepo.Repo, *gitrepo.Trap) Spec {
		return func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, Read, sub)
			if sub == "log" {
				s.Opts = []string{"-p", "-1"}
			}
			s.Revs = revs
			return s
		}
	}
	signed := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
		s := at(r, Read, "log", "-1")
		s.Revs = []string{"trap-signed"}
		return s
	}
	showSignature := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.SetConfig("log.showSignature", "true") }
	switchNew := func(p Profile) func(*testing.T, *gitrepo.Repo, *gitrepo.Trap) Spec {
		return func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			// the branch that is checked out: a checkout still runs post-checkout for it, and a branch to create
			// is no switch of the view (GG-26a)
			s := at(r, p, "switch")
			s.Opts, s.Revs = []string{"--no-guess", "--no-overwrite-ignore"}, []string{"main"}
			return s
		}
	}

	// a branch created at the commit HEAD is on: `branch --no-track --end-of-options trap-new <full hash>`
	branchNew := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
		s := at(r, WriteLocal, "branch", "--no-track")
		s.Revs = []string{"trap-new", r.Head()}
		return s
	}

	// a merged branch to delete (GG-29): `branch --delete --end-of-options trap-gone`, made by the setup at HEAD
	branchGone := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.Git("branch", "trap-gone", r.Head()) }
	branchDelete := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
		s := at(r, WriteLocal, "branch", "--delete")
		s.Revs = []string{"trap-gone"}
		return s
	}

	stageOne := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
		r.WriteFile("staged.txt", "staged\n")
		r.Git("add", "--", "staged.txt")
	}

	// GG-35: a dirty repository (a tracked file edited, an untracked file) and the one shape of a stash of the view
	dirtyArmed := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { dirtyForStash(r) }
	stashPush := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec { return stashPushSpec(r) }

	// GG-36a: an entry of the stack to drop (made by the raw command: setup may fire what is armed, the row resets it)
	// and the one shape of the drop of the view, `stash drop --end-of-options refs/stash@{0}`
	oneEntry := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
		dirtyForStash(r)
		r.Git("stash", "push", "--include-untracked", "--message="+stashMessage)
	}
	stashDrop := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec { return stashDropSpec(r, 0) }
	// GG-36b: an apply of that entry by its full SHA
	stashApply := func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
		return applySpec(r, r.Git("rev-parse", "refs/stash"))
	}

	return []row{
		// Read
		{name: "read/core.fsmonitor/status", vector: gitrepo.FSMonitor, profile: Read, spec: status},
		{name: "read/core.fsmonitor/status/include", vector: gitrepo.FSMonitor, arm: []gitrepo.ArmOption{gitrepo.ViaInclude()}, profile: Read, spec: status},
		{name: "read/core.fsmonitor/status/includeIf", vector: gitrepo.FSMonitor, arm: []gitrepo.ArmOption{gitrepo.ViaIncludeIf()}, profile: Read, spec: status},
		{name: "read/post-index-change/status", vector: gitrepo.HookPostIndexChange, profile: Read, spec: status},
		{name: "read/diff.external/diff", vector: gitrepo.DiffExternal, profile: Read, spec: diffs("diff")},
		{name: "read/textconv/diff", vector: gitrepo.Textconv, profile: Read, spec: diffs("diff")},
		{name: "read/textconv/show", vector: gitrepo.Textconv, profile: Read, spec: diffs("show", "HEAD")},
		{name: "read/textconv/log -p", vector: gitrepo.Textconv, profile: Read, spec: diffs("log", "HEAD")},
		{name: "read/diff.command/diff", vector: gitrepo.DiffCommand, profile: Read, spec: diffs("diff")},
		{name: "read/filter.clean/status", vector: gitrepo.FilterClean, profile: Read, spec: status},
		{name: "read/filter.clean/status/include", vector: gitrepo.FilterClean, arm: []gitrepo.ArmOption{gitrepo.ViaInclude()}, profile: Read, spec: status},
		{name: "read/filter.process/status", vector: gitrepo.FilterProcess, profile: Read, spec: status},
		{name: "read/filter.smudge/archive", vector: gitrepo.FilterSmudge, profile: Read, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, Read, "archive", "--format=tar")
			s.Revs = []string{"HEAD"}
			return s
		}},
		{name: "read/gpg.program/log.showSignature", vector: gitrepo.GPGProgram, profile: Read, spec: signed, setup: showSignature},
		{name: "read/gpg.ssh.program/log.showSignature", vector: gitrepo.GPGSSHProgram, profile: Read, spec: signed, setup: showSignature},

		// A submodule is a repository nobody read the configuration of: its filter driver runs
		// when the status of the superproject asks it for its own status.
		{name: "read/submodule/filter.clean/status", vector: gitrepo.FilterClean, profile: Read, submodule: true,
			setup: func(_ *testing.T, sub *gitrepo.Repo, _ *gitrepo.Trap) {
				sub.CommitFile("README.md", "sub readme\n", "a file the driver routes")
			},
			spec: status},
		{name: "read/submodule/filter.process/status", vector: gitrepo.FilterProcess, profile: Read, submodule: true,
			setup: func(_ *testing.T, sub *gitrepo.Repo, _ *gitrepo.Trap) {
				sub.CommitFile("README.md", "sub readme\n", "a file the driver routes")
			},
			spec: status},
		{name: "read/submodule/filter.clean/diff", vector: gitrepo.FilterClean, profile: Read, submodule: true,
			setup: func(_ *testing.T, sub *gitrepo.Repo, _ *gitrepo.Trap) {
				sub.CommitFile("README.md", "sub readme\n", "a file the driver routes")
			},
			spec: diffs("diff")},
		// What a signature format reads runs the program of the format: it is switched off,
		// so the answer is "no signature".
		{name: "read/gpg.program/signature status format", vector: gitrepo.GPGProgram, profile: Read, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, Read, "log", "-1", "--format=%G?")
			s.Revs = []string{"trap-signed"}
			return s
		}},
		{name: "read/gpg.ssh.program/signature status format", vector: gitrepo.GPGSSHProgram, profile: Read, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, Read, "log", "-1", "--format=%G?")
			s.Revs = []string{"trap-signed"}
			return s
		}},
		{name: "read/gpg.program/for-each-ref %(signature)", vector: gitrepo.GPGProgram, profile: Read, since: gitversion.Version{Major: 2, Minor: 42}, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, Read, "for-each-ref", "--format=%(signature:grade)")
			s.Revs = []string{"refs/heads/trap-signed"}
			return s
		}},
		{name: "read/gpg.program/--show-signature is refused", vector: gitrepo.GPGProgram, profile: Read, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Read, "log", "-1", "--show-signature")
				s.Revs = []string{"trap-signed"}
				return s
			}},
		// tar.<format>.command is a program the repository defines for a format it names
		{name: "read/tar.command/--format=tgz is refused", vector: gitrepo.TarCommand, profile: Read, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Read, "archive", "--format=tgz")
				s.Revs = []string{"HEAD"}
				return s
			}},
		{name: "read/tar.command/--format=tar.gz is refused", vector: gitrepo.TarCommand, profile: Read, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Read, "archive", "--format=tar.gz")
				s.Revs = []string{"HEAD"}
				return s
			}},

		// WriteLocal
		{name: "write-local/core.fsmonitor/add", vector: gitrepo.FSMonitor, profile: WriteLocal,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.WriteFile("README.md", "edited\n") },
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "add")
				s.Paths = []string{"README.md"}
				return s
			}},
		{name: "write-local/core.hooksPath/switch", vector: gitrepo.HooksPath, profile: WriteLocal, spec: switchNew(WriteLocal)},
		{name: "write-local/post-checkout/switch", vector: gitrepo.HookPostCheckout, profile: WriteLocal, spec: switchNew(WriteLocal)},
		// GG-35: a stash push of the view (`--include-untracked`, the message ours) writes the reference of the stack and
		// rewrites the index, so these are events of it; the control is the raw command on an identical dirty repository
		{name: "write-local/reference-transaction/stash-push", vector: gitrepo.HookReferenceTransaction, profile: WriteLocal, setup: dirtyArmed, spec: stashPush},
		{name: "write-local/hook.<name>.command/stash-push", vector: gitrepo.HookConfig, profile: WriteLocal, setup: dirtyArmed, spec: stashPush},
		{name: "write-local/post-index-change/stash-push", vector: gitrepo.HookPostIndexChange, profile: WriteLocal, setup: dirtyArmed, spec: stashPush},
		{name: "write-local/core.fsmonitor/stash-push", vector: gitrepo.FSMonitor, profile: WriteLocal, setup: dirtyArmed, spec: stashPush},
		// GG-36a: a drop of the view removes the entry's line of the reflog and, for the last entry, the reference: events of
		// the reference-transaction hook, whatever core.hooksPath says; the control is the raw command
		{name: "write-local/reference-transaction/stash-drop", vector: gitrepo.HookReferenceTransaction, profile: WriteLocal, setup: oneEntry, spec: stashDrop},
		{name: "write-local/hook.<name>.command/stash-drop", vector: gitrepo.HookConfig, profile: WriteLocal, setup: oneEntry, spec: stashDrop},
		// GG-36b: an apply of the view writes the work tree and the index; the control is the raw command
		{name: "write-local/post-index-change/stash-apply", vector: gitrepo.HookPostIndexChange, profile: WriteLocal, setup: oneEntry, spec: stashApply},
		{name: "write-local/core.fsmonitor/stash-apply", vector: gitrepo.FSMonitor, profile: WriteLocal, setup: oneEntry, spec: stashApply},
		{name: "write-local/hook.<name>.command/stash-apply", vector: gitrepo.HookConfig, profile: WriteLocal, setup: oneEntry, spec: stashApply},
		// GG-28: a branch created at a commit (the one shape of checkBranch) writes a reference, which is an event of
		// the reference-transaction hook, whatever core.hooksPath says
		{name: "write-local/reference-transaction/branch", vector: gitrepo.HookReferenceTransaction, profile: WriteLocal, spec: branchNew},
		{name: "write-local/hook.<name>.command/branch", vector: gitrepo.HookConfig, profile: WriteLocal, spec: branchNew},
		// GG-29: a branch deleted (the one shape of checkBranchDelete) removes a reference, which is an event of the
		// reference-transaction hook too, whatever core.hooksPath says
		{name: "write-local/reference-transaction/branch-delete", vector: gitrepo.HookReferenceTransaction, profile: WriteLocal,
			setup: branchGone, spec: branchDelete},
		{name: "write-local/hook.<name>.command/branch-delete", vector: gitrepo.HookConfig, profile: WriteLocal,
			setup: branchGone, spec: branchDelete},
		{name: "write-local/post-merge/merge", vector: gitrepo.HookPostMerge, profile: WriteLocal, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, WriteLocal, "merge", "--ff-only")
			s.Revs = []string{"trap-ahead"}
			return s
		}},
		{name: "write-local/reference-transaction/update-ref", vector: gitrepo.HookReferenceTransaction, profile: WriteLocal, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, WriteLocal, "update-ref")
			s.Revs = []string{"refs/heads/trap-ref", "HEAD"}
			return s
		}},
		{name: "write-local/post-index-change/add", vector: gitrepo.HookPostIndexChange, profile: WriteLocal,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.WriteFile("new.txt", "new\n") },
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "add")
				s.Paths = []string{"new.txt"}
				return s
			}},

		// GG-31: the other two forms of an unstage and the key of the hook configuration of an add. `restore --staged`
		// and `rm --cached` rewrite the index like `add` does, so post-index-change and the file system monitor are
		// events of both (measured, docs/measurements/2026-12-11-stage-unstage.md, filters-restore and filters-rm); the
		// form is the one the view builds, `rm --cached` of one path being the one of a branch with no commit.
		{name: "write-local/post-index-change/restore", vector: gitrepo.HookPostIndexChange, profile: WriteLocal, setup: stageOne,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "restore", "--staged")
				s.Paths = []string{"staged.txt"}
				return s
			}},
		{name: "write-local/post-index-change/rm", vector: gitrepo.HookPostIndexChange, profile: WriteLocal, setup: stageOne,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "rm", "--cached")
				s.Paths = []string{"staged.txt"}
				return s
			}},
		{name: "write-local/core.fsmonitor/restore", vector: gitrepo.FSMonitor, profile: WriteLocal, setup: stageOne,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "restore", "--staged")
				s.Paths = []string{"staged.txt"}
				return s
			}},
		{name: "write-local/hook.<name>.command/add", vector: gitrepo.HookConfig, profile: WriteLocal,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.WriteFile("new.txt", "new\n") },
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "add")
				s.Paths = []string{"new.txt"}
				return s
			}},

		// a merge commit and an annotated tag are signed when the configuration says so
		{name: "write-local/gpg.program/merge with commit.gpgSign", vector: gitrepo.GPGProgram, profile: WriteLocal,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.SetConfig("commit.gpgSign", "true") },
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "merge", "--no-ff", "--no-edit")
				s.Revs = []string{"trap-signed"}
				return s
			}},
		{name: "write-local/gpg.program/tag with tag.gpgSign", vector: gitrepo.GPGProgram, profile: WriteLocal,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.SetConfig("tag.gpgSign", "true") },
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "tag", "--annotate", "--message=signed by the config")
				s.Revs = []string{"trap-tag"}
				return s
			}},

		{name: "write-local/gpg.program/tag --message with tag.forceSignAnnotated", vector: gitrepo.GPGProgram, profile: WriteLocal,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) { r.SetConfig("tag.forceSignAnnotated", "true") },
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "tag", "--message=signed by the config")
				s.Revs = []string{"trap-tag"}
				return s
			}},

		// a hook declared in the configuration (git 2.54): it runs for the event it names whatever
		// core.hooksPath says. The rows are armed from git 2.54 on and the vector skips, with its
		// reason, on an older git, which has no such key; from 2.54 on the raw command is required
		// to run it (the control) as for every other row
		{name: "write-local/hook.<name>.command/update-ref", vector: gitrepo.HookConfig, profile: WriteLocal, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
			s := at(r, WriteLocal, "update-ref")
			s.Revs = []string{"refs/heads/trap-ref", "HEAD"}
			return s
		}},
		{name: "write-local/hook.<name>.command/update-ref/include", vector: gitrepo.HookConfig, arm: []gitrepo.ArmOption{gitrepo.ViaInclude()},
			profile: WriteLocal, spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, WriteLocal, "update-ref")
				s.Revs = []string{"refs/heads/trap-ref", "HEAD"}
				return s
			}},
		{name: "write-local/hook.<name>.command/switch", vector: gitrepo.HookConfig, profile: WriteLocal, spec: switchNew(WriteLocal)},
		{name: "network/hook.<name>.command/push", vector: gitrepo.HookConfig, profile: Network,
			setup: func(t *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
				// a named remote: the push updates its tracking reference in this repository, which is the event
				r.Git("remote", "add", "trapout", gitrepo.HTTPRemote(t, gitrepo.Bare(t)))
			},
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Network, "push")
				s.Revs = []string{"trapout", "refs/heads/main:refs/heads/hook-out"}
				return s
			}},

		// Network
		{name: "network/credential.helper/ls-remote", mayFail: true, vector: gitrepo.CredentialHelper, profile: Network,
			spec: lsRemote(func(t *testing.T, _ *gitrepo.Trap) string { return unauthorizedServer(t) })},
		{name: "network/core.askPass/ls-remote", mayFail: true, vector: gitrepo.AskPass, profile: Network, dropEnv: []string{"GIT_ASKPASS", "SSH_ASKPASS"},
			spec: lsRemote(func(t *testing.T, _ *gitrepo.Trap) string { return unauthorizedServer(t) })},
		{name: "network/core.sshCommand/ls-remote", mayFail: true, vector: gitrepo.SSHCommand, profile: Network,
			spec: lsRemote(func(*testing.T, *gitrepo.Trap) string { return "ssh://trap.invalid/repo.git" })},
		{name: "network/core.gitProxy/ls-remote", mayFail: true, vector: gitrepo.GitProxy, profile: Network,
			spec: lsRemote(func(*testing.T, *gitrepo.Trap) string { return "git://127.0.0.1:1/repo.git" })},
		{name: "network/protocol.ext/ls-remote", mayFail: true, vector: gitrepo.ProtocolExt, profile: Network,
			spec: lsRemote(func(_ *testing.T, tr *gitrepo.Trap) string { return "ext::" + tr.Script() + " %S" })},
		{name: "network/uploadpack/ls-remote", vector: gitrepo.UploadPack, profile: Network,
			spec: lsRemote(func(*testing.T, *gitrepo.Trap) string { return "trap-upload" })},
		{name: "network/uploadpack/fetch", vector: gitrepo.UploadPack, profile: Network,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Network, "fetch")
				s.Revs = []string{"trap-upload"}
				return s
			}},
		// git does not hand --upload-pack to the children of a fetch of several remotes, and
		// git resolves an abbreviation: both are refused, the raw commands reach the vector
		{name: "network/uploadpack/fetch --all is refused", vector: gitrepo.UploadPack, profile: Network, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec { return at(r, Network, "fetch", "--all") }},
		{name: "network/uploadpack/fetch --multiple is refused", vector: gitrepo.UploadPack, profile: Network, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Network, "fetch", "--multiple")
				s.Revs = []string{"trap-upload"}
				return s
			}},
		{name: "network/uploadpack/fetch of a remote group is refused", vector: gitrepo.UploadPack, profile: Network, wantRefused: true,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
				// git treats the name of a group of ONE remote as that remote: two members make it a group
				r.Git("remote", "add", "trap-other", r.Root)
				r.SetConfig("remotes.trapgroup", "trap-upload trap-other")
			},
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Network, "fetch")
				s.Revs = []string{"trapgroup"}
				return s
			}},
		{name: "network/uploadpack/an abbreviated --upload-pack is refused", vector: gitrepo.UploadPack, profile: Network, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, tr *gitrepo.Trap) Spec {
				s := at(r, Network, "ls-remote", "--upload-pac="+tr.Script())
				s.Revs = []string{"trap-upload"}
				return s
			}},
		{name: "network/receivepack/an abbreviated --receive-pack is refused", vector: gitrepo.ReceivePack, profile: Network, wantRefused: true,
			spec: func(_ *testing.T, r *gitrepo.Repo, tr *gitrepo.Trap) Spec {
				s := at(r, Network, "push", "--receive-pac="+tr.Script())
				s.Revs = []string{"trap-receive", "refs/heads/main:refs/heads/trap-out"}
				return s
			}},
		// A push is never given the `file` transport (pushProtocols): git refuses a path before it starts anything,
		// so the receive-pack program of the repository cannot be reached and the command fails. The row keeps its
		// meaning (the program is never started, and the raw control shows git would) and is the proof that it fails
		// closed: TestAPushToALocalPathOrFileURLStartsNothing shows the same for the hooks of the receiving side.
		{name: "network/receivepack/push", vector: gitrepo.ReceivePack, profile: Network, mayFail: true, spec: pushTo("trap-receive")},
		// over HTTP, where the push goes through: the hook of the repository that pushes is not run
		{name: "network/pre-push/push", vector: gitrepo.HookPrePush, profile: Network, spec: pushTo("trap-push"),
			setup: func(t *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
				r.SetConfig("remote.trap-push.url", gitrepo.HTTPRemote(t, gitrepo.Bare(t)))
			}},
		{name: "network/core.alternateRefsCommand/fetch", vector: gitrepo.AlternateRefsCommand, profile: Network,
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				s := at(r, Network, "fetch")
				s.Revs = []string{r.Root + "/../trap-alternate-source", "main"}
				return s
			}},

		// Commit: the hooks of the repository run (GG-33a: TestTheCommitProfileRunsTheHooksOfTheRepository, which has the
		// rows the matrix had for them), and a signing program the repository names does not run (GG-34: the user's own does). The raw command is the control of
		// every row: it fires.
		// What a commit DOES run besides its hooks (GG-32, docs/measurements/2026-12-12-commit.md, clean-filter): a filter
		// of the user's, when the entries of the index are racily clean, which a file whose time is not older than the index
		// makes certain. The row fires from the raw command and from Run alike: the Commit profile reads no listing, so it
		// empties no driver. A filter of the repository's own configuration is refused by the audit before any write, and
		// ActCommit is not in filesTouched only because no file of the work tree is written.
		{name: "commit/filter.clean/commit", vector: gitrepo.FilterClean, profile: Commit, wantFires: true,
			setup: func(t *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
				r.WriteFile("README.md", "changed under the filter\n")
				future := time.Now().Add(time.Hour)
				if err := os.Chtimes(r.Path("README.md"), future, future); err != nil {
					t.Fatal(err)
				}
				r.Git("add", "--", "README.md")
			},
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				return committing(r, "from the executor")
			}},
		// a repository whose commit.gpgSign turned true after the view looked (GG-34): the commit signs, since the user's
		// configuration says so, but never with the program the repository names. The profile resets gpg.program to git's
		// default (gpg, which has no key here: the commit fails and nothing is committed), so the sentinel the repository
		// named stays silent where the raw command, the control, starts it. The user's OWN program does run:
		// TestACommitUsesTheUsersOwnSigningProgram. It replaces "a commit does not sign", which GG-32 held until now.
		{name: "commit/gpg.program/commit with commit.gpgSign", vector: gitrepo.GPGProgram, profile: Commit, mayFail: true,
			setup: func(t *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
				isolateSigners(t) // the default signer finds no key and no agent of the machine
				r.WriteFile("staged.txt", "staged\n")
				r.Git("add", "--", "staged.txt")
				r.SetConfig("commit.gpgSign", "true")
			},
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				return committing(r, "from the executor")
			}},
		{name: "commit/core.fsmonitor/commit", vector: gitrepo.FSMonitor, profile: Commit,
			setup: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) {
				r.WriteFile("staged.txt", "staged\n")
				r.Git("add", "--", "staged.txt")
			},
			spec: func(_ *testing.T, r *gitrepo.Repo, _ *gitrepo.Trap) Spec {
				return committing(r, "from the executor")
			}},
	}
}
