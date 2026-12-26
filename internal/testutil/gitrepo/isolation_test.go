package gitrepo

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func envMap(t *testing.T, env []string) map[string]string {
	t.Helper()
	m := make(map[string]string, len(env))
	for _, kv := range env {
		// Windows keeps the current directory of each drive as `=C:=C:\dir` (and `=ExitCode=...`): the name starts
		// with its `=`, so the separator is the next one. Read from the first byte, every such entry had the empty
		// name and the test said "environment names  twice" (DEVDESK-1057).
		k, v, ok := strings.Cut(kv[min(1, len(kv)):], "=")
		k = kv[:min(1, len(kv))] + k
		if !ok {
			t.Fatalf("environment entry %q has no '='", kv)
		}
		if _, dup := m[k]; dup {
			t.Errorf("environment names %s twice", k)
		}
		m[k] = v
	}
	return m
}

func TestIsolationCutsEveryConfigurationLayer(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	got := envMap(t, Isolation(home))
	empty := filepath.Join(home, "gitconfig")
	want := map[string]string{
		"GIT_CONFIG_GLOBAL":   empty,
		"GIT_CONFIG_SYSTEM":   empty,
		"GIT_CONFIG_NOSYSTEM": "1",
		"HOME":                home,
		"USERPROFILE":         home,
		"XDG_CONFIG_HOME":     home,
		"GNUPGHOME":           filepath.Join(home, "gnupg"), // GG-34: a gpg of a command never reaches the user's keyring
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("Isolation names %d variables, want exactly the %d that cut the configuration and the keyring off", len(got), len(want))
	}
}

func TestEnvDropsWhatTheMachineSetsAndKeepsTheRest(t *testing.T) {
	for k, v := range map[string]string{
		"GIT_DIR":                 "/elsewhere/.git",
		"GIT_WORK_TREE":           "/elsewhere",
		"GIT_INDEX_FILE":          "/elsewhere/index",
		"GIT_OBJECT_DIRECTORY":    "/elsewhere/objects",
		"GIT_EXEC_PATH":           "/elsewhere/exec",
		"GIT_CONFIG_PARAMETERS":   "'user.name=Evil'",
		"GIT_CONFIG_COUNT":        "1",
		"GIT_CONFIG_KEY_0":        "user.name",
		"GIT_CONFIG_VALUE_0":      "Evil",
		"GIT_AUTHOR_NAME":         "Evil",
		"GIT_COMMITTER_EMAIL":     "evil@example.com",
		"GIT_SSH_COMMAND":         "evil",
		"GIT_TEMPLATE_DIR":        "/elsewhere/tpl",
		"GCM_INTERACTIVE":         "always",
		"SSH_ASKPASS":             "/elsewhere/askpass",
		"SSH_AUTH_SOCK":           "/elsewhere/agent",
		"GPG_AGENT_INFO":          "/elsewhere/gpg",
		"XDG_DATA_HOME":           "/elsewhere/data",
		"EDITOR":                  "evil",
		"HOME":                    "/elsewhere/home",
		"USERPROFILE":             "/elsewhere/home",
		"XDG_CONFIG_HOME":         "/elsewhere/xdg",
		"GIT_CONFIG_GLOBAL":       "/elsewhere/gitconfig",
		"GIT_CEILING_DIRECTORIES": "/elsewhere",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("DEVDESK_GITREPO_KEPT", "kept")

	home := t.TempDir()
	got := envMap(t, env(home, filepath.Join(home, "ceiling")))

	for k, v := range got {
		if strings.Contains(v, "/elsewhere") {
			t.Errorf("%s=%s: a value of the machine reached the command", k, v)
		}
	}
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_EXEC_PATH",
		"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_SSH_COMMAND",
		"GCM_INTERACTIVE", "SSH_ASKPASS", "SSH_AUTH_SOCK", "GPG_AGENT_INFO", "EDITOR", "XDG_DATA_HOME"} {
		if v, ok := got[k]; ok && v != "" {
			t.Errorf("%s=%q must not be inherited", k, v)
		}
	}
	if got["DEVDESK_GITREPO_KEPT"] != "kept" {
		t.Error("an unrelated variable must be kept")
	}
	if _, ok := os.LookupEnv("PATH"); ok && got["PATH"] != os.Getenv("PATH") {
		t.Error("PATH must be kept, git cannot find its helpers without it")
	}
	if got["GIT_CONFIG_GLOBAL"] != filepath.Join(home, "gitconfig") || got["HOME"] != home {
		t.Errorf("the isolation must win over the machine: %v", got)
	}
}

