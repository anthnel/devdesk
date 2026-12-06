package gitexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/anthnel/devdesk/internal/gitversion"
)

// The executor works on a git it knows the version of, and from the minimum on. A git older than
// 2.31 ignores GIT_CONFIG_COUNT, the way the settings of every profile reach it, and one older
// than 2.32 ignores GIT_CONFIG_GLOBAL and GIT_CONFIG_SYSTEM, the way the user's files are cut off
// from a command: on such a git a command would start with none of its hardening, with no error
// to say so. So Run refuses (ErrGitTooOld) below gitversion.Minimum, the one constant of that
// floor, and refuses as well when it cannot tell (ErrGitVersionUnreadable), whatever the profile:
// a read is what a hook, a filter driver or a file system monitor of the repository would run
// under, as much as a write.

var (
	// ErrGitVersionUnreadable is returned when the version of git is neither in the Spec nor
	// readable from `git --version` (git cannot be started, or says something that is not a
	// version): nothing of the command was run. The text names nothing git said.
	ErrGitVersionUnreadable = errors.New("gitexec: the version of git could not be read")
)

// ErrGitTooOld is returned when git is older than gitversion.Minimum: nothing of the command
// was run. The text is fixed apart from the two versions.
type ErrGitTooOld struct {
	// Have is the version of git that was found.
	Have gitversion.Version
}

func (e ErrGitTooOld) Error() string {
	return fmt.Sprintf("gitexec: git %s is too old: git %s or later is needed", e.Have, gitversion.Minimum.MajorMinor())
}

// ErrUnsupportedByGit is returned when a form of the Spec (a subcommand or an option of the
// lists) was added by a git newer than the one that is there: nothing of the command was run,
// and the Spec itself is fine. A view greys what it cannot do on this git and says which version
// it needs. It is not an ErrInvalidSpec. Form is written by the code (rules.go), never by a
// repository, and the text holds nothing else.
type ErrUnsupportedByGit struct {
	// Form is the subcommand, or the subcommand and the option: "worktree list -z".
	Form string
	// Needs is the release that added the form and Have the version of git that was found.
	Needs, Have gitversion.Version
}

func (e ErrUnsupportedByGit) Error() string {
	return fmt.Sprintf("gitexec: %s needs git %s or later (this git is %s)", e.Form, e.Needs.MajorMinor(), e.Have)
}

// requiredVersion is the newest version the forms of a command ask for: its subcommand's and
// each option's, with the form that asks for it (the subcommand, then the first option of the
// newest date). The zero version means the minimum is enough.
func requiredVersion(sub string, r subRule, names []string) (need gitversion.Version, form string) {
	need, form = r.since, sub
	for _, name := range names {
		if spec, ok := r.opts[name]; ok && need.Less(spec.since) {
			need, form = spec.since, sub+" "+name
		}
	}
	return need, form
}

// requires is requiredVersion of a Spec that validate accepted.
func (s Spec) requires() (gitversion.Version, string) {
	sub, _ := cleanSub(s.Sub)
	r := rules[s.Profile][sub]
	names := make([]string, 0, len(s.Opts))
	for _, o := range s.Opts {
		if name, err := checkOpt(r, o); err == nil {
			names = append(names, name)
		}
	}
	return requiredVersion(sub, r, names)
}

// Version is the version of the git DevDesk runs: the answer of `git --version`, asked once per
// binary and kept (see probeVersion). It is the one source the executor judges on, and what a
// caller that wants the version (the availability of the view, gitread.LazyFetchRisk) reads. A
// version below gitversion.Minimum is returned as it is: refusing it is Run's. An error is
// ErrGitVersionUnreadable, the cancellation of ctx, or its deadline.
func Version(ctx context.Context) (gitversion.Version, error) { return probeVersion(ctx) }

// checkFloor refuses a git older than the minimum, or one whose version cannot be read, and
// returns the version otherwise. It is the whole check of the entry points that are not a Run
// (Locate, Init, Clone), which set the same switches up. The version is never an input: no
// field of a Spec says which git runs, since a caller that is wrong, stale or lying would then
// disarm the floor and the dating of the forms.
func checkFloor(ctx context.Context) (gitversion.Version, error) {
	have, err := probeVersion(ctx)
	if err != nil {
		return have, deadline(ctx, err)
	}
	if have.TooOld() {
		return have, ErrGitTooOld{Have: have}
	}
	return have, nil
}

// judge refuses a git that is too old for a form of the Spec, once the floor is checked.
func (s Spec) judge(have gitversion.Version) error {
	if need, form := s.requires(); have.Less(need) {
		return ErrUnsupportedByGit{Form: form, Needs: need, Have: have}
	}
	return nil
}

