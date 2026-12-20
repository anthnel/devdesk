package gitaudit

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// Class says what a setting of the repository's own configuration is to DevDesk.
type Class uint8

const (
	// Safe is a setting git reads that starts nothing and reaches nothing new.
	Safe Class = iota + 1
	// Neutralized is a setting the executor overrides, or one that names no program as
	// written: it is there and it changes nothing.
	Neutralized
	// Refused is a setting that names a program, moves what git works on or reaches, or
	// redirects it: a write on a repository that has one is refused.
	Refused
	// Unknown is a setting the table does not list. A later git can add a key that starts
	// a program, so an unlisted key is not assumed harmless; whether it refuses a write is
	// the Policy's.
	Unknown
)

func (c Class) String() string {
	switch c {
	case Safe:
		return "safe"
	case Neutralized:
		return "neutralized"
	case Refused:
		return "refused"
	case Unknown:
		return "unknown"
	}
	return "invalid"
}

// Reason is why a setting is not safe: a fixed phrase that completes "which ...". It
// holds no value, no path and no name taken from the repository.
type Reason string

// The reasons.
const (
	ReasonProgram        Reason = "names a program git would run"
	ReasonHelper         Reason = "names a transport helper"
	ReasonWorkTree       Reason = "moves the work tree"
	ReasonNetwork        Reason = "changes how git reaches the network"
	ReasonProtocol       Reason = "allows a protocol the executor forbids"
	ReasonHooksOut       Reason = "points the hooks outside the repository"
	ReasonHooksUnread    Reason = "points the hooks at a folder that cannot be judged"
	ReasonUnknown        Reason = "is not a setting DevDesk knows"
	ReasonMalformed      Reason = "is not a valid setting name"
	ReasonUnreadable     Reason = "could not be read"
	ReasonPathProtection Reason = "turns off the protection of .git paths"

	ReasonOverridden Reason = "is overridden by the executor"
	ReasonNoProgram  Reason = "names no program"
	ReasonNeverRun   Reason = "is read only by a command the executor never starts"
)

// A judgement is the verdict on one entry.
type judgement struct {
	class  Class
	reason Reason
	// hooksInRepo is set for a core.hooksPath that stays inside the repository.
	hooksInRepo bool
}

// entry is one setting as the listing gave it: the value and whether the key had one
// (`[core] fsmonitor` has none, which git reads as true).
type entry struct {
	key      string
	value    string
	hasValue bool
}

// parsedKey is a key split the way git splits it: the section is what precedes the first
// dot, the variable what follows the last, the subsection (which keeps its case and may
// hold dots) what is between.
type parsedKey struct {
	section, sub, variable string
	hasSub                 bool
}

// parseKey splits a key and checks the two parts git restricts: a section and a variable
// are letters, digits and dashes, and a variable starts with a letter. A key git printed
// always passes; one that does not is refused rather than guessed at.
func parseKey(key string) (parsedKey, bool) {
	first := strings.IndexByte(key, '.')
	last := strings.LastIndexByte(key, '.')
	if first <= 0 || last == len(key)-1 {
		return parsedKey{}, false
	}
	k := parsedKey{section: strings.ToLower(key[:first]), variable: strings.ToLower(key[last+1:])}
	if last > first {
		k.hasSub, k.sub = true, key[first+1:last]
	}
	if !nameChars(k.section) || !nameChars(k.variable) || !isLetter(k.variable[0]) {
		return parsedKey{}, false
	}
	return k, true
}

