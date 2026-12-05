package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
)

// The helpers below arm a repository: they put into it what a hostile
// repository would carry, so a test can prove a defence neutralises it. They
// only write; none runs the thing it writes, and the harness's own commands
// (CommitFile, Head, Clone, the factories) switch the hooks, the file system
// monitor and signing off and apply no filter, so arming a repository never
// fires it. A test fires it on purpose by running
// git itself (Repo.Git, Repo.Try) or the code under test. The scripts that
// write a sentinel file are GG-3b's.

// Config returns the value of a key in the repository's own configuration, or ""
// when it is not set there.
func (r *Repo) Config(key string) string {
	r.w.t.Helper()
	res := r.w.run(r.Root, r.w.env, r.w.harness("config", "--local", "--get", key)...)
	if res.Err != nil {
		return ""
	}
	return res.Stdout
}

// SetConfig sets a key of the repository's own configuration, replacing every
// value it had.
func (r *Repo) SetConfig(key, value string) {
	r.w.t.Helper()
	r.w.must(r.Root, r.w.env, r.w.harness("config", "--local", "--replace-all", key, value)...)
}

// AddConfig adds one more value to a key that may hold several (credential.helper).
func (r *Repo) AddConfig(key, value string) {
	r.w.t.Helper()
	r.w.must(r.Root, r.w.env, r.w.harness("config", "--local", "--add", key, value)...)
}

// UnsetConfig removes every value of a key; a key that is not set is not an error.
func (r *Repo) UnsetConfig(key string) {
	r.w.t.Helper()
	res := r.w.run(r.Root, r.w.env, r.w.harness("config", "--local", "--unset-all", key)...)
	if res.Err != nil && res.ExitCode != 5 { // 5: the key was not set
		r.w.t.Fatalf("gitrepo: git config --unset-all %s: %v\n%s", key, res.Err, res.Stderr)
	}
}

// WriteHook writes an executable hook, with exactly the text given (shebang
// included), in the default hooks directory of the repository (the common one,
// for a linked worktree), and returns its path. A hooks directory chosen by
// core.hooksPath is the test's to fill.
func (r *Repo) WriteHook(name, script string) string {
	r.w.t.Helper()
	common := r.w.must(r.Root, r.w.env, r.w.harness("rev-parse", "--git-common-dir")...)
	common = filepath.FromSlash(common)
	if !filepath.IsAbs(common) {
		common = filepath.Join(r.Root, common)
	}
	dir := filepath.Join(common, "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.w.t.Fatalf("gitrepo: %v", err)
	}
	path := filepath.Join(dir, strings.TrimSpace(name))
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		r.w.t.Fatalf("gitrepo: %v", err)
	}
	return path
}
