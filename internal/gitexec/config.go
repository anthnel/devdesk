package gitexec

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/anthnel/devdesk/internal/gitversion"
)

// kv is one setting handed to git through the environment (GIT_CONFIG_COUNT and its
// KEY and VALUE variables), which git reads after every configuration file: it beats
// .git/config, an included file and the global file, and it reaches the processes git
// starts (hooks and submodules included), as a -c option does.
type kv struct{ key, value string }

// configEntry is one line of `git config --list --show-scope -z`.
type configEntry struct{ scope, key, value string }

// parseConfigList reads that output: a scope, a NUL, the key, a newline (when there is a
// value) and the value, a NUL, repeated.
func parseConfigList(out string) ([]configEntry, error) {
	if out == "" {
		return nil, nil
	}
	parts := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(parts)%2 != 0 {
		return nil, fmt.Errorf("gitexec: unreadable configuration listing (%d fields)", len(parts))
	}
	entries := make([]configEntry, 0, len(parts)/2)
	for i := 0; i < len(parts); i += 2 {
		key, value, _ := strings.Cut(parts[i+1], "\n")
		entries = append(entries, configEntry{scope: parts[i], key: key, value: value})
	}
	return entries, nil
}

// listsConfig says whether a command reads the configuration of the repository to know what to
// switch off: a Read command for the filter drivers (unless it is one of the forms that cannot
// start one, noFilterForms), a Network command for the credential helpers and the ssh command of
// the user's own files, and every WriteLocal command for the hooks the configuration declares, by
// name (git 2.54 turns off a hook by its name only, hook.<event>.enabled came with 2.55). It costs
// a write one more process. Commit reads it too, for the signing programs of the user's own files
// (signingPrograms, GG-34); it runs the hooks (GG-33a), so it has none to turn off.
func listsConfig(p Profile, sub string) bool {
	switch p {
	case Read:
		return !noFilterForms[sub]
	case Network, WriteLocal, Commit:
		return true
	}
	return false
}

// trusted reports whether a scope is the user's own configuration: the system and the
// global files. The repository's (local, worktree) and anything else are not.
func trusted(scope string) bool { return scope == "system" || scope == "global" }

