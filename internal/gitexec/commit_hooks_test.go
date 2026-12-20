package gitexec

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-33a (DEVDESK-935, Q8 a): the Commit profile runs the hooks of the repository and of the user's configuration, and
// everything else it neutralised in GG-32 stays neutralised. The announcement and the fingerprint that make this safe
// are the view's; the executor's part is what these tests hold: the settings that turned the hooks off are gone from
// the Commit profile alone, a commit still starts two processes, and a hook sees the environment of a terminal but for
// what the profile keeps on purpose.

// withHome is an environment with HOME (and the other spellings) pointed at dir: what the control of a `~/` hooks path
// needs, since the harness's own home is another directory than the one useGlobalConfig made for Run.
func withHome(env []string, dir string) []string {
	var out []string
	for _, e := range env {
		if k, _, _ := strings.Cut(e, "="); k == "HOME" || k == "USERPROFILE" || k == "XDG_CONFIG_HOME" {
			continue
		}
		out = append(out, e)
	}
	return append(out, "HOME="+dir, "USERPROFILE="+dir, "XDG_CONFIG_HOME="+dir)
}

// stageForCommit stages one file on a repository, for a commit that has something to commit.
func stageForCommit(r *gitrepo.Repo) {
	r.WriteFile("commit-staged.txt", "staged\n")
	r.Git("add", "--", "commit-staged.txt")
}

// commitHookCase is one way a hook reaches a commit: a hook file of the default directory, of a directory
// core.hooksPath names (relative to the top of the work tree, or under ~), or a hook the configuration declares.
type commitHookCase struct {
	name string
	// arm puts a sentinel where git finds it for a commit and returns it. home is the directory `~` stands for.
	arm func(t *testing.T, r *gitrepo.Repo, home string) *gitrepo.Sentinel
}

func fileHook(name string) commitHookCase {
	return commitHookCase{name: name, arm: func(t *testing.T, r *gitrepo.Repo, _ string) *gitrepo.Sentinel {
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		return s
	}}
}

func commitHookCases() []commitHookCase {
	inDir := func(t *testing.T, dir, name string, s *gitrepo.Sentinel) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s.ScriptText()), 0o755); err != nil { //nolint:gosec // a hook is executable
			t.Fatal(err)
		}
	}
	cases := []commitHookCase{
		fileHook("pre-commit"), fileHook("prepare-commit-msg"), fileHook("commit-msg"), fileHook("post-commit"),
		fileHook("reference-transaction"), fileHook("post-index-change"),
		{name: "core.hooksPath relative to the top of the work tree", arm: func(t *testing.T, r *gitrepo.Repo, _ string) *gitrepo.Sentinel {
			s := gitrepo.NewSentinel(t)
			inDir(t, r.Path("team-hooks"), "pre-commit", s)
			r.SetConfig("core.hooksPath", "team-hooks")
			return s
		}},
		{name: "core.hooksPath under ~", arm: func(t *testing.T, r *gitrepo.Repo, home string) *gitrepo.Sentinel {
			s := gitrepo.NewSentinel(t)
			inDir(t, filepath.Join(home, "user-hooks"), "commit-msg", s)
			r.SetConfig("core.hooksPath", "~/user-hooks")
			return s
		}},
		// git 2.54 and later: a hook the configuration declares. The vector skips, with its reason, on an older git, which
		// has no such key; from 2.54 on the raw command is the control as for every other case.
		{name: "hook.<name>.command", arm: func(_ *testing.T, r *gitrepo.Repo, _ string) *gitrepo.Sentinel {
			return r.Arm(gitrepo.HookConfig).Sentinel
		}},
	}
	return cases
}

// Every hook a commit meets runs from Run(Commit), as it does from the raw command: the six names git starts for a
// commit, the directory a relative core.hooksPath or a `~/` one names, and the hooks of the configuration. The raw
// command on an identical repository is the control, so a silent sentinel could not mean a dead trap.
func TestTheCommitProfileRunsTheHooksOfTheRepository(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts")
	for _, c := range commitHookCases() {
		t.Run(c.name, func(t *testing.T) {
			useGlobalConfig(t, committer)
			home := os.Getenv("HOME")

			control := newRepo(t)
			cs := c.arm(t, control, home)
			stageForCommit(control)
			cs.Reset() // the raw `git add` of the setup runs post-index-change: the control starts clean
			if res := control.TryWith(withHome(control.Env(), home), "commit", "--quiet", "--message=control"); res.Err != nil {
				t.Fatalf("the control commit failed: %v\n%s", res.Err, res.Stderr)
			}
			cs.SentinelExists(t)

			r := newRepo(t)
			s := c.arm(t, r, home)
			stageForCommit(r)
			s.Reset() // the raw `git add` of the setup runs post-index-change: only the commit counts
			res, err := Run(t.Context(), committing(r, "from the executor"))
			if err != nil {
				t.Fatalf("Run failed, so a silent sentinel proves nothing: %v\n%s", err, res.Stderr)
			}
			s.SentinelExists(t)
		})
	}
}

