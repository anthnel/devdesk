//go:build unix

package clusters

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-66 (DEVDESK-884), the half of `Y` that needs a FIFO, a mode, a shell or a home with characters a
// shell reads. Criterion 3 (the path is quoted for a POSIX shell) and criterion 4 (the file is never
// opened, so never read).

// A FIFO with no writer blocks an open for ever: a Y that returns proves the file was not opened. The
// row is built by hand with Origin DevDesk, so what Y does about a file that is not what the list said is
// not decided here, only that it never opens it.
func TestYNeverOpensTheDedicatedKubeconfig(t *testing.T) {
	rec := useClipboard(t, nil)
	home := isolateHome(t)
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no FIFO on this file system: %v", err)
	}
	t.Cleanup(func() { // frees a reader that a regression would leave blocked in open(2)
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	m := loadedWith(t, modelAtHome(t), prereqOK(), rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))

	type outcome struct {
		model  Model
		opened bool
	}
	done := make(chan outcome, 1)
	go func() {
		next, opened := tryPicking(t, m, keysOnly...)
		done <- outcome{next, opened}
	}()
	select {
	case res := <-done:
		next := res.model
		if !res.opened {
			t.Fatalf("Y opened no choice (footer %q)", next.footer.Text())
		}
		if got := rec.Items(); len(got) > 1 || (len(got) == 1 && got[0] != exportOf(home, "dev")) {
			t.Errorf("the clipboard received %q", got)
		}
		if next.footer.Text() == "" {
			t.Error("Y said nothing: it either copies or says why it does not")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Y blocked: the dedicated kubeconfig was opened, and DevDesk must never read it")
	}
}

// A kubeconfig the user cannot read is the dedicated one all the same, and Y copies the path to it.
func TestYCopiesThePathOfAFileItCannotRead(t *testing.T) {
	rec := useClipboard(t, nil)
	home := isolateHome(t)
	writeKubeconfigs(t, home, "dev")
	if err := os.Chmod(dedicatedPath(home, "dev"), 0); err != nil {
		t.Fatal(err)
	}
	m := listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 1, 0)), prereqOK())

	pressY(t, m)

	if got, want := rec.Items(), exportOf(home, "dev"); len(got) != 1 || got[0] != want {
		t.Errorf("the clipboard received %q, want %q", got, want)
	}
}

// ── A home a shell would read ────────────────────────────────────────────────

// weirdHome makes a real home whose name holds what a shell reads inside a double quote or after a
// dollar: a space, an apostrophe, a dollar and backticks. It returns the base directory and the home.
func weirdHome(t *testing.T, name string) (base, home string) {
	t.Helper()
	base = t.TempDir()
	home = filepath.Join(base, name)
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Skipf("this file system refuses the name %q: %v", name, err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return base, home
}

func listedAtThisHome(t *testing.T, home string) Model {
	t.Helper()
	writeKubeconfigs(t, home, "dev")
	return listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 1, 0)), prereqOK())
}

// The whole path of criterion 3: a home with an apostrophe, a space, a dollar and backticks gives a line
// where every one of them is between single quotes, and a shell that runs the line puts exactly the path
// in KUBECONFIG (or, for the line that adds, after the list in force) and runs nothing else.
func TestYQuotesAHomeThatAShellWouldRead(t *testing.T) {
	base, home := weirdHome(t, "o'neil dir $HOME `touch pwned`")
	quotedPath := base + `/o'\''neil dir $HOME ` + "`touch pwned`" + `/.kube/devdesk-dev.yaml'`
	path := dedicatedPath(home, "dev")

	t.Run("use this cluster only", func(t *testing.T) {
		rec := useClipboard(t, nil)
		pressY(t, listedAtThisHome(t, home))

		want := "export KUBECONFIG='" + quotedPath
		got := rec.Items()
		if len(got) != 1 || got[0] != want {
			t.Fatalf("the clipboard received %q, want %q", got, want)
		}
		if read := shellReads(t, got[0]); read != path {
			t.Errorf("a shell that runs the line reads KUBECONFIG = %q, want %q", read, path)
		}
	})

	t.Run("add to KUBECONFIG", func(t *testing.T) {
		rec := useClipboard(t, nil)
		pressYAdd(t, listedAtThisHome(t, home))

		want := addPrefix + "'" + quotedPath
		got := rec.Items()
		if len(got) != 1 || got[0] != want {
			t.Fatalf("the clipboard received %q, want %q", got, want)
		}
		// The half the shell expands is its own $HOME, which is this home: the list is the default of kubectl.
		wantRead := home + "/.kube/config:" + path
		if read := shellRuns(t, "sh", []string{"HOME=" + home}, got[0]); read != wantRead {
			t.Errorf("a shell that runs the line reads KUBECONFIG = %q, want %q", read, wantRead)
		}
	})
}

