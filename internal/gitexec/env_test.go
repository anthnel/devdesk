package gitexec

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// envValue returns the value of a variable of an environment, the last one wins as it
// does for a child process.
func envValue(env []string, name string) (string, bool) {
	val, found := "", false
	for _, e := range env {
		if k, v, _ := strings.Cut(e, "="); k == name {
			val, found = v, true
		}
	}
	return val, found
}

// A process started from a hook or an alias of git inherits the variables that aim git at
// the repository that started it; none of them reaches the command (finding C4), and nor
// does any other GIT_ variable that says what to run or where to write.
func TestEveryInheritedGitVariableIsDropped(t *testing.T) {
	base := []string{
		"PATH=/usr/bin", "HOME=/home/u", "SSH_AUTH_SOCK=/run/agent",
		"GIT_DIR=/elsewhere/.git", "GIT_WORK_TREE=/elsewhere", "GIT_INDEX_FILE=/elsewhere/index",
		"GIT_OBJECT_DIRECTORY=/elsewhere/objects", "GIT_CONFIG_PARAMETERS='core.fsmonitor=/x'",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=/x",
		"GIT_CONFIG_GLOBAL=/x", "GIT_CONFIG_SYSTEM=/x", "GIT_CONFIG_NOSYSTEM=1", "GIT_EXEC_PATH=/evil",
		"GIT_EXTERNAL_DIFF=/evil", "GIT_SSH=/evil", "GIT_PROXY_COMMAND=/evil", "GIT_TRACE=1",
		"GIT_PREFIX=sub/", "git_dir=/lowercase", "GPG_TTY=/dev/pts/1", "LC_ALL=fr_FR.UTF-8", "SSH_ASKPASS=/evil",
	}
	env := environment(base, Read, nil, "")
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(strings.ToUpper(name), "GIT_") && !fixedGit[name] {
			t.Errorf("%s was inherited", e)
		}
	}
	for _, kept := range []string{"PATH=/usr/bin", "HOME=/home/u", "SSH_AUTH_SOCK=/run/agent"} {
		if !slices.Contains(env, kept) {
			t.Errorf("%s was dropped: the agent and the home are the user's", kept)
		}
	}
	if v, _ := envValue(env, "GPG_TTY"); v != "" {
		t.Errorf("GPG_TTY = %q, the terminal of DevDesk is not a pinentry's", v)
	}
	if v, _ := envValue(env, "LC_ALL"); v != "C" {
		t.Errorf("LC_ALL = %q", v)
	}
}

// fixedGit are the GIT_ variables environment sets itself.
var fixedGit = map[string]bool{
	"GIT_LITERAL_PATHSPECS": true, "GIT_TERMINAL_PROMPT": true, "GIT_ASKPASS": true,
	"GIT_EDITOR": true, "GIT_SEQUENCE_EDITOR": true, "GIT_PAGER": true, "GIT_ALLOW_PROTOCOL": true,
	"GIT_PROXY_COMMAND": true, "GIT_SSH_COMMAND": true, "GIT_OPTIONAL_LOCKS": true,
	"GIT_NO_LAZY_FETCH": true, "GIT_CONFIG_COUNT": true,
}

