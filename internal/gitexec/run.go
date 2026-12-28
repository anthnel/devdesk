// Package gitexec is the one place DevDesk starts git. A command is a Spec: a repository,
// a profile that says what the command may do, and an argv built from separate parts, so
// no value that came from a repository (a branch, a tag, a file name) can become an
// option, and no setting of the repository (a hook, a filter, a program named in its
// configuration) can run a program of its choosing. The profiles are Read, WriteLocal,
// Network and Commit; docs/architecture/git-graph.md lists what each switches off and
// what it leaves. Three functions start git where there is no repository at the top to run
// a Spec in: Locate finds the repository a directory belongs to, Init makes an empty
// directory one, and Clone makes one from a remote.
//
// The package is a leaf: it imports nothing of DevDesk but the log redaction and the
// run-time guard of the tests (rootguard, itself a leaf).
package gitexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec/rootguard"
	"github.com/anthnel/devdesk/internal/logredact"
)

// Run starts the command a Spec describes, waits for it and returns what it wrote. The
// whole of Run (the checks of the repository included) is bounded by the Spec's timeout
// and by ctx. An error before the command started wraps ErrInvalidSpec or
// ErrWrongRepository, or is one of the refusals of the version of git: ErrGitTooOld,
// ErrGitVersionUnreadable and ErrUnsupportedByGit (version.go); a command that ran and failed
// is an *ExitError, with the Result.
func Run(ctx context.Context, s Spec) (Result, error) {
	started := time.Now()
	var launched launches
	res, err := run(ctx, s, &launched)
	res.Elapsed = time.Since(started)
	res.Processes = int(launched.n.Load())
	return res, err
}

// launches counts the git processes one Run starts for its repository: the check of the
// repository, the reading of its configuration when the form needs it, the question about a
// remote's URL when a token is sent, and the command. The probe of the version of git is not
// one of them: it is shared by every Run and kept (version.go).
type launches struct{ n atomic.Int64 }

type launchesKey struct{}

// countLaunch records one process started under ctx, when ctx carries a counter.
func countLaunch(ctx context.Context) {
	if l, ok := ctx.Value(launchesKey{}).(*launches); ok {
		l.n.Add(1)
	}
}

