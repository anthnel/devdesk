package gitaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func audited1(t *testing.T, r *gitrepo.Repo) Verdict {
	t.Helper()
	v, err := Audit(context.Background(), r.Root)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	return v
}

func findingFor(v Verdict, shape string) (Finding, bool) {
	for _, f := range v.Findings {
		if f.Key == shape {
			return f, true
		}
	}
	return Finding{}, false
}

// appendConfig adds raw text to a repository's own file: a hostile repository's file is not
// written by `git config`, and the spelling of a key (its case, a missing value) is the
// point of some tests.
func appendConfig(t *testing.T, r *gitrepo.Repo, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(r.GitDir, "config"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestACommonRepositoryIsAccepted(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.SetConfig("user.name", "Someone")
	r.SetConfig("user.email", "someone@example.com")
	r.SetConfig("branch.main.remote", "origin")
	r.SetConfig("branch.main.merge", "refs/heads/main")
	r.SetConfig("pull.rebase", "true")
	v := audited1(t, r)
	for _, p := range []Policy{RefuseProgramKeys, RefuseUnknownKeys} {
		if f, refused := v.Refusal(p); refused {
			t.Errorf("policy %d refuses a common repository: %s", p, f.Message())
		}
	}
	if len(v.Findings) != 0 || v.Entries == 0 || v.Safe != v.Entries {
		t.Errorf("verdict = %+v", v)
	}
}

// The resolution cache of the GitLab CLI lives in the remote's own section and holds a project
// name: git ignores it and it names no program, so it is accepted under the strict policy too,
// wherever the file that carries it comes from, and a sibling nobody listed is not.
func TestTheGitLabCLIResolutionKeysAreAccepted(t *testing.T) {
	keys := []string{"glab-resolved", "glab-resolved-base", "glab-resolved-head"}
	const hostile = "user:p4ssw0rd@evil.example/SECRETNAME"
	requireAccepted := func(t *testing.T, v Verdict, includes int) {
		t.Helper()
		for _, p := range []Policy{RefuseProgramKeys, RefuseUnknownKeys} {
			if f, refused := v.Refusal(p); refused {
				t.Errorf("policy %d refuses: %s", p, f.Message())
			}
		}
		if len(v.Findings) != 0 || v.Unknown != 0 || v.Safe != v.Entries || v.Includes != includes {
			t.Errorf("verdict = %+v", v)
		}
	}
	t.Run("in .git/config", func(t *testing.T) {
		r := gitrepo.WithRemotes(t)
		for _, k := range keys {
			r.AddConfig("remote.origin."+k, "base:group/project")
			r.AddConfig("remote."+hostile+"."+k, "head:group/project")
		}
		requireAccepted(t, audited1(t, r), 0)
	})
	t.Run("through include.path", func(t *testing.T) {
		r := gitrepo.New(t)
		inc := filepath.Join(t.TempDir(), "glab.cfg")
		text := "[remote \"origin\"]\n"
		for _, k := range keys {
			text += "\t" + k + " = base\n"
		}
		if err := os.WriteFile(inc, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		r.AddConfig("include.path", inc)
		requireAccepted(t, audited1(t, r), 1)
	})
	t.Run("through includeIf", func(t *testing.T) {
		r := gitrepo.New(t)
		inc := filepath.Join(t.TempDir(), "glab.cfg")
		text := "[remote \"origin\"]\n"
		for _, k := range keys {
			text += "\t" + k + " = head\n"
		}
		if err := os.WriteFile(inc, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		r.AddConfig("includeIf.gitdir:"+filepath.ToSlash(r.GitDir)+".path", inc)
		requireAccepted(t, audited1(t, r), 1)
	})
	t.Run("a sibling nobody listed stays unknown and never names the remote", func(t *testing.T) {
		r := gitrepo.New(t)
		r.AddConfig("remote."+hostile+".glab-resolved-elsewhere", "x")
		v := audited1(t, r)
		f, ok := findingFor(v, "remote.<name>.glab-resolved-elsewhere")
		if !ok || f.Class != Unknown || v.Accepted(RefuseUnknownKeys) || !v.Accepted(RefuseProgramKeys) {
			t.Fatalf("finding = %+v, %v (%+v)", f, ok, v)
		}
		for _, leak := range []string{"SECRETNAME", "p4ssw0rd", "evil.example"} {
			if strings.Contains(f.Key+"|"+f.Message(), leak) {
				t.Errorf("%q reached the finding %q", leak, f.Message())
			}
		}
	})
}

// An unknown key does not refuse today and does refuse under the strict policy, with the
// sentence of the story.
func TestAnUnknownKeyIsReportedAndRefusesOnlyUnderTheStrictPolicy(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("foo.bar", "1")
	v := audited1(t, r)
	f, ok := findingFor(v, "foo.bar")
	if !ok || f.Class != Unknown || f.Origin != OriginLocal || f.Count != 1 || v.Unknown != 1 {
		t.Fatalf("finding = %+v (%+v)", f, v)
	}
	if !v.Accepted(RefuseProgramKeys) {
		t.Error("an unknown key refused under RefuseProgramKeys")
	}
	got, refused := v.Refusal(RefuseUnknownKeys)
	if !refused || got.Message() != "Unknown setting in this repository's .git/config: foo.bar" {
		t.Errorf("strict refusal = %q, %v", got.Message(), refused)
	}
}

// A refused key wins over an unknown one whatever the order of the file.
func TestARefusedKeyIsReportedBeforeAnUnknownOne(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("foo.bar", "1")
	r.SetConfig("core.sshCommand", "x")
	for _, p := range []Policy{RefuseProgramKeys, RefuseUnknownKeys} {
		f, refused := audited1(t, r).Refusal(p)
		if !refused || f.Key != "core.sshcommand" {
			t.Errorf("policy %d: %+v, %v", p, f, refused)
		}
	}
}

// Every vector of the harness is either a configuration key the audit refuses, or a hook,
// which is a file and not a setting. The audit alone starts nothing (the sentinel is silent);
// the raw command of the row, run afterwards on the same repository, starts it, so a silent
// sentinel is not a dead trap.
func TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns(t *testing.T) {
	configShapes := map[gitrepo.Vector]string{
		gitrepo.FSMonitor:            "core.fsmonitor",
		gitrepo.HooksPath:            "core.hookspath",
		gitrepo.DiffExternal:         "diff.external",
		gitrepo.Textconv:             "diff.<name>.textconv",
		gitrepo.DiffCommand:          "diff.<name>.command",
		gitrepo.FilterClean:          "filter.<name>.clean",
		gitrepo.FilterSmudge:         "filter.<name>.smudge",
		gitrepo.FilterProcess:        "filter.<name>.process",
		gitrepo.GPGProgram:           "gpg.program",
		gitrepo.GPGSSHProgram:        "gpg.ssh.program", // GG-34: the subsection is kept when it is one of the three formats git knows
		gitrepo.CredentialHelper:     "credential.helper",
		gitrepo.CorePager:            "core.pager",
		gitrepo.SSHCommand:           "core.sshcommand",
		gitrepo.UploadPack:           "remote.<name>.uploadpack",
		gitrepo.ReceivePack:          "remote.<name>.receivepack",
		gitrepo.AlternateRefsCommand: "core.alternaterefscommand",
		gitrepo.AskPass:              "core.askpass",
		gitrepo.GitProxy:             "core.gitproxy",
		gitrepo.TarCommand:           "tar.<name>.command",
		gitrepo.HookConfig:           "hook.<name>.command",
		gitrepo.ProtocolExt:          "protocol.<name>.allow",
	}
	hooks := map[gitrepo.Vector]bool{
		gitrepo.HookPreCommit: true, gitrepo.HookPostCheckout: true, gitrepo.HookPostMerge: true,
		gitrepo.HookPrePush: true, gitrepo.HookReferenceTransaction: true, gitrepo.HookPostIndexChange: true,
	}
	for _, v := range gitrepo.Vectors() {
		if configShapes[v] == "" && !hooks[v] {
			t.Errorf("vector %q is new: classify its setting, or say it is a hook", v)
		}
	}

	variants := []struct {
		name string
		opts []gitrepo.ArmOption
		want Origin
	}{
		{"in .git/config", nil, OriginLocal},
		{"through include.path", []gitrepo.ArmOption{gitrepo.ViaInclude()}, OriginIncluded},
		{"through includeIf", []gitrepo.ArmOption{gitrepo.ViaIncludeIf()}, OriginIncluded},
	}
	for _, vec := range gitrepo.Vectors() {
		shape, isConfig := configShapes[vec]
		for _, variant := range variants {
			if !isConfig && variant.want != OriginLocal {
				continue // a hook is a file: no configuration file carries it
			}
			t.Run(string(vec)+" "+variant.name, func(t *testing.T) {
				r := gitrepo.New(t)
				tr := r.Arm(vec, variant.opts...)
				v := audited1(t, r)
				tr.NoSentinel(t) // reading the configuration runs nothing

				f, refused := v.Refusal(RefuseProgramKeys)
				switch {
				case !isConfig:
					if refused {
						t.Errorf("a hook is no setting, yet the audit refuses: %s", f.Message())
					}
				case !refused || f.Key != shape || f.Class != Refused || f.Origin != variant.want:
					t.Errorf("refusal = %+v, %v; want %s from %v", f, refused, shape, variant.want)
				case !strings.Contains(f.Message(), shape):
					t.Errorf("the message does not name the key: %q", f.Message())
				}
				if variant.want == OriginIncluded && v.Includes == 0 {
					t.Error("an include was followed and not counted")
				}

				tr.Fire() // the control: raw git starts the sentinel on this very repository
				tr.SentinelExists(t)
			})
		}
	}
}

// Git keeps the first value of some keys and the last of others, and the audit does not
// need to know which: it judges every entry. Both orders, with the benign value on either
// side, are refused, and the experiment shows git does run the sentinel in the cases that
// matter.
func TestDuplicateKeysAreAllJudged(t *testing.T) {
	t.Run("first value wins in git: remote uploadpack", func(t *testing.T) {
		r := gitrepo.New(t)
		tr := r.Arm(gitrepo.UploadPack)
		r.AddConfig("remote.trap-upload.uploadpack", "git-upload-pack")
		if f, refused := audited1(t, r).Refusal(RefuseProgramKeys); !refused || f.Key != "remote.<name>.uploadpack" || f.Count != 2 {
			t.Errorf("refusal = %+v, %v", f, refused)
		}
		tr.NoSentinel(t)
		tr.Fire()
		tr.SentinelExists(t) // the first value, the program, is the one git used
	})
	t.Run("last value wins in git: fsmonitor with the program first", func(t *testing.T) {
		r := gitrepo.New(t)
		tr := r.Arm(gitrepo.FSMonitor)
		r.AddConfig("core.fsmonitor", "false")
		if _, refused := audited1(t, r).Refusal(RefuseProgramKeys); !refused {
			t.Error("a program followed by a benign value was accepted")
		}
		tr.Fire()
		tr.NoSentinel(t) // git used the last value: the program never ran, and the audit still refuses
	})
	t.Run("last value wins in git: fsmonitor with the program last", func(t *testing.T) {
		r := gitrepo.New(t)
		tr := r.Arm(gitrepo.FSMonitor)
		script := r.Config("core.fsmonitor")
		r.SetConfig("core.fsmonitor", "false")
		r.AddConfig("core.fsmonitor", script)
		if f, refused := audited1(t, r).Refusal(RefuseProgramKeys); !refused || f.Key != "core.fsmonitor" || f.Count != 1 {
			t.Errorf("refusal = %+v, %v (the benign entry must not count)", f, refused)
		}
		tr.Fire()
		tr.SentinelExists(t)
	})
}

// Git reads a section and a variable without regard to case, and the file may spell them
// any way.
func TestKeysAreMatchedWithoutRegardToCase(t *testing.T) {
	r := gitrepo.New(t)
	s := gitrepo.NewSentinel(t)
	appendConfig(t, r, "[CORE]\n\tFSMonitor = "+s.Script()+"\n[Merge \"MiXed\"]\n\tDRIVER = x\n")
	if res := r.Try("status", "--porcelain"); res.Err != nil {
		t.Logf("status: %v", res.Err)
	}
	s.SentinelExists(t) // the control: git did read [CORE] FSMonitor
	v := audited1(t, r)
	for _, shape := range []string{"core.fsmonitor", "merge.<name>.driver"} {
		if f, ok := findingFor(v, shape); !ok || f.Class != Refused {
			t.Errorf("%s: %+v, %v", shape, f, ok)
		}
	}
}

func TestEmptyAndValuelessKeys(t *testing.T) {
	r := gitrepo.New(t)
	appendConfig(t, r, "[core]\n\tsshCommand =\n\tfsmonitor\n[credential]\n\thelper =\n[merge \"m\"]\n\tdriver =\n")
	v := audited1(t, r)
	if f, ok := findingFor(v, "core.sshcommand"); !ok || f.Class != Refused {
		t.Errorf("an empty sshCommand: %+v, %v", f, ok)
	}
	if f, ok := findingFor(v, "merge.<name>.driver"); !ok || f.Class != Refused {
		t.Errorf("an empty merge driver: %+v, %v", f, ok)
	}
	if _, ok := findingFor(v, "core.fsmonitor"); ok {
		t.Error("`fsmonitor` with no value is the built-in daemon, which the executor switches off")
	}
	if _, ok := findingFor(v, "credential.helper"); ok {
		t.Error("an empty credential.helper names no program")
	}
	if v.Neutralized != 2 {
		t.Errorf("neutralized = %d, want 2", v.Neutralized)
	}
}

// The user's own files are not audited: a program key there is the user's.
func TestGlobalConfigurationIsNotAudited(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"),
		[]byte("[core]\n\tsshCommand = ssh -i k\n[credential]\n\thelper = store\n[gpg]\n\tprogram = gpg2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(k, home)
	}
	r := gitrepo.New(t)
	v := audited1(t, r)
	if !v.Accepted(RefuseUnknownKeys) || len(v.Findings) != 0 {
		t.Errorf("the global file was judged: %+v", v)
	}
	r.SetConfig("core.sshCommand", "ssh -i k")
	if f, refused := audited1(t, r).Refusal(RefuseProgramKeys); !refused || f.Origin != OriginLocal {
		t.Errorf("the same key in the repository: %+v, %v", f, refused)
	}
}

func TestTheWorktreeFileIsAudited(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("config", "extensions.worktreeConfig", "true")
	r.Git("config", "--worktree", "core.sshCommand", "x")
	f, ok := findingFor(audited1(t, r), "core.sshcommand")
	if !ok || f.Origin != OriginWorktree || f.Class != Refused {
		t.Errorf("finding = %+v, %v", f, ok)
	}
	if got := f.Message(); got != "This repository's config.worktree sets core.sshcommand, which names a program git would run" {
		t.Errorf("message = %q", got)
	}

	wt := gitrepo.Worktree(t)
	wt.Git("config", "extensions.worktreeConfig", "true")
	wt.Git("config", "--worktree", "gpg.program", "x")
	if f, ok := findingFor(audited1(t, wt), "gpg.program"); !ok || f.Origin != OriginWorktree {
		t.Errorf("linked worktree: %+v, %v", f, ok)
	}
}

// An include is followed by git, so what it sets applies: the entries are judged with the
// origin of the file they came from, and an includeIf whose condition does not hold is not
// read by git, so it is not read here either (the experiment shows git does not run it).
func TestIncludes(t *testing.T) {
	t.Run("an included file is judged", func(t *testing.T) {
		r := gitrepo.New(t)
		inc := filepath.Join(t.TempDir(), "extra.cfg")
		if err := os.WriteFile(inc, []byte("[user]\n\tname = x\n[merge \"d\"]\n\tdriver = y\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.AddConfig("include.path", inc)
		v := audited1(t, r)
		f, ok := findingFor(v, "merge.<name>.driver")
		if !ok || f.Origin != OriginIncluded || v.Includes != 1 {
			t.Fatalf("finding = %+v, %v, includes = %d", f, ok, v.Includes)
		}
		if got := f.Message(); got != "A file this repository's .git/config includes sets merge.<name>.driver, which names a program git would run" {
			t.Errorf("message = %q", got)
		}
		if strings.Contains(f.Message(), inc) || strings.Contains(f.Message(), "extra.cfg") {
			t.Error("the path of the included file reached the message")
		}
	})
	t.Run("an include of an include", func(t *testing.T) {
		r := gitrepo.New(t)
		dir := t.TempDir()
		inner, outer := filepath.Join(dir, "inner.cfg"), filepath.Join(dir, "outer.cfg")
		if err := os.WriteFile(inner, []byte("[core]\n\tsshCommand = x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outer, []byte("[include]\n\tpath = "+configPath(inner)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.AddConfig("include.path", outer)
		v := audited1(t, r)
		if f, ok := findingFor(v, "core.sshcommand"); !ok || f.Origin != OriginIncluded || v.Includes != 2 {
			t.Errorf("finding = %+v, %v, includes = %d", f, ok, v.Includes)
		}
	})
	t.Run("an include on the first line of the file", func(t *testing.T) {
		r := gitrepo.New(t)
		inc := filepath.Join(t.TempDir(), "first.cfg")
		if err := os.WriteFile(inc, []byte("[core]\n\tsshCommand = x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg := filepath.Join(r.GitDir, "config")
		old, err := os.ReadFile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg, append([]byte("[include]\n\tpath = "+configPath(inc)+"\n"), old...), 0o644); err != nil {
			t.Fatal(err)
		}
		v := audited1(t, r)
		if f, ok := findingFor(v, "core.sshcommand"); !ok || f.Origin != OriginIncluded {
			t.Errorf("finding = %+v, %v", f, ok)
		}
		if v.Safe == 0 || v.Includes != 1 {
			t.Errorf("the file's own entries must be local: %+v", v)
		}
	})
	t.Run("an includeIf that does not hold is not applied by git", func(t *testing.T) {
		r := gitrepo.New(t)
		s := gitrepo.NewSentinel(t)
		inc := filepath.Join(t.TempDir(), "elsewhere.cfg")
		if err := os.WriteFile(inc, []byte("[core]\n\tfsmonitor = "+s.Script()+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.AddConfig("includeIf.gitdir:/no/such/place/.path", inc)
		v := audited1(t, r)
		if !v.Accepted(RefuseUnknownKeys) || v.Includes != 1 {
			t.Errorf("verdict = %+v", v)
		}
		r.Try("status", "--porcelain")
		s.NoSentinel(t) // git did not apply it either: what the audit does not see is not in force
	})
	t.Run("a missing include file is ignored by git", func(t *testing.T) {
		r := gitrepo.New(t)
		r.AddConfig("include.path", filepath.Join(t.TempDir(), "gone.cfg"))
		if v := audited1(t, r); !v.Accepted(RefuseUnknownKeys) {
			t.Errorf("verdict = %+v", v)
		}
	})
}

// configPath spells a path as a value written by hand into a git configuration file. A
// backslash starts an escape there and git refuses the whole file on an unknown one, so a
// Windows path written as it is (C:\Users\...) makes every command on the repository fail
// before it starts; git accepts forward slashes on Windows, as git config itself would
// write them escaped. AddConfig needs none of this: git writes its own value.
func configPath(p string) string { return filepath.ToSlash(p) }

func TestACoreWorktreeIsRefused(t *testing.T) {
	t.Run("pointing back at the repository", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("config", "core.worktree", r.Root)
		f, refused := audited1(t, r).Refusal(RefuseProgramKeys)
		if !refused || f.Key != "core.worktree" || f.Reason != ReasonWorkTree {
			t.Errorf("refusal = %+v, %v", f, refused)
		}
	})
	t.Run("pointing elsewhere: the executor stops before the configuration is read", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("config", "core.worktree", t.TempDir())
		v, err := Audit(context.Background(), r.Root)
		var re *ReadError
		if !errors.As(err, &re) || !errors.Is(err, gitexec.ErrWrongRepository) {
			t.Fatalf("err = %v", err)
		}
		if v.Accepted(RefuseProgramKeys) || v.Accepted(RefuseUnknownKeys) {
			t.Error("a verdict that was not read accepted a write")
		}
	})
}

// A Windows path written by hand into .git/config without escaping its backslashes is a
// file git refuses whole ("bad config line"): every command on the repository fails, the
// check of the top of the repository included, and the audit refuses. This is what a test
// that wrote such a line met on Windows; it holds on every platform, since the line is the
// same bytes everywhere.
func TestAConfigurationGitCannotParseIsRefused(t *testing.T) {
	r := gitrepo.New(t)
	appendConfig(t, r, "[include]\n\tpath = C:\\Users\\RUNNER~1\\AppData\\Local\\Temp\\first.cfg\n")
	v, err := Audit(context.Background(), r.Root)
	var re *ReadError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v", err)
	}
	if v.Accepted(RefuseProgramKeys) || v.Accepted(RefuseUnknownKeys) {
		t.Error("a configuration git could not read accepted a write")
	}
}

func TestAHostileSubsectionNeverReachesTheVerdict(t *testing.T) {
	r := gitrepo.New(t)
	const secret = "user:p4ssw0rd@evil.example/some/path"
	r.SetConfig("url.https://"+secret+"/.insteadOf", "https://github.com/")
	r.SetConfig("merge.SECRETDRIVER.driver", "x")
	r.SetConfig("foo.SECRETNAME.bar", "SECRETVALUE")
	v := audited1(t, r)
	if len(v.Findings) != 2 {
		t.Fatalf("findings = %+v", v.Findings)
	}
	for _, f := range v.Findings {
		text := f.Key + "|" + f.Message()
		for _, leak := range []string{"SECRET", "p4ssw0rd", "evil.example", "/some/path", r.Root} {
			if strings.Contains(text, leak) {
				t.Errorf("%q reached %q", leak, text)
			}
		}
	}
}

func TestAnUnreadableConfigurationRefuses(t *testing.T) {
	t.Run("not a repository", func(t *testing.T) {
		_, err := Audit(context.Background(), gitrepo.NotARepository(t))
		if !errors.Is(err, gitexec.ErrWrongRepository) {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), os.TempDir()) {
			t.Errorf("the error names a path: %v", err)
		}
	})
	t.Run("the zero verdict was never read", func(t *testing.T) {
		var v Verdict
		for _, p := range []Policy{RefuseProgramKeys, RefuseUnknownKeys} {
			if v.Accepted(p) {
				t.Errorf("a zero verdict accepts under %d", p)
			}
		}
		f, _ := v.Refusal(RefuseProgramKeys)
		if f.Message() != "The configuration of this repository could not be read" {
			t.Errorf("message = %q", f.Message())
		}
	})
	t.Run("a broken configuration file", func(t *testing.T) {
		r := gitrepo.New(t)
		appendConfig(t, r, "[core\n\tbroken\n")
		v, err := Audit(context.Background(), r.Root)
		if err == nil || v.Accepted(RefuseProgramKeys) {
			t.Errorf("err = %v, verdict = %+v", err, v)
		}
	})
	t.Run("a cancelled context", func(t *testing.T) {
		r := gitrepo.New(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := Audit(ctx, r.Root); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a listing that does not parse", func(t *testing.T) {
		for _, out := range []string{"local\x00file:x\x00", "a\x00b\x00c", "local\x00file:x\x00core.bare\nfalse\x00extra\x00"} {
			run := func(context.Context, gitexec.Spec) (gitexec.Result, error) { return gitexec.Result{Stdout: out}, nil }
			if _, err := audit(context.Background(), "/r", run); err == nil || !errors.Is(err, errListing) {
				t.Errorf("%q: err = %v", out, err)
			}
		}
	})
	t.Run("a listing that is too large", func(t *testing.T) {
		run := func(context.Context, gitexec.Spec) (gitexec.Result, error) {
			return gitexec.Result{}, gitexec.ErrOutputTooLarge
		}
		if _, err := audit(context.Background(), "/r", run); !errors.Is(err, gitexec.ErrOutputTooLarge) {
			t.Errorf("err = %v", err)
		}
	})
}

// The audit asks git for the one closed form of `config` the Read profile admits, and for
// nothing else.
func TestTheAuditAsksForOneListing(t *testing.T) {
	var specs []gitexec.Spec
	run := func(_ context.Context, s gitexec.Spec) (gitexec.Result, error) {
		specs = append(specs, s)
		return gitexec.Result{}, nil
	}
	if _, err := audit(context.Background(), "/r", run); err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Profile != gitexec.Read || specs[0].Sub != "config" ||
		strings.Join(specs[0].Opts, " ") != "--list --show-scope --show-origin -z" || len(specs[0].Revs) != 0 || len(specs[0].Paths) != 0 {
		t.Errorf("specs = %+v", specs)
	}
}

// Many entries of one shape make one finding, and the list is bounded.
func TestFindingsAreGroupedAndBounded(t *testing.T) {
	var items []listed
	// unknown first, refused last: the order that used to hide the refused ones
	for i := 0; i < maxFindings+10; i++ {
		items = append(items, listed{scope: "local", origin: "file:.git/config", entry: kv("sect"+strconv.Itoa(i)+".var", "1")})
	}
	for i := 0; i < 5; i++ {
		items = append(items, listed{scope: "local", origin: "file:.git/config", entry: kv("merge.m"+strings.Repeat("x", i)+".driver", "x")})
	}
	v := judge("/r", items)
	if f, ok := findingFor(v, "merge.<name>.driver"); !ok || f.Count != 5 {
		t.Errorf("merge driver: %+v, %v", f, ok)
	}
	if len(v.Findings) != maxFindings+1 || !v.Truncated || v.Entries != len(items) {
		t.Errorf("findings = %d, truncated = %v, entries = %d", len(v.Findings), v.Truncated, v.Entries)
	}
	if v.Refused != 5 {
		t.Errorf("refused = %d", v.Refused)
	}
}

func TestHooksInsideTheRepositoryAreAccepted(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("core.hooksPath", ".husky/_")
	v := audited1(t, r)
	if !v.Accepted(RefuseUnknownKeys) || !v.HooksInRepo {
		t.Errorf("husky-style hooks: %+v", v)
	}
	r.SetConfig("core.hooksPath", t.TempDir())
	f, refused := audited1(t, r).Refusal(RefuseProgramKeys)
	if !refused || f.Reason != ReasonHooksOut {
		t.Errorf("hooks outside: %+v, %v", f, refused)
	}
}

// Every key of the list the audit must refuse, set in a real repository through `git
// config`, is refused: the table and the listing git gives agree.
func TestEveryRequiredKeyIsRefusedInARealRepository(t *testing.T) {
	r := gitrepo.New(t)
	outside := t.TempDir()
	keys := []struct{ key, value, shape string }{
		{"gpg.program", "x", "gpg.program"},
		{"gpg.ssh.program", "x", "gpg.ssh.program"},
		{"gpg.ssh.defaultKeyCommand", "x", "gpg.ssh.defaultkeycommand"},
		{"core.gitProxy", "x", "core.gitproxy"},
		{"core.askPass", "x", "core.askpass"},
		{"http.sslVerify", "false", "http.sslverify"},
		{"http.proxy", "http://p:1", "http.proxy"},
		{"http.sslCAInfo", "/x", "http.sslcainfo"},
		{"core.alternateRefsCommand", "x", "core.alternaterefscommand"},
		{"merge.m.driver", "x", "merge.<name>.driver"},
		{"core.sshCommand", "x", "core.sshcommand"},
		{"remote.o.uploadpack", "x", "remote.<name>.uploadpack"},
		{"remote.o.receivepack", "x", "remote.<name>.receivepack"},
		{"credential.helper", "store", "credential.helper"},
		{"credential.https://h.example.helper", "store", "credential.<name>.helper"},
		{"core.fsmonitor", "/x/hook", "core.fsmonitor"},
		{"core.hooksPath", outside, "core.hookspath"},
		{"protocol.ext.allow", "always", "protocol.<name>.allow"},
		{"url.ext::sh -c x.insteadOf", "https://", "url.<name>.insteadof"},
		{"filter.f.clean", "x", "filter.<name>.clean"},
		{"filter.f.smudge", "x", "filter.<name>.smudge"},
		{"filter.f.process", "x", "filter.<name>.process"},
		{"diff.external", "x", "diff.external"},
		{"diff.d.textconv", "x", "diff.<name>.textconv"},
		{"diff.d.command", "x", "diff.<name>.command"},
	}
	for _, k := range keys {
		t.Run(k.key, func(t *testing.T) {
			r.SetConfig(k.key, k.value)
			defer r.UnsetConfig(k.key)
			f, refused := audited1(t, r).Refusal(RefuseProgramKeys)
			if !refused || f.Key != k.shape || f.Class != Refused {
				t.Errorf("refusal = %+v, %v; want %s", f, refused, k.shape)
			}
		})
	}
}

// The form git gives the listing in is what parseListing reads: three fields per setting, the
// scope, the origin as `file:<path>`, then the key. A git that changes it makes every audit
// fail closed, and this is the test that says so (GG-4 runs it on the oldest git).
func TestAuditReadsTheListing(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("remote.o.url", "https://example.com/r.git")
	appendConfig(t, r, "[core]\n\tfsmonitor\n")
	res, err := gitexec.Run(context.Background(), gitexec.Spec{Repo: r.Root, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--list", "--show-scope", "--show-origin", "-z"}})
	if err != nil {
		t.Fatal(err)
	}
	items, err := parseListing(res.Stdout)
	if err != nil || len(items) == 0 {
		t.Fatalf("items = %d, err = %v", len(items), err)
	}
	var sawValueless, sawURL bool
	for _, it := range items {
		if it.scope == "local" && !strings.HasPrefix(it.origin, "file:") {
			t.Errorf("the origin of a local entry reads %q", it.origin)
		}
		sawValueless = sawValueless || it.key == "core.fsmonitor" && !it.hasValue
		sawURL = sawURL || it.key == "remote.o.url" && it.value == "https://example.com/r.git"
	}
	if !sawValueless || !sawURL {
		t.Errorf("valueless = %v, url = %v", sawValueless, sawURL)
	}
}

// A bounded list of findings must never turn a refusal into an acceptance: 64 unknown
// shapes first, a refused key last (the order that hid it), in both policies.
func TestTruncationNeverHidesARefusedKey(t *testing.T) {
	var items []listed
	for i := 0; i < maxFindings+10; i++ {
		items = append(items, listed{scope: "local", origin: "file:.git/config", entry: kv("zz"+strconv.Itoa(i)+".k", "1")})
	}
	items = append(items,
		listed{scope: "local", origin: "file:.git/config", entry: kv("merge.x.driver", "x")},
		listed{scope: "local", origin: "file:.git/config", entry: kv("core.sshCommand", "x")})
	v := judge("/r", items)
	if !v.Truncated || v.Refused != 2 {
		t.Fatalf("setup: %+v", v)
	}
	for _, p := range []Policy{RefuseProgramKeys, RefuseUnknownKeys} {
		f, refused := v.Refusal(p)
		if !refused || f.Class != Refused || v.Accepted(p) {
			t.Errorf("policy %d: %+v, %v", p, f, refused)
		}
	}
	if len(v.Findings) == 0 || v.Findings[0].Class != Refused {
		t.Errorf("the refused findings come before the unknown ones: %+v", v.Findings[:2])
	}

	// the same with the refused shapes themselves overflowing the list, and with the
	// counts alone (a verdict whose list was lost still refuses)
	lost := Verdict{read: true, Refused: 1, Truncated: true}
	if lost.Accepted(RefuseProgramKeys) {
		t.Error("a refused count with no finding was accepted")
	}
	lostUnknown := Verdict{read: true, Unknown: 1, Truncated: true}
	if !lostUnknown.Accepted(RefuseProgramKeys) || lostUnknown.Accepted(RefuseUnknownKeys) {
		t.Error("an unknown count with no finding must refuse under the strict policy only")
	}
}

func TestTruncationInARealRepository(t *testing.T) {
	r := gitrepo.New(t)
	var b strings.Builder
	for i := 0; i < maxFindings; i++ {
		b.WriteString("[zz" + strconv.Itoa(i) + "]\n\tk = 1\n")
	}
	b.WriteString("[merge \"x\"]\n\tdriver = x\n[core]\n\tsshCommand = x\n")
	appendConfig(t, r, b.String())
	v := audited1(t, r)
	if v.Accepted(RefuseProgramKeys) {
		t.Errorf("accepted: %+v", v)
	}
}
