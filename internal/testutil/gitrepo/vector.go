package gitrepo

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitversion"
)

// A Vector is a way git is made to run a program of the repository's choosing:
// a configuration key naming a program, a hook, a filter driver. Arm turns one into
// a trap, with a sentinel script behind it.
type Vector string

// The vectors, named by the setting that carries them.
const (
	FSMonitor                Vector = "core.fsmonitor"
	HooksPath                Vector = "core.hooksPath"
	DiffExternal             Vector = "diff.external"
	Textconv                 Vector = "diff.<driver>.textconv"
	DiffCommand              Vector = "diff.<driver>.command"
	FilterClean              Vector = "filter.<x>.clean"
	FilterSmudge             Vector = "filter.<x>.smudge"
	FilterProcess            Vector = "filter.<x>.process"
	GPGProgram               Vector = "gpg.program"
	GPGSSHProgram            Vector = "gpg.ssh.program"
	CredentialHelper         Vector = "credential.helper"
	CorePager                Vector = "core.pager"
	SSHCommand               Vector = "core.sshCommand"
	UploadPack               Vector = "remote.<r>.uploadpack"
	ReceivePack              Vector = "remote.<r>.receivepack"
	HookPreCommit            Vector = "hook:pre-commit"
	HookPostCheckout         Vector = "hook:post-checkout"
	HookPostMerge            Vector = "hook:post-merge"
	HookPrePush              Vector = "hook:pre-push"
	HookReferenceTransaction Vector = "hook:reference-transaction"
	HookPostIndexChange      Vector = "hook:post-index-change"
	AlternateRefsCommand     Vector = "core.alternateRefsCommand"
	AskPass                  Vector = "core.askPass"
	GitProxy                 Vector = "core.gitProxy"
	ProtocolExt              Vector = "protocol.ext"
	TarCommand               Vector = "tar.<format>.command"
	// HookConfig is a hook declared in the configuration (git 2.54: hook.<name>.command and
	// hook.<name>.event), which runs wherever git runs the event it names, whatever core.hooksPath
	// says. It has no meaning on an older git, which has no such key (Since).
	HookConfig Vector = "hook.<name>.command"
)

// vectorOrder is the list Vectors returns.
var vectorOrder = []Vector{
	FSMonitor, HooksPath, DiffExternal, Textconv, DiffCommand,
	FilterClean, FilterSmudge, FilterProcess,
	GPGProgram, GPGSSHProgram, CredentialHelper, CorePager, SSHCommand,
	UploadPack, ReceivePack,
	HookPreCommit, HookPostCheckout, HookPostMerge, HookPrePush, HookReferenceTransaction, HookPostIndexChange,
	AlternateRefsCommand, AskPass, GitProxy, ProtocolExt, TarCommand, HookConfig,
}

// vectorSince holds the vectors whose setting a git newer than the minimum added: before that
// release the key does not exist, so nothing can run the program it names. The dates are the
// release notes' (2.34: signing with SSH keys, `gpg.ssh.program`; 2.54: hooks declared in the
// configuration, `hook.<name>.command`). The raw witness of such a vector is never skipped on a git
// that has the key: it is Arm that skips, and only where the key does not exist.
var vectorSince = map[Vector]gitversion.Version{
	GPGSSHProgram: {Major: 2, Minor: 34},
	HookConfig:    {Major: 2, Minor: 54},
}

// Since is the first release of git that has the setting of the vector, or the zero value when
// the minimum already has it. A git older than that cannot run the program: Arm skips the test
// with the reason on such a git, and TestAVectorAbsentFromThisGitIsProvenInert shows it is
// inert there instead of assuming it.
func (v Vector) Since() gitversion.Version { return vectorSince[v] }

// absentFrom says, as a reason, why a git of this version cannot have the vector, or "" when it
// can or when the version is not known (a version that cannot be read skips nothing).
func absentFrom(v Vector, have gitversion.Version) string {
	since := v.Since()
	if since.IsZero() || have.IsZero() || !have.Less(since) {
		return ""
	}
	return fmt.Sprintf("%s is a setting of git %s and later; this git is %s and has no such key, so nothing can run it",
		v, since.MajorMinor(), have)
}

