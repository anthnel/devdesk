package gitexec

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/anthnel/devdesk/internal/gitversion"
)

// subRule is what a profile allows of one subcommand: a closed list of options, how many
// revisions it takes, and the option that must be there for the command to be the read
// (or the write) it is meant to be.
//
// The list is closed because git resolves abbreviations (`--upload-pac` is
// `--upload-pack`), has short forms (`-o` writes an archive, `-S` signs) and adds
// options with each release: a deny list of names misses all three, an exact list of
// the options a story needs misses none.
type subRule struct {
	opts map[string]optSpec
	// minRevs and maxRevs bound len(Revs); maxRevs < 0 is unbounded.
	minRevs, maxRevs int
	// needOne lists option names of which at least one must be given.
	needOne []string
	// since is the release that added the subcommand, when it is newer than the minimum; the
	// zero value is "the minimum has it". No subcommand of the lists needs one today.
	since gitversion.Version
}

// optKind says how an option takes its value. It is what keeps a value from being the
// next element of the argument list: git reads `--grep <x>` as `--grep=<x>`, so a bare
// option that takes a value would swallow the `--end-of-options` the executor puts after
// the options, and the first revision would be read as an option.
type optKind int

const (
	optFlag     optKind = iota // takes nothing: only the bare name
	optValued                  // takes a value: only the glued form, --name=value
	optOptional                // takes a value only glued: the bare name or --name=value
)

type optSpec struct {
	kind   optKind
	values []string // for optValued: the allowed values, nil when any
	// since is the release that added the option, when it is newer than the minimum
	// (gitversion.Minimum); the zero value is "the minimum has it". A git older than that is
	// refused by Run (ErrUnsupportedByGit) before anything starts.
	since gitversion.Version
}

// valuedNames take a value, whatever the subcommand: `--name=value` and nothing else.
// optionalNames take one only when it is glued, and never read the next element. A name in
// neither is a flag. Spell a name here when in doubt: a flag that takes a value is the
// mistake that matters (TestNoOptionTakesTheNextElementAsItsValue proves each with git).
var valuedNames = set("--max-count", "--skip", "--since", "--until", "--min-parents", "--max-parents",
	"--format", "--date", "--author", "--grep", "--unified", "--sort", "--merged", "--no-merged",
	"--contains", "--no-contains", "--points-at", "--prefix", "--match", "--exclude", "--candidates",
	"--default", "--source", "--create", "--set-upstream-to", "--message", "--file", "--type", "--diff-merges")

var optionalNames = set("--abbrev", "--porcelain", "--short", "--decorate", "--find-renames", "--batch",
	"--batch-check", "--abbrev-ref", "--pretty", "--stat", "--track", "--branches", "--remotes", "--tags",
	"--no-walk", "--ignored", "--hash")

// emptyValue stands, in the spelling of an option, for the one value that is the empty string:
// `--name=<empty>` is accepted as `--name=` and as nothing else.
const emptyValue = "<empty>"

// o builds the option table of a rule. A bare "--name" is classified by valuedNames and
// optionalNames; "--name=" is a value of any kind, "--name=a|b" one of a list, "--name=<empty>"
// the empty value only. The numeric
// forms of a count are spelled "-<n>", "-n<n>" and "-U<n>". An option that a git newer than the
// minimum added ends in the release that did, "-z@2.36": the executor refuses it on an older
// git, and a git that does not know an option the lists do not date fails
// TestEveryFormAboveTheMinimumDeclaresItsVersion.
func o(items ...string) map[string]optSpec {
	m := make(map[string]optSpec, len(items))
	for _, it := range items {
		var since gitversion.Version
		if i := strings.LastIndex(it, "@"); i >= 0 {
			since = parseSince(it[i+1:])
			it = it[:i]
		}
		name, vals, hasEq := strings.Cut(it, "=")
		spec := optSpec{kind: optFlag}
		switch {
		case hasEq && vals == "":
			spec = optSpec{kind: optValued}
		case hasEq && vals == emptyValue:
			spec = optSpec{kind: optValued, values: []string{""}}
		case hasEq:
			spec = optSpec{kind: optValued, values: strings.Split(vals, "|")}
		case valuedNames[name]:
			spec = optSpec{kind: optValued}
		case optionalNames[name]:
			spec = optSpec{kind: optOptional}
		}
		spec.since = since
		m[name] = spec
	}
	return m
}