func TestEnvCarriesTheFixedIdentityDatesAndNoPrompt(t *testing.T) {
	home := t.TempDir()
	got := envMap(t, env(home, home))
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME":     AuthorName,
		"GIT_AUTHOR_EMAIL":    AuthorEmail,
		"GIT_COMMITTER_NAME":  AuthorName,
		"GIT_COMMITTER_EMAIL": AuthorEmail,
		"GIT_AUTHOR_DATE":     BaseDate,
		"GIT_COMMITTER_DATE":  BaseDate,
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_TEMPLATE_DIR":    filepath.Join(home, "templates"),
		"LC_ALL":              "C",
	} {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if got["GIT_CEILING_DIRECTORIES"] != home {
		t.Errorf("GIT_CEILING_DIRECTORIES = %q, want %q", got["GIT_CEILING_DIRECTORIES"], home)
	}
}

func TestSetIsolationUnsetsWhatTheMachineSetsAndSetsEveryVariableOfIsolation(t *testing.T) {
	dir := t.TempDir()
	set := map[string]string{}
	var unset []string
	environ := []string{"GIT_DIR=/elsewhere", "GIT_AUTHOR_NAME=Evil", "git_ssh_command=x", "GCM_INTERACTIVE=always",
		"SSH_AUTH_SOCK=/agent", "PATH=/bin", "DEVDESK_KEPT=1", "HOME=/elsewhere/home"}
	err := setIsolation(dir, environ,
		func(k, v string) error { set[k] = v; return nil },
		func(k string) error { unset = append(unset, k); return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"GIT_DIR", "GIT_AUTHOR_NAME", "git_ssh_command", "GCM_INTERACTIVE", "SSH_AUTH_SOCK"} {
		if !slices.Contains(unset, k) {
			t.Errorf("%s was not unset: %v", k, unset)
		}
	}
	for _, k := range []string{"PATH", "DEVDESK_KEPT"} {
		if slices.Contains(unset, k) {
			t.Errorf("%s must be kept", k)
		}
	}
	want := envMap(t, Isolation(dir))
	for k, v := range want {
		if set[k] != v {
			t.Errorf("%s = %q, want %q", k, set[k], v)
		}
	}
	if len(set) != len(want) {
		t.Errorf("set %d variables, Isolation names %d", len(set), len(want))
	}
	if fi, err := os.Stat(filepath.Join(dir, "gitconfig")); err != nil || fi.Size() != 0 {
		t.Errorf("the empty git configuration must exist and be empty: %v", err)
	}
}

// The harness passes the environment to each command and never changes the
// process's own, so t.Parallel stays possible. The one place that sets it is
// the process-wide isolation of a package whose code under test inherits
// os.Environ (internal/git), through setIsolation.
func TestOnlySetIsolationTouchesTheProcessEnvironment(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || pkg.Name != "os" || !slices.Contains([]string{"Setenv", "Unsetenv", "Clearenv", "Chdir"}, sel.Sel.Name) {
					return true
				}
				if fn.Name.Name != "RunIsolated" {
					t.Errorf("%s:%d: os.%s in %s: pass the environment to the command instead",
						name, fset.Position(sel.Pos()).Line, sel.Sel.Name, fn.Name.Name)
				}
				return true
			})
		}
	}
	if checked < 4 {
		t.Fatalf("read %d source files, want at least 4: wrong directory?", checked)
	}
}