// profileConfig is the settings of a profile, in the order git applies them, and the
// ssh command for the transport. entries is the listing of the repository's
// configuration (nil for a profile that does not read it).
func profileConfig(p Profile, hooksDir string, entries []configEntry) (cfg []kv, sshCmd string) {
	cfg = []kv{
		// the file system monitor is a program the repository names. The value is EMPTY and not
		// "false": before git 2.36 the key is the path of a hook, so "false" is a program git
		// starts (in the work tree, through the shell) and only happens to do nothing; from 2.36
		// the key is also a boolean. An empty value disables it on every version.
		{"core.fsmonitor", ""},
		// the program that lists the refs of an alternate object store: empty runs nothing
		{"core.alternateRefsCommand", ""},
		// a log that verifies signatures starts gpg.program
		{"log.showSignature", "false"},
		{"merge.verifySignatures", "false"},
		// no maintenance process detached after the command
		{"gc.auto", "0"},
		{"maintenance.auto", "false"},
		// a submodule is a repository with a configuration nobody read: git does not go in
		{"submodule.recurse", "false"},
		// git 2.39 and later: `git branch` creates and deletes branches in the submodules too when
		// this is on and --recurse-submodules is given (the option is no form of ours, but the
		// setting makes it the default of submodule.recurse). Ignored by an older git
		{"submodule.propagateBranches", "false"},
		// `git merge` starts the program git-merge-<name> for the strategy these two name, found in the
		// exec path or on the PATH: a repository that names one runs it. The strategies they are given
		// here are built in: "octopus" is a script of git's own exec path and the default of a merge
		// of more than two heads; "recursive" is a name every git since the minimum knows, and the one
		// a profile sends when it does not know the version. Run sends "ort" from git 2.34 on
		// (twoheadFor), which is what a merge of two heads uses there by default: a strategy of
		// "recursive" would give the older backend to every real merge up to 2.49 (the alias to ort
		// came with 2.50). A merge that is a fast-forward uses neither
		{"pull.twohead", "recursive"},
		{"pull.octopus", "octopus"},
		{"fetch.recurseSubmodules", "no"},
		{"push.recurseSubmodules", "no"},
		{"diff.submodule", "short"},
		{"status.submoduleSummary", "false"},
		// an empty value empties the list of credential helpers every file made so far
		{"credential.helper", ""},
	}
	// Only a commit signs (GG-34): the other profiles never sign (a merge commit or an annotated tag would start the
	// signer, with no one to unlock it), and run no program of a signature format at all, so a format that reads a
	// signature (%G?, %(signature)) says there is none instead of running it. A tag and a push never sign, in any profile.
	cfg = append(cfg, kv{"tag.gpgSign", "false"}, kv{"tag.forceSignAnnotated", "false"}, kv{"push.gpgSign", "false"})
	if p != Commit {
		// the hooks declared in the configuration (git 2.54: hook.<name>.command and .event) run
		// wherever git runs the event they name, whatever core.hooksPath says: core.hooksPath is the
		// directory of hooks, and these are another source. A hook is turned off by its name from git
		// 2.54 (hookOverrides, from the listing) and every hook of an event is turned off by the event
		// from git 2.55 ("hook.<event>.enabled"); an older git ignores the keys it does not know, as it
		// ignores the rest of that section
		cfg = append(cfg, hookEventSwitches()...)
		cfg = append(cfg, kv{"core.hooksPath", hooksDir})
	}
	if p != Commit {
		// a program of a signature format is a path nothing is at: git cannot start it, so it is
		// never written to. `false` was a program found on the PATH, which git did start for a
		// signature to verify, and which exited before it had read the payload: SIGPIPE ended the
		// read (the answer is "no signature" instead, grade N)
		none := noSignatureProgram(hooksDir)
		cfg = append(cfg,
			kv{"commit.gpgSign", "false"},
			kv{"gpg.program", none}, kv{"gpg.openpgp.program", none},
			kv{"gpg.x509.program", none}, kv{"gpg.ssh.program", none})
	} else {
		// a commit sets nothing that asks for a signature: commit.gpgSign is the configuration's, whatever file it
		// is in. The programs go back to git's own defaults, so that none the repository names survives (it would
		// run in the work tree's context with the key of the user), then the system and global files' values are put
		// back in the order of the listing, so the user's own program (op-ssh-sign, a gpg wrapper) is the one that runs
		cfg = append(cfg, signingDefaults()...)
		cfg = append(cfg, signingPrograms(entries)...)
	}
	if p == Network {
		// a stalled transfer is stopped by git itself, which cleans up after it
		cfg = append(cfg, kv{"http.lowSpeedLimit", "1000"}, kv{"http.lowSpeedTime", "60"})
		// an empty push.pushOption empties the list every file made so far: a push option of the
		// configuration is a string sent to the server (`merge_request.create` opens a merge request on
		// GitLab), and a push of DevDesk sends none
		cfg = append(cfg, kv{"push.pushOption", ""})
	}
	var trustedHelpers []kv
	for _, e := range entries {
		if p == Network && trusted(e.scope) && isHelperKey(e.key) {
			trustedHelpers = append(trustedHelpers, kv{e.key, e.value})
		}
		if p == Network && trusted(e.scope) && e.key == "core.sshcommand" {
			sshCmd = e.value
		}
	}
	// the user's own helpers, put back after the empty value that cleared them and the
	// repository's with them
	cfg = append(cfg, trustedHelpers...)
	if p == Read {
		// `git diff` refreshes the index on its own (diff.autoRefreshIndex, on by default): it
		// takes index.lock and rewrites the index, a split index's shared file included, whatever
		// GIT_OPTIONAL_LOCKS says, and a view that is open would make the user's next
		// `git add` fail with "index.lock exists". The status needs no such setting: its
		// refresh is the optional write that GIT_OPTIONAL_LOCKS=0 already stops.
		cfg = append(cfg, kv{"diff.autoRefreshIndex", "false"})
		// the untracked cache of the index (core.untrackedCache) remembers what a folder held when the user's own
		// `git status` last listed it: a folder it could not open then is remembered as empty, and a status that
		// trusts the cache neither opens it again nor prints the warning that says it could not (DEVDESK-1067), so the
		// files under it are left out silently. Off, the status lists the work tree itself. A read writes no index
		// (GIT_OPTIONAL_LOCKS=0), so the user's cache is neither dropped nor rewritten; git 2.8 and later know the key
		cfg = append(cfg, kv{"core.untrackedCache", "false"})
		// the readers of the view parse the log by its fields: a repository that sets the output
		// encoding to UTF-16 would make every record a different shape (the encoding header of a
		// commit is converted to this one)
		cfg = append(cfg, kv{"i18n.logOutputEncoding", "UTF-8"})
		// Copy and rename detection compares every added file with every candidate source, so its
		// cost grows with the square of the number of files, and the limit is a setting of the
		// repository: with it raised to its maximum a commit of a few thousand near-identical files
		// takes as long as the timeout of the profile. 400 files on each side is 160 000 pairs, a
		// fraction of a second; past it git skips the inexact detection (exact renames, found by
		// hash, are still found) and the files show as added and deleted. The status asks for renames
		// too and falls back the same way. The command line option -l is not used: it is not in the
		// closed list, and a setting of the command scope beats the repository's and the user's.
		cfg = append(cfg, kv{"diff.renameLimit", renameLimit})
		// the viewer reads a file's header by git's default prefixes, which the user's configuration can
		// change or drop (diff.noprefix beats the two prefix settings, so it is off too). An older git
		// ignores the keys it does not know
		cfg = append(cfg, kv{"diff.mnemonicPrefix", "false"}, kv{"diff.noprefix", "false"},
			kv{"diff.srcPrefix", "a/"}, kv{"diff.dstPrefix", "b/"})
		cfg = append(cfg, filterOverrides(entries)...)
	}
	if p == Commit {
		// git never makes an identity up from EMAIL, the host name or the gecos field: the executor drops the
		// GIT_AUTHOR_* and GIT_COMMITTER_* variables, so the identity is the configuration's or there is none
		// (GG-32). The encoding is the one the message is written in, whatever the repository says. And a commit
		// takes the diff in its editor only when asked to edit, which no commit of the executor does
		cfg = append(cfg, kv{"user.useConfigOnly", "true"}, kv{"i18n.commitEncoding", "UTF-8"}, kv{"commit.verbose", "false"})
	}
	if p != Commit {
		// and each hook the listing names, whatever event its configuration gives it: a second
		// line for an event the list above lacks
		cfg = append(cfg, hookOverrides(entries)...)
	}
	return cfg, sshCmd
}

