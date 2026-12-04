package kind

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engineguard"
)

// toolBinary is the name of the cluster tool, found on PATH: data, the one word of the tool
// outside tests. This file is the only one that starts it (guard G2); a process it starts is
// stopped by the context it was started with and by nothing else (guard G6), and on Windows its
// descendants by the job object it runs in (runner_windows.go, the one other named site).
const toolBinary = "kind"

const (
	// waitDelay bounds how long Run waits for the pipes after the process was killed: the
	// tool starts children (`docker exec ... kubeadm`) and a grandchild that keeps a pipe
	// open would hold Wait otherwise. It signals nothing.
	waitDelay = 5 * time.Second

	// stdoutCap bounds what is kept of stdout; stderr keeps its head and its tail, because
	// the cause of a failure of kubeadm is at the end of a long text.
	stdoutCap  = 1 << 20
	stderrHead = 64 << 10
	stderrTail = 64 << 10
)

// invocation is one run of the tool.
type invocation struct {
	Op   cluster.Operation // for the log and the error
	Args []string          // after the binary; built by argv.go only
	// Stdin is what the tool reads on its standard input; nil gives it an empty one. Only Create
	// sets it: it hands the native configuration to the tool this way (`--config -`).
	Stdin []byte
}

// outcome is what a run produced, bounded.
type outcome struct {
	Stdout []byte // at most stdoutCap
	Stderr []byte // head and tail, joined by one marker line when cut
	// Truncated is true when stdout or stderr was cut. The read side reads StdoutCut; the
	// classification of a creation (classifyFailure) reads Truncated, since a cut stderr may have
	// lost the line that decides the class.
	Truncated bool
	StdoutCut bool // stdout was cut: what it lists is incomplete
	ExitCode  int
	// Started is true once the process was launched, whatever became of it: it exits, it is killed
	// by its context, the call returns the error of an ended context. A context that had ended at
	// the entry, and a tool that is not on PATH, leave it false. Create reads it to tell a tool
	// killed while it worked (nodes may exist) from one that never ran. Reading cmd.Process is no
	// signal: guard G6 is untouched.
	Started bool
}

// toolRunner starts the tool.
type toolRunner interface {
	// LookPath finds the tool on PATH.
	LookPath() (string, error)
	// Run starts the tool with exactly env as its environment and waits for it. A tool that
	// exits with a code other than 0 is not an error here: the code is in the outcome. An
	// error is a tool that could not be started or waited for, or the end of ctx.
	Run(ctx context.Context, env []string, inv invocation) (outcome, error)
}

type execRunner struct{}

// runner is swapped by tests, never by production: tests that swap it do not run in parallel.
var runner toolRunner = execRunner{}

// commandContext is the seam of the cancellation test, which starts a helper process in
// place of the tool. It builds the command with exec.CommandContext: a cancel kills the
// process (the case measured by OC-58, section 3) and nothing else stops it.
var commandContext = func(ctx context.Context, _ string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, toolBinary, args...) //nolint:gosec // toolBinary is a constant; the argv comes from argv.go
}

// LookPath finds the tool on PATH, as the guard of the real engine requires (G1).
func (execRunner) LookPath() (string, error) {
	engineguard.Check("LookPath", toolBinary)
	return exec.LookPath(toolBinary)
}