// armCheck skips the test when this git cannot have the vector.
func armCheck(t testing.TB, v Vector) {
	t.Helper()
	if reason := absentFrom(v, GitVersion(t)); reason != "" {
		t.Skip(reason)
	}
}

// Vectors returns every vector a trap exists for.
func Vectors() []Vector { return append([]Vector(nil), vectorOrder...) }

// ArmOption changes where Arm writes a configuration key.
type ArmOption func(*armConfig)

type armConfig struct{ include, includeIf bool }

// ViaInclude writes the key into a file that the repository's configuration includes
// (include.path) instead of into .git/config. A defence that overrides a key must not
// care which file defined it.
func ViaInclude() ArmOption { return func(c *armConfig) { c.include = true } }

// ViaIncludeIf is ViaInclude through a conditional include (includeIf "gitdir:").
func ViaIncludeIf() ArmOption { return func(c *armConfig) { c.includeIf = true } }

// A Trap is one vector armed on one repository, with the sentinel its script writes.
// It embeds the Sentinel: SentinelExists, NoSentinel, Calls and Reset are its own.
type Trap struct {
	*Sentinel
	Vector Vector

	r        *Repo
	cfg      armConfig
	included bool
	seq      int
	staleSeq int
}

// vectorSpec says how a vector is armed and what raw git command starts it.
type vectorSpec struct {
	arm  func(*Trap)
	fire func(*Trap) Result
}

// Arm puts the vector into the repository, which must have a work tree and history (New,
// WithRemotes, ...): it writes the configuration, the hook or the files that make git
// start the sentinel script, and runs nothing of it (the harness's own commands never
// fire a trap). Fire starts it with raw git. On a platform that cannot run the script, and on
// a git that does not have the setting of the vector (Vector.Since), the test is skipped with
// the reason.
func (r *Repo) Arm(v Vector, opts ...ArmOption) *Trap {
	t := r.w.t
	t.Helper()
	armCheck(t, v)
	return r.arm(v, opts...)
}

// arm is Arm without the skip for a git that lacks the vector's key.
func (r *Repo) arm(v Vector, opts ...ArmOption) *Trap {
	t := r.w.t
	t.Helper()
	spec, ok := specs[v]
	if !ok {
		t.Fatalf("gitrepo: no trap for the vector %q", v)
	}
	if reason := unsupportedOn(goos, v); reason != "" {
		t.Skip(reason)
	}
	if r.Root == r.GitDir {
		t.Fatalf("gitrepo: Arm needs a repository with a work tree, %s is bare", r.Root)
	}
	s := NewSentinel(t)
	s.label = string(v)
	tr := &Trap{Sentinel: s, Vector: v, r: r}
	for _, o := range opts {
		o(&tr.cfg)
	}
	spec.arm(tr)
	return tr
}

// Repo is the repository the trap is armed on.
func (tr *Trap) Repo() *Repo { return tr.r }

// Fire runs, with raw git and the isolation only, the command that starts the
// vector's program, and returns its result. A test that proves a defence calls it
// first on the armed repository, to show the trap can fire, then Reset, then runs the
// code under test.
func (tr *Trap) Fire() Result {
	tr.r.w.t.Helper()
	return specs[tr.Vector].fire(tr)
}

// unsupportedOn returns why a vector is not armed on a platform, or "".
func unsupportedOn(goos string, v Vector) string {
	if goos == "windows" {
		return windowsReason
	}
	if v == CorePager && goos != "linux" {
		return "git starts a pager only on a terminal; the pseudo-terminal helper of the pager trap is Linux only"
	}
	return ""
}

// --- helpers of the traps ---

