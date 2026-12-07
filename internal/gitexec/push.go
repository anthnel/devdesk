package gitexec

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a push may be (GG-24a). The closed list of options (rules.go) keeps every flag that forces,
// deletes, mirrors or sends tags out of the command, and the executor adds `--no-follow-tags` itself.
// What the list cannot judge are the two revisions of a push, the remote and the refspec, and the
// repository's configuration that could turn a push into another one; checkPush is that judgement. It
// is a safety net that holds for every caller, whatever the view asked: the view builds exactly one
// shape and a Spec of any other shape is refused before anything starts.
//
//   - the remote is the NAME of a configured remote, never a URL, a path or a group: a URL of a
//     repository's own text would be a remote nobody configured, and `remote.<name>.receivepack` is
//     only forced away (`--receive-pack`) for a named remote;
//   - the refspec is `refs/heads/<a>:refs/heads/<b>`, exactly one colon, no leading `+` (a forced
//     update), no `*` (a pattern pushes many branches), a non-empty source (an empty one deletes the
//     destination), and both sides inside refs/heads/ (no tag, no HEAD, no arbitrary reference);
//   - `remote.<name>.mirror` is refused: git itself dies on a refspec next to it, and the check is
//     there so that a later git that did not would not push everything.

// ValidBranchRef reports whether ref is a full branch reference that may be pushed: the namespace
// `refs/heads/` and a name after it that follows the rules of `git check-ref-format` (no `..`, no
// `@{`, no character git refuses in a reference, no component that starts with a dot or ends in
// `.lock`, no empty component, no trailing dot), no control, bidirectional or zero-width
// character, and at most 255 bytes. A name that starts with a dash is legal: `refs/heads/-x` is a
// branch, and it stays literal because the refspec always starts with `refs/heads/` and goes after
// the executor's `--end-of-options`. It is the rule of git.ValidRemoteName for a branch, but for
// the leading dash, and a test of that package holds the two equal.
func ValidBranchRef(ref string) bool {
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok {
		return false
	}
	return validRefName(name)
}

// maxRefNameBytes bounds a name the executor lets through.
const maxRefNameBytes = 255

func validRefName(name string) bool {
	if name == "" || len(name) > maxRefNameBytes || !utf8.ValidString(name) {
		return false
	}
	if name[0] == '/' || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") || name == "@" {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "//") {
		return false
	}
	for _, r := range name {
		if !unicode.IsGraphic(r) || unicode.IsSpace(r) || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	for _, component := range strings.Split(name, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

// checkPush refuses a push that is not one remote and one explicit branch refspec.
func checkPush(s Spec, entries []configEntry) error {
	if len(s.Revs) != 2 {
		return invalid("a push names its remote and one refspec")
	}
	remote, refspec := s.Revs[0], s.Revs[1]
	if strings.HasPrefix(remote, "-") || !configuredRemote(entries, remote) {
		return invalid("Revs[0] of a push is not the name of a configured remote")
	}
	src, dst, ok := strings.Cut(refspec, ":")
	if !ok || strings.Contains(dst, ":") {
		return invalid("Revs[1] of a push is not one source:destination refspec")
	}
	if !ValidBranchRef(src) || !ValidBranchRef(dst) {
		return invalid("Revs[1] of a push is not refs/heads/<a>:refs/heads/<b>: no force, no deletion, no pattern, no tag")
	}
	if remoteMirrors(entries, remote) {
		return invalid("the remote of a push is a mirror")
	}
	if emptyAddress(entries, remote) {
		// since git 2.46 an empty `url` or `pushurl` empties the list read so far: `url=A`, `url=B`, `pushurl=`
		// would count as one address while git pushes to A and B
		return invalid("the remote of a push has an empty address")
	}
	if n := pushAddresses(entries, remote); n != 1 {
		// git pushes to EVERY url of a remote (every `pushurl`, or every `url` when it has no `pushurl`), and
		// a caller that judged the first one has judged nothing of the others
		return invalid("the remote of a push has %d addresses, a push goes to exactly one", n)
	}
	return nil
}

// emptyAddress says the remote has a `url` or a `pushurl` with no value, in any file.
func emptyAddress(entries []configEntry, name string) bool {
	for _, e := range entries {
		if (e.key == "remote."+name+".url" || e.key == "remote."+name+".pushurl") && strings.TrimSpace(e.value) == "" {
			return true
		}
	}
	return false
}

// pushAddresses is how many addresses a push of the remote goes to: its `pushurl` values when it has any,
// else its `url` values, counted in every file. A remote with none is no remote (configuredRemote).
func pushAddresses(entries []configEntry, name string) int {
	var urls, pushurls int
	for _, e := range entries {
		switch e.key {
		case "remote." + name + ".url":
			urls++
		case "remote." + name + ".pushurl":
			pushurls++
		}
	}
	if pushurls > 0 {
		return pushurls
	}
	return urls
}

// configuredRemote says the listing has an entry for the remote: a `url` or a `pushurl`.
func configuredRemote(entries []configEntry, name string) bool {
	for _, e := range entries {
		if e.key == "remote."+name+".url" || e.key == "remote."+name+".pushurl" {
			return true
		}
	}
	return false
}

// remoteMirrors says `remote.<name>.mirror` is on in any file, in the forms git reads as true.
func remoteMirrors(entries []configEntry, name string) bool {
	for _, e := range entries {
		if e.key == "remote."+name+".mirror" && gitTrue(e.value) {
			return true
		}
	}
	return false
}

// gitTrue reads a value the way git reads a boolean: yes, on, true and any non-zero integer, in any
// case. An empty value is read as true: a key with no value (`mirror` alone in a file) is true for git, the listing
// does not tell it from an empty one, and refusing is the safe side.
func gitTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "true", "yes", "on":
		return true
	case "false", "no", "off":
		return false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 0, 64)
	return err == nil && n != 0
}
