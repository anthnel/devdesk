package gitaudit

import (
	"strings"
	"testing"
)

// kv builds an entry that has a value.
func kv(key, value string) entry { return entry{key: key, value: value, hasValue: true} }

func TestClassify(t *testing.T) {
	const repo = "/nonexistent-repo"
	tests := []struct {
		name   string
		e      entry
		shape  string
		class  Class
		reason Reason
	}{
		// the list the audit must refuse before any write
		{"gpg.program", kv("gpg.program", "x"), "gpg.program", Refused, ReasonProgram},
		{"gpg.ssh.program", kv("gpg.ssh.program", "x"), "gpg.ssh.program", Refused, ReasonProgram},
		{"gpg.openpgp.program", kv("gpg.openpgp.program", "x"), "gpg.openpgp.program", Refused, ReasonProgram},
		{"gpg.ssh.defaultKeyCommand", kv("gpg.ssh.defaultKeyCommand", "x"), "gpg.ssh.defaultkeycommand", Refused, ReasonProgram},
		// GG-34: the subsection is kept only when it is exactly openpgp, x509 or ssh (case-sensitive); any other stays <name>
		{"gpg.x509.program", kv("gpg.x509.program", "x"), "gpg.x509.program", Refused, ReasonProgram},
		{"gpg.SSH.program", kv("gpg.SSH.program", "x"), "gpg.<name>.program", Refused, ReasonProgram},
		{"gpg.other.program", kv("gpg.other.program", "x"), "gpg.<name>.program", Refused, ReasonProgram},
		{"gpg.other.defaultKeyCommand", kv("gpg.other.defaultKeyCommand", "x"), "gpg.<name>.defaultkeycommand", Refused, ReasonProgram},
		{"core.gitProxy", kv("core.gitProxy", "x"), "core.gitproxy", Refused, ReasonProgram},
		{"core.askPass", kv("core.askPass", "x"), "core.askpass", Refused, ReasonProgram},
		{"core.sshCommand", kv("core.sshCommand", "x"), "core.sshcommand", Refused, ReasonProgram},
		{"core.alternateRefsCommand", kv("core.alternateRefsCommand", "x"), "core.alternaterefscommand", Refused, ReasonProgram},
		{"core.pager", kv("core.pager", "less"), "core.pager", Refused, ReasonProgram},
		{"core.editor", kv("core.editor", "vi"), "core.editor", Refused, ReasonProgram},
		{"sequence.editor", kv("sequence.editor", "vi"), "sequence.editor", Refused, ReasonProgram},
		{"core.fsmonitor program", kv("core.fsmonitor", "/x/hook"), "core.fsmonitor", Refused, ReasonProgram},
		{"core.worktree", kv("core.worktree", "/elsewhere"), "core.worktree", Refused, ReasonWorkTree},
		{"merge driver", kv("merge.mine.driver", "x %O %A %B"), "merge.<name>.driver", Refused, ReasonProgram},
		{"hook command", kv("hook.mine.command", "x"), "hook.<name>.command", Refused, ReasonProgram},
		{"hook event", kv("hook.mine.event", "reference-transaction"), "hook.<name>.event", Refused, ReasonProgram},
		{"hook enabled", kv("hook.mine.enabled", "true"), "hook.<name>.enabled", Refused, ReasonProgram},
		{"hook parallel", kv("hook.mine.parallel", "true"), "hook.<name>.parallel", Refused, ReasonProgram},
		{"hook of an event", kv("hook.pre-commit.enabled", "false"), "hook.<name>.enabled", Refused, ReasonProgram},
		{"hook jobs", kv("hook.jobs", "4"), "hook.jobs", Refused, ReasonProgram},
		{"hook, any case", kv("HOOK.Mine.COMMAND", "x"), "hook.<name>.command", Refused, ReasonProgram},
		{"hook with dots in its name", kv("hook.a.b.command", "x"), "hook.<name>.command", Refused, ReasonProgram},
		{"merge strategy of a pull", kv("pull.twohead", "mine"), "pull.twohead", Refused, ReasonProgram},
		{"octopus strategy of a pull", kv("pull.octopus", "mine"), "pull.octopus", Refused, ReasonProgram},
		{"pull.rebase starts nothing here", kv("pull.rebase", "true"), "pull.rebase", Safe, ""},
		{"diff.external", kv("diff.external", "x"), "diff.external", Refused, ReasonProgram},
		{"diff textconv", kv("diff.d.textconv", "x"), "diff.<name>.textconv", Refused, ReasonProgram},
		{"diff command", kv("diff.d.command", "x"), "diff.<name>.command", Refused, ReasonProgram},
		{"difftool cmd", kv("difftool.t.cmd", "x"), "difftool.<name>.cmd", Refused, ReasonProgram},
		{"mergetool path", kv("mergetool.t.path", "x"), "mergetool.<name>.path", Refused, ReasonProgram},
		{"filter clean", kv("filter.f.clean", "x"), "filter.<name>.clean", Refused, ReasonProgram},
		{"filter smudge", kv("filter.f.smudge", "x"), "filter.<name>.smudge", Refused, ReasonProgram},
		{"filter process", kv("filter.f.process", "x"), "filter.<name>.process", Refused, ReasonProgram},
		{"filter required", kv("filter.f.required", "true"), "filter.<name>.required", Refused, ReasonProgram},
		{"credential.helper", kv("credential.helper", "store"), "credential.helper", Refused, ReasonProgram},
		{"credential url helper", kv("credential.https://h.example.helper", "store"), "credential.<name>.helper", Refused, ReasonProgram},
		{"uploadpack", kv("remote.o.uploadpack", "x"), "remote.<name>.uploadpack", Refused, ReasonProgram},
		{"receivepack", kv("remote.o.receivepack", "x"), "remote.<name>.receivepack", Refused, ReasonProgram},
		{"remote vcs", kv("remote.o.vcs", "x"), "remote.<name>.vcs", Refused, ReasonHelper},
		{"packObjectsHook", kv("uploadpack.packObjectsHook", "x"), "uploadpack.packobjectshook", Refused, ReasonProgram},
		{"tar command", kv("tar.tgz.command", "x"), "tar.<name>.command", Refused, ReasonProgram},
		{"trailer command", kv("trailer.t.command", "x"), "trailer.<name>.command", Refused, ReasonProgram},
		{"interactive.diffFilter", kv("interactive.diffFilter", "x"), "interactive.difffilter", Refused, ReasonProgram},
		{"browser cmd", kv("browser.b.cmd", "x"), "browser.<name>.cmd", Refused, ReasonProgram},
		{"pager.log program", kv("pager.log", "less -R"), "pager.log", Refused, ReasonProgram},
		{"pager.log bool", kv("pager.log", "true"), "pager.log", Safe, ""},
		{"submodule update command", kv("submodule.s.update", "!x"), "submodule.<name>.update", Refused, ReasonProgram},
		{"submodule update merge", kv("submodule.s.update", "merge"), "submodule.<name>.update", Safe, ""},
		{"lfs custom transfer", kv("lfs.customtransfer.t.path", "x"), "lfs.<name>.path", Refused, ReasonProgram},
		{"lfs custom transfer args", kv("lfs.customtransfer.t.args", "x"), "lfs.<name>.args", Refused, ReasonProgram},
		{"lfs url", kv("lfs.url", "https://x/y"), "lfs.url", Refused, ReasonNetwork},
		{"lfs pushurl", kv("lfs.pushurl", "https://x/y"), "lfs.pushurl", Refused, ReasonNetwork},
		{"lfs per-url", kv("lfs.https://x/y.access", "basic"), "lfs.<name>.access", Refused, ReasonNetwork},
		{"remote lfsurl", kv("remote.o.lfsurl", "https://x/y"), "remote.<name>.lfsurl", Refused, ReasonNetwork},
		{"remote lfspushurl", kv("remote.o.lfspushurl", "https://x/y"), "remote.<name>.lfspushurl", Refused, ReasonNetwork},
		{"lfs extension clean", kv("lfs.extension.e.clean", "x %f"), "lfs.<name>.clean", Refused, ReasonProgram},
		{"lfs extension smudge", kv("lfs.extension.e.smudge", "x %f"), "lfs.<name>.smudge", Refused, ReasonProgram},
		{"lfs extension priority", kv("lfs.extension.e.priority", "0"), "lfs.<name>.priority", Refused, ReasonProgram},
		{"lfs standalonetransferagent", kv("lfs.standalonetransferagent", "x"), "lfs.standalonetransferagent", Refused, ReasonProgram},
		{"lfs per-url standalonetransferagent", kv("lfs.https://x/y.standalonetransferagent", "x"), "lfs.<name>.standalonetransferagent", Refused, ReasonProgram},
		{"lfs unlisted", kv("lfs.repositoryformatversion", "0"), "lfs.repositoryformatversion", Unknown, ReasonUnknown},
		{"lfs unlisted is never neutralized", kv("lfs.somethingNew", "x"), "lfs.somethingnew", Unknown, ReasonUnknown},
		{"gc.recentObjectsHook", kv("gc.recentObjectsHook", "x"), "gc.recentobjectshook", Refused, ReasonProgram},
		{"gc unlisted", kv("gc.somethingNew", "x"), "gc.somethingnew", Unknown, ReasonUnknown},
		{"maintenance unlisted", kv("maintenance.somethingNew", "x"), "maintenance.somethingnew", Unknown, ReasonUnknown},
		{"extensions unlisted", kv("extensions.somethingNew", "x"), "extensions.somethingnew", Unknown, ReasonUnknown},
		{"color unlisted", kv("color.somethingNew", "x"), "color.somethingnew", Unknown, ReasonUnknown},
		{"advice unlisted", kv("advice.somethingNew", "x"), "advice.somethingnew", Unknown, ReasonUnknown},
		{"remotes group", kv("remotes.all", "a b"), "remotes.all", Unknown, ReasonUnknown},
		{"pretty format", kv("pretty.mine", "%h"), "pretty.mine", Unknown, ReasonUnknown},
		{"color.ui", kv("color.ui", "auto"), "color.ui", Safe, ""},
		{"extensions.worktreeConfig listed", kv("extensions.worktreeConfig", "true"), "extensions.worktreeconfig", Safe, ""},
		{"protectNTFS false", kv("core.protectNTFS", "false"), "core.protectntfs", Refused, ReasonPathProtection},
		{"protectNTFS NO", kv("core.protectNTFS", "NO"), "core.protectntfs", Refused, ReasonPathProtection},
		{"protectNTFS off", kv("core.protectNTFS", " off "), "core.protectntfs", Refused, ReasonPathProtection},
		{"protectNTFS 0", kv("core.protectNTFS", "0"), "core.protectntfs", Refused, ReasonPathProtection},
		{"protectNTFS empty", kv("core.protectNTFS", ""), "core.protectntfs", Refused, ReasonPathProtection},
		{"protectNTFS junk", kv("core.protectNTFS", "maybe"), "core.protectntfs", Refused, ReasonPathProtection},
		{"protectNTFS true", kv("core.protectNTFS", "true"), "core.protectntfs", Safe, ""},
		{"protectNTFS no value", entry{key: "core.protectNTFS"}, "core.protectntfs", Safe, ""},
		{"protectHFS false", kv("core.protectHFS", "false"), "core.protecthfs", Refused, ReasonPathProtection},
		{"protectHFS true", kv("core.protectHFS", "1"), "core.protecthfs", Safe, ""},
		{"fetch.bundleURI", kv("fetch.bundleURI", "https://x/b"), "fetch.bundleuri", Refused, ReasonNetwork},
		{"transfer.bundleURI", kv("transfer.bundleURI", "true"), "transfer.bundleuri", Refused, ReasonNetwork},
		{"http.proactiveAuth", kv("http.proactiveAuth", "basic"), "http.proactiveauth", Refused, ReasonNetwork},
		{"http url proactiveAuth", kv("http.https://h/.proactiveAuth", "basic"), "http.<name>.proactiveauth", Refused, ReasonNetwork},
		{"sendmailcmd", kv("sendemail.sendmailCmd", "x"), "sendemail.sendmailcmd", Refused, ReasonProgram},
		{"core.sharedRepository", kv("core.sharedRepository", "0666"), "core.sharedrepository", Unknown, ReasonUnknown},

		// the network
		{"http.proxy", kv("http.proxy", "http://p:1"), "http.proxy", Refused, ReasonNetwork},
		{"http url proxy", kv("http.https://h/.proxy", "http://p:1"), "http.<name>.proxy", Refused, ReasonNetwork},
		{"http.sslCAInfo", kv("http.sslCAInfo", "/x"), "http.sslcainfo", Refused, ReasonNetwork},
		{"http.sslVerify false", kv("http.sslVerify", "false"), "http.sslverify", Refused, ReasonNetwork},
		{"http.sslVerify 0", kv("http.sslVerify", "0"), "http.sslverify", Refused, ReasonNetwork},
		{"http.sslVerify junk", kv("http.sslVerify", "maybe"), "http.sslverify", Refused, ReasonNetwork},
		{"http.sslVerify true", kv("http.sslVerify", "true"), "http.sslverify", Safe, ""},
		{"http.sslVerify no value", entry{key: "http.sslVerify"}, "http.sslverify", Safe, ""},
		{"http.postBuffer", kv("http.postBuffer", "1"), "http.postbuffer", Safe, ""},
		{"http unlisted", kv("http.somethingNew", "1"), "http.somethingnew", Unknown, ReasonUnknown},
		{"protocol ext always", kv("protocol.ext.allow", "always"), "protocol.<name>.allow", Refused, ReasonProtocol},
		{"protocol user", kv("protocol.file.allow", "user"), "protocol.<name>.allow", Refused, ReasonProtocol},
		{"protocol never", kv("protocol.ext.allow", "never"), "protocol.<name>.allow", Safe, ""},
		{"protocol.allow always", kv("protocol.allow", "always"), "protocol.allow", Refused, ReasonProtocol},
		{"insteadOf ext", kv("url.ext::sh -c x%S.insteadOf", "https://"), "url.<name>.insteadof", Refused, ReasonHelper},
		{"pushInsteadOf helper", kv("url.hg::https://x/.pushInsteadOf", "https://"), "url.<name>.pushinsteadof", Refused, ReasonHelper},
		{"insteadOf plain", kv("url.git@host:.insteadOf", "https://host/"), "url.<name>.insteadof", Safe, ""},
		{"remote url helper", kv("remote.o.url", "ext::sh -c x"), "remote.<name>.url", Refused, ReasonHelper},
		{"remote url ordinary", kv("remote.o.url", "https://h/r.git"), "remote.<name>.url", Safe, ""},
		{"remote url scp", kv("remote.o.url", "git@h:r.git"), "remote.<name>.url", Safe, ""},
		{"submodule url helper", kv("submodule.s.url", "fd::3"), "submodule.<name>.url", Refused, ReasonHelper},

		// a value that makes the key harmless
		{"fsmonitor false", kv("core.fsmonitor", "false"), "core.fsmonitor", Neutralized, ReasonNoProgram},
		{"fsmonitor true", kv("core.fsmonitor", "true"), "core.fsmonitor", Neutralized, ReasonNoProgram},
		{"fsmonitor no value", entry{key: "core.fsmonitor"}, "core.fsmonitor", Neutralized, ReasonNoProgram},
		{"fsmonitor empty", kv("core.fsmonitor", ""), "core.fsmonitor", Neutralized, ReasonNoProgram},
		{"fsmonitor 1 is a program name before git 2.37", kv("core.fsmonitor", "1"), "core.fsmonitor", Refused, ReasonProgram},
		{"fsmonitor words", kv("core.fsmonitor", " TRUE "), "core.fsmonitor", Neutralized, ReasonNoProgram},
		{"helper reset", kv("credential.helper", ""), "credential.helper", Neutralized, ReasonNoProgram},
		{"helper no value", entry{key: "credential.helper"}, "credential.helper", Refused, ReasonProgram},

		// empty and valueless program keys stay refused
		{"sshCommand empty", kv("core.sshCommand", ""), "core.sshcommand", Refused, ReasonProgram},
		{"sshCommand no value", entry{key: "core.sshCommand"}, "core.sshcommand", Refused, ReasonProgram},
		{"driver empty", kv("merge.m.driver", ""), "merge.<name>.driver", Refused, ReasonProgram},
		{"filter empty", kv("filter.f.clean", ""), "filter.<name>.clean", Refused, ReasonProgram},

		// case: git compares section and variable without regard to it
		{"upper", kv("CORE.SSHCOMMAND", "x"), "core.sshcommand", Refused, ReasonProgram},
		{"mixed", kv("Core.SshCommand", "x"), "core.sshcommand", Refused, ReasonProgram},
		{"mixed driver", kv("Merge.Mine.DRIVER", "x"), "merge.<name>.driver", Refused, ReasonProgram},
		{"mixed gpg", kv("GPG.SSH.Program", "x"), "gpg.<name>.program", Refused, ReasonProgram},
		{"subsection case kept apart", kv("merge.MINE.driver", "x"), "merge.<name>.driver", Refused, ReasonProgram},

		// safe, neutralized, unknown
		{"repositoryformatversion", kv("core.repositoryformatversion", "0"), "core.repositoryformatversion", Safe, ""},
		{"remote fetch", kv("remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"), "remote.<name>.fetch", Safe, ""},
		{"branch merge", kv("branch.main.merge", "refs/heads/main"), "branch.<name>.merge", Safe, ""},
		{"glab resolved base", kv("remote.origin.glab-resolved-base", "base:group/project"), "remote.<name>.glab-resolved-base", Safe, ""},
		{"glab resolved base bare", kv("remote.origin.glab-resolved-base", "base"), "remote.<name>.glab-resolved-base", Safe, ""},
		{"glab resolved head", kv("remote.origin.glab-resolved-head", "head:group/project"), "remote.<name>.glab-resolved-head", Safe, ""},
		{"glab resolved legacy", kv("remote.origin.glab-resolved", "base:group/project"), "remote.<name>.glab-resolved", Safe, ""},
		{"glab resolved case", kv("Remote.Origin.GLAB-Resolved-Base", "base"), "remote.<name>.glab-resolved-base", Safe, ""},
		{"glab resolved no value", entry{key: "remote.origin.glab-resolved-base"}, "remote.<name>.glab-resolved-base", Safe, ""},
		{"glab resolved unlisted sibling", kv("remote.origin.glab-resolved-other", "x"), "remote.<name>.glab-resolved-other", Unknown, ReasonUnknown},
		{"glab resolved without a remote name", kv("remote.glab-resolved-base", "x"), "remote.glab-resolved-base", Unknown, ReasonUnknown},
		{"glab resolved in another section", kv("branch.main.glab-resolved-base", "x"), "branch.<name>.glab-resolved-base", Unknown, ReasonUnknown},
		{"user.email", kv("user.email", "a@b"), "user.email", Safe, ""},
		{"include.path", kv("include.path", "../x"), "include.path", Safe, ""},
		{"includeIf", kv("includeIf.gitdir:/x/.path", "../x"), "includeif.<name>.path", Safe, ""},
		{"gc.auto overridden", kv("gc.auto", "0"), "gc.auto", Neutralized, ReasonOverridden},
		{"gc listed", kv("gc.pruneExpire", "now"), "gc.pruneexpire", Safe, ""},
		{"alias", kv("alias.st", "!sh -c x"), "alias.st", Neutralized, ReasonNeverRun},
		{"unknown", kv("foo.bar", "1"), "foo.bar", Unknown, ReasonUnknown},
		{"unknown with subsection", kv("foo.SECRET.bar", "1"), "foo.<name>.bar", Unknown, ReasonUnknown},
		{"core unlisted", kv("core.somethingNew", "1"), "core.somethingnew", Unknown, ReasonUnknown},
		{"no subsection form of a per-name key", kv("remote.url", "x"), "remote.url", Unknown, ReasonUnknown},

		// a name git would never print
		{"no dot", kv("nodot", "1"), "<malformed>", Refused, ReasonMalformed},
		{"empty section", kv(".bar", "1"), "<malformed>", Refused, ReasonMalformed},
		{"trailing dot", kv("foo.", "1"), "<malformed>", Refused, ReasonMalformed},
		{"control character", kv("fo\x1bo.bar", "1"), "<malformed>", Refused, ReasonMalformed},
		{"variable starts with a digit", kv("foo.1bar", "1"), "<malformed>", Refused, ReasonMalformed},
		{"too long", kv("foo."+strings.Repeat("a", 65), "1"), "<malformed>", Refused, ReasonMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shape, j := classify(tt.e, repo)
			if shape != tt.shape || j.class != tt.class || j.reason != tt.reason {
				t.Errorf("classify(%q, %q) = %q, %v, %q; want %q, %v, %q",
					tt.e.key, tt.e.value, shape, j.class, j.reason, tt.shape, tt.class, tt.reason)
			}
		})
	}
}

