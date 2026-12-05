package gitexec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// panicOf runs f and returns what it panicked with, "" when it did not.
func panicOf(f func()) (text string) {
	defer func() {
		if r := recover(); r != nil {
			text, _ = r.(string)
			if text == "" {
				text = "a panic that is not a string"
			}
		}
	}()
	f()
	return ""
}

// moduleRoot is the checkout this test runs from: a real repository that is not the harness's.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}

// GX-2, criterion 3: Run aimed at a directory no factory of the harness made panics with the
// named identifier, before any process starts. The DevDesk checkout itself is the case that
// matters, and an empty PATH shows nothing was launched: a launch would have returned an error
// (git not found) and never reached the panic.
func TestRunPanicsOnARepositoryTheHarnessDidNotMake(t *testing.T) {
	t.Setenv("PATH", "")
	for name, repo := range map[string]string{
		"the DevDesk checkout":        moduleRoot(t),
		"a directory that exists":     t.TempDir(),
		"a directory that is missing": filepath.Join(t.TempDir(), "missing"),
	} {
		t.Run(name, func(t *testing.T) {
			got := panicOf(func() { _, _ = Run(t.Context(), Spec{Repo: repo, Profile: Read, Sub: "status"}) })
			if !strings.Contains(got, "DEVDESK-GG") {
				t.Fatalf("Run on %s: panic = %q, want one that names DEVDESK-GG", repo, got)
			}
		})
	}
}

// A repository the harness made, and what is inside it, is allowed.
func TestRunAcceptsWhatTheHarnessMade(t *testing.T) {
	r := newRepo(t)
	for _, dir := range []string{r.Root, r.Path("src")} {
		if got := panicOf(func() { _, _ = Run(t.Context(), Spec{Repo: dir, Profile: Read, Sub: "status"}) }); got != "" {
			t.Errorf("Run on %s panicked: %s", dir, got)
		}
	}
}

// An invalid spec is refused as before, with no panic: the check of the directory comes after
// the check of the spec, which starts nothing either.
func TestAnInvalidSpecIsStillAnErrorNotAPanic(t *testing.T) {
	for name, s := range map[string]Spec{
		"an unknown subcommand": {Repo: moduleRoot(t), Profile: Read, Sub: "no-such-subcommand"},
		"a relative directory":  {Repo: ".", Profile: Read, Sub: "status"},
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			if got := panicOf(func() { _, err = Run(t.Context(), s) }); got != "" {
				t.Fatalf("panicked: %s", got)
			}
			if !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("err = %v, want ErrInvalidSpec", err)
			}
		})
	}
}