// parseSince reads the "X.Y" of a dated option. The table is code, so a date that cannot be
// read is a mistake in the code and stops the program at start-up.
func parseSince(s string) gitversion.Version {
	v, err := gitversion.Parse(s)
	if err != nil || strings.Count(s, ".") != 1 {
		panic(fmt.Sprintf("gitexec: %q is not a release written X.Y", s))
	}
	return v
}

func rule(opts map[string]optSpec) subRule { return subRule{opts: opts, maxRevs: -1} }

func (r subRule) revs(min, max int) subRule    { r.minRevs, r.maxRevs = min, max; return r }
func (r subRule) need(names ...string) subRule { r.needOne = names; return r }

// diffOpts are the options of a command that draws a diff. `--submodule` is not here: it
// asks git to run `git log` in the submodule, whose configuration nobody read.
var diffOpts = []string{"-p", "--patch", "--no-patch", "-s", "--stat", "--numstat", "--shortstat",
	"--name-only", "--name-status", "--raw", "-z", "--no-color", "--binary", "--full-index",
	"--no-renames", "-M", "--find-renames", "-U<n>", "--unified", "--abbrev", "--no-abbrev"}

func with(base []string, more ...string) map[string]optSpec {
	return o(append(append([]string(nil), base...), more...)...)
}