// The shape is the only form of a key that leaves the package: whatever the subsection
// held, none of it is in it.
func TestTheShapeNeverHoldsTheSubsection(t *testing.T) {
	for _, sub := range []string{"SECRET", "user:pw@host", "/home/someone/work", "has space", "a.b.c", "\x1b[31m"} {
		shape, _ := classify(kv("merge."+sub+".driver", "x"), "/r")
		if shape != "merge.<name>.driver" {
			t.Errorf("subsection %q: shape %q", sub, shape)
		}
		f := Finding{Key: shape, Class: Refused, Reason: ReasonProgram, Origin: OriginLocal}
		if strings.Contains(f.Message(), sub) {
			t.Errorf("subsection %q reached the message %q", sub, f.Message())
		}
	}
}

func TestTheTableIsClosedAndCoherent(t *testing.T) {
	for shape, r := range exact {
		if shape != strings.ToLower(shape) {
			t.Errorf("%q: the table is spelled in lower case", shape)
		}
		if _, ok := parseShape(shape); !ok {
			t.Errorf("%q is not a shape parseKey can produce", shape)
		}
		if r.refine == nil && r.class == 0 {
			t.Errorf("%q has no class", shape)
		}
		if r.refine == nil && (r.class == Refused || r.class == Neutralized) && r.reason == "" {
			t.Errorf("%q has no reason", shape)
		}
	}
}