// subcommandConfig is the settings one command needs on top of its profile's.
//
// `stash apply` merges, and merge-ort moves a new file of one side into the folder the other side renamed that folder to
// (merge.directoryRenames): a path the caller never saw, where git overwrites an ignored file. "false" keeps every file
// where its side put it.
func subcommandConfig(sub string) []kv {
	if sub == "stash apply" {
		return []kv{{"merge.directoryRenames", "false"}}
	}
	return nil
}

// signingProgramKeys are the settings that name a program git starts to sign: one per format, and the command that finds the
// default key of an SSH signature (git 2.34). Lower case, as the listing prints them.
var signingProgramKeys = [...]string{"gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program", "gpg.ssh.defaultkeycommand"}

// signingDefaults is every signing program at git's own default, which the Commit profile sets before the user's own
// values are put back: a value of the repository's files is thereby replaced, and git starts only a program of the
// user's system or global files, or its default.
func signingDefaults() []kv {
	return []kv{
		{"gpg.program", "gpg"}, {"gpg.openpgp.program", "gpg"}, {"gpg.x509.program", "gpgsm"},
		{"gpg.ssh.program", "ssh-keygen"}, {"gpg.ssh.defaultKeyCommand", ""},
	}
}

// signingPrograms is the signing programs of the system and global files, in the order of the listing (the later file
// wins, as it does for git), to be put back after signingDefaults. The repository's own (local, worktree) and the
// command scope are never put back.
func signingPrograms(entries []configEntry) []kv {
	var out []kv
	for _, e := range entries {
		if trusted(e.scope) && slices.Contains(signingProgramKeys[:], strings.ToLower(e.key)) {
			out = append(out, kv{e.key, e.value})
		}
	}
	return out
}

