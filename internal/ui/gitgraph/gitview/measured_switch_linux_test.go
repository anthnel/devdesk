//go:build linux

package gitview

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// longName is the run of x the long-name scenarios use; the table writes it `<x300>`.
var longName = regexp.MustCompile(`x{255,}`)

func unlong(s string) string { return longName.ReplaceAllString(s, "<x300>") }

// The three measured scenarios, replayed on the git of the machine through the executor: when a git words a
// line otherwise, this fails and the table is measured again (a text is never guessed). Linux only: the
// read-only directory is a POSIX permission, and the other platforms have their own probe or none.
func TestTheMeasuredSwitchTextsAreWhatThisGitSays(t *testing.T) {
	builds := map[string]func(t *testing.T) *gitrepo.Repo{
		"read-only-directory": func(t *testing.T) *gitrepo.Repo {
			if os.Geteuid() == 0 {
				t.Skip("root writes in a directory whatever its mode: the scenario needs a user that is refused")
			}
			r := gitrepo.New(t)
			r.CommitFile("d/f", "main\n", "a file in a directory")
			r.Git("switch", "-q", "-c", "feat")
			r.CommitFile("d/f", "feat\n", "the branch changes it")
			r.Git("switch", "-q", "main")
			if err := os.Chmod(r.Path("d"), 0o555); err != nil {
				t.Fatalf("the directory cannot be made read-only: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(r.Path("d"), 0o755) }) // the temporary directory must be removable
			return r
		},
		"top-level-name-too-long": func(t *testing.T) *gitrepo.Repo {
			r := gitrepo.New(t)
			branchAddingPath(t, r, "feat", "README.md", strings.Repeat("x", 300))
			return r
		},
		"nested-name-too-long": func(t *testing.T) *gitrepo.Repo {
			r := gitrepo.New(t)
			branchAddingPath(t, r, "feat", "README.md", "d/"+strings.Repeat("x", 300))
			return r
		},
	}
	for _, m := range measuredSwitch {
		if m.Platform != "linux" {
			continue // a Windows text is replayed nowhere: the probe of switch_probe_windows_test.go is how it is read
		}
		build, ok := builds[m.ID]
		if !ok {
			t.Fatalf("no scenario builds %s", m.ID)
		}
		t.Run(m.ID, func(t *testing.T) {
			r := build(t)
			res, _ := gitexec.Run(context.Background(), gitexec.Spec{
				Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"feat"},
			})
			head := r.Try("symbolic-ref", "HEAD")
			status := r.Try("status", "--porcelain")
			got := []struct{ what, got, want string }{
				{"exit code", itoa(res.ExitCode), itoa(m.Exit)},
				{"standard output", unlong(res.Stdout), m.Stdout},
				{"standard error", unlong(res.Stderr), m.Stderr},
				{"HEAD after", head.Stdout, m.HeadAfter},
				{"status after", unlong(status.Stdout), m.StatusOut},
				{"status error after", unlong(status.Stderr), m.StatusErr},
			}
			for _, g := range got {
				if g.got != g.want {
					t.Errorf("%s: got %q, measured %q (a git that words it otherwise: measure again, do not edit the table)", g.what, g.got, g.want)
				}
			}
		})
	}
}