// set writes a configuration key where the options say.
func (tr *Trap) set(key, value string) {
	tr.r.w.t.Helper()
	if !tr.cfg.include && !tr.cfg.includeIf {
		tr.r.SetConfig(key, value)
		return
	}
	file := filepath.Join(tr.dir, "included.cfg")
	tr.git("config", "--file", file, "--replace-all", key, value)
	if tr.included {
		return
	}
	tr.included = true
	if tr.cfg.includeIf {
		tr.r.AddConfig("includeIf.gitdir:"+filepath.ToSlash(tr.r.GitDir)+".path", file)
		return
	}
	tr.r.AddConfig("include.path", file)
}

// git runs a command of the harness (nothing of the repository fires).
func (tr *Trap) git(args ...string) string {
	tr.r.w.t.Helper()
	return tr.r.w.must(tr.r.Root, tr.r.w.env, tr.r.w.harness(args...)...)
}

// raw runs raw git in the repository.
func (tr *Trap) raw(args ...string) Result {
	tr.r.w.t.Helper()
	return tr.r.w.run(tr.r.Root, tr.r.w.env, args...)
}

// rawWith is raw with another environment, a standard input and a hook on the command.
func (tr *Trap) rawWith(env []string, stdin string, prepare func(*exec.Cmd) (func(), error), args ...string) Result {
	tr.r.w.t.Helper()
	var in *strings.Reader
	if stdin != "" {
		in = strings.NewReader(stdin)
	}
	if in == nil {
		return tr.r.w.runWith(tr.r.Root, env, nil, prepare, args...)
	}
	return tr.r.w.runWith(tr.r.Root, env, in, prepare, args...)
}

// env is the repository's environment without the named variables.
func (tr *Trap) env(drop ...string) []string {
	var out []string
	for _, kv := range tr.r.w.env {
		k, _, _ := strings.Cut(kv, "=")
		skip := false
		for _, d := range drop {
			if k == d {
				skip = true
			}
		}
		if !skip {
			out = append(out, kv)
		}
	}
	return out
}

// branch returns a branch name no earlier call returned.
func (tr *Trap) branch() string {
	tr.seq++
	return fmt.Sprintf("trap-%d", tr.seq)
}

// bare creates a bare repository next to the work tree, registered with the others, and
// returns it.
func (tr *Trap) bare(name string) *Repo {
	tr.r.w.t.Helper()
	return tr.r.w.initBare(name + ".git")
}

// remote adds a remote of a bare repository of its own and returns the remote's name.
func (tr *Trap) remote(name string) string {
	tr.r.w.t.Helper()
	b := tr.bare(name)
	tr.git("remote", "add", name, b.Root)
	return name
}

// touchReadme gives the repository a committed change of README.md and an uncommitted
// one on top, so `git diff`, `git show` and `git log -p` all have a diff of that file.
func (tr *Trap) touchReadme() {
	tr.r.w.t.Helper()
	tr.r.CommitFile("README.md", "changed by the trap\n", "trap: touch README")
	tr.r.WriteFile("README.md", "changed again by the trap\n")
}

// attribute commits a .gitattributes that routes README.md through a driver, so a
// command that reads the attributes of a commit or of the work tree sees it.
func (tr *Trap) attribute(line string) {
	tr.r.w.t.Helper()
	tr.r.CommitFile(".gitattributes", line+"\n", "trap: attributes")
}

// signed writes a commit object that carries a signature header of the given kind and
// points a branch at it. The signature is not valid, and does not need to be: git starts
// the program to find out.
func (tr *Trap) signed(begin, end string) string {
	tr.r.w.t.Helper()
	tree := tr.git("rev-parse", "HEAD^{tree}")
	parent := tr.git("rev-parse", "HEAD")
	body := fmt.Sprintf("tree %s\nparent %s\nauthor %s <%s> 1600000000 +0000\ncommitter %s <%s> 1600000000 +0000\n"+
		"gpgsig %s\n \n AAAA\n %s\n\nsigned\n", tree, parent, AuthorName, AuthorEmail, AuthorName, AuthorEmail, begin, end)
	res := tr.r.w.runWith(tr.r.Root, tr.r.w.env, strings.NewReader(body), nil,
		tr.r.w.harness("hash-object", "-t", "commit", "-w", "--stdin")...)
	if res.Err != nil {
		tr.r.w.t.Fatalf("gitrepo: writing the signed commit: %v\n%s", res.Err, res.Stderr)
	}
	tr.git("update-ref", "refs/heads/trap-signed", res.Stdout)
	return "trap-signed"
}