// What a hook may not make a commit do stays off, and the hooks that do run change none of it: every trap below is armed
// next to a pre-commit sentinel that MUST run in the same Run (so the hooks are on) while the trap stays silent. The
// control of each is its own raw command on an identical repository (the commit for the file system monitor and the
// signing program; the command the vector names for the others, which a commit does not reach).
func TestTheCommitProfileStillNeutralisesTheRest(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts")
	for _, tc := range []struct {
		name   string
		vector gitrepo.Vector
		setup  func(r *gitrepo.Repo)
		// rawCommit says the raw `git commit` reaches the vector: otherwise the control is the vector's own command
		rawCommit bool
		// mayFail says the commit is allowed to fail: with commit.gpgSign on, a commit signs (GG-34) with the default
		// program, which has no key here, so git refuses and nothing is committed. What the row proves is that the
		// repository's own program is not the one that was started
		mayFail bool
	}{
		{name: "core.fsmonitor", vector: gitrepo.FSMonitor, rawCommit: true},
		{name: "gpg.program with commit.gpgSign", vector: gitrepo.GPGProgram, rawCommit: true, mayFail: true,
			setup: func(r *gitrepo.Repo) { r.SetConfig("commit.gpgSign", "true") }},
		{name: "core.alternateRefsCommand", vector: gitrepo.AlternateRefsCommand},
		{name: "credential.helper of the repository", vector: gitrepo.CredentialHelper},
		{name: "core.pager", vector: gitrepo.CorePager},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, committer)
			prepare := func(r *gitrepo.Repo) *gitrepo.Trap {
				tr := r.Arm(tc.vector)
				if tc.setup != nil {
					tc.setup(r)
				}
				stageForCommit(r)
				tr.Reset() // the raw `git add` of the setup fires the monitor: the row starts clean
				return tr
			}

			control := newRepo(t)
			ctr := prepare(control)
			if tc.rawCommit {
				control.Try("commit", "--quiet", "--message=control") // it may fail: only the sentinel matters
			} else {
				ctr.Fire()
			}
			ctr.SentinelExists(t)

			r := newRepo(t)
			tr := prepare(r)
			ran := gitrepo.NewSentinel(t)
			r.WriteHook("pre-commit", ran.ScriptText())
			if tc.mayFail {
				isolateSigners(t) // the default signer is started: it finds no key, and no agent of the machine
			}
			res, err := Run(t.Context(), committing(r, "from the executor"))
			var exit *ExitError
			if err != nil && (!tc.mayFail || !errors.As(err, &exit)) {
				t.Fatalf("Run failed, so a silent sentinel proves nothing: %v\n%s", err, res.Stderr)
			}
			ran.SentinelExists(t) // the hooks are on: the trap is silent because of the profile, not because nothing ran
			tr.NoSentinel(t)
		})
	}

	// the editor and the pager the repository, the user's files and the environment name: a commit gives git its message
	// by file, so no editor is asked for, and nothing is attached to a terminal
	t.Run("core.editor and the environment's editors", func(t *testing.T) {
		useGlobalConfig(t, committer)
		editor, ran := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)

		control := newRepo(t)
		control.SetConfig("core.editor", editor.Script())
		stageForCommit(control)
		control.TryWith(append(control.Env(), "GIT_EDITOR="+editor.Script()), "commit", "--quiet") // no message: git opens the editor
		editor.SentinelExists(t)
		editor.Reset()

		r := newRepo(t)
		r.SetConfig("core.editor", editor.Script())
		r.SetConfig("sequence.editor", editor.Script())
		r.WriteHook("pre-commit", ran.ScriptText())
		for _, k := range []string{"EDITOR", "VISUAL", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR"} {
			t.Setenv(k, editor.Script())
		}
		if _, err := Run(t.Context(), stagedCommitting(r, "no editor")); err != nil {
			t.Fatal(err)
		}
		ran.SentinelExists(t)
		editor.NoSentinel(t)
	})
}

