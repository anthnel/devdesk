package gitexec

import (
	"fmt"
	"slices"
	"strings"
)

// hookSkipVariables is the one list of the inherited variables a commit does not pass on: each makes a hook framework (or
// a hook of the repository) exit at once, so a `SKIP=pre-commit` or a `HUSKY=0` of the machine would let the commit look
// checked when nothing ran (GG-33a). Names are in capitals; the match ignores the case of the variable, as dropped does.
var hookSkipVariables = [...]string{
	"HUSKY", "HUSKY_SKIP_HOOKS", // husky
	"SKIP", // the pre-commit framework
	"LEFTHOOK", "LEFTHOOK_EXCLUDE",
	"SKIP_SIMPLE_GIT_HOOKS",
	"OVERCOMMIT_DISABLE",
}

// skipsHooks says an inherited variable (its name in capitals) is one of hookSkipVariables and the command is a commit: the
// other profiles run no hook of the repository, so they keep what they inherit.
func skipsHooks(p Profile, upper string) bool {
	return p == Commit && slices.Contains(hookSkipVariables[:], upper)
}

// askpassRequire is the variable that makes ssh consult an askpass program even with a terminal or a display
// (SSH_ASKPASS_REQUIRE=force): a commit signed with an ssh key has no one to answer it, so Commit replaces it.
const askpassRequire = "SSH_ASKPASS_REQUIRE"

// sshVariable names the one GIT_* variable that is read before the others are dropped: the
// ssh command the user's own environment names is theirs, and the transport keeps it.
const sshVariable = "GIT_SSH_COMMAND"

// environment builds the environment of a git command from the process environment and
// nothing else: every GIT_* variable is dropped (GIT_DIR, GIT_WORK_TREE and GIT_INDEX_FILE
// would aim the command at another repository when DevDesk runs from a hook or an alias;
// GIT_CONFIG_*, GIT_EXEC_PATH, GIT_EXTERNAL_DIFF, GIT_TRACE... say what to run or what
// to write), then the variables below are set and the settings of the profile follow as
// GIT_CONFIG_COUNT, GIT_CONFIG_KEY_n and GIT_CONFIG_VALUE_n.
func environment(base []string, p Profile, cfg []kv, sshCmd string) []string {
	out := make([]string, 0, len(base)+16+3*len(cfg))
	inherited := ""
	for _, e := range base {
		name, value, _ := strings.Cut(e, "=")
		upper := strings.ToUpper(name)
		if upper == sshVariable {
			inherited = value
		}
		if dropped(upper) || skipsHooks(p, upper) || (p == Commit && upper == askpassRequire) {
			continue
		}
		out = append(out, e)
	}
	out = append(out,
		// git's messages are parsed by DevDesk: they are English, whatever the locale
		"LC_ALL=C",
		// no prompt, no browser, no askpass: nothing a child could take the terminal with.
		// An empty GIT_ASKPASS also beats core.askPass of the repository.
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		// no editor, whatever core.editor says
		"GIT_EDITOR=false",
		"GIT_SEQUENCE_EDITOR=false",
		// GIT_PAGER beats core.pager and pager.<command> of the repository
		"GIT_PAGER=cat",
		// ext:: and the other remote helpers are not transports of ours, whatever the
		// repository's protocol.<name>.allow says; and a read allows no protocol at all
		"GIT_ALLOW_PROTOCOL="+allowedProtocols(p),
		// an empty proxy command beats core.gitProxy, which git reads first-value-wins
		"GIT_PROXY_COMMAND=",
		"GIT_SSH_COMMAND="+sshCommand(p, sshCmd, inherited),
	)
	if p == Commit {
		// a signer that needs a passphrase fails at once instead of asking on a terminal or a program nobody sees: no
		// GPG_TTY (dropped), no askpass program, and ssh consults none whatever DISPLAY says. DISPLAY and WAYLAND_DISPLAY
		// stay, as do the agent socket and the home of the keys: a graphical pinentry is the user's own way to unlock one
		out = append(out, askpassRequire+"=never")
	}
	if p != Commit {
		// a pathspec is a file name, never magic or a glob. A commit has no path (checkCommit refuses one), and the
		// hooks it runs read pathspecs as they do from a terminal: the variable would make a lint hook that lists the
		// staged "*.go" files see none of them and succeed having checked nothing (GG-33a)
		out = append(out, "GIT_LITERAL_PATHSPECS=1")
	}
	if p == Read {
		// the refresh of the index is an optional write, and a status must not take the lock
		out = append(out, "GIT_OPTIONAL_LOCKS=0")
	}
	if p != Network {
		// a partial clone fetches the missing object from its remote while a local command
		// runs; this git (2.44 and later) does not
		out = append(out, "GIT_NO_LAZY_FETCH=1")
	}
	out = append(out, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(cfg)))
	for i, c := range cfg {
		out = append(out,
			fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, c.key),
			fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, c.value))
	}
	return out
}

