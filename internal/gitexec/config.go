package gitexec

import (
	"fmt"
	"sort"
	"strings"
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
// the user's own files. WriteLocal and Commit read none: what they may do is gated by the audit of
// the configuration, which reads it itself.
func listsConfig(p Profile, sub string) bool {
	switch p {
	case Read:
		return !noFilterForms[sub]
	case Network:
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
		{"fetch.recurseSubmodules", "no"},
		{"push.recurseSubmodules", "no"},
		{"diff.submodule", "short"},
		{"status.submoduleSummary", "false"},
		// an empty value empties the list of credential helpers every file made so far
		{"credential.helper", ""},
	}
	// What signs is the user's to ask for, and a commit is the one place that does: the
	// others never sign (a merge commit or an annotated tag would start gpg.program of the
	// repository), and no program of a signature format runs at all, so a format that
	// reads a signature (%G?, %(signature)) says there is none instead of running it.
	cfg = append(cfg, kv{"tag.gpgSign", "false"}, kv{"tag.forceSignAnnotated", "false"}, kv{"push.gpgSign", "false"})
	if p != Commit {
		cfg = append(cfg,
			kv{"commit.gpgSign", "false"},
			kv{"gpg.program", "false"}, kv{"gpg.openpgp.program", "false"},
			kv{"gpg.x509.program", "false"}, kv{"gpg.ssh.program", "false"},
			kv{"core.hooksPath", hooksDir})
	}
	if p == Network {
		// a stalled transfer is stopped by git itself, which cleans up after it
		cfg = append(cfg, kv{"http.lowSpeedLimit", "1000"}, kv{"http.lowSpeedTime", "60"})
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
		cfg = append(cfg, filterOverrides(entries)...)
	}
	return cfg, sshCmd
}

// renameLimit is the most files on each side of the detection of renames and copies a Read command
// compares (diff.renameLimit): git's own default is 1000, which an exact-copy search over 990 modified
// and 990 added files took three seconds to exhaust.
const renameLimit = "400"

func isHelperKey(key string) bool {
	if key == "credential.helper" {
		return true
	}
	return strings.HasPrefix(key, "credential.") && strings.HasSuffix(key, ".helper")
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