// rules is the closed list: a subcommand, with its options, is added by the story that
// needs it, which is when its execution vectors get looked at.
var rules = map[Profile]map[string]subRule{
	Read: {
		"rev-parse": rule(o("--verify", "--quiet", "-q", "--short", "--abbrev-ref", "--symbolic-full-name",
			"--git-dir", "--absolute-git-dir", "--git-common-dir", "--show-toplevel", "--is-bare-repository",
			"--is-inside-work-tree", "--is-shallow-repository")),
		"rev-list": rule(o("--count", "--max-count", "-n<n>", "-<n>", "--skip", "--topo-order", "--date-order",
			"--author-date-order", "--branches", "--remotes", "--tags", "--first-parent", "--parents",
			"--reverse", "--no-walk", "--left-right", "--ancestry-path", "--merges", "--no-merges",
			"--min-parents", "--max-parents", "--since", "--until", "--abbrev-commit", "--boundary", "--full-history",
			// the revision toggle (GG-27): a flag with no value, so the namespaces between two of them are
			// excluded and what follows them is counted; `--all` stays out because it names HEAD itself
			"--not")),
		"log": rule(with(diffOpts, "--format", "--pretty", "--max-count", "-n<n>", "-<n>", "--skip", "-z",
			"--topo-order", "--date-order", "--author-date-order", "--branches", "--remotes", "--tags",
			"--parents", "--decorate", "--no-decorate", "--first-parent", "--date", "--abbrev-commit",
			"--no-merges", "--merges", "--follow", "--reverse", "--left-right", "--since", "--until",
			"--author", "--grep", "--full-history", "--no-notes",
			// a revision that does not resolve is left out instead of ending the command: the
			// history of a repository whose HEAD names no commit yet is the history of its other
			// references, which spares the read of the commit list a `rev-parse` to ask first
			"--ignore-missing",
			// the files of one commit (gitread.ReadCommitFiles): `--root` shows a root commit whatever
			// log.showRoot says, `--diff-merges=first-parent` compares a merge with its first parent
			// whatever log.diffMerges says, and `--find-copies` (never the short `-C`, which is refused)
			// names a copy; the name-status form needs only the trees, never a file of the work tree
			"--root", "--find-copies", "--diff-merges=first-parent")),
		"show": rule(with(diffOpts, "--format", "--pretty", "--abbrev-commit", "--no-notes", "--first-parent", "-m")),
		"diff": rule(with(diffOpts, "--cached", "--staged", "--exit-code", "--quiet")),
		// Two trees and nothing else (GG-26b): `diff-tree` has no work tree mode, which is why it can be a form without the
		// listing of the configuration (noFilterForms) where `diff` cannot. The raw form with the modes, NUL-separated,
		// recursive, is what the list of the paths a switch writes is read from.
		"diff-tree": rule(o("-r", "-z", "--raw", "--no-renames")).revs(2, 2),
		"for-each-ref": rule(o("--format", "--sort", "--count=", "--merged", "--no-merged", "--contains",
			"--no-contains", "--points-at", "--ignore-case")),
		"status": rule(o("--porcelain", "-z", "--branch", "-b", "--short", "-s", "--untracked-files=no|normal|all",
			"--ignored", "--no-renames", "--renames", "--show-stash", "--ahead-behind", "--no-ahead-behind")),
		"stash list":    rule(with(diffOpts, "--format", "--pretty", "-n<n>", "--max-count", "-z", "--date")),
		"worktree list": rule(o("--porcelain", "-z@2.36")).revs(0, 0),
		"ls-files": rule(o("-z", "--cached", "-c", "--others", "--modified", "-m", "--deleted", "-d",
			"--exclude-standard", "--stage", "-s", "--full-name", "--ignored", "--error-unmatch", "--eol",
			"--directory", "--no-empty-directory", "--deduplicate")),
		"ls-tree": rule(o("-z", "-r", "-t", "-d", "--name-only", "--long", "-l", "--full-name", "--full-tree",
			"--abbrev")),
		"cat-file": rule(o("-t", "-s", "-p", "-e", "--batch", "--batch-check", "--batch-all-objects",
			"--follow-symlinks", "--allow-unknown-type", "--buffer")),
		"merge-base":   rule(o("--is-ancestor", "--all", "--octopus", "--fork-point", "--independent")),
		"symbolic-ref": rule(o("--short", "--quiet", "-q")).revs(1, 1),
		"show-ref": rule(o("--heads", "--tags", "--head", "--verify", "--quiet", "-q", "--dereference", "-d",
			"--hash", "--abbrev")),
		"describe": rule(o("--tags", "--always", "--abbrev", "--long", "--exact-match", "--match",
			"--exclude", "--first-parent", "--candidates")),
		// `--source` reads the attributes of a commit instead of the work tree and the index (git 2.40): what a
		// switch asks to know which filter driver the files it writes would go through (GG-26b)
		"check-attr": rule(o("-a", "--all", "-z", "--cached", "--stdin", "--source=@2.40")),
		// the built-in formats only: any other is a `tar.<format>.command` the repository may define
		"archive": rule(o("--format=tar|zip", "--prefix")),
		// only the reading forms: one of the flags below, so `git config key value` (a write) is out
		"config": rule(o("--get", "--get-all", "--get-regexp", "--list", "-l", "--name-only", "--show-scope",
			"--show-origin", "-z", "--includes", "--no-includes", "--local", "--global", "--system", "--worktree",
			"--default", "--type=bool|int|path")).need("--get", "--get-all", "--get-regexp", "--list", "-l"),
		// A name checked by git (GG-28): the one form `check-ref-format --branch <name>`, exactly three words (see
		// bareRevs). No `--normalize`, `--allow-onelevel` or `--refspec-pattern`: the answer is a yes or a no.
		"check-ref-format": rule(o("--branch")).revs(1, 1).need("--branch"),
		"remote":           rule(o("-v", "--verbose")).revs(0, 0),
		"remote get-url":   rule(o("--all", "--push")).revs(1, 1),
		// The display of one reflog (GG-35): the SHA and the subject of the newest entry of the stash reference. `expire`, `delete`
		// and `exists` are no Sub, and a revision named like one is a revision, after `--end-of-options`.
		"reflog": rule(o("--format", "-n<n>", "-<n>", "--max-count")).revs(0, 1),
	},
	WriteLocal: {
		// A switch of the view is `--no-guess --no-overwrite-ignore <branch>` and nothing else (GG-26a, checkSwitch):
		// No branch is created by a switch of the view (`--create`, `-c`, `-C` and `--force-create` are not here, and
		// checkSwitch refuses `--track`, `-t` and `--no-track`, which are listed only so that it can name them: D239). No detached checkout is listed (a checkout of a commit is no story of the view), and
		// none of the options that move work with the switch (`--force`, `--discard-changes`, `--merge`,
		// `--autostash`, `--conflict`, `--orphan`) is, or ever will be, here.
		"switch": rule(o("--no-guess", "--no-overwrite-ignore", "--track", "-t",
			"--no-track", "--quiet", "-q")),
		// A branch made by the view is `--no-track <name> <full hash>` and nothing else (GG-28, checkBranch); no
		// `--force`, `--move`, `--copy`, `--edit-description` or `--recurse-submodules` is, or ever will be, here.
		"branch": rule(o("--list", "--delete", "--all", "-a", "--remotes", "-r", "--show-current", "--format",
			"--contains", "--merged", "--no-merged", "--track", "--no-track", "--set-upstream-to",
			"--unset-upstream", "--quiet", "-q")),
		// The three forms of staging and unstaging (GG-31, stage.go): `add -- <path>...` takes no option at all,
		// `restore --staged -- <path>...` takes that one, and `rm --cached -- <path>` that one. Nothing that forces an
		// ignored file in (`--force`), widens the command (`--all`, `--update`), reaches the work tree (`--worktree`),
		// reads another commit (`--source`) or removes a folder (`-r`) is here, or ever will be.
		"add":     rule(o()),
		"restore": rule(o("--staged")),
		"rm":      rule(o("--cached")),
		"merge": rule(o("--ff-only", "--ff", "--no-ff", "--no-commit", "--squash", "--quiet", "-q", "--no-edit",
			"--no-verify-signatures")),
		"update-ref": rule(o("--no-deref", "-d", "--create-reflog", "--stdin", "-z")),
		"tag": rule(o("--list", "-l", "--delete", "-d", "--annotate", "-a", "--message", "--no-sign", "--points-at",
			"--contains", "--sort", "--format", "-n<n>", "--merged", "--no-merged")),
		// A stash push of the view is `[--include-untracked] [--message=<msg>]` and nothing else (GG-35, checkStashPush): no path
		// (it runs without GIT_LITERAL_PATHSPECS), no `--keep-index`, `--patch`, `--all`, `--staged` or `--pathspec-from-file`.
		"stash push": rule(o("--include-untracked", "-u", "--message", "--quiet", "-q")).revs(0, 0),
		// A stash apply of the view is `-q --end-of-options <full SHA>` and nothing else (GG-36b, checkStashApply). `stash pop`
		// is no form: it drops the entry with no chance to check which one.
		"stash apply": rule(o("--quiet", "-q")).revs(1, 1),
		// A stash drop of the view is `--end-of-options refs/stash@{<n>}` and nothing else (GG-36a, checkStashDrop): no option,
		// because `-q` would remove the `Dropped refs/stash@{n} (<sha>)` line the view reads back. `stash clear` is no form.
		"stash drop":   rule(o()).revs(1, 1),
		"symbolic-ref": rule(o("--short", "--quiet", "-q")).revs(1, 2),
	},
	Network: {
		// no `--prune`, `--prune-tags`, `--tags` or `--no-tags`: a fetch of DevDesk deletes no reference
		// and forces no tag (GG-22), and passes the two `--no-prune` forms so that the user's `fetch.prune`
		// cannot do it either. `--refmap=` with its value empty (and only that) switches off the refspecs
		// the repository's configuration adds to a fetch that names its own: without it git still applies
		// `remote.<name>.fetch`, a forced refspec of which can overwrite a local branch or a tag.
		"fetch": rule(o("--no-prune", "--no-prune-tags", "--refmap=<empty>", "--quiet", "-q", "--dry-run", "--depth=")).revs(1, -1),
		// A push names its remote and ONE refspec, nothing else (GG-24a): `--porcelain` is the only way
		// its result is read (a `--quiet` push prints nothing but "Done"), `--no-follow-tags` is forced by
		// the executor (forcedOpts) and `--quiet` is left out so the line of the result is always there. No
		// force of any kind, no `--mirror`, `--all`, `--tags`, `--delete`, `--prune` or `--push-option` is
		// in the list, and what the two revisions may be is judged by checkPush.
		"push":      rule(o("--porcelain", "--dry-run", "-n", "--atomic")).revs(2, 2),
		"ls-remote": rule(o("--heads", "--tags", "--refs", "--quiet", "-q", "--symref", "--sort")),
	},
	Commit: {
		// One shape (GG-32, commit.go): the message is the Spec's and the executor's `--file`, the cleanup is forced;
		// nothing that skips a hook, amends, signs, adds files or allows an empty commit is, or ever will be, here.
		"commit": rule(o("--quiet", "-q")).revs(0, 0),
	},
}