func nameChars(s string) bool {
	if s == "" || len(s) > maxNameLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isLetter(c) && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// maxNameLen bounds a section and a variable name: nothing git defines is near it, and it
// keeps a hostile name from reaching a log whole.
const maxNameLen = 64

// shape is the key the table is spelled in and the only form of a key that leaves the
// package: the section and the variable in lower case (git compares them without regard
// to case) and `<name>` where the subsection was. The subsection is the repository's own
// text (a path, a URL that may carry a password, a driver name): it is never kept.
func (k parsedKey) shape() string {
	if k.hasSub {
		return k.section + ".<name>." + k.variable
	}
	return k.section + "." + k.variable
}

// shown is the shape as it leaves the package: the table's, except that the subsection of a gpg key is kept when it is one of the
// three signature formats git knows (`gpg.ssh.program`), because those names are git's and not the repository's text and the
// sentence of a refused commit names the key (GG-34). The names are case-sensitive in git, so only the lower-case ones count;
// any other subsection stays `<name>`.
func (k parsedKey) shown() string {
	if k.section == "gpg" && k.hasSub {
		switch k.sub {
		case "openpgp", "x509", "ssh":
			return k.section + "." + k.sub + "." + k.variable
		}
	}
	return k.shape()
}

// rule is what the table says of a shape. refine, when set, looks at the value (and at the
// subsection, which a rule may read but never keep) and has the last word.
type rule struct {
	class  Class
	reason Reason
	refine func(k parsedKey, e entry, repo string) judgement
}

var (
	exact    = map[string]rule{}
	sections = map[string]func(k parsedKey, e entry, repo string) judgement{}
)

func put(c Class, r Reason, shapes ...string) {
	for _, s := range shapes {
		exact[s] = rule{class: c, reason: r}
	}
}

func putRefined(f func(k parsedKey, e entry, repo string) judgement, shapes ...string) {
	for _, s := range shapes {
		exact[s] = rule{refine: f}
	}
}

// both spells a setting that exists on its own and per URL (`http.proxy`,
// `http.<url>.proxy`).
func both(section string, vars ...string) []string {
	out := make([]string, 0, 2*len(vars))
	for _, v := range vars {
		out = append(out, section+"."+v, section+".<name>."+v)
	}
	return out
}

// per spells a setting of a named section (`remote.<name>.url`).
func per(section string, vars ...string) []string {
	out := make([]string, 0, len(vars))
	for _, v := range vars {
		out = append(out, section+".<name>."+v)
	}
	return out
}

// plain spells settings of a section with no subsection.
func plain(section string, vars ...string) []string {
	out := make([]string, 0, len(vars))
	for _, v := range vars {
		out = append(out, section+"."+v)
	}
	return out
}

func cat(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func pass(c Class, r Reason) judgement { return judgement{class: c, reason: r} }

func init() {
	// --- Refused: the closed list. A setting here names a program git would start, moves
	// the work tree, or changes where and how git connects. The executor already switches
	// off what it can (docs/architecture/git-graph.md, "Executor"); the list is the
	// second line, and what a write refuses on whatever profile it runs under.
	put(Refused, ReasonProgram, cat(
		plain("core", "sshcommand", "gitproxy", "askpass", "alternaterefscommand", "pager", "editor"),
		plain("sequence", "editor"),
		plain("diff", "external"),
		per("diff", "command", "textconv"),
		per("difftool", "cmd", "path"),
		per("mergetool", "cmd", "path"),
		per("merge", "driver"),
		plain("gpg", "program"),
		per("gpg", "program", "defaultkeycommand"),
		per("remote", "uploadpack", "receivepack"),
		plain("uploadpack", "packobjectshook"),
		per("tar", "command"),
		plain("interactive", "difffilter"),
		per("trailer", "command", "cmd"),
		per("browser", "cmd", "path"),
		per("man", "cmd", "path"),
		per("guitool", "cmd"),
		plain("web", "browser"),
		plain("gc", "recentobjectshook"),
		plain("sendemail", "sendmailcmd"), per("sendemail", "sendmailcmd"),
		// `git merge` picks the strategy named here and starts the program `git-merge-<name>` found
		// in the exec path or on the PATH: a repository that names one runs whatever carries that
		// name (a work tree script is not found, but a binary on the PATH of the user is)
		plain("pull", "octopus", "twohead"),
	)...)
	put(Refused, ReasonWorkTree, "core.worktree")
	put(Refused, ReasonHelper, per("remote", "vcs")...)
	// the settings that shape the connection are gitexec's list, which the rule that holds a forge
	// token back reads too: one list, kept equal by TestTheAuditAndTheTokenRuleShareTheirConnectionList
	put(Refused, ReasonNetwork, cat(
		per("remote", "lfsurl", "lfspushurl"),
		per("remote", gitexec.RemoteConnectionVariables...),
		plain("fetch", "bundleuri"), plain("transfer", "bundleuri"),
		both("http", gitexec.HTTPConnectionVariables...),
	)...)

	putRefined(pathProtection, "core.protectntfs", "core.protecthfs")
	putRefined(fsmonitor, "core.fsmonitor")
	putRefined(hooksPath, "core.hookspath")
	putRefined(helperKey, "credential.helper", "credential.<name>.helper")
	putRefined(sslVerify, cat(both("http", gitexec.HTTPVerifyVariables...))...)
	putRefined(protocolAllow, "protocol.allow", "protocol.<name>.allow")
	putRefined(insteadOf, per("url", "insteadof", "pushinsteadof")...)
	putRefined(remoteURL, cat(per("remote", "url", "pushurl"), per("submodule", "url"))...)
	putRefined(submoduleUpdate, "submodule.<name>.update")

	sections["filter"] = func(parsedKey, entry, string) judgement { return pass(Refused, ReasonProgram) }
	// a hook declared in the configuration (git 2.54: hook.<name>.command and .event) runs a command of
	// the repository wherever git runs the event it names, whatever core.hooksPath says. Every variable
	// of the section is refused, the ones that only switch or order a hook (enabled, parallel, jobs)
	// included: a repository that has no hook to configure has no use for them
	sections["hook"] = func(parsedKey, entry, string) judgement { return pass(Refused, ReasonProgram) }
	sections["pager"] = pagerKey
	sections["lfs"] = lfsKey
	sections["alias"] = func(parsedKey, entry, string) judgement { return pass(Neutralized, ReasonNeverRun) }

	// --- Neutralized: the executor sets its own value in every profile.
	put(Neutralized, ReasonOverridden,
		"gc.auto", "maintenance.auto", "log.showsignature", "merge.verifysignatures",
		"submodule.recurse", "fetch.recursesubmodules", "push.recursesubmodules", "diff.submodule",
		"status.submodulesummary", "submodule.propagatebranches", "tag.gpgsign", "tag.forcesignannotated", "push.gpgsign")

	// --- Safe: settings git reads that start nothing. The table is closed and versioned:
	// a key a repository carries that is not here is Unknown, and is added by whoever
	// looks at what it does.
	put(Safe, "", cat(
		plain("core", "repositoryformatversion", "filemode", "bare", "logallrefupdates", "ignorecase",
			"precomposeunicode", "symlinks", "autocrlf", "eol", "safecrlf", "whitespace", "quotepath",
			"sparsecheckout", "sparsecheckoutcone", "compression", "loosecompression", "preloadindex",
			"abbrev", "longpaths", "trustctime", "checkstat", "splitindex",
			"multipackindex", "commitgraph", "untrackedcache", "fsync", "fsyncmethod", "bigfilethreshold",
			"warnambiguousrefs", "notesref", "commentchar", "excludesfile",
			"attributesfile", "fscache", "packedgitlimit", "packedgitwindowsize", "deltabasecachelimit",
			"hidedotfiles", "ignorestat", "alternaterefsprefixes", "checkroundtripencoding"),
		plain("include", "path"), per("includeif", "path"),
		// the sections git has many keys in are listed one by one: a key a later git adds
		// there is Unknown until somebody looks at what it does
		plain("extensions", "worktreeconfig", "objectformat", "partialclone", "preciousobjects", "noop",
			"noop-v1", "refstorage", "compatobjectformat", "relativeworktrees", "submodulepathconfig"),
		plain("gc", "reflogexpire", "reflogexpireunreachable", "pruneexpire", "autopacklimit", "autodetach",
			"bigpackthreshold", "packrefs", "aggressivewindow", "aggressivedepth", "writecommitgraph",
			"logexpiry", "worktreepruneexpire", "cruftpacks", "maxcruftsize"),
		per("gc", "reflogexpire", "reflogexpireunreachable"),
		plain("maintenance", "strategy", "autodetach"), per("maintenance", "enabled", "schedule"),
		plain("color", "ui", "branch", "diff", "status", "grep", "showbranch", "pager", "decorate",
			"interactive", "advice", "remote", "blame"),
		per("color", "meta", "frag", "func", "commit", "whitespace", "context", "old", "new", "current",
			"local", "remote", "upstream", "plain", "added", "updated", "changed", "untracked", "branch",
			"nobranch", "header", "help", "prompt", "error", "localbranch", "remotebranch", "unmerged"),
		plain("advice", "statushints", "pushupdaterejected", "commitbeforemerge", "detachedhead",
			"resolveconflict", "addignoredfile", "ignoredhook", "implicitidentity", "skippedcherrypicks",
			"waitingforeditor", "nestedtag", "pushnonffcurrent", "pushnonffmatching", "pushalreadyexists",
			"pushfetchfirst", "pushneedsforce", "pushunqualifiedrefname", "pushrefneedsupdate"),
		per("branch", "remote", "merge", "rebase", "description", "pushremote", "mergeoptions",
			"vscode-merge-base", "gh-merge-base"),
		plain("branch", "autosetupmerge", "autosetuprebase", "sort"),
		per("remote", "fetch", "push", "tagopt", "prune", "prunetags", "mirror", "promisor",
			"partialclonefilter", "skipfetchall", "skipdefaultupdate", "followremotehead"),
		plain("remote", "pushdefault"),
		// the GitLab CLI caches which project a remote stands for (`base`, `head:<path>`...) in
		// these three variables of the remote's own section. Only that tool reads them, as a
		// project name it looks up through the forge API: git ignores them, and nothing here is
		// a program or a URL git would contact
		per("remote", "glab-resolved", "glab-resolved-base", "glab-resolved-head"),
		plain("user", "name", "email", "signingkey", "useconfigonly"),
		plain("author", "name", "email"), plain("committer", "name", "email"),
		plain("init", "defaultbranch"),
		plain("pull", "rebase", "ff"),
		plain("push", "default", "followtags", "autosetupremote", "negotiate"),
		plain("fetch", "prune", "prunetags", "parallel", "writecommitgraph", "all", "fsckobjects",
			"negotiationalgorithm", "unpacklimit", "output"),
		plain("merge", "ff", "conflictstyle", "renormalize", "renames", "directoryrenames", "log", "stat",
			"autostash", "verbosity", "defaulttoupstream", "branchdesc", "tool", "guitool", "suppressdest"),
		per("merge", "name", "recursive"),
		plain("diff", "algorithm", "renames", "context", "interhunkcontext", "mnemonicprefix", "noprefix",
			"orderfile", "wordregex", "colormoved", "colormovedws", "tool", "guitool", "ignoresubmodules",
			"indentheuristic", "renamelimit", "statgraphwidth", "relative", "suppressblankempty", "dirstat",
			"wserrorhighlight"),
		per("diff", "binary", "xfuncname", "wordregex", "cachetextconv"),
		plain("status", "showuntrackedfiles", "branch", "short", "aheadbehind", "renames", "relativepaths"),
		plain("log", "date", "decorate", "abbrevcommit", "follow", "mailmap", "graphcolors", "showroot"),
		plain("commit", "template", "verbose", "cleanup", "status", "gpgsign"),
		plain("tag", "sort"),
		plain("rebase", "autostash", "autosquash", "updaterefs", "missingcommitscheck", "instructionformat",
			"abbreviatecommands", "stat"),
		plain("stash", "showstat", "showpatch", "showincludeuntracked"),
		plain("checkout", "guess", "defaultremote", "workers"),
		per("submodule", "path", "branch", "ignore", "active", "fetchrecursesubmodules", "shallow"),
		plain("submodule", "active", "alternatelocation", "alternateerrorstrategy", "fetchjobs"),
		plain("credential", "username", "usehttppath", "interactive"),
		per("credential", "username", "usehttppath"),
		both("http", "lowspeedlimit", "lowspeedtime", "postbuffer", "version", "useragent", "maxrequests",
			"minsessions", "sslversion", "sslcipherlist"),
		plain("gpg", "format", "mintrustlevel"),
		per("gpg", "allowedsignersfile", "revocationfile"),
		plain("ssh", "variant"),
		plain("safe", "directory", "barerepository"),
		plain("index", "version", "sparse", "threads", "recordendofindexentries"),
		plain("pack", "threads", "window", "depth", "windowmemory", "compression", "packsizelimit", "usesparse"),
		plain("feature", "manyfiles", "experimental"),
		plain("transfer", "fsckobjects", "unpacklimit"),
		plain("receive", "fsckobjects", "denycurrentbranch", "denynonfastforwards"),
		plain("uploadpack", "allowfilter", "allowanysha1inwant", "allowreachablesha1inwant"),
		plain("versionsort", "suffix"),
		plain("worktree", "guessremote"),
		plain("reset", "quiet"),
		plain("revert", "reference"),
		plain("grep", "linenumber", "extendedregexp", "fallbacktonoindex"),
		plain("blame", "coloring", "date", "showemail"),
		plain("notes", "displayref", "rewriteref"),
		plain("rerere", "enabled", "autoupdate"),
		plain("help", "autocorrect"),
		plain("format", "pretty", "signoff", "numbered", "suffixpatch", "thread"),
		plain("tar", "umask"), per("tar", "remote"),
		plain("mailmap", "file", "blob"),
		plain("column", "ui"),
		plain("protocol", "version"),
		per("trailer", "key", "ifexists", "ifmissing", "where"),
	)...)
}

// --- the rules that read a value ---

var (
	// a transport helper is a URL that starts `<name>::`: git hands the rest to the program
	// git-remote-<name>. The scheme characters are git's own.
	helperPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*::`)
	trueWords    = set("true", "yes", "on")
	falseWords   = set("false", "no", "off")
)

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}

// parseBool reads a value the way git reads a boolean: the words, or an integer (non-zero is
// true). A key with no value is true. ok is false for anything else, which git refuses.
func parseBool(e entry) (value, ok bool) {
	if !e.hasValue {
		return true, true
	}
	v := strings.ToLower(strings.TrimSpace(e.value))
	switch {
	case v == "":
		return false, true
	case trueWords[v]:
		return true, true
	case falseWords[v]:
		return false, true
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n != 0, true
	}
	return false, false
}

// fsmonitor: a boolean word (or nothing, or an empty value) is the built-in daemon, which the
// executor switches off; anything else is the path of a hook program. A number is not read
// as a boolean here: before git 2.37 the value is only ever a hook, and `1` would name a
// program.
func fsmonitor(_ parsedKey, e entry, _ string) judgement {
	v := strings.ToLower(strings.TrimSpace(e.value))
	if !e.hasValue || v == "" || trueWords[v] || falseWords[v] {
		return pass(Neutralized, ReasonNoProgram)
	}
	return pass(Refused, ReasonProgram)
}

// helperKey: a credential helper is a program. An empty value is the documented way to
// empty the list (the executor writes one itself), so it names none; a key with no value is
// not that and stays refused.
func helperKey(_ parsedKey, e entry, _ string) judgement {
	if e.hasValue && e.value == "" {
		return pass(Neutralized, ReasonNoProgram)
	}
	return pass(Refused, ReasonProgram)
}

// sslVerify: only switching verification off is a change; a value git cannot read as a
// boolean is refused too, since git refuses it and what it falls back on is not ours to guess.
func sslVerify(_ parsedKey, e entry, _ string) judgement {
	if v, ok := parseBool(e); ok && v {
		return pass(Safe, "")
	}
	return pass(Refused, ReasonNetwork)
}

// protocolAllow: `never` is the one value that cannot allow more than the executor does.
func protocolAllow(_ parsedKey, e entry, _ string) judgement {
	if e.hasValue && strings.EqualFold(strings.TrimSpace(e.value), "never") {
		return pass(Safe, "")
	}
	return pass(Refused, ReasonProtocol)
}

// insteadOf: `url.<base>.insteadOf` rewrites a URL to start with <base>, which is the
// subsection; a base that is `<helper>::` sends the URL to a program.
func insteadOf(k parsedKey, _ entry, _ string) judgement {
	if helperPrefix.MatchString(k.sub) {
		return pass(Refused, ReasonHelper)
	}
	return pass(Safe, "")
}

// remoteURL: a URL that starts `<name>::` is handed to a transport helper program.
func remoteURL(_ parsedKey, e entry, _ string) judgement {
	if helperPrefix.MatchString(e.value) {
		return pass(Refused, ReasonHelper)
	}
	return pass(Safe, "")
}

// submoduleUpdate: a value that starts with `!` is a command.
func submoduleUpdate(_ parsedKey, e entry, _ string) judgement {
	if strings.HasPrefix(e.value, "!") {
		return pass(Refused, ReasonProgram)
	}
	return pass(Safe, "")
}

// pagerKey: `pager.<command>` is a boolean or the pager to use for that command.
func pagerKey(_ parsedKey, e entry, _ string) judgement {
	if _, ok := parseBool(e); ok {
		return pass(Safe, "")
	}
	return pass(Refused, ReasonProgram)
}

// lfsKey: git-lfs is not started by a repository's own filter only. Its `extension` keys are
// commands, and a custom transfer or a standalone transfer agent is a program; its `url`
// and the per-URL keys decide where the objects come from. None of it is read as safe: the
// user's own global `filter.lfs` runs on a write (the executor only empties filter
// drivers for a read), so a repository that points git-lfs at a program or a server of its
// choosing would be obeyed. A key of this section that is not listed is Unknown.
func lfsKey(k parsedKey, _ entry, _ string) judgement {
	sub := strings.ToLower(k.sub)
	switch {
	case k.variable == "standalonetransferagent",
		k.hasSub && (strings.HasPrefix(sub, "extension.") || strings.HasPrefix(sub, "customtransfer.")):
		return pass(Refused, ReasonProgram)
	case !k.hasSub && (k.variable == "url" || k.variable == "pushurl"), k.hasSub:
		return pass(Refused, ReasonNetwork)
	}
	return pass(Unknown, ReasonUnknown)
}

// pathProtection: core.protectNTFS and core.protectHFS keep git from checking out a path
// that the file system would read as part of `.git` (`.git ` or `git~1` on NTFS, a
// zero-width character on HFS+, which includes /mnt/c under WSL2). Only switching one off is
// a change: a value git cannot read as a boolean is refused too.
func pathProtection(_ parsedKey, e entry, _ string) judgement {
	if v, ok := parseBool(e); ok && v {
		return pass(Safe, "")
	}
	return pass(Refused, ReasonPathProtection)
}

// classify judges one entry of the repository's own configuration. repo is the work tree
// (the git directory of a bare repository): a relative core.hooksPath is read against it.
func classify(e entry, repo string) (shape string, j judgement) {
	k, ok := parseKey(e.key)
	if !ok {
		return "<malformed>", pass(Refused, ReasonMalformed)
	}
	shape = k.shape()
	// the table is spelled with `<name>`; what leaves the package keeps the subsection of a signature format
	shown := k.shown()
	if r, ok := exact[shape]; ok {
		if r.refine != nil {
			return shown, r.refine(k, e, repo)
		}
		return shown, pass(r.class, r.reason)
	}
	if f, ok := sections[k.section]; ok {
		return shown, f(k, e, repo)
	}
	return shown, pass(Unknown, ReasonUnknown)
}
