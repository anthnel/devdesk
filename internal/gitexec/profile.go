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

// allowedSubs is the closed list of subcommands each profile may run. A command is added
// by the story that needs it, with the profile it belongs to: that is the moment its
// execution vectors are looked at. Nothing here starts a program the user configured
// as a tool (difftool, mergetool, submodule foreach, bisect run, rebase --exec, credential,
// maintenance, help...).
var allowedSubs = map[Profile]map[string]bool{
	Read: set("rev-parse", "rev-list", "log", "show", "diff", "for-each-ref", "status",
		"stash list", "worktree list", "ls-files", "ls-tree", "cat-file", "merge-base",
		"symbolic-ref", "show-ref", "describe", "check-ref-format", "check-attr", "archive",
		"config", "remote"),
	WriteLocal: set("switch", "branch", "add", "restore", "rm", "merge", "update-ref", "tag",
		"stash push", "stash apply", "stash pop", "stash drop", "symbolic-ref"),
	Network: set("fetch", "push", "ls-remote"),
	Commit:  set("commit"),
}

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}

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

// refusedOpts are options a caller may never pass: they run a program, reach a remote
// from a command that is local, or write a file of the caller's choosing.
var refusedOpts = set("--upload-pack", "--receive-pack", "--exec", "--remote", "--output",
	"--ext-diff", "--textconv", "--open-files-in-pager", "--paginate")

func optName(o string) string {
	name, _, _ := strings.Cut(o, "=")
	return name
}