// Allows reports whether a profile lists the subcommand, spelled as Spec.Sub spells it: the
// one way a caller outside the package can ask the closed list, which it does not get to read.
func Allows(p Profile, sub string) bool { return allowedSubs[p][sub] }

// noFilterForms are the forms of the Read profile that cannot start a filter driver, so Run does
// not read the configuration of the repository for them: the listing is used by the Read profile
// for one thing only, to empty the clean, smudge and process programs of every filter driver the
// configuration declares (filterOverrides), and a driver runs only when git converts the content
// of a file of the work tree (a status, a diff of the work tree, an archive, a checkout) or reads
// it through the attributes. These forms read references, the configuration, the objects of a
// commit or its tree, or the list of the work trees: none of them reads the work tree. The key is
// the subcommand as Sub spells it ("stash list", not "stash"); the Read profile only.
//
// The default is to list: a form that is not here, and every form added to the Read rules later,
// keeps the listing, so a new form has to be proved before it is added here. `show` is left out on
// purpose, as a precaution: it can be given a blob or a path, and one extra process is little to
// pay for not having to prove it. TestTheFormsWithoutAListingCannotStartAFilter shows that each
// form here cannot start a filter, wherever a driver is declared.
var noFilterForms = set("rev-parse", "symbolic-ref", "for-each-ref", "show-ref", "rev-list", "log",
	"stash list", "worktree list", "ls-tree", "diff-tree", "merge-base", "config", "remote", "remote get-url",
	"check-ref-format", "reflog")