func TestTheFixedVariablesAreSet(t *testing.T) {
	// GIT_LITERAL_PATHSPECS is every profile's but Commit's (GG-33a): a hook of the user's reads pathspecs as a terminal does
	want := map[string]string{
		"LC_ALL": "C", "GIT_TERMINAL_PROMPT": "0", "GCM_INTERACTIVE": "never",
		"GIT_ASKPASS": "", "SSH_ASKPASS": "", "GIT_EDITOR": "false", "GIT_SEQUENCE_EDITOR": "false",
		"GIT_PAGER": "cat", "GIT_PROXY_COMMAND": "",
	}
	// the inherited values that would have won are placed before, so they must be overridden
	base := []string{"GCM_INTERACTIVE=always", "LC_ALL=de_DE", "SSH_ASKPASS=/x", "GIT_ASKPASS=/x"}
	for p := Read; p <= Commit; p++ {
		env := environment(base, p, nil, "")
		for k, v := range want {
			if got, ok := envValue(env, k); !ok || got != v {
				t.Errorf("%s: %s = %q (set %v), want %q", p, k, got, ok, v)
			}
		}
		if got, ok := envValue(env, "GIT_LITERAL_PATHSPECS"); (p == Commit) == ok || (ok && got != "1") {
			t.Errorf("%s: GIT_LITERAL_PATHSPECS = %q (set %v), want 1 for every profile but Commit and unset for it", p, got, ok)
		}
		// ext:: and the other remote helpers are not transports of ours; and a read talks to no
		// remote at all, nor does a write that stays in the repository
		wantProtocols := "none"
		if p == Network {
			wantProtocols = "file:git:http:https:ssh"
		}
		if got, ok := envValue(env, "GIT_ALLOW_PROTOCOL"); !ok || got != wantProtocols {
			t.Errorf("%s: GIT_ALLOW_PROTOCOL = %q (set %v), want %q", p, got, ok, wantProtocols)
		}
	}
}

func TestOnlyReadSkipsTheIndexLockAndOnlyNetworkMayFetchLazily(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		env := environment(nil, p, nil, "")
		_, locks := envValue(env, "GIT_OPTIONAL_LOCKS")
		_, lazy := envValue(env, "GIT_NO_LAZY_FETCH")
		if locks != (p == Read) {
			t.Errorf("%s: GIT_OPTIONAL_LOCKS set = %v", p, locks)
		}
		if lazy != (p != Network) {
			t.Errorf("%s: GIT_NO_LAZY_FETCH set = %v", p, lazy)
		}
	}
	if v, _ := envValue(environment(nil, Read, nil, ""), "GIT_OPTIONAL_LOCKS"); v != "0" {
		t.Errorf("GIT_OPTIONAL_LOCKS = %q", v)
	}
}

// The settings travel as GIT_CONFIG_COUNT, KEY_n and VALUE_n, in order, and nothing else
// of that family is left over from the process.
func TestSettingsTravelThroughTheEnvironmentInOrder(t *testing.T) {
	cfg := []kv{{"a.b", "1"}, {"c.d", ""}, {"e.f.g", "x=y"}}
	env := environment([]string{"GIT_CONFIG_COUNT=9", "GIT_CONFIG_KEY_8=z", "GIT_CONFIG_VALUE_8=z"}, Commit, cfg, "")
	if v, _ := envValue(env, "GIT_CONFIG_COUNT"); v != "3" {
		t.Errorf("GIT_CONFIG_COUNT = %q", v)
	}
	for i, c := range cfg {
		if k, _ := envValue(env, "GIT_CONFIG_KEY_"+string(rune('0'+i))); k != c.key {
			t.Errorf("KEY_%d = %q, want %q", i, k, c.key)
		}
		if v, ok := envValue(env, "GIT_CONFIG_VALUE_"+string(rune('0'+i))); !ok || v != c.value {
			t.Errorf("VALUE_%d = %q (%v), want %q", i, v, ok, c.value)
		}
	}
	if _, ok := envValue(env, "GIT_CONFIG_KEY_8"); ok {
		t.Error("an inherited GIT_CONFIG_KEY_8 survived")
	}
}

func TestSSHCommandIsBatchModeAndOnlyNetworkKeepsTheUsersOwn(t *testing.T) {
	tests := []struct {
		p              Profile
		config, fromEn string
		want           string
	}{
		{Read, "ssh -i key", "ssh -F x", "ssh -o BatchMode=yes"},
		{WriteLocal, "ssh -i key", "", "ssh -o BatchMode=yes"},
		{Commit, "ssh -i key", "", "ssh -o BatchMode=yes"},
		{Network, "", "", "ssh -o BatchMode=yes"},
		{Network, "ssh -i key", "", "ssh -i key -o BatchMode=yes"},
		{Network, "ssh -i key", "ssh -F x", "ssh -F x -o BatchMode=yes"},
	}
	for _, tt := range tests {
		base := []string{}
		if tt.fromEn != "" {
			base = append(base, "GIT_SSH_COMMAND="+tt.fromEn)
		}
		env := environment(base, tt.p, nil, tt.config)
		if got, _ := envValue(env, "GIT_SSH_COMMAND"); got != tt.want {
			t.Errorf("%s config=%q env=%q: GIT_SSH_COMMAND = %q, want %q", tt.p, tt.config, tt.fromEn, got, tt.want)
		}
	}
}