// A Commit command reads the configuration listing (GG-34, Q7 a): the executor cannot both honour the signing program of
// the user's own files (1Password's op-ssh-sign is common there) and empty the one a repository's configuration named
// between the audit and git, without knowing which file says what. The hooks the configuration declares are still the
// user's to run, so none is turned off by the listing: a commit is the check, the listing and the command, three
// processes, whatever the configuration holds. It replaces TestTheCommitProfileReadsNoListing.
func TestTheCommitProfileReadsTheListing(t *testing.T) {
	useGlobalConfig(t, committer+"[hook \"user\"]\n\tcommand = true\n\tevent = post-commit\n")
	r := newRepo(t)
	r.SetConfig("hook.mine.command", "true")
	r.SetConfig("hook.mine.event", "pre-commit")
	calls := recordGit(t, nil)
	res, err := Run(t.Context(), stagedCommitting(r, "the listing"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"rev-parse", "config", "commit"}; !slices.Equal(subsStarted(calls), want) {
		t.Errorf("started %v, want %v: a commit lists the configuration for the signing programs", subsStarted(calls), want)
	}
	if res.Processes != 3 {
		t.Errorf("a Commit Run started %d processes, want 3 (the check, the listing and the command)", res.Processes)
	}
	if !listsConfig(Commit, "commit") {
		t.Error("listsConfig(Commit, commit) is false")
	}
}

var hookEnabledKey = regexp.MustCompile(`(?i)^hook\..*\.enabled$`)

// commitEnvironment runs a commit through Run and returns the environment git was given, from the Spec's own command.
func commitEnvironment(t *testing.T) (env []string, res Result) {
	t.Helper()
	useGlobalConfig(t, committer+"[hook \"user\"]\n\tcommand = true\n\tevent = pre-commit\n")
	r := newRepo(t)
	calls := recordGit(t, nil)
	res = mustRun(t, stagedCommitting(r, "environment"))
	for i, argv := range calls.all() {
		if len(argv) > 0 && argv[0] == "commit" {
			env = calls.cmds[i].Env
		}
	}
	if len(env) == 0 {
		t.Fatal("the commit command was not started")
	}
	return env, res
}

// settingsOf is the GIT_CONFIG_KEY_n / GIT_CONFIG_VALUE_n pairs of an environment.
func settingsOf(env []string) []kv {
	var out []kv
	for i := 0; ; i++ {
		k, ok := envValue(env, "GIT_CONFIG_KEY_"+strconv.Itoa(i))
		if !ok {
			return out
		}
		v, _ := envValue(env, "GIT_CONFIG_VALUE_"+strconv.Itoa(i))
		out = append(out, kv{k, v})
	}
}

// What the environment of a commit says about hooks: nothing turns one off (no core.hooksPath, no hook.<event>.enabled
// or hook.<name>.enabled), no variable that makes a hook framework skip itself is passed on (hookSkipVariables: HUSKY=0 of the machine would
// make husky exit at once, so a commit would "succeed" with no lint), and a hook gets no literal pathspecs. What is kept
// on purpose is listed too: git speaks English, no transport, no lazy fetch, no editor, no pager, no prompt.
func TestTheCommitEnvironmentTurnsNoHookOff(t *testing.T) {
	for _, n := range hookSkipVariables {
		t.Setenv(n, "1")
	}
	t.Setenv("husky", "0")
	t.Setenv("GIT_LITERAL_PATHSPECS", "1") // inherited GIT_ variables are dropped, this one included
	env, _ := commitEnvironment(t)

	var off []string
	for _, s := range settingsOf(env) {
		if strings.EqualFold(s.key, "core.hooksPath") || hookEnabledKey.MatchString(s.key) {
			off = append(off, s.key+"="+s.value)
		}
	}
	if len(off) > 0 {
		t.Errorf("the commit command was given %d settings that turn a hook off (a hook of the repository would not run), among them %v", len(off), off[:min(3, len(off))])
	}
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if slices.Contains(hookSkipVariables[:], strings.ToUpper(name)) {
			t.Errorf("%s reached the commit: a hook framework would skip itself", e)
		}
		if name == "GIT_LITERAL_PATHSPECS" {
			t.Errorf("%s reached the commit: a hook would read its pathspecs as file names", e)
		}
	}
	for k, want := range map[string]string{
		"LC_ALL": "C", "GIT_ALLOW_PROTOCOL": "none", "GIT_NO_LAZY_FETCH": "1", "GIT_EDITOR": "false", "GIT_PAGER": "cat",
		"GIT_TERMINAL_PROMPT": "0", "GIT_ASKPASS": "", "GIT_SSH_COMMAND": "ssh -o BatchMode=yes",
	} {
		if got, ok := envValue(env, k); !ok || got != want {
			t.Errorf("%s = %q (set %v), want %q: a hook still runs under it", k, got, ok, want)
		}
	}
	// the rest of the hardening is in the settings
	for key, want := range map[string]string{"core.fsmonitor": "", "core.alternateRefsCommand": "", "credential.helper": "",
		"gc.auto": "0", "submodule.recurse": "false"} {
		found := false
		for _, s := range settingsOf(env) {
			if s.key == key && s.value == want {
				found = true
			}
		}
		if !found {
			t.Errorf("the commit command was not given %s=%q", key, want)
		}
	}
}