func run(ctx context.Context, s Spec, launched *launches) (Result, error) {
	if err := s.validate(); err != nil {
		return Result{}, err
	}
	// In a test binary, a repository the harness did not make panics here, before any process
	// starts (GX-2); outside one this is a no-op.
	rootguard.Check(s.Repo)
	// a context that already ended starts nothing, and is not mistaken for a git that is too old
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	timeout := s.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout(s.Profile)
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	maxOut := s.MaxOut
	if maxOut == 0 {
		maxOut = DefaultMaxOut
	}

	// What the command runs on is known before anything of it starts: the settings of every
	// profile reach a git of 2.32 or later only (version.go).
	have, err := checkFloor(ctx)
	if err != nil {
		return Result{}, err
	}
	if err := s.judge(have); err != nil {
		return Result{}, err
	}

	// from here the processes are counted: the probe of the version above is not one of them
	ctx = context.WithValue(ctx, launchesKey{}, launched)
	hooks, err := emptyHooksDir()
	if err != nil {
		return Result{}, err
	}
	base := os.Environ()
	// The checks of the repository and the reading of its configuration run under the Read
	// profile's switches without the filter drivers (they are not known yet): they start
	// no program of the repository, since `rev-parse` and `config` run none.
	bootstrap := environment(base, Read, mustProfileConfig(Read, hooks, nil), "")
	if err := verifyRepo(ctx, s.Repo, bootstrap); err != nil {
		return Result{}, deadline(ctx, err)
	}
	sub, _ := cleanSub(s.Sub)
	var entries []configEntry
	if listsConfig(s.Profile, sub) {
		if entries, err = readConfig(ctx, s.Repo, bootstrap); err != nil {
			return Result{}, deadline(ctx, err)
		}
	}
	if err := checkNetwork(s, entries); err != nil {
		return Result{}, err
	}
	cfg, ssh := profileConfig(s.Profile, hooks, entries)
	cfg = withTwohead(cfg, have)
	cfg = append(cfg, subcommandConfig(sub)...)
	withheld, tokenSent := false, false
	if s.Token != "" {
		// the remote is asked about under the switches of the profile, without the token
		probe := environment(base, s.Profile, cfg, ssh)
		set, w, err := tokenFor(ctx, s.Repo, probe, entries, s.Revs, s.Token, tokenOrigin(s))
		if err != nil {
			return Result{}, deadline(ctx, err)
		}
		withheld = w
		cfg = append(cfg, set...)
		tokenSent = set != nil
	}
	env := environment(base, s.Profile, cfg, ssh)
	if s.Profile == Network && sub == "push" {
		env = withoutFileProtocol(env)
	}
	if s.Profile == WriteLocal && sub == "stash push" {
		env = withoutLiteralPathspecs(env)
	}

	args := buildArgv(s)
	var trace string
	if s.Message != "" {
		// the message goes by a private file that exists for the length of the command, never by the argv or the
		// standard input (commit.go)
		path, remove, err := writeMessage(s.Repo, s.Message)
		if err != nil {
			return Result{}, err
		}
		defer remove()
		args = withMessageFile(args, path)
		if s.Profile == Commit {
			// the one place trace2 is switched on, and only for the commit: it says which hook ran and with what
			// code (trace2.go). The file is in the private directory of the message, which Run removes.
			trace = filepath.Join(filepath.Dir(path), traceFile)
			env = append(slices.Clone(env), traceVariable+"="+trace,
				traceConfigParams+"="+traceNoConfigParams, traceEnvVars+"="+traceNoEnvVars)
		}
	}
	out := execute2(ctx, s.Repo, env, s.Stdin, maxOut, args...)
	res := Result{Stdout: out.stdout, Stderr: maskStderr(out.stderr, append(slices.Clone(s.Revs), configURLs(entries, s.Revs)...)), ExitCode: out.code, TokenWithheld: withheld,
		WindowsHelper: namesWindowsHelper(s.Profile, entries), StderrDropped: out.dropped, CommandStarted: out.started}
	res.TokenRedirected = tokenRedirected(tokenSent, out.err, res.Stderr)
	if trace != "" && out.started {
		// git that never ran wrote no trace: its absence is not an incomplete reading
		res.Hooks, res.HooksIncomplete = readHookTrace(trace)
	}
	return finish(ctx, sub, res, out.err)
}

// finish turns what execute reported into the error of Run: the output cap, a descendant
// that kept the pipes (a success), the end of the context, or the failure of the command.
func finish(ctx context.Context, sub string, res Result, err error) (Result, error) {
	switch {
	case errors.Is(err, ErrOutputTooLarge):
		return res, err
	case errors.Is(err, errPipesHeld) && ctx.Err() == nil:
		res.PipesHeld = true
	case ctx.Err() != nil:
		return res, deadline(ctx, ctx.Err())
	case err != nil:
		return res, &ExitError{Sub: sub, Code: res.ExitCode, Detail: lastLine(res.Stderr), Signal: killedBy(err),
			TokenRedirected: res.TokenRedirected}
	}
	return res, nil
}

// mustProfileConfig is profileConfig for a caller that has no listing and wants no ssh
// command: the settings alone.
func mustProfileConfig(p Profile, hooks string, entries []configEntry) []kv {
	cfg, _ := profileConfig(p, hooks, entries)
	return cfg
}

// deadline names the timeout of Run's own context ErrTimeout and leaves a cancellation of
// the caller's context as it is.
func deadline(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrTimeout
	}
	return err
}

// readConfig lists the configuration git applies to the repository, scope by scope.
func readConfig(ctx context.Context, repo string, env []string) ([]configEntry, error) {
	out, _, _, err := execute(ctx, repo, env, nil, 4<<20, "config", "--list", "--show-scope", "-z")
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("gitexec: cannot read the configuration of the repository")
	}
	return parseConfigList(out)
}

// gitCommand builds the command that starts git. It is the one place the program is named,
// and the seam of the tests of the process control, which start a helper process of their
// own in its place; a test never changes it to run another program on a repository.
var gitCommand = func(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "git", args...) //nolint:gosec // a constant program; the argv is built by buildArgv
}

