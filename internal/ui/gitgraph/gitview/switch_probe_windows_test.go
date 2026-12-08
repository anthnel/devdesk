//go:build windows

package gitview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The probe of GG-26c (DEVDESK-928): what git says on Windows when a switch is cut short. Nothing is known
// yet (docs/measurements/2026-12-08-switch-cut-short.md says "Windows: to be measured, see the probe"), and
// the project does not guess an error text, so this test LOGS what git did and asserts nothing about it.
// It fails only when a case cannot be set up, and says which.
//
// Two cases, each run through the executor (`gitexec.Run`, `WriteLocal`, `switch --no-guess
// --no-overwrite-ignore <branch>`), the way the view starts a switch:
//
//   - locked-file: the branch changes three files and this test holds one of them open with os.Open, which
//     on Windows opens without FILE_SHARE_DELETE, so git cannot delete or rename it. One of the two others
//     sorts before it and one after, so the state a failure leaves (which files were written) shows;
//   - long-path: the branch adds a file whose path is longer than 260 characters, with core.longpaths=false.
//     The branch is built with plumbing in a throwaway index, so the work tree is never asked to hold it.
//
// Every block of output starts with "PROBE gg-26c" on each line, so a CI log or a job summary is filtered
// with `grep "PROBE gg-26c"`. `go test` hides the log of a test that passes unless it runs with -v, so the
// block is also appended to the file GITHUB_STEP_SUMMARY names when the variable is set (the job summary of
// a GitHub runner), and nowhere else. The path of the temporary repository is replaced by <repo>.
const probeTag = "PROBE gg-26c"

type probe struct {
	t     *testing.T
	name  string
	root  string
	lines []string
}

func newProbe(t *testing.T, name string, r *gitrepo.Repo) *probe {
	t.Helper()
	p := &probe{t: t, name: name, root: r.Root}
	t.Cleanup(p.flush)
	return p
}

func (p *probe) add(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	text = strings.ReplaceAll(text, p.root, "<repo>")
	text = strings.ReplaceAll(text, filepath.ToSlash(p.root), "<repo>")
	p.lines = append(p.lines, fmt.Sprintf("%s case=%s %s", probeTag, p.name, text))
}

// flush logs the block in one call, and appends it to the job summary of a GitHub runner when there is one.
func (p *probe) flush() {
	if len(p.lines) == 0 {
		return
	}
	block := strings.Join(p.lines, "\n")
	p.t.Logf("\n%s", block)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "\n```text\n%s\n```\n", block)
}

// the switch, as the view runs it, and everything of it that can be read
func (p *probe) runSwitch(r *gitrepo.Repo, branch string) {
	p.t.Helper()
	spec := gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{branch}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := gitexec.Run(ctx, spec)
	p.add("argv: git switch <the executor's forced options> %s --end-of-options %s", strings.Join(spec.Opts, " "), branch)
	p.add("exit code: %d", res.ExitCode)
	p.add("run error: %v", err)
	var ee *gitexec.ExitError
	if errors.As(err, &ee) {
		p.add("exit error: code=%d signal=%q detail=%q", ee.Code, ee.Signal, ee.Detail)
	}
	p.add("stdout: %q", res.Stdout)
	p.add("stderr: %q", res.Stderr)
}

// the state after, read raw (harness commands, nothing armed): HEAD, the status, the version
func (p *probe) after(r *gitrepo.Repo, label string) {
	p.t.Helper()
	head := r.Try("symbolic-ref", "HEAD")
	p.add("%s: git symbolic-ref HEAD: exit=%d stdout=%q stderr=%q", label, head.ExitCode, head.Stdout, head.Stderr)
	status := r.Try("status", "--porcelain")
	p.add("%s: git status --porcelain: exit=%d stdout=%q stderr=%q", label, status.ExitCode, status.Stdout, status.Stderr)
}

func (p *probe) environment(r *gitrepo.Repo) {
	v := r.Try("version")
	p.add("git: %q", v.Stdout)
	lp := r.Try("config", "--show-origin", "--get", "core.longpaths")
	p.add("core.longpaths: exit=%d stdout=%q", lp.ExitCode, lp.Stdout)
}

func TestProbeGG26cSwitchCutShort(t *testing.T) {
	t.Run("locked-file", probeLockedFile)
	t.Run("long-path", probeLongPath)
}

func probeLockedFile(t *testing.T) {
	r := gitrepo.New(t)
	files := []string{"a.txt", "m/locked.txt", "z.txt"}
	for _, f := range files {
		r.CommitFile(f, "main\n", "main: "+f)
	}
	r.Git("switch", "-q", "-c", "feat")
	for _, f := range files {
		r.CommitFile(f, "feat\n", "feat: "+f)
	}
	r.Git("switch", "-q", "main")
	p := newProbe(t, "locked-file", r)
	p.environment(r)

	// the other handle: Go opens a file for reading with FILE_SHARE_READ|FILE_SHARE_WRITE and not
	// FILE_SHARE_DELETE, which is what makes the file impossible to delete or to rename while it is held
	held, err := os.Open(r.Path("m", "locked.txt"))
	if err != nil {
		t.Fatalf("the locked-file case cannot be set up: the file cannot be opened: %v", err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = held.Close()
		}
	}
	t.Cleanup(release)

	p.runSwitch(r, "feat")
	p.after(r, "handle still open")
	for _, f := range files {
		raw, err := os.ReadFile(r.Path(filepath.FromSlash(f)))
		p.add("handle still open: %s content=%q error=%v", f, string(raw), err)
	}
	release()
	p.after(r, "handle released")
}

func probeLongPath(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("core.longpaths", "false")
	segment := strings.Repeat("d", 40)
	rel := "deep/" + strings.Join([]string{segment, segment, segment, segment, segment, segment, segment}, "/") + "/file.txt"
	if len(rel) <= 260 {
		t.Fatalf("the long-path case cannot be set up: the path is %d characters, not more than 260", len(rel))
	}
	branchAddingPath(t, r, "feat", "README.md", rel)
	p := newProbe(t, "long-path", r)
	p.environment(r)
	p.add("relative path length: %d", len(rel))

	p.runSwitch(r, "feat")
	p.after(r, "after")
	_, statErr := os.Stat(r.Path(filepath.FromSlash(rel)))
	p.add("after: the file exists on disk: %t (stat error: %v)", statErr == nil, statErr)
}