// pushProtocols is GIT_ALLOW_PROTOCOL of a push: the network transports and not `file`. For a path or a
// `file://` address git starts `git-receive-pack` on THIS machine, in the repository the address names, and
// that repository runs its own hooks here (pre-receive, update, post-receive, reference-transaction...),
// which no setting of the pushing command reaches (measured). With `file` not allowed git refuses the
// transport before it starts anything, and GIT_ALLOW_PROTOCOL beats `protocol.*.allow` of the repository.
const pushProtocols = "git:http:https:ssh"

// withoutFileProtocol replaces the protocols a Network command allows with those of a push.
func withoutFileProtocol(env []string) []string {
	out := slices.Clone(env)
	for i, e := range out {
		if strings.HasPrefix(e, "GIT_ALLOW_PROTOCOL=") {
			out[i] = "GIT_ALLOW_PROTOCOL=" + pushProtocols
		}
	}
	return out
}

// withoutLiteralPathspecs drops GIT_LITERAL_PATHSPECS from the environment of a stash push (stash.go): with it set, git 2.47
// makes the entry of `stash push --include-untracked` and leaves the untracked files in the work tree. checkStashPush
// refuses every path and revision for that form, so no name of a caller is read as a pathspec.
func withoutLiteralPathspecs(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(e string) bool { return strings.HasPrefix(e, "GIT_LITERAL_PATHSPECS=") })
}

// allowedProtocols is GIT_ALLOW_PROTOCOL of a profile. Only Network talks to a remote. Every
// other profile allows no protocol at all, because a partial clone makes git fetch the object a
// local command lacks, which GIT_NO_LAZY_FETCH stops only from git 2.44: with no protocol allowed
// that fetch fails on every git, and the command fails with git's own error instead of
// downloading. No form of Read, WriteLocal or Commit needs a transport: the whole suite runs
// them under it, and TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit shows the fetch it stops.
// "none" is a name no transport has.
func allowedProtocols(p Profile) string {
	if p != Network {
		return "none"
	}
	return "file:git:http:https:ssh"
}

// sshCommand is the command git runs for an ssh remote. With BatchMode it never asks:
// a passphrase or an unknown host key is a failure, not a prompt. The Network profile
// takes the user's own command (the environment's, then the global or system
// configuration's) and adds BatchMode to it; the repository's core.sshCommand is
// never used, since GIT_SSH_COMMAND beats it.
func sshCommand(p Profile, fromConfig, fromEnvironment string) string {
	cmd := "ssh"
	if p == Network {
		switch {
		case fromEnvironment != "":
			cmd = fromEnvironment
		case fromConfig != "":
			cmd = fromConfig
		}
	}
	return cmd + " -o BatchMode=yes"
}

// dropped says whether an inherited variable (its name in capitals) must not reach git.
func dropped(upper string) bool {
	switch {
	case strings.HasPrefix(upper, "GIT_"):
		return true
	}
	switch upper {
	case "GCM_INTERACTIVE", "GPG_TTY", "SSH_ASKPASS", "LC_ALL":
		return true
	}
	return false
}