// noSignatureProgram is the program of a signature format for every profile but Commit (which signs with the user's own): an
// absolute path inside the empty hooks directory the executor made, where no file ever is (it is
// judged empty at each use). Slashes, since git may hand a program to the shell.
func noSignatureProgram(hooksDir string) string {
	return filepath.ToSlash(filepath.Join(hooksDir, "no-signature-program"))
}

// renameLimit is the most files on each side of the detection of renames and copies a Read command
// compares (diff.renameLimit): git's own default is 1000, which an exact-copy search over 990 modified
// and 990 added files took three seconds to exhaust.
const renameLimit = "400"

// windowsHelperPattern finds a program that is a Windows executable in a helper value: `.exe`
// ending a word or followed by a space or a quote ("/mnt/c/Program\ Files/Git/mingw64/bin/
// git-credential-manager.exe get"), in any case.
var windowsHelperPattern = regexp.MustCompile(`(?i)\.exe(?:[\s"']|$)`)

// namesWindowsHelper reports whether a Network command would start a credential helper of the
// user's own that is a Windows executable (git-credential-manager.exe called from WSL, git for
// Windows' manager): the one kind of helper that opens a window of its own where a terminal prompt
// was switched off, and which a message must say it may have. It reads the same trusted entries the
// helpers are put back from, the value as written and never a path of the machine, and answers a
// heuristic: a helper that is a wrapper script around such an executable is not seen.
func namesWindowsHelper(p Profile, entries []configEntry) bool {
	if p != Network {
		return false
	}
	for _, e := range entries {
		if trusted(e.scope) && isHelperKey(e.key) && windowsHelperPattern.MatchString(e.value) {
			return true
		}
	}
	return false
}

func isHelperKey(key string) bool {
	if key == "credential.helper" {
		return true
	}
	return strings.HasPrefix(key, "credential.") && strings.HasSuffix(key, ".helper")
}

// ortSince is the first release whose default strategy for two heads is ort, and the one the
// executor then names for it.
var ortSince = gitversion.Version{Major: 2, Minor: 34}

// twoheadFor is the built-in strategy pull.twohead is given for a git of this version: the one that
// git would use by default, so that a repository's own setting is replaced and nothing else changes.
func twoheadFor(have gitversion.Version) string {
	if have.AtLeast(ortSince) {
		return "ort"
	}
	return "recursive"
}

// withTwohead sets the strategy of two heads, which profileConfig leaves at the one every git knows.
func withTwohead(cfg []kv, have gitversion.Version) []kv {
	out := slices.Clone(cfg)
	for i := range out {
		if out[i].key == "pull.twohead" {
			out[i].value = twoheadFor(have)
		}
	}
	return out
}