// A new line in the home would make the copied text two lines, the second of which a terminal would run on
// paste: either line is refused at the pick, and says so at Warn.
func TestYRefusesAHomeWithANewLine(t *testing.T) {
	const reason = "The kubeconfig path cannot be copied safely"
	for pick, keys := range map[string][]string{choiceAdd: keysAdd, choiceOnly: keysOnly} {
		t.Run(pick, func(t *testing.T) {
			rec := useClipboard(t, nil)
			_, home := weirdHome(t, "a\nb")
			m := listedAtThisHome(t, home)

			m = refusedAtThePick(t, m, keys...)

			if got := rec.Items(); len(got) != 0 {
				t.Errorf("the clipboard received %q", got)
			}
			if m.footer.Text() != reason || m.footer.Level() != components.LevelWarning {
				t.Errorf("footer = %q at %v, want %q at Warn", m.footer.Text(), m.footer.Level(), reason)
			}
		})
	}
}

// A home that the line cannot carry safely makes the pick refuse, at Warn, and write nothing: a colon splits
// the KUBECONFIG list (kubectl would read the home up to the colon, then a relative path), a backslash is
// read between apostrophes by fish. Both lines share the rule.
func TestYRefusesAHomeThePathOfWhichSplitsOrEscapes(t *testing.T) {
	const reason = "The kubeconfig path cannot be copied safely"
	for _, tc := range []struct{ name, dir string }{
		{"a colon", "a:b"},
		{"a backslash", `a\b`},
		{"a backslash before an apostrophe", `x\'; echo PWNED; #`},
	} {
		for pick, keys := range map[string][]string{choiceAdd: keysAdd, choiceOnly: keysOnly} {
			t.Run(tc.name+", "+pick, func(t *testing.T) {
				rec := useClipboard(t, nil)
				_, home := weirdHome(t, tc.dir)
				m := listedAtThisHome(t, home)

				m = refusedAtThePick(t, m, keys...)

				if got := rec.Items(); len(got) != 0 {
					t.Errorf("the clipboard received %q", got)
				}
				if m.footer.Text() != reason || m.footer.Level() != components.LevelWarning {
					t.Errorf("footer = %q at %v, want %q at Warn", m.footer.Text(), m.footer.Level(), reason)
				}
			})
		}
	}
}

// The line is read back by a real shell for every path that is accepted: the strongest proof the quoting
// is a quoting, and not a look-alike.
func TestExportLineIsReadBackByAShell(t *testing.T) {
	for _, path := range shellSafePaths {
		line, ok := exportLine(path)
		if !ok {
			t.Errorf("exportLine(%q) refused a path a shell can be given", path)
			continue
		}
		if got := shellReads(t, line); got != path {
			t.Errorf("a shell that runs %q reads KUBECONFIG = %q, want %q", line, got, path)
		}
	}
}

// shellReads runs line in a POSIX shell in an empty directory and returns the KUBECONFIG it sets; it fails
// the test when the line created a file (a command ran) or the shell is missing.
func shellReads(t *testing.T, line string) string {
	t.Helper()
	return shellRuns(t, "sh", nil, line)
}

// shellRuns runs line in the named shell, in an empty directory, with exactly the environment env (plus
// PATH), and returns the KUBECONFIG the shell holds afterwards ("" when it holds none: the line is followed
// by a print that shows a variable that is unset as an empty text, which the callers that care read as
// such). A missing shell skips the test; a line that created a file in the directory (a command ran), or
// that the shell refused, fails it.
func shellRuns(t *testing.T, shell string, env []string, line string) string {
	t.Helper()
	out, ran, err := runInShell(t, shell, env, line)
	if err != nil {
		t.Fatalf("%s failed on %q: %v", shell, line, err)
	}
	if len(ran) != 0 {
		t.Errorf("running %q in %s created %v in the working directory: a command ran", line, shell, ran)
	}
	return out
}

// runInShell is shellRuns without the verdict: it returns what the shell printed, what it created in its
// working directory and the error of the run. The shell is looked up, and a missing one skips the test.
func runInShell(t *testing.T, shell string, env []string, line string) (out string, created []string, err error) {
	t.Helper()
	path, lookErr := exec.LookPath(shell)
	if lookErr != nil {
		t.Skipf("no %s on this machine", shell)
	}
	dir := t.TempDir()
	cmd := exec.Command(path, "-c", line+`; printf '%s' "$KUBECONFIG"`)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	raw, err := cmd.Output()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		created = append(created, e.Name())
	}
	return string(raw), created, err
}