const (
	// maxVersionOutput is more than any build of git says about itself.
	maxVersionOutput = 4 << 10
)

// probeTimeout bounds `git --version`, whatever the callers waiting for it. A variable only so a
// test can shorten it.
var probeTimeout = 10 * time.Second

// probeFlight is a `git --version` that is running. Every caller that finds the answer missing for
// the binary it is about to ask joins the flight of that binary instead of starting a process.
type probeFlight struct {
	done chan struct{} // closed once have and err are set
	have gitversion.Version
	err  error
	// waiters is the number of callers on this flight, the one that started it included, under
	// versions' lock. Only the tests read it, to know every caller has joined.
	waiters int
}

// versions remembers what `git --version` said, per binary: the path git resolves to, its size
// and its date, so a git replaced on the disk is asked again. Only a version that was read is
// kept, never a failure. The map is small (a process uses one git, a test a few). flying holds
// the probes under way, one per binary: the first opening of the git view asks for the floor from
// several reads at once, and they share one process.
var versions = struct {
	sync.Mutex
	m      map[string]gitversion.Version
	flying map[string]*probeFlight
}{m: map[string]gitversion.Version{}, flying: map[string]*probeFlight{}}

// forgetVersions empties the memory of the probe: the seam of the tests. A probe under way is not
// stopped; a test waits for it first (settleProbes).
func forgetVersions() {
	versions.Lock()
	defer versions.Unlock()
	clear(versions.m)
}

// probeVersion asks git for its version, once per binary. It starts git through gitCommand like
// every other command (so the one place that names the program stays the one place), in a
// directory of no repository and with the environment of a read, and reads the answer with
// gitversion.Parse, which refuses what it cannot read with certainty.
//
// Callers that ask while the answer is not known yet share ONE process per binary. That process
// runs under a context of its own, detached from every caller and bounded by probeTimeout, so no
// caller's cancellation can stop it or fail the others; each caller waits on its own context and,
// when that ends, returns its error and leaves the probe and what it caches alone. A failure is
// handed to every caller waiting on that probe and is not kept: the next caller asks again.
func probeVersion(ctx context.Context) (gitversion.Version, error) {
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeTimeout)
	cmd := gitCommand(runCtx, "--version")
	key := binaryKey(cmd)
	versions.Lock()
	if known, ok := versions.m[key]; ok {
		versions.Unlock()
		cancel()
		return known, nil
	}
	if err := ctx.Err(); err != nil {
		versions.Unlock()
		cancel()
		return gitversion.Version{}, err
	}
	f, joined := versions.flying[key]
	if !joined {
		f = &probeFlight{done: make(chan struct{})}
		versions.flying[key] = f
	}
	f.waiters++
	versions.Unlock()
	if joined {
		cancel()
	} else {
		go runProbe(key, f, runCtx, cancel, cmd, environment(os.Environ(), Read, nil, ""))
	}
	select {
	case <-f.done:
		if f.err != nil && ctx.Err() != nil {
			return gitversion.Version{}, ctx.Err()
		}
		return f.have, f.err
	case <-ctx.Done():
		return gitversion.Version{}, ctx.Err()
	}
}

// probeRead is readVersion, a seam of the tests (a test makes the probe panic or hold it).
var probeRead = readVersion

// runProbe starts the process of a flight, keeps a version that was read and ends the flight. The
// flight always ends, even when the probe panics: the waiters are answered with the refusal of an
// unreadable version, as for any probe that fails, and the binary survives.
func runProbe(key string, f *probeFlight, runCtx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, env []string) {
	defer cancel()
	defer func() {
		if recover() != nil {
			f.have, f.err = gitversion.Version{}, ErrGitVersionUnreadable
		}
		versions.Lock()
		if f.err == nil {
			versions.m[key] = f.have
		}
		delete(versions.flying, key)
		versions.Unlock()
		close(f.done)
	}()
	f.have, f.err = probeRead(runCtx, cancel, cmd, env)
}

// readVersion runs `git --version` and parses what it said.
func readVersion(runCtx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, env []string) (gitversion.Version, error) {
	out, _, _, err := executeCmd(runCtx, cancel, cmd, os.TempDir(), env, nil, maxVersionOutput)
	if err != nil {
		return gitversion.Version{}, ErrGitVersionUnreadable
	}
	have, perr := gitversion.Parse(out)
	if perr != nil {
		return gitversion.Version{}, ErrGitVersionUnreadable
	}
	return have, nil
}

// binaryKey names the git a command would start: its resolved path, size and date.
func binaryKey(cmd *exec.Cmd) string {
	var b strings.Builder
	b.WriteString(cmd.Path)
	if fi, err := os.Stat(cmd.Path); err == nil {
		fmt.Fprintf(&b, "|%d|%d", fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}