// The Commit profile is the one that gives up GIT_LITERAL_PATHSPECS (a commit has no path, and a hook of the user's reads
// pathspecs the way a terminal does). The others keep it: a name from a repository is a file name there.
func TestTheOtherProfilesKeepGitLiteralPathspecs(t *testing.T) {
	for _, p := range []Profile{Read, WriteLocal, Network} {
		env := environment([]string{"PATH=/usr/bin", "GIT_LITERAL_PATHSPECS=0"}, p, nil, "")
		if got, ok := envValue(env, "GIT_LITERAL_PATHSPECS"); !ok || got != "1" {
			t.Errorf("%s: GIT_LITERAL_PATHSPECS = %q (set %v), want 1", p, got, ok)
		}
	}
	if _, ok := envValue(environment([]string{"PATH=/usr/bin", "GIT_LITERAL_PATHSPECS=1"}, Commit, nil, ""), "GIT_LITERAL_PATHSPECS"); ok {
		t.Error("Commit: GIT_LITERAL_PATHSPECS is set")
	}
}

// Measured (M15): a hook that lists the staged Go files with a glob sees none of them under GIT_LITERAL_PATHSPECS=1, so a
// lint hook "succeeds" having checked nothing. Under Run(Commit) it sees them, as in a terminal; the raw command with the
// variable set by hand is the control that shows what it would have seen.
func TestACommitHookSeesGlobPathspecsAsInATerminal(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	useGlobalConfig(t, committer)
	hookFor := func(out string) string {
		return "#!/bin/sh\ngit diff --cached --name-only -- '*.go' > '" + out + "'\nexit 0\n"
	}
	stageTwo := func(r *gitrepo.Repo) {
		r.WriteFile("main.go", "package main\n")
		r.WriteFile("notes.txt", "notes\n")
		r.Git("add", "--", "main.go", "notes.txt")
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("the hook did not run: %v", err)
		}
		return string(b)
	}

	literal := newRepo(t)
	literalOut := filepath.Join(t.TempDir(), "seen")
	literal.WriteHook("pre-commit", hookFor(literalOut))
	stageTwo(literal)
	if res := literal.TryWith(append(literal.Env(), "GIT_LITERAL_PATHSPECS=1"), "commit", "--quiet", "--message=control"); res.Err != nil {
		t.Fatalf("the control commit failed: %v\n%s", res.Err, res.Stderr)
	}
	if got := read(literalOut); got != "" {
		t.Fatalf("the control hook saw %q under GIT_LITERAL_PATHSPECS=1: the variable no longer breaks a glob, the test proves nothing", got)
	}

	terminal := newRepo(t)
	terminalOut := filepath.Join(t.TempDir(), "seen")
	terminal.WriteHook("pre-commit", hookFor(terminalOut))
	stageTwo(terminal)
	if res := terminal.Try("commit", "--quiet", "--message=terminal"); res.Err != nil {
		t.Fatalf("the commit of a terminal failed: %v\n%s", res.Err, res.Stderr)
	}
	if got := read(terminalOut); got != "main.go\n" {
		t.Fatalf("the hook saw %q from a terminal, want main.go", got)
	}

	r := newRepo(t)
	out := filepath.Join(t.TempDir(), "seen")
	r.WriteHook("pre-commit", hookFor(out))
	stageTwo(r)
	if res, err := Run(t.Context(), committing(r, "from the executor")); err != nil {
		t.Fatalf("Run: %v\n%s", err, res.Stderr)
	}
	if got := read(out); got != "main.go\n" {
		t.Errorf("the hook saw %q under Run(Commit), want main.go as in a terminal", got)
	}
}
