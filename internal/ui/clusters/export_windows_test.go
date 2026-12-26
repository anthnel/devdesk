//go:build windows

package clusters

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// OC-87e: the lines `Y` copies for PowerShell and cmd, run in the real shells of the machine. NOT RUN YET on a
// Windows machine: this file is cross-compiled (GOOS=windows go vet) and runs for the first time in the job
// `Test (Windows)`, which is not required (D249). Each shell starts the test binary itself as a helper (the usual
// pattern of os/exec's own tests, no copy of the binary and no change of PATH), and the helper writes what
// the variable holds when it starts to a file, which the test reads back: the value the shell set is the one a
// program started from it sees. The shells are resolved by absolute path under %SystemRoot%\System32, except
// pwsh, which is skipped when it is not installed.

const (
	dumpKubeconfigEnv = "DEVDESK_TEST_DUMP_KUBECONFIG"
	dumpShellEnv      = "DEVDESK_TEST_DUMP_SHELL"
)

// TestExportDumpKubeconfig is the helper a shell starts: it writes the KUBECONFIG it inherited to the file the
// test named. Run on its own it does nothing.
func TestExportDumpKubeconfig(t *testing.T) {
	out := os.Getenv(dumpKubeconfigEnv)
	if out == "" {
		t.Skip("helper of the tests that run the lines in a shell")
	}
	if err := os.WriteFile(out, []byte(os.Getenv("KUBECONFIG")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestExportReportParentShell is the helper that says which shell it reads as its parent.
func TestExportReportParentShell(t *testing.T) {
	out := os.Getenv(dumpShellEnv)
	if out == "" {
		t.Skip("helper of the tests of the parent shell")
	}
	if err := os.WriteFile(out, []byte(strconv.Itoa(int(readParentShell()))), 0o600); err != nil {
		t.Fatal(err)
	}
}

func system32(t *testing.T, rel string) string {
	t.Helper()
	root := os.Getenv("SystemRoot")
	if root == "" {
		t.Skip("no SystemRoot: not a Windows environment this test can use")
	}
	path := filepath.Join(root, "System32", rel)
	if _, err := os.Stat(path); err != nil {
		t.Skipf("%s is not on this machine: %v", rel, err)
	}
	return path
}

// testShell is a shell of the machine and the way to run a line in it.
type testShell struct {
	kind shellKind
	exe  string
	run  func(t *testing.T, exe, line, helper string, env []string) error
}

// shellsOfTheMachine are the shells the lines are run in.
func shellsOfTheMachine(t *testing.T) map[string]testShell {
	t.Helper()
	out := map[string]testShell{
		"cmd":        {shellCmd, system32(t, "cmd.exe"), runInCmd},
		"powershell": {shellPowerShell, system32(t, `WindowsPowerShell\v1.0\powershell.exe`), runInPowerShell},
	}
	if pwsh, err := exec.LookPath("pwsh"); err == nil {
		out["pwsh"] = testShell{shellPowerShell, pwsh, runInPowerShell}
	} else {
		t.Logf("pwsh is not installed: its run is skipped (%v)", err)
	}
	return out
}

func runInPowerShell(t *testing.T, exe, line, helper string, env []string) error {
	t.Helper()
	script := line + "\n& '" + strings.ReplaceAll(helper, "'", "''") + "' '-test.run=^TestExportDumpKubeconfig$'\n"
	units := utf16.Encode([]rune(script))
	raw := make([]byte, 0, 2*len(units))
	for _, u := range units {
		raw = append(raw, byte(u), byte(u>>8))
	}
	cmd := exec.Command(exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(raw))
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("%s said: %s", filepath.Base(exe), out)
		return err
	}
	return nil
}

// runInCmd runs the line with the command line of cmd.exe written by hand: os/exec escapes a double quote as
// \", which cmd does not read.
func runInCmd(t *testing.T, exe, line, helper string, env []string) error {
	t.Helper()
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `"` + exe + `" /d /s /c "(` + line + `) & "` + helper + `" "-test.run=^TestExportDumpKubeconfig$""`,
	}
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("cmd said: %s", out)
		return err
	}
	return nil
}

// envWith is the environment of the machine without the names the test sets and without the ones a stale
// value would confuse, plus the entries given.
func envWith(set ...string) []string {
	drop := map[string]bool{
		"KUBECONFIG": true, "USERPROFILE": true,
		strings.ToUpper(dumpKubeconfigEnv): true, strings.ToUpper(dumpShellEnv): true,
	}
	for _, kv := range set {
		name, _, _ := strings.Cut(kv, "=")
		drop[strings.ToUpper(name)] = true
	}
	var out []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !drop[strings.ToUpper(name)] {
			out = append(out, kv)
		}
	}
	return append(out, set...)
}