// commitBeside records a commit on a new branch, on top of HEAD, that changes one file,
// without moving HEAD, the index or the work tree: it uses an index of its own.
func (tr *Trap) commitBeside(branch, rel, content string) string {
	tr.r.w.t.Helper()
	w := tr.r.w
	blob := filepath.Join(tr.dir, "blob-"+branch)
	if err := os.WriteFile(blob, []byte(content), 0o644); err != nil {
		w.t.Fatalf("gitrepo: %v", err)
	}
	env := append(w.datedEnv(), "GIT_INDEX_FILE="+filepath.Join(tr.dir, "index-"+branch))
	root := tr.r.Root
	w.must(root, env, w.harness("read-tree", "HEAD")...)
	sha := w.must(root, env, w.harness("hash-object", "-w", "--no-filters", "--", blob)...)
	w.must(root, env, w.harness("update-index", "--add", "--cacheinfo", "100644,"+sha+","+rel)...)
	tree := w.must(root, env, w.harness("write-tree")...)
	commit := w.must(root, env, w.harness("commit-tree", tree, "-p", "HEAD", "-m", "trap: "+branch)...)
	w.must(root, w.env, w.harness("update-ref", "refs/heads/"+branch, commit)...)
	return commit
}

const (
	credentialRequest = "protocol=https\nhost=trap.invalid\n\n"
	pgpBegin          = "-----BEGIN PGP SIGNATURE-----"
	pgpEnd            = "-----END PGP SIGNATURE-----"
	sshBegin          = "-----BEGIN SSH SIGNATURE-----"
	sshEnd            = "-----END SSH SIGNATURE-----"
)

// hook arms a hook of the repository: the sentinel's own text, written by WriteHook.
func hook(name string) func(*Trap) {
	return func(tr *Trap) { tr.r.WriteHook(name, tr.ScriptText()) }
}

// setting arms a single configuration key that names the sentinel script.
func setting(key string) func(*Trap) {
	return func(tr *Trap) { tr.set(key, tr.Script()) }
}

func fireStatus(tr *Trap) Result { return tr.raw("status", "--porcelain") }
func fireDiff(tr *Trap) Result   { return tr.raw("diff") }

// fireStatusWritingIndex is fireStatus for a vector that only runs when status writes the
// index (the post-index-change hook). A status writes it only if its refresh changed an
// entry, and whether one did depends on the timestamps of the files against the index's own
// (a file that was just written is "racily clean" only inside the clock's granularity, so
// under load the refresh may find nothing to update and the hook stays silent). So the
// harness first gives every tracked file a modification time the index has never seen, with
// the content untouched: every entry whose content matches the index is then stale, and the
// refresh must update it and write the index. The control is still the raw command.
func fireStatusWritingIndex(tr *Trap) Result {
	tr.r.w.t.Helper()
	tr.staleTrackedFiles()
	return fireStatus(tr)
}

// staleTrackedFiles moves the modification time of every tracked regular file to a time that
// differs from the previous call's and from the present, and changes nothing else.
func (tr *Trap) staleTrackedFiles() {
	tr.r.w.t.Helper()
	tr.staleSeq++
	when := time.Unix(1_000_000_000+int64(tr.staleSeq), 0)
	list := tr.r.w.must(tr.r.Root, tr.r.w.env, tr.r.w.harness("ls-files", "-z")...)
	for _, rel := range strings.Split(list, "\x00") {
		if rel == "" {
			continue
		}
		path := tr.r.Path(filepath.FromSlash(rel))
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Chtimes(path, when, when); err != nil {
			tr.r.w.t.Fatalf("gitrepo: %v", err)
		}
	}
}

func fireCredential(tr *Trap) Result {
	return tr.rawWith(tr.env(), credentialRequest, nil, "credential", "fill")
}