// hookEvents are the events git runs hooks for (githooks(5)): the names `hook.<name>.event` may
// carry that git acts on. A name git does not know is an event nothing runs. A hook of an event a
// later git adds is covered by hookOverrides, which turns each hook off by its name wherever the
// configuration is listed (every profile but Commit), and by the audit, which refuses the section
// whole before a write.
var hookEvents = []string{
	"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit",
	"prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge",
	"pre-push", "pre-receive", "update", "proc-receive", "post-receive", "post-update",
	"reference-transaction", "push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate",
	"fsmonitor-watchman", "post-index-change", "p4-changelist", "p4-prepare-changelist",
	"p4-post-changelist", "p4-pre-submit",
}

// hookEventSwitches turns off, for every event, the hooks the configuration declares for it: the
// setting git 2.55 added, which needs no listing. On git 2.54 only the name does (hookOverrides).
func hookEventSwitches() []kv {
	out := make([]kv, len(hookEvents))
	for i, e := range hookEvents {
		out[i] = kv{"hook." + e + ".enabled", "false"}
	}
	return out
}

// hookOverrides turns off every hook the listing declares, by its name (git 2.54 and later), in any file (the user's own
// included: a hook of the user's configuration is as switched off as a hook of the user's hooks
// directory is). The name is the middle of a `hook.<name>.<variable>` key and may hold dots.
func hookOverrides(entries []configEntry) []kv {
	names := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(strings.ToLower(e.key), "hook.") {
			continue
		}
		rest := e.key[len("hook."):]
		if i := strings.LastIndex(rest, "."); i > 0 {
			names[rest[:i]] = true
		}
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	sort.Strings(list)
	out := make([]kv, len(list))
	for i, n := range list {
		out[i] = kv{"hook." + n + ".enabled", "false"}
	}
	return out
}

// filterOverrides empties every filter driver the configuration defines, wherever it
// is defined (a file the repository includes too, and the user's own, git-lfs
// included): a driver is a program git starts for a file a .gitattributes names, on
// status, diff and archive. The three program settings are emptied together because
// git prefers `process` to `clean` and `smudge`, and `required` goes to false because a
// required driver whose program is gone fails the command. A path with no driver
// defined is left as it is by git.
func filterOverrides(entries []configEntry) []kv {
	drivers := map[string]bool{}
	for _, e := range entries {
		if d, ok := filterDriver(e.key); ok {
			drivers[d] = true
		}
	}
	names := make([]string, 0, len(drivers))
	for d := range drivers {
		names = append(names, d)
	}
	sort.Strings(names)
	var out []kv
	for _, d := range names {
		out = append(out,
			kv{"filter." + d + ".clean", ""},
			kv{"filter." + d + ".smudge", ""},
			kv{"filter." + d + ".process", ""},
			kv{"filter." + d + ".required", "false"},
		)
	}
	return out
}

// filterDriver returns the driver of a key of the shape filter.<driver>.<variable>. A
// driver name may hold dots: the variable is what follows the last one.
func filterDriver(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, "filter.")
	if !ok {
		return "", false
	}
	i := strings.LastIndex(rest, ".")
	if i <= 0 {
		return "", false
	}
	return rest[:i], true
}

// checkNetwork refuses a fetch that does not name one remote. `git fetch --all`,
// `--multiple` and the name of a remote group (remotes.<group>) fetch each member in a
// child process that does not get the --upload-pack option the executor forces, so the
// program of a member remote would be the one .git/config names.
func checkNetwork(s Spec, entries []configEntry) error {
	if s.Profile == Network && s.Sub == "push" {
		return checkPush(s, entries)
	}
	if s.Profile != Network || s.Sub != "fetch" {
		return nil
	}
	if len(s.Revs) == 0 {
		return invalid("a fetch names its remote")
	}
	for _, e := range entries {
		if group, ok := strings.CutPrefix(e.key, "remotes."); ok && group == s.Revs[0] {
			return invalid("Revs[0] of a fetch is a remote group, not a remote")
		}
	}
	return nil
}
