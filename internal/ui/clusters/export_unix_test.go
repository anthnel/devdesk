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

	done := make(chan Model, 1)
	go func() {
		next, _ := pressY(t, m)
		done <- next
	}()
	select {
	case next := <-done:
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
// in KUBECONFIG and runs nothing else.
func TestYQuotesAHomeThatAShellWouldRead(t *testing.T) {
	rec := useClipboard(t, nil)
	base, home := weirdHome(t, "o'neil dir $HOME `touch pwned`")
	m := listedAtThisHome(t, home)

	pressY(t, m)

	want := "export KUBECONFIG='" + base + `/o'\''neil dir $HOME ` + "`touch pwned`" + `/.kube/devdesk-dev.yaml'`
	got := rec.Items()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("the clipboard received %q, want %q", got, want)
	}
	if read := shellReads(t, got[0]); read != dedicatedPath(home, "dev") {
		t.Errorf("a shell that runs the line reads KUBECONFIG = %q, want %q", read, dedicatedPath(home, "dev"))
	}
}

// A new line in the home would make the copied text two lines, the second of which a terminal would run on
// paste: Y refuses and says so, at Warn.
func TestYRefusesAHomeWithANewLine(t *testing.T) {
	const reason = "The kubeconfig path cannot be copied safely"
	rec := useClipboard(t, nil)
	_, home := weirdHome(t, "a\nb")
	m := listedAtThisHome(t, home)

	m = pressRefused(t, m)

	if got := rec.Items(); len(got) != 0 {
		t.Errorf("the clipboard received %q", got)
	}
	if m.footer.Text() != reason || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q at %v, want %q at Warn", m.footer.Text(), m.footer.Level(), reason)
	}
}

// A home that the line cannot carry safely makes Y refuse, at Warn, and write nothing: a colon splits the
// KUBECONFIG list (kubectl would read the home up to the colon, then a relative path), a backslash is read
// between apostrophes by fish.
func TestYRefusesAHomeThePathOfWhichSplitsOrEscapes(t *testing.T) {
	const reason = "The kubeconfig path cannot be copied safely"
	for _, tc := range []struct{ name, dir string }{
		{"a colon", "a:b"},
		{"a backslash", `a\b`},
		{"a backslash before an apostrophe", `x\'; echo PWNED; #`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			_, home := weirdHome(t, tc.dir)
			m := listedAtThisHome(t, home)

			m = pressRefused(t, m)

			if got := rec.Items(); len(got) != 0 {
				t.Errorf("the clipboard received %q", got)
			}
			if m.footer.Text() != reason || m.footer.Level() != components.LevelWarning {
				t.Errorf("footer = %q at %v, want %q at Warn", m.footer.Text(), m.footer.Level(), reason)
			}
		})
	}
}

// The line is read back by a real shell for every path that is accepted: the strongest proof the quoting
// is a quoting, and not a look-alike.
func TestExportLineIsReadBackByAShell(t *testing.T) {
	for _, path := range []string{
		"/home/u/.kube/devdesk-dev.yaml",
		"/home/a b/.kube/x",
		"/home/o'neil/.kube/x",
		"/home/''/x",
		"/home/$HOME/x",
		"/home/$(touch pwned)/x",
		"/home/`touch pwned`/x",
		`/home/"x"/y`,
		"/home/a;b&c|d>e<f/y",
		"/home/*?[a]~!/y",
		"/home/josé/日本/y",
	} {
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
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell on this machine")
	}
	dir := t.TempDir()
	cmd := exec.Command(sh, "-c", line+`; printf '%s' "$KUBECONFIG"`)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the shell failed on %q: %v", line, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("running %q created %d files in the working directory: a command ran", line, len(entries))
	}
	return string(out)
}