// parseShape reads a shape back as the key that would give it.
func parseShape(shape string) (string, bool) {
	key := strings.Replace(shape, "<name>", "x", 1)
	k, ok := parseKey(key)
	if !ok {
		return "", false
	}
	return k.shape(), k.shape() == shape
}

// Every key of the list the audit was asked to refuse is in the table as refused, and
// none of them is accepted by a sibling rule.
func TestEveryRequiredKeyIsRefused(t *testing.T) {
	required := []string{
		"merge.x.driver", "core.worktree", "http.proxy", "http.sslCAInfo", "gpg.ssh.defaultKeyCommand",
		"core.sshCommand", "credential.helper", "core.fsmonitor=/x", "core.hooksPath=/elsewhere",
		"remote.r.uploadpack", "remote.r.receivepack", "core.alternateRefsCommand", "core.askPass",
		"core.gitProxy", "protocol.ext.allow=always", "url.ext::x.insteadOf", "diff.external",
		"diff.d.textconv", "diff.d.command", "filter.f.clean", "filter.f.smudge", "filter.f.process",
		"gpg.program", "gpg.ssh.program", "http.sslVerify=false",
	}
	for _, spec := range required {
		key, value, _ := strings.Cut(spec, "=")
		if value == "" {
			value = "x"
		}
		if _, j := classify(kv(key, value), "/nonexistent-repo"); j.class != Refused {
			t.Errorf("%s is %v, want refused", key, j.class)
		}
	}
}