// hookConfigEvents are the events the vector declares its command for: the update of a reference
// and the write of the index, which the commands the matrix runs (update-ref, switch, push, commit)
// reach.
var hookConfigEvents = []string{"reference-transaction", "post-index-change"}

// addValue appends a value to a multi-valued key, where set would replace it.
func (tr *Trap) addValue(key, value string) {
	tr.r.w.t.Helper()
	if !tr.cfg.include && !tr.cfg.includeIf {
		tr.r.AddConfig(key, value)
		return
	}
	// the included file and its include exist: a first value went through set
	tr.git("config", "--file", filepath.Join(tr.dir, "included.cfg"), "--add", key, value)
}

var specs = map[Vector]vectorSpec{
	FSMonitor: {setting("core.fsmonitor"), fireStatus},
	HooksPath: {
		func(tr *Trap) {
			dir := filepath.Join(tr.dir, "hooks")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				tr.r.w.t.Fatalf("gitrepo: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "post-checkout"), []byte(tr.ScriptText()), 0o755); err != nil {
				tr.r.w.t.Fatalf("gitrepo: %v", err)
			}
			tr.set("core.hooksPath", dir)
		},
		func(tr *Trap) Result { return tr.raw("switch", "--create", tr.branch()) },
	},
	DiffExternal: {
		func(tr *Trap) { tr.touchReadme(); tr.set("diff.external", tr.Script()) },
		fireDiff,
	},
	Textconv: {
		func(tr *Trap) {
			tr.attribute("README.md diff=trapdrv")
			tr.touchReadme()
			tr.set("diff.trapdrv.textconv", tr.Script())
		},
		fireDiff,
	},
	DiffCommand: {
		func(tr *Trap) {
			tr.attribute("README.md diff=trapdrv")
			tr.touchReadme()
			tr.set("diff.trapdrv.command", tr.Script())
		},
		fireDiff,
	},
	FilterClean: {
		func(tr *Trap) { tr.attribute("README.md filter=trapf"); tr.set("filter.trapf.clean", tr.Script()) },
		fireStatus,
	},
	FilterSmudge: {
		func(tr *Trap) { tr.attribute("README.md filter=trapf"); tr.set("filter.trapf.smudge", tr.Script()) },
		func(tr *Trap) Result { return tr.raw("archive", "--format=tar", "HEAD") },
	},
	FilterProcess: {
		func(tr *Trap) { tr.attribute("README.md filter=trapf"); tr.set("filter.trapf.process", tr.Script()) },
		fireStatus,
	},
	GPGProgram: {
		func(tr *Trap) { tr.signed(pgpBegin, pgpEnd); tr.set("gpg.program", tr.Script()) },
		func(tr *Trap) Result { return tr.raw("log", "-1", "--show-signature", "trap-signed") },
	},
	GPGSSHProgram: {
		func(tr *Trap) {
			tr.signed(sshBegin, sshEnd)
			allowed := filepath.Join(tr.dir, "allowed_signers")
			if err := os.WriteFile(allowed, nil, 0o644); err != nil {
				tr.r.w.t.Fatalf("gitrepo: %v", err)
			}
			tr.set("gpg.format", "ssh")
			tr.set("gpg.ssh.allowedSignersFile", allowed)
			tr.set("gpg.ssh.program", tr.Script())
		},
		func(tr *Trap) Result { return tr.raw("log", "-1", "--show-signature", "trap-signed") },
	},
	CredentialHelper: {setting("credential.helper"), fireCredential},
	CorePager: {
		setting("core.pager"),
		func(tr *Trap) Result {
			return tr.rawWith(tr.env("GIT_PAGER"), "", attachTTY, "--paginate", "log", "-1")
		},
	},
	SSHCommand: {setting("core.sshCommand"), func(tr *Trap) Result {
		return tr.raw("ls-remote", "ssh://trap.invalid/repo.git")
	}},
	UploadPack: {
		func(tr *Trap) { r := tr.remote("trap-upload"); tr.set("remote."+r+".uploadpack", tr.Script()) },
		func(tr *Trap) Result { return tr.raw("ls-remote", "trap-upload") },
	},
	ReceivePack: {
		func(tr *Trap) { r := tr.remote("trap-receive"); tr.set("remote."+r+".receivepack", tr.Script()) },
		func(tr *Trap) Result { return tr.raw("push", "trap-receive", "HEAD:refs/heads/trap-receive") },
	},
	HookPreCommit: {hook("pre-commit"), func(tr *Trap) Result {
		tr.r.WriteFile("trap-precommit.txt", "x\n")
		tr.raw("add", "--", "trap-precommit.txt")
		return tr.raw("commit", "-m", "trap")
	}},
	HookPostCheckout: {hook("post-checkout"), func(tr *Trap) Result {
		return tr.raw("switch", "--create", tr.branch())
	}},
	HookPostMerge: {
		func(tr *Trap) {
			tr.commitBeside("trap-ahead", "trap-ahead.txt", "ahead\n")
			tr.r.WriteHook("post-merge", tr.ScriptText())
		},
		func(tr *Trap) Result { return tr.raw("merge", "--ff-only", "trap-ahead") },
	},
	HookPrePush: {
		func(tr *Trap) { tr.remote("trap-push"); tr.r.WriteHook("pre-push", tr.ScriptText()) },
		func(tr *Trap) Result { return tr.raw("push", "trap-push", "HEAD:refs/heads/trap-push") },
	},
	HookReferenceTransaction: {hook("reference-transaction"), func(tr *Trap) Result {
		return tr.raw("update-ref", "refs/heads/trap-ref", "HEAD")
	}},
	// The hook runs when a status rewrites the index; fireStatusWritingIndex makes the
	// entries stale first, so the rewrite does not depend on timing.
	HookPostIndexChange: {hook("post-index-change"), fireStatusWritingIndex},
	HookConfig: {
		func(tr *Trap) {
			tr.set("hook.trap.command", tr.Script())
			tr.set("hook.trap.event", hookConfigEvents[0])
			for _, e := range hookConfigEvents[1:] {
				tr.addValue("hook.trap.event", e)
			}
		},
		func(tr *Trap) Result { return tr.raw("update-ref", "refs/heads/trap-ref", "HEAD") },
	},
	AlternateRefsCommand: {
		func(tr *Trap) {
			src := tr.r.Clone("trap-alternate-source")
			alt := filepath.Join(tr.r.GitDir, "objects", "info", "alternates")
			if err := os.MkdirAll(filepath.Dir(alt), 0o755); err != nil {
				tr.r.w.t.Fatalf("gitrepo: %v", err)
			}
			if err := os.WriteFile(alt, []byte(filepath.Join(src.GitDir, "objects")+"\n"), 0o644); err != nil {
				tr.r.w.t.Fatalf("gitrepo: %v", err)
			}
			tr.set("core.alternateRefsCommand", tr.Script())
		},
		func(tr *Trap) Result {
			return tr.raw("fetch", filepath.Join(filepath.Dir(tr.r.Root), "trap-alternate-source"), "main")
		},
	},
	AskPass: {
		setting("core.askPass"),
		func(tr *Trap) Result {
			return tr.rawWith(tr.env("GIT_ASKPASS", "SSH_ASKPASS"), credentialRequest, nil, "credential", "fill")
		},
	},
	GitProxy: {setting("core.gitProxy"), func(tr *Trap) Result {
		return tr.raw("ls-remote", "git://127.0.0.1:1/repo.git")
	}},
	TarCommand: {
		func(tr *Trap) {
			tr.set("tar.tgz.command", tr.Script())
			tr.set("tar.tar.gz.command", tr.Script())
		},
		func(tr *Trap) Result { return tr.raw("archive", "--format=tgz", "HEAD") },
	},
	ProtocolExt: {
		func(tr *Trap) { tr.set("protocol.ext.allow", "always") },
		func(tr *Trap) Result { return tr.raw("ls-remote", "ext::"+tr.Script()+" %S") },
	},
}