// longPath expands a 8.3 name (the runner's temporary directory is one) to the long name the shells print.
func longPath(t *testing.T, p string) string {
	t.Helper()
	short, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	n, err := windows.GetLongPathName(short, nil, 0)
	if err != nil || n == 0 {
		return p
	}
	buf := make([]uint16, n)
	n, err = windows.GetLongPathName(short, &buf[0], n)
	if err != nil {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}

// weirdDedicatedPath is the dedicated path under a directory whose name holds what a profile folder may hold
// and the shells still read: an apostrophe, spaces, an accent, parentheses and a short-name tilde.
func weirdDedicatedPath(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(longPath(t, t.TempDir()), "Zoë O'Brien (Work) PROGRA~1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Skipf("this file system refuses the name: %v", err)
	}
	return filepath.Join(dir, ".kube", "devdesk-dev.yaml")
}

// dumpOf runs a line in a shell with env and returns the KUBECONFIG a program started after it sees.
func dumpOf(t *testing.T, name string, sh testShell, line string, env ...string) string {
	t.Helper()
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "dump.txt")
	if err := sh.run(t, sh.exe, line, helper, envWith(append(env, dumpKubeconfigEnv+"="+out)...)); err != nil {
		t.Fatalf("%s failed on the line %q: %v", name, line, err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("%s: the helper wrote nothing (the line may have stopped the shell): %v", name, err)
	}
	return string(got)
}

func TestTheOnlyLineSetsTheVariableToThePathInEveryShell(t *testing.T) {
	path := weirdDedicatedPath(t)
	for name, sh := range shellsOfTheMachine(t) {
		t.Run(name, func(t *testing.T) {
			line, verdict := shellLine(sh.kind, exportOnly, path)
			if verdict != pathOK {
				t.Fatalf("the path was refused: %d", verdict)
			}
			got := dumpOf(t, name, sh, line, "KUBECONFIG=stale;list", `USERPROFILE=C:\fake profile`)
			if got != path {
				t.Errorf("KUBECONFIG = %q, want %q", got, path)
			}
		})
	}
}

func TestTheAddLineAppendsToTheListOrToTheDefault(t *testing.T) {
	path := weirdDedicatedPath(t)
	const profile = `C:\fake profile`
	for name, sh := range shellsOfTheMachine(t) {
		line, verdict := shellLine(sh.kind, exportAdd, path)
		if verdict != pathOK {
			t.Fatalf("the path was refused: %d", verdict)
		}
		t.Run(name+" with a list", func(t *testing.T) {
			got := dumpOf(t, name, sh, line, `KUBECONFIG=C:\a.yaml;C:\b.yaml`, "USERPROFILE="+profile)
			if want := `C:\a.yaml;C:\b.yaml;` + path; got != want {
				t.Errorf("KUBECONFIG = %q, want %q", got, want)
			}
		})
		t.Run(name+" with no variable", func(t *testing.T) {
			got := dumpOf(t, name, sh, line, "USERPROFILE="+profile)
			if want := profile + `\.kube\config;` + path; got != want {
				t.Errorf("KUBECONFIG = %q, want %q: the default kubectl reads goes first", got, want)
			}
		})
		if sh.kind == shellPowerShell {
			// An empty value is false in PowerShell, so it falls back to the default as an unset one does.
			t.Run(name+" with an empty variable", func(t *testing.T) {
				got := dumpOf(t, name, sh, line, "KUBECONFIG=", "USERPROFILE="+profile)
				if want := profile + `\.kube\config;` + path; got != want {
					t.Errorf("KUBECONFIG = %q, want %q", got, want)
				}
			})
		}
	}
}

// A path with what either shell would read (a caret, a percent sign, an ampersand, a dollar) is refused before
// any shell is asked: the shell is only a guess, so the line is never run.
func TestAPathWithASpecialCharacterIsNeverRun(t *testing.T) {
	for _, name := range []string{"a^b", "a!b", "a%b%", "a&b", "a$b", "a;b", "a`b"} {
		path := filepath.Join(`C:\Users`, name, "devdesk-dev.yaml")
		for _, shell := range []shellKind{shellCmd, shellPowerShell} {
			if line, verdict := shellLine(shell, exportOnly, path); verdict == pathOK || line != "" {
				t.Errorf("shell %v accepted %q: %q", shell, path, line)
			}
		}
	}
}

// The parent of a process is read from the snapshot of the process list: a program started by cmd.exe reads
// cmd, one started by a PowerShell reads PowerShell, one started by the test binary reads an unknown shell.
func TestTheParentShellIsReadFromTheProcessSnapshot(t *testing.T) {
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T, start func(out string) *exec.Cmd) shellKind {
		t.Helper()
		out := filepath.Join(t.TempDir(), "shell.txt")
		cmd := start(out)
		cmd.Env = envWith(dumpShellEnv + "=" + out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		raw, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		return shellKind(n)
	}
	t.Run("started by the test binary", func(t *testing.T) {
		got := read(t, func(string) *exec.Cmd { return exec.Command(helper, "-test.run=^TestExportReportParentShell$") })
		if got != shellUnknown {
			t.Errorf("the parent is the test binary, read as %v", got)
		}
	})
	t.Run("started by cmd.exe", func(t *testing.T) {
		cmdExe := system32(t, "cmd.exe")
		got := read(t, func(string) *exec.Cmd {
			cmd := exec.Command(cmdExe)
			cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + cmdExe + `" /d /s /c ""` + helper + `" "-test.run=^TestExportReportParentShell$""`}
			return cmd
		})
		if got != shellCmd {
			t.Errorf("the parent is cmd.exe, read as %v", got)
		}
	})
	t.Run("started by PowerShell", func(t *testing.T) {
		ps := system32(t, `WindowsPowerShell\v1.0\powershell.exe`)
		got := read(t, func(string) *exec.Cmd {
			return exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command",
				"& '"+strings.ReplaceAll(helper, "'", "''")+"' '-test.run=^TestExportReportParentShell$'")
		})
		if got != shellPowerShell {
			t.Errorf("the parent is powershell.exe, read as %v", got)
		}
	})
}
