package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewIsANormalRepositoryOfThreeCommits(t *testing.T) {
	r := New(t)
	if got := r.Git("rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Errorf("branch = %q, want main", got)
	}
	if got := r.Git("rev-list", "--count", "HEAD"); got != "3" {
		t.Errorf("commits = %s, want 3", got)
	}
	if got := r.Git("status", "--porcelain"); got != "" {
		t.Errorf("the repository must be clean, status says %q", got)
	}
	if got := r.Git("log", "-1", "--format=%an <%ae>|%cn <%ce>|%aI"); got !=
		AuthorName+" <"+AuthorEmail+">|"+AuthorName+" <"+AuthorEmail+">|2020-01-01T00:03:00Z" {
		t.Errorf("identity and date of the last commit = %q", got)
	}
	if !sameFile(t, r.GitDir, filepath.Join(r.Root, ".git")) {
		t.Errorf("Root = %q, GitDir = %q", r.Root, r.GitDir)
	}
	if got := r.Path("src", "a.txt"); got != filepath.Join(r.Root, "src", "a.txt") {
		t.Errorf("Path = %q", got)
	}
}

func TestTheSameBuildGivesTheSameHistory(t *testing.T) {
	a, b := New(t), New(t)
	if a.Head() != b.Head() {
		t.Errorf("two builds of New differ: %s and %s; the fixed identity, dates and content must make them equal", a.Head(), b.Head())
	}
	if a.Root == b.Root {
		t.Error("two builds must not share a directory")
	}
}

func TestCommitFileMovesTheClockForward(t *testing.T) {
	r := New(t)
	before := r.Git("log", "-1", "--format=%ct")
	sha := r.CommitFile("src/c.txt", "c\n", "fourth")
	if sha != r.Head() {
		t.Errorf("CommitFile returned %s, HEAD is %s", sha, r.Head())
	}
	if got := r.Git("log", "-1", "--format=%s"); got != "fourth" {
		t.Errorf("subject = %q", got)
	}
	if after := r.Git("log", "-1", "--format=%ct"); after <= before {
		t.Errorf("commit time %s must come after %s so the graph has an order", after, before)
	}
}

func TestTryReportsAFailureInsteadOfEndingTheTest(t *testing.T) {
	r := New(t)
	res := r.Try("rev-parse", "--verify", "refs/heads/nope")
	if res.Err == nil || res.ExitCode == 0 {
		t.Fatalf("Try on a failing command: err = %v, exit = %d", res.Err, res.ExitCode)
	}
	if res.Stderr == "" {
		t.Error("the error output must be kept")
	}
	ok := r.Try("rev-parse", "HEAD")
	if ok.Err != nil || ok.ExitCode != 0 || ok.Stdout != r.Head() {
		t.Errorf("Try on a working command = %+v", ok)
	}
}

func TestEnvOfARepoIsACopy(t *testing.T) {
	r := New(t)
	env := r.Env()
	if len(env) == 0 {
		t.Fatal("empty environment")
	}
	env[0] = "CHANGED=1"
	if r.Env()[0] == "CHANGED=1" {
		t.Error("Env must hand out a copy")
	}
	if m := envMap(t, r.Env()); filepath.Dir(m["HOME"]) != filepath.Dir(r.Root) {
		t.Errorf("HOME = %q must sit next to the repositories of the build, %q", m["HOME"], filepath.Dir(r.Root))
	}
}

// A machine with a hostile global configuration, a hostile environment and a
// hostile template directory changes nothing in what the harness builds.
func TestRepositoriesIgnoreTheMachine(t *testing.T) {
	hostile := t.TempDir()
	cfg := filepath.Join(hostile, "gitconfig")
	tpl := filepath.Join(hostile, "tpl")
	if err := os.MkdirAll(filepath.Join(tpl, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tpl, "hooks", "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "[user]\n\tname = Hostile\n\temail = hostile@example.com\n" +
		"[commit]\n\tgpgsign = true\n[init]\n\tdefaultBranch = hostile\n\ttemplateDir = " + filepath.ToSlash(tpl) + "\n" +
		"[core]\n\thooksPath = " + filepath.ToSlash(filepath.Join(hostile, "nowhere")) + "\n"
	if err := os.WriteFile(cfg, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	xdg := filepath.Join(hostile, "xdg")
	if err := os.MkdirAll(filepath.Join(xdg, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdg, "git", "config"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"HOME": hostile, "USERPROFILE": hostile, "XDG_CONFIG_HOME": xdg,
		"GIT_CONFIG_GLOBAL": cfg, "GIT_CONFIG_SYSTEM": cfg, "GIT_TEMPLATE_DIR": tpl,
		"GIT_DIR": filepath.Join(hostile, "nowhere"), "GIT_WORK_TREE": hostile,
		"GIT_INDEX_FILE": filepath.Join(hostile, "index"), "GIT_AUTHOR_NAME": "Evil",
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "user.name", "GIT_CONFIG_VALUE_0": "Evil",
	} {
		t.Setenv(k, v)
	}
	homeBefore := os.Getenv("HOME")

	r := New(t)

	if got := r.Git("log", "-1", "--format=%an"); got != AuthorName {
		t.Errorf("author = %q, the machine's identity leaked in", got)
	}
	if got := r.Git("rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Errorf("branch = %q, the machine's init.defaultBranch leaked in", got)
	}
	for _, key := range []string{"commit.gpgsign", "core.hooksPath", "init.templateDir"} {
		if res := r.Try("config", "--get", key); res.Err == nil {
			t.Errorf("%s = %q is visible from the repository", key, res.Stdout)
		}
	}
	entries, err := os.ReadDir(filepath.Join(r.GitDir, "hooks"))
	if err == nil && len(entries) != 0 {
		t.Errorf("the hooks directory holds %d entries, the machine's templates leaked in", len(entries))
	}
	for _, line := range strings.Split(r.Git("config", "--list", "--show-origin"), "\n") {
		origin := strings.Fields(line)
		if len(origin) > 0 && strings.Contains(origin[0], hostile) {
			t.Errorf("a configuration entry comes from the machine: %s", line)
		}
	}
	if got := os.Getenv("HOME"); got != homeBefore {
		t.Errorf("the harness changed HOME of the process: %q", got)
	}
}