// allowedSubs is the list of subcommands of each profile.
var allowedSubs = func() map[Profile]map[string]bool {
	m := map[Profile]map[string]bool{}
	for p, subs := range rules {
		m[p] = map[string]bool{}
		for s := range subs {
			m[p][s] = true
		}
	}
	return m
}()

// refusedOpts are options no profile ever takes, named so the refusal says why and so a
// shorter spelling of one is refused too (git resolves `--exe` to `--exec`): they run a
// program, reach a remote from a local command, sign, or write a file.
var refusedOpts = []string{"--upload-pack", "--receive-pack", "--exec", "--remote", "--output",
	"--ext-diff", "--textconv", "--open-files-in-pager", "--paginate", "--show-signature",
	"--gpg-sign", "--sign", "--submodule", "--recurse-submodules", "--force", "--force-create",
	"--multiple", "-o", "-O", "-S", "-f", "-D", "-C",
	// named for a push (GG-24a), so that the refusal says why and a shorter spelling of one is refused too:
	// no option of any command takes a name that is one of these or a prefix of one
	"--force-with-lease", "--force-if-includes", "--mirror", "--signed", "--repo", "--thin",
	// named for a switch (GG-26a), for the same reason: the options that discard, carry or merge the changes of
	// the work tree, make a branch with no history, ignore where a branch is checked out, let git guess a
	// branch or overwrite an ignored file. A switch of the view takes none, and `--detach` and `-d` are not in
	// its list either, so a shorter spelling of one of these never reaches git
	"--discard-changes", "--orphan", "--ignore-other-worktrees", "--overwrite-ignore", "--guess", "--merge", "--conflict",
	"--autostash",
	// named for a commit (GG-32): what skips a hook, rewrites a commit, takes a message from elsewhere, adds a trailer
	// or a signature line, reads paths from a file or changes the author. A commit of the view takes none, and a
	// shorter spelling of one never reaches git (`--am` is `--amend`, `--no-ver` is `--no-verify`). `--all` and
	// `--allow-empty` are not here: `--all` of `check-attr` and `branch` is a prefix of the second
	// (TestNoRefusedOptionIsAPrefixOfAnAllowedOption), and the closed rule of `commit` keeps both out.
	"--no-verify", "--amend", "--fixup", "--reuse-message", "--reedit-message", "--trailer", "--signoff",
	"--pathspec-from-file", "--reset-author", "--template"}

var numericOpt = []struct {
	re    *regexp.Regexp
	token string
}{
	{regexp.MustCompile(`^-[0-9]+$`), "-<n>"},
	{regexp.MustCompile(`^-n[0-9]+$`), "-n<n>"},
	// -U takes at most seven digits: git keeps the number in an int and a value past 2^31 wraps to a
	// negative one, which prints a diff of no content instead of failing. A longer one is not the
	// option, so it is refused as an unknown one.
	{regexp.MustCompile(`^-U[0-9]{1,7}$`), "-U<n>"},
}

// countValue is what `--unified=` may carry, the same bound as -U<n> (see numericOpt): at most seven
// digits, no sign, no empty value.
var countValue = regexp.MustCompile(`^[0-9]{1,7}$`)

// refusedOpt reports whether an option is one of refusedOpts or a prefix of a long one.
func refusedOpt(name string) bool {
	for _, r := range refusedOpts {
		if name == r {
			return true
		}
		if strings.HasPrefix(name, "--") && len(name) > 2 && strings.HasPrefix(r, name) {
			return true
		}
	}
	return false
}

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}
