package clusters

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-87e: helpers of the tests of `Y` for PowerShell and cmd.

// pinExportToPOSIX keeps every other test of the package on the platform it was written for, even when the
// test binary itself runs on Windows (where the parent of the process was read when it started): TestMain
// calls it, and a test that wants a Windows shell asks for it with useShell or useWindows. Not an init, whose
// order against the Windows file's init would decide the result.
//
// A POSIX shell cannot be given a backslash (quotedPath refuses it: fish reads it between apostrophes), so on
// Windows the path of the dedicated kubeconfig is written with slashes, which it reads as well. On any other
// platform the conversion changes nothing.
func pinExportToPOSIX() {
	exportGOOS = "linux"
	parentShell = shellUnknown
	real := kubeconfigPathOf
	kubeconfigPathOf = func(home string, ref cluster.Name) (string, error) {
		path, err := real(home, ref)
		return filepath.ToSlash(path), err
	}
}

// winHome is the profile directory the tests that stand on Windows give the seam of the home.
const winHome = `C:\Users\dev`

// winPath is the dedicated kubeconfig of name under winHome, as a Windows machine would write it.
func winPath(name string) string { return winHome + `\.kube\devdesk-` + name + `.yaml` }

// useShell stands the export on a platform with a parent program, for one test.
func useShell(t *testing.T, goos string, parent shellKind) {
	t.Helper()
	previousGOOS, previousParent := exportGOOS, parentShell
	exportGOOS, parentShell = goos, parent
	t.Cleanup(func() { exportGOOS, parentShell = previousGOOS, previousParent })
}

// useWindows stands the export on Windows with the given parent shell, a home and a path as Windows spells
// them (the real cluster.KubeconfigPath refuses a home that is not absolute for the machine running the test),
// and a clipboard that records. The listing still reads the real, isolated home of the test.
func useWindows(t *testing.T, parent shellKind) *canary.Recorder {
	t.Helper()
	useShell(t, "windows", parent)
	useHome(t, winHome, nil)
	previous := kubeconfigPathOf
	kubeconfigPathOf = func(home string, ref cluster.Name) (string, error) {
		return home + `\.kube\devdesk-` + ref.String() + `.yaml`, nil
	}
	t.Cleanup(func() { kubeconfigPathOf = previous })
	return useClipboard(t, nil)
}

// usePath makes the dedicated path of every cluster this one, for a test of a refusal.
func usePath(t *testing.T, path string) {
	t.Helper()
	previous := kubeconfigPathOf
	kubeconfigPathOf = func(string, cluster.Name) (string, error) { return path, nil }
	t.Cleanup(func() { kubeconfigPathOf = previous })
}

// The lines a Windows shell must copy for the dedicated kubeconfig of name, spelled out here and not built by
// shellLine, so a test of the view does not stand on the function it tests.
func powerShellOnlyOf(name string) string { return `$env:KUBECONFIG = '` + winPath(name) + `'` }
func powerShellAddOf(name string) string {
	return `$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + '` + winPath(name) + `'`
}
func cmdOnlyOf(name string) string { return `set "KUBECONFIG=` + winPath(name) + `"` }
func cmdAddOf(name string) string {
	return `if defined KUBECONFIG (set "KUBECONFIG=%KUBECONFIG%;` + winPath(name) + `") else (set "KUBECONFIG=%USERPROFILE%\.kube\config;` + winPath(name) + `")`
}

// The keys that reach each button of the choice of a shell from its first one: PowerShell has the focus, cmd
// is one step to the right, Cancel is the last.
var (
	keysPowerShell = []string{"enter"}
	keysCmd        = []string{"right", "enter"}
)

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o600) }

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

// sprintMsg is a message as a log line could print it.
func sprintMsg(msg tea.Msg) string { return fmt.Sprintf("%+v %#v", msg, msg) }
