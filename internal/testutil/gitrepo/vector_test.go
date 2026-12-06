package gitrepo

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The vectors the traps cover, as the list the story names. A vector missing from
// Vectors() fails here, so a trap cannot be dropped without saying so.
func TestVectorsCoverTheExecutionVectorsOfGit(t *testing.T) {
	want := []string{
		"core.fsmonitor", "core.hooksPath", "diff.external", "diff.<driver>.textconv",
		"diff.<driver>.command",
		"filter.<x>.clean", "filter.<x>.smudge", "filter.<x>.process",
		"gpg.program", "gpg.ssh.program", "credential.helper", "core.pager", "core.sshCommand",
		"remote.<r>.uploadpack", "remote.<r>.receivepack",
		"hook:pre-commit", "hook:post-checkout", "hook:post-merge", "hook:pre-push", "hook:reference-transaction", "hook:post-index-change",
		"core.alternateRefsCommand", "core.askPass", "core.gitProxy", "protocol.ext", "tar.<format>.command",
		"hook.<name>.command",
	}
	var got []string
	for _, v := range Vectors() {
		got = append(got, string(v))
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("no trap for the vector %q (have %v)", w, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("Vectors() has %d entries, the test lists %d: add the new one above", len(got), len(want))
	}
}

// A trap armed on a repository runs nothing (the harness's own commands never fire
// it), and the raw git command that triggers it writes the sentinel. Without the
// second half a test that says "nothing ran" would pass for the wrong reason: the
// trap could be dead. Every vector, once.
func TestEveryTrapIsArmedAndFiresOnRawGit(t *testing.T) {
	for _, v := range Vectors() {
		t.Run(string(v), func(t *testing.T) {
			r := New(t)
			tr := r.Arm(v)
			tr.NoSentinel(t)
			res := tr.Fire()
			tr.SentinelExists(t)
			if len(tr.Calls()) == 0 {
				t.Errorf("the sentinel exists but recorded no call; the command answered %+v", res)
			}
		})
	}
}

// The trap of a configuration key also fires when git reads the key from a file the
// configuration includes, plain or conditional: a defence that overrides the key
// must not care where the key was written.
func TestATrapFiresThroughAnIncludedFile(t *testing.T) {
	for name, opt := range map[string]ArmOption{"include": ViaInclude(), "includeIf": ViaIncludeIf()} {
		for _, v := range []Vector{FSMonitor, CredentialHelper, SSHCommand, FilterClean} {
			t.Run(name+"/"+string(v), func(t *testing.T) {
				r := New(t)
				tr := r.Arm(v, opt)
				tr.NoSentinel(t)
				if got := r.Git("config", "--local", "--list"); strings.Contains(got, tr.Script()) {
					t.Fatalf("the key is in .git/config itself, not in the included file:\n%s", got)
				}
				tr.Fire()
				tr.SentinelExists(t)
			})
		}
	}
}

// Two traps armed on one repository have two sentinels: firing one says nothing of the
// other.
func TestTrapsOfOneRepositoryDoNotShareASentinel(t *testing.T) {
	r := New(t)
	a, b := r.Arm(FSMonitor), r.Arm(HookReferenceTransaction)
	a.Fire()
	a.SentinelExists(t)
	b.NoSentinel(t)
	b.Fire()
	b.SentinelExists(t)
}

// Reset forgets what ran, so one armed repository serves a raw positive control and then
// the command under test.
func TestResetForgetsTheCalls(t *testing.T) {
	r := New(t)
	tr := r.Arm(FSMonitor)
	tr.Fire()
	tr.SentinelExists(t)
	tr.Reset()
	tr.NoSentinel(t)
	tr.Fire()
	tr.SentinelExists(t)
}

// A trap names what ran: the hook, the program and its arguments, so a failure says which
// vector fired.
func TestCallsNameWhatRan(t *testing.T) {
	r := New(t)
	tr := r.Arm(HookPostCheckout)
	tr.Fire()
	calls := strings.Join(tr.Calls(), "\n")
	if !strings.Contains(calls, "post-checkout") {
		t.Errorf("calls = %q, want the hook's name", calls)
	}
}

// The assertions report through the *testing.TB they are given, with the name of the
// vector, and need no path.
func TestSentinelAssertionsFail(t *testing.T) {
	r := New(t)
	tr := r.Arm(FSMonitor)

	rec := &failRecorder{TB: t}
	tr.SentinelExists(rec)
	if !rec.failed || !strings.Contains(rec.msg, "core.fsmonitor") {
		t.Errorf("SentinelExists must fail for a trap that did not fire, naming it: failed=%v %q", rec.failed, rec.msg)
	}

	tr.Fire()
	rec = &failRecorder{TB: t}
	tr.NoSentinel(rec)
	if !rec.failed || !strings.Contains(rec.msg, "core.fsmonitor") {
		t.Errorf("NoSentinel must fail for a trap that fired, naming it: failed=%v %q", rec.failed, rec.msg)
	}

	rec = &failRecorder{TB: t}
	tr.SentinelExists(rec)
	tr.Reset()
	tr.NoSentinel(rec)
	if rec.failed {
		t.Errorf("the right assertions must pass: %q", rec.msg)
	}
}

// failRecorder is a testing.TB that records a failure instead of ending the test.
type failRecorder struct {
	testing.TB
	failed bool
	msg    string
}

func (r *failRecorder) Helper() {}
func (r *failRecorder) Errorf(format string, args ...any) {
	r.failed = true
	r.msg += fmt.Sprintf(format, args...)
}
func (r *failRecorder) Fatalf(format string, args ...any) {
	r.failed = true
	r.msg += fmt.Sprintf(format, args...)
}

// A sentinel needs a shell-safe path: the path goes into configuration values a shell reads.
func TestSentinelPathsAreShellSafe(t *testing.T) {
	for path, safe := range map[string]bool{
		"/tmp/TestX/001":          true,
		"/var/folders/ab/c_d/T/x": true,
		"/tmp/with space/x":       false,
		"/tmp/it's/x":             false,
		"/tmp/$HOME/x":            false,
		"/tmp/back`tick/x":        false,
		`C:\Users\x\AppData\Temp`: false,
		"/tmp/semi;colon/x":       false,
		"/tmp/new\nline":          false,
		"/tmp/a-b_c.d+e/f":        true,
	} {
		if got := shellSafe(path); got != safe {
			t.Errorf("shellSafe(%q) = %v, want %v", path, got, safe)
		}
	}
}

// On Windows no trap is armed: the scripts are POSIX shell, and what the shell of Git for
// Windows does with each vector is not measured. The reason is written, never dropped.
func TestWindowsIsSkippedWithAReasonForEveryVector(t *testing.T) {
	for _, v := range Vectors() {
		if reason := unsupportedOn("windows", v); reason == "" {
			t.Errorf("%s: no reason written for Windows", v)
		}
		if reason := unsupportedOn("darwin", v); v != CorePager && reason != "" {
			t.Errorf("%s: skipped on darwin: %s", v, reason)
		}
	}
	if reason := unsupportedOn("linux", CorePager); reason != "" {
		t.Errorf("the pager trap must run on Linux: %s", reason)
	}
	if reason := unsupportedOn("darwin", CorePager); reason == "" {
		t.Errorf("the pager trap needs the pseudo-terminal helper, which is Linux only: a reason is required")
	}
}

// The scripts leave the repository alone: arming a vector must not touch the files git
// tracks beyond what the vector needs, and a sentinel is never inside the repository.
func TestTheSentinelLivesOutsideTheRepository(t *testing.T) {
	r := New(t)
	tr := r.Arm(FSMonitor)
	rel, err := filepath.Rel(r.Root, tr.Script())
	if err == nil && !strings.HasPrefix(rel, "..") {
		t.Errorf("the script %s is inside the repository %s", tr.Script(), r.Root)
	}
	if _, err := os.Stat(tr.Script()); err != nil {
		t.Errorf("the script does not exist: %v", err)
	}
}