// Run starts the tool. The child gets env and nothing of DevDesk's own environment. A process that exited
// by itself answers its exit code with a nil error even when ctx ended since; a process the context killed
// answers the error of the context, with Started set.
func (execRunner) Run(ctx context.Context, env []string, inv invocation) (outcome, error) {
	engineguard.Check("Run", toolBinary)
	if err := ctx.Err(); err != nil {
		return outcome{}, err
	}
	if env == nil {
		env = []string{} // a nil Env would hand the child the whole environment of DevDesk
	}
	// cmdCtx is what the command is built with. Where a job object stops the descendants (Windows) it is a
	// context the caller's cancellation does not reach on its own: the job is ended first, with the code Run
	// reads as "killed by the context", and only then is cmdCtx cancelled, so exec.CommandContext finds the
	// process gone and never wins the race that would leave an ambiguous exit code (OC-87f, DEVDESK-985).
	cmdCtx, endCmd := commandScope(ctx)
	defer endCmd()
	cmd := commandContext(cmdCtx, toolBinary, inv.Args...)
	cmd.Env = env
	cmd.WaitDelay = waitDelay
	if inv.Stdin != nil {
		cmd.Stdin = bytes.NewReader(inv.Stdin)
	}
	stdout := &capWriter{limit: stdoutCap}
	stderr := &headTailWriter{}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	job, startErr := startInJob(cmd)
	if startErr != nil {
		if cmd.Process != nil {
			// Started and never placed: it is still suspended (a failed resume resumes nothing) and ran nothing. The context of the command ends
			// it (the one mechanism) and it is waited for, so no process is left behind. Not a run: Started
			// stays false, a creation is not compensated for a tool that never executed.
			endCmd()
			_ = cmd.Wait()
		}
		return outcome{}, startErr
	}
	// The end of the context ends the whole tree, then the command; the end of the run closes the job too,
	// so a child the tool left behind (a `docker logs -f`) does not outlive a normal exit.
	stop := context.AfterFunc(ctx, func() {
		closeJob(job, true)
		endCmd()
	})
	runErr := cmd.Wait()
	stop()
	closeJob(job, false)
	out := outcome{
		Stdout: stdout.buf, Stderr: stderr.bytes(),
		StdoutCut: stdout.cut, Truncated: stdout.cut || stderr.cut(),
		Started: cmd.Process != nil,
	}
	// A process that exited by itself reports its exit code, whatever the context says afterwards: the
	// context killed nothing, and a failure the tool reported is its own. Only a process the context
	// killed (signalled, or ended by the job object with its own code on Windows, where Exited() is true
	// for every ended process), or one that ended 0 when the context was over, is the error of the context.
	var exit *exec.ExitError
	if errors.As(runErr, &exit) && endedByItself(exit, job) {
		out.ExitCode = exit.ExitCode()
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if exit != nil {
		out.ExitCode = exit.ExitCode()
		return out, nil
	}
	return out, runErr
}

// capWriter keeps the first limit bytes and drops the rest. It always reports the whole
// write as done, so the tool never meets a broken pipe because of the cap.
type capWriter struct {
	buf   []byte
	limit int
	cut   bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	if room := w.limit - len(w.buf); n > room {
		w.cut = true
		p = p[:room]
	}
	w.buf = append(w.buf, p...)
	return n, nil
}

// headTailWriter keeps the first stderrHead bytes and the last stderrTail bytes.
type headTailWriter struct {
	head    []byte
	tail    []byte
	dropped int // bytes between the head and the tail that are not kept
}

func (w *headTailWriter) Write(p []byte) (int, error) {
	written := len(p)
	if room := stderrHead - len(w.head); room > 0 {
		take := min(room, len(p))
		w.head = append(w.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return written, nil
	}
	w.tail = append(w.tail, p...)
	if len(w.tail) > 2*stderrTail { // trimmed in chunks, so the cost stays linear
		w.trim(len(w.tail) - stderrTail)
	}
	return written, nil
}

// trim drops the first n bytes of the tail.
func (w *headTailWriter) trim(n int) {
	w.dropped += n
	w.tail = append(w.tail[:0], w.tail[n:]...)
}

func (w *headTailWriter) cut() bool {
	return w.dropped > 0 || len(w.tail) > stderrTail
}

// bytes is the head, then one line that says how much was left out, then the tail.
func (w *headTailWriter) bytes() []byte {
	if len(w.tail) > stderrTail {
		w.trim(len(w.tail) - stderrTail)
	}
	out := make([]byte, 0, len(w.head)+len(w.tail)+64)
	out = append(out, w.head...)
	if w.dropped == 0 {
		return append(out, w.tail...)
	}
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	out = append(out, "[output cut: "+strconv.Itoa(w.dropped)+" bytes omitted]\n"...)
	return append(out, w.tail...)
}
