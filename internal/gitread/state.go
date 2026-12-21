package gitread

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitversion"
)

// RepoState says what kind of repository this is.
type RepoState struct {
	// Bare says there is no work tree.
	Bare bool
	// Shallow says the history stops at a boundary.
	Shallow bool
	// Linked says the work tree is a linked worktree (its .git is a file).
	Linked bool
	// Partial says the repository is a partial clone: objects are left on a remote.
	Partial bool
	// Hooks says which of the hooks a push would start the repository holds (GG-24b). DevDesk starts none
	// of them; the view says so in the confirmation of a push. Never set for a bare repository.
	Hooks PushHooks
	// CommitHooks says which of the hooks a commit would start the repository holds, files and hooks of the
	// configuration (GG-32), found by the same probe as Hooks. Never set for a bare repository.
	CommitHooks CommitHooks
	// CommonDir is the absolute git directory the work trees of the repository share: the one stack of stashes of a main
	// work tree and of its linked ones lives under it, and the memory of the entries DevDesk made is keyed by it (GG-35).
	// Empty when git did not say it (a git too old for the option).
	CommonDir string
	// Operation is the merge, rebase, cherry-pick, revert or am session the work tree is in the middle of
	// (GG-26a), from the files git leaves in the git directory of the work tree: found with the facts the check
	// of the repository already gave, so no process is added. Never set for a bare repository. A directory that
	// could not be searched leaves it empty: the check before a switch looks again and refuses on its own.
	Operation gitlock.Operation
}

// ReadState reads the kind of the repository: ONE `rev-parse` that also checks the repository (the
// bare, shallow and linked-worktree facts: gitexec.Inspect, which is the check every command makes
// before it runs, so none is made twice), and one `config --get-regexp` for the partial clone and the
// hooks directory, started together (neither needs the other). The promisor is read as a key of the
// configuration and is never run; the two hooks of a push are looked for by their names in the directory
// git would take them from (see ProbePushHooks), and nothing of them is read.
//
// Its commands go before the others when they wait for a slot (see MaxInFlight): the status and the
// work trees wait for its answer, and a failure of it ends the opening.
func ReadState(ctx context.Context, repo string) (RepoState, error) {
	v, err := doState(gatingReads(ctx), repo)
	return v, fail("state", err)
}

func doState(ctx context.Context, repo string) (RepoState, error) {
	var (
		got  gitexec.Inspection
		err  error
		conf stateConfig
		perr error
	)
	together(
		func() { got, err = inspect(ctx, repo) },
		func() { conf, perr = readStateConfig(ctx, repo) },
	)
	if err != nil {
		return RepoState{}, err
	}
	s := RepoState{Bare: got.Bare, Shallow: got.Shallow, CommonDir: absoluteIn(repo, got.CommonDir)}
	s.Linked = !sameDirectory(got.GitDir, got.CommonDir, repo)
	if perr != nil {
		return RepoState{}, perr
	}
	s.Partial = conf.partial
	if !s.Bare {
		found := probeHooksScoped(repo, got.CommonDir, conf.hooksPath, conf.hooks, conf.hooksScope)
		s.Hooks, s.CommitHooks = found.push, found.commit
		s.CommitHooks.Configured, s.CommitHooks.FirstConfigured = conf.configuredHooks(ctx)
		s.CommitHooks.Print = fingerprint(found.files, conf)
		s.Operation, _ = gitlock.Detect(got.GitDir)
	}
	return s, nil
}

// absoluteIn makes dir, which git prints relative to the repository outside a linked work tree, an absolute clean path.
// An empty dir stays empty.
func absoluteIn(repo, dir string) string {
	if dir == "" {
		return ""
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repo, dir)
	}
	return filepath.Clean(dir)
}

