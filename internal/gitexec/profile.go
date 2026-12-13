package gitexec

import (
	"strings"
	"time"
)

// DefaultMaxOut caps the standard output of a command that gave no MaxOut.
const DefaultMaxOut int64 = 16 << 20

// maxStderr is how much of the standard error is kept, half from its head and half from its tail; the rest is read and dropped.
const maxStderr = 64 << 10

// waitDelay is how long Run waits for the output pipes after the command was stopped, or
// after it exited, when a descendant still holds them: a grandchild that keeps them open
// cannot hold Run longer. It is a variable only so that a test of the process control does not
// really wait.
var waitDelay = 2 * time.Second

func (p Profile) valid() bool { return p >= Read && p <= Commit }

// diffSubs are the subcommands that draw a diff: they get --no-ext-diff and --no-textconv,
// so neither diff.external, a diff driver's command nor its textconv runs.
var diffSubs = set("diff", "show", "log", "stash list")

// forcedOpts are the options the executor puts in front of the caller's, for what no
// configuration override reaches: git keeps the FIRST value of remote.<name>.uploadpack,
// remote.<name>.receivepack and core.gitProxy it reads, so a value from the command line
// cannot replace the one in .git/config, but an option of the command does.
func forcedOpts(p Profile, sub string) []string {
	var out []string
	if diffSubs[sub] {
		out = append(out, "--no-ext-diff", "--no-textconv")
	}
	if diffSubs[sub] || sub == "status" || sub == "diff-tree" {
		// A submodule is a repository with a configuration and attributes nobody read:
		// a status or a diff of the work tree asks it for its own status, which runs its
		// filter drivers. The option of the command beats submodule.<name>.ignore of
		// .git/config, which a -c setting does not. The commit a submodule points at is
		// still compared; what is changed inside it is not read. `diff-tree` compares two trees and never looks
		// inside a submodule, but it is given the option too: the list of the paths of a switch is read from it, and
		// it must not depend on a `submodule.<name>.ignore` or `diff.ignoreSubmodules` that could drop the line of a
		// gitlink from the output.
		out = append(out, "--ignore-submodules=dirty")
	}
	if p == Commit && sub == "commit" {
		// beats commit.cleanup of the repository: a message that starts with the comment character is kept
		out = append(out, "--cleanup=whitespace")
	}
	if noRecurseSubs[sub] {
		out = append(out, "--no-recurse-submodules")
	}
	if p == Network {
		switch sub {
		case "fetch", "ls-remote":
			out = append(out, "--upload-pack=git-upload-pack")
		case "push":
			// --no-follow-tags beats push.followTags=true of any file (the option is read after the
			// configuration), so a push sends no tag whatever the repository or the user configured
			out = append(out, "--receive-pack=git-receive-pack", "--no-follow-tags")
		}
	}
	return out
}

// noRecurseSubs are the write forms that take --no-recurse-submodules: a switch and a restore
// go into the submodules of the work tree to update them, a fetch and a push to fetch or push
// their commits. Each gets the option from the executor, so no caller has to remember it and
// none can leave it out. The settings of every profile say the same (submodule.recurse and the
// fetch and push keys), and a setting is read from the configuration files a repository and a
// user write; the option is the one of the command, which no file can overrule. It goes only
// where git accepts it: a form that does not know the option fails on it (TestTheRecursionOptionIsForcedWhereGitAcceptsIt
// asks git which forms take it).
var noRecurseSubs = set("switch", "restore", "fetch", "push")

func optName(o string) string {
	name, _, _ := strings.Cut(o, "=")
	return name
}
