package gitexec

import (
	"strings"
	"time"
)

// DefaultMaxOut caps the standard output of a command that gave no MaxOut.
const DefaultMaxOut int64 = 16 << 20

// maxStderr is how much of the standard error is kept; the rest is read and dropped.
const maxStderr = 64 << 10

// waitDelay is how long Run waits for the output pipes after the command was stopped: a
// grandchild that keeps them open cannot hold Run.
const waitDelay = 2 * time.Second

// DefaultTimeout is what Run gives a command whose Spec set none: a short read, a longer
// write, a network call that may be slow, and for a commit no automatic stop at all (its
// hooks are the user's own and can legitimately run long: the caller cancels the
// context). These are assumed values, to be confirmed with the process control.
func DefaultTimeout(p Profile) time.Duration {
	switch p {
	case Read:
		return 30 * time.Second
	case WriteLocal:
		return time.Minute
	case Network:
		return 5 * time.Minute
	}
	return 0
}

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
	if diffSubs[sub] || sub == "status" {
		// A submodule is a repository with a configuration and attributes nobody read:
		// a status or a diff of the work tree asks it for its own status, which runs its
		// filter drivers. The option of the command beats submodule.<name>.ignore of
		// .git/config, which a -c setting does not. The commit a submodule points at is
		// still compared; what is changed inside it is not read.
		out = append(out, "--ignore-submodules=dirty")
	}
	if p == Network {
		switch sub {
		case "fetch", "ls-remote":
			out = append(out, "--upload-pack=git-upload-pack")
		case "push":
			out = append(out, "--receive-pack=git-receive-pack")
		}
	}
	return out
}

func optName(o string) string {
	name, _, _ := strings.Cut(o, "=")
	return name
}