// What Run really passes to git is what the tests above describe: git itself, asked in
// the repository, reports the settings in force.
func TestGitSeesTheSettingsOfTheProfile(t *testing.T) {
	r := newRepo(t)
	r.SetConfig("core.fsmonitor", "/evil")
	r.SetConfig("log.showSignature", "true")
	r.SetConfig("credential.helper", "/evil")
	r.SetConfig("core.hooksPath", "/evil")
	for key, want := range map[string]string{"core.fsmonitor": "", "log.showSignature": "false", "credential.helper": ""} {
		s := Spec{Repo: r.Root, Profile: Read, Sub: "config", Opts: []string{"--get"}, Revs: []string{key}}
		res, err := Run(t.Context(), s)
		if err != nil || res.Stdout != want+"\n" {
			t.Errorf("%s = %q, %v; want %q", key, res.Stdout, err, want)
		}
	}
	res := mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "config", Opts: []string{"--get"}, Revs: []string{"core.hooksPath"}})
	dir := strings.TrimSpace(res.Stdout)
	if dir == "" || dir == os.DevNull || dir == "/evil" {
		t.Fatalf("core.hooksPath = %q", dir)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("core.hooksPath %q must be an existing empty directory: %v %v", dir, entries, err)
	}
}

// The variables that make a hook framework skip itself (GG-33a review): a `SKIP=pre-commit` or `HUSKY=0` of the machine would
// make the hooks of the repository exit at once and a commit would look checked. Each is dropped for the Commit profile, in
// any case, and for it alone: the table is the one list, and a name that is not in it is passed on.
func TestTheCommitDropsEveryVariableThatSkipsAHook(t *testing.T) {
	want := []string{"HUSKY", "HUSKY_SKIP_HOOKS", "SKIP", "LEFTHOOK", "LEFTHOOK_EXCLUDE", "SKIP_SIMPLE_GIT_HOOKS", "OVERCOMMIT_DISABLE"}
	for _, n := range want {
		if !slices.Contains(hookSkipVariables[:], n) {
			t.Errorf("hookSkipVariables lacks %s", n)
		}
	}
	if len(hookSkipVariables) != len(want) {
		t.Errorf("hookSkipVariables = %v, want exactly %v", hookSkipVariables, want)
	}
	var base []string
	for _, n := range want {
		base = append(base, n+"=1", strings.ToLower(n)+"=1", strings.ToUpper(n[:1])+strings.ToLower(n[1:])+"=1")
	}
	base = append(base, "SKIPPER=1", "HUSKY_DEBUG=1", "PATH=/usr/bin")
	for p := Read; p <= Commit; p++ {
		env := environment(base, p, nil, "")
		for _, n := range want {
			_, set := envValue(env, n)
			if p == Commit && set {
				t.Errorf("Commit: %s reached git", n)
			}
			if p != Commit && !set {
				t.Errorf("%s: %s was dropped: only a commit runs the hooks of the repository", p, n)
			}
		}
		for _, e := range env {
			name, _, _ := strings.Cut(e, "=")
			if p == Commit && slices.Contains(hookSkipVariables[:], strings.ToUpper(name)) {
				t.Errorf("Commit: %s reached git (another case of a listed name)", e)
			}
		}
		for _, n := range []string{"SKIPPER", "HUSKY_DEBUG", "PATH"} {
			if _, set := envValue(env, n); !set {
				t.Errorf("%s: %s was dropped: only the listed names go", p, n)
			}
		}
	}
}