// errPipesHeld is returned by execute for a command that exited with success while a
// descendant kept its output open past waitDelay: what was read is what git and the
// descendant had written by then.
var errPipesHeld = errors.New("gitexec: a descendant of the command kept its output open")

// execute starts git with the arguments and returns its output. A command that exits
// with a failure returns its code and a non-nil error; one that wrote more than maxOut is
// stopped and returns ErrOutputTooLarge. git runs in a process group of its own, with no
// terminal, and the end of ctx stops the whole group (process.go and its files).
func execute(ctx context.Context, dir string, env []string, stdin io.Reader, maxOut int64, args ...string) (stdout, stderr string, code int, err error) {
	o := execute2(ctx, dir, env, stdin, maxOut, args...)
	return o.stdout, o.stderr, o.code, o.err
}

// executed is what a command wrote and how it ended; dropped is the number of bytes of standard error kept in
// neither its head nor its tail.
type executed struct {
	stdout, stderr string
	dropped        int64
	code           int
	err            error
	// started says the process of the command was started (a program that could not be run was not).
	started bool
}

// execute2 is execute with the count of the standard error that was dropped.
func execute2(ctx context.Context, dir string, env []string, stdin io.Reader, maxOut int64, args ...string) executed {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	countLaunch(runCtx)
	return executeCmd2(runCtx, cancel, gitCommand(runCtx, args...), dir, env, stdin, maxOut)
}

// executeCmd is execute for a command gitCommand built on runCtx; cancel ends runCtx.
func executeCmd(runCtx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, dir string, env []string, stdin io.Reader, maxOut int64) (stdout, stderr string, code int, err error) {
	o := executeCmd2(runCtx, cancel, cmd, dir, env, stdin, maxOut)
	return o.stdout, o.stderr, o.code, o.err
}

func executeCmd2(runCtx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, dir string, env []string, stdin io.Reader, maxOut int64) (o executed) {
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.WaitDelay = waitDelay
	out := &capWriter{max: maxOut, stop: cancel}
	errw := newHeadTailWriter(maxStderr/2, maxStderr/2)
	cmd.Stdout, cmd.Stderr = out, errw
	group, err := startCommand(cmd)
	if err != nil {
		if cmd.Process != nil {
			// Started and never placed in its group (Windows: it is still suspended and ran
			// nothing): the context ends it and it is waited for, so none is left behind.
			cancel()
			_ = cmd.Wait()
		}
		return executed{code: -1, err: err}
	}
	stop := context.AfterFunc(runCtx, group.interrupt)
	err = cmd.Wait()
	stop()
	group.release()
	o = executed{stdout: out.buf.String(), stderr: errw.String(), dropped: errw.Dropped(), started: true}
	if out.exceeded {
		o.code, o.err = -1, ErrOutputTooLarge
		return o
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		o.err = errPipesHeld
		return o
	}
	if err != nil {
		o.code = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			o.code = ee.ExitCode()
		}
	}
	o.err = err
	return o
}

// killedBy is the signal that ended a command, in the words of the standard library, or "" when
// none did (the command exited, or could not be started). Go says "signal: broken pipe" for it,
// and the exit code of such a command is -1.
func killedBy(err error) string {
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != -1 {
		return ""
	}
	sig, _ := strings.CutPrefix(ee.Error(), "signal: ")
	if sig == ee.Error() {
		return ""
	}
	return sig
}

// capWriter keeps at most max bytes. Past it, it stops the command, since a command that
// talks past its allowance is not worth waiting for.
type capWriter struct {
	buf      bytes.Buffer
	max      int64
	stop     context.CancelFunc
	exceeded bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	room := w.max - int64(w.buf.Len())
	if int64(len(p)) <= room {
		return w.buf.Write(p)
	}
	if room > 0 {
		w.buf.Write(p[:room])
	}
	w.exceeded = true
	if w.stop != nil {
		w.stop()
	}
	return 0, ErrOutputTooLarge
}

// lastLine is the last non-empty line of git's standard error, fit to show.
func lastLine(stderr string) string {
	lines := strings.Split(strings.ReplaceAll(stderr, "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return logredact.Line(l)
		}
	}
	return ""
}