// sameDirectory reports whether the git directory and the common directory are one: in a
// linked worktree the first is inside the second. b may be relative to dir.
func sameDirectory(a, b, dir string) bool {
	if !filepath.IsAbs(b) {
		b = filepath.Join(dir, b)
	}
	if ia, err := os.Stat(a); err == nil {
		if ib, err := os.Stat(b); err == nil {
			return os.SameFile(ia, ib)
		}
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// stateKeys are the settings ReadState looks for: the keys of a partial clone (the extension, and a
// remote that is a promisor) and the directory git takes its hooks from. Keys are matched in their
// lower-case form.
const stateKeys = `^(extensions\.partialclone|remote\..*\.promisor|core\.hookspath|hook\..*\.event|hook\..*\.command)$`

// stateConfig is what readStateConfig found.
type stateConfig struct {
	partial bool
	// hooksPath is the value of core.hooksPath git would use if the executor did not replace it: the last
	// value of any scope but the command line's (the executor writes its own there, an empty directory, so
	// the value in force in this process says nothing about the hooks the repository has). A key with no
	// value is hooksUnknown, which never keeps an earlier value.
	hooksPath string
	hooks     hooksSetting
	// hooksScope is the scope of the value of core.hooksPath that is in force (system, global, local, worktree): the
	// user's own files are not the repository's text.
	hooksScope string
	// hookValues are the `<key>=<value>` entries of the hook.<name>.command and .event keys of every scope but the
	// command line's. They exist to be hashed into the fingerprint and are never kept past it: the value of a
	// command is the repository's own text.
	hookValues []string
	// configured are the names of the hooks of the configuration that name an event a commit starts, in the order
	// of the configuration, each once (git 2.54 or later runs them; an older git ignores the keys).
	configured []string
}

// configuredHooks is how many hooks of the configuration a commit would start, and the name of the first. They are
// counted unless the git that runs is known to be older than 2.54, which ignores `hook.<name>.event`.
func (c stateConfig) configuredHooks(ctx context.Context) (int, string) {
	if len(c.configured) == 0 {
		return 0, ""
	}
	if v, err := gitexec.Version(ctx); err == nil && v.Less(gitversion.Version{Major: 2, Minor: 54}) {
		return 0, ""
	}
	return len(c.configured), c.configured[0]
}

func readStateConfig(ctx context.Context, repo string) (stateConfig, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "--show-scope", "-z"}, Revs: []string{stateKeys}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // no key matches
		return stateConfig{}, nil
	}
	if err != nil {
		return stateConfig{}, err
	}
	return parseStateConfig(res.Stdout)
}

// parseStateConfig reads the output of `config --get-regexp --show-scope -z` for stateKeys.
func parseStateConfig(out string) (stateConfig, error) {
	// with --show-scope and -z each entry is "<scope> NUL <key> LF <value> NUL"
	fields := strings.Split(out, "\x00")
	fields = fields[:len(fields)-1]
	if len(fields)%2 != 0 {
		return stateConfig{}, ErrUnexpectedOutput
	}
	var c stateConfig
	for i := 0; i < len(fields); i += 2 {
		scope, entry := fields[i], fields[i+1]
		key, value, hasValue := strings.Cut(entry, "\n")
		switch {
		case key == "":
		case strings.HasPrefix(key, "hook.") && strings.HasSuffix(key, ".event"):
			name := strings.TrimSuffix(strings.TrimPrefix(key, "hook."), ".event")
			if scope != "command" {
				c.hookValues = append(c.hookValues, entry)
			}
			if scope != "command" && name != "" && startsForACommit(value, hasValue) && !slices.Contains(c.configured, name) {
				c.configured = append(c.configured, name)
			}
		case strings.HasPrefix(key, "hook.") && strings.HasSuffix(key, ".command"):
			// only hashed: a command is no event, and is never taken for a key of a partial clone
			if scope != "command" {
				c.hookValues = append(c.hookValues, entry)
			}
		case key == "core.hookspath":
			switch {
			case scope == "command":
			case hasValue:
				c.hooksPath, c.hooks, c.hooksScope = value, hooksSet, scope
			default:
				c.hooksPath, c.hooks, c.hooksScope = "", hooksUnknown, scope
			}
		case strings.HasPrefix(key, "extensions."):
			c.partial = true
		case !hasValue || isTrue(value):
			c.partial = true
		}
	}
	return c, nil
}

// startsForACommit says a hook of the configuration may run for a commit, from the event it names. Only an event git is
// known to run for something else (a push, a merge, a checkout...) is left out; the events of a commit, an event written
// in another case, one git added since, an empty one and a key with no value all count (fail closed: a commit runs the
// hooks, and a hook nobody could read is not one that does not run).
func startsForACommit(event string, hasValue bool) bool {
	if !hasValue {
		return true
	}
	return !otherHookEvents[strings.ToLower(strings.TrimSpace(event))]
}

// isTrue reads a boolean value of git's configuration.
func isTrue(v string) bool {
	switch strings.ToLower(v) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// ReadCommitHooks is ReadState's reading of the hooks a commit would start, made again right before a commit: one
// `rev-parse` for the directories and one `config`, at most three processes, and the same answer.
func ReadCommitHooks(ctx context.Context, repo string) (CommitHooks, error) {
	s, err := doState(ctx, repo)
	if err != nil {
		return CommitHooks{}, fail("commit hooks", err)
	}
	return s.CommitHooks, nil
}

// LazyFetchRisk reports whether a read of this repository on this git may download a missing
// object: a partial clone on a git older than 2.44, which has no GIT_NO_LAZY_FETCH (the
// executor sets it, and an older git ignores it). A version that could not be read is the old
// one. The caller gives the result to ReadDiff, which then refuses with ErrWouldFetch.
func LazyFetchRisk(s RepoState, v gitversion.Version) bool {
	return s.Partial && v.Less(gitversion.Version{Major: 2, Minor: 44})
}
