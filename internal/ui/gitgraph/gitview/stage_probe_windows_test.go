//go:build windows

package gitview

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The probe of GG-31 (DEVDESK-923): what git for Windows says when an `add` meets a path of more than 260 characters with
// core.longpaths=false, and what it says about the line endings of a file when core.autocrlf is set. Nothing is known yet
// (the note docs/measurements/2026-12-11-stage-unstage.md says "Windows: to be measured, see the probe"), and the project
// does not guess an error text, so this test LOGS what git did and asserts nothing about it. It fails only when a case cannot
// be set up. Its output goes to the log and to the job summary of the runner; once observed, a text goes into the note and,
// with its anchor, into measured_stage_test.go.
func TestProbeGG31StageLongPathAndLineEndings(t *testing.T) {
	t.Run("long-path", func(t *testing.T) {
		r := repoWith(t, "keep.txt")
		r.SetConfig("core.longpaths", "false")
		rel := longFile()
		if len(rel) <= 260 {
			t.Fatalf("the long-path case cannot be set up: the path is %d characters", len(rel))
		}
		r.WriteFile(filepath.ToSlash(rel), "deep\n")
		r.WriteFile("ok.txt", "ok\n")
		p := newProbe(t, "stage-long-path", r)
		p.environment(r)
		p.add("relative path length: %d", len(rel))
		p.runStage(r, "add", nil, "ok.txt", filepath.ToSlash(rel))
		p.after(r, "after a lot of two")
		p.runStage(r, "add", nil, filepath.ToSlash(rel))
		p.after(r, "after the long path alone")
	})
	t.Run("line-endings", func(t *testing.T) {
		r := repoWith(t, "keep.txt")
		r.SetConfig("core.autocrlf", "true")
		r.WriteFile("f.txt", "one\ntwo\n")
		p := newProbe(t, "stage-autocrlf", r)
		p.environment(r)
		p.runStage(r, "add", nil, "f.txt")
		p.after(r, "after")
	})
}

// runStage runs a stage form as the view does, through the executor, and logs everything of it.
func (p *probe) runStage(r *gitrepo.Repo, sub string, opts []string, paths ...string) {
	p.t.Helper()
	spec := gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: sub, Opts: opts, Paths: paths}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := gitexec.Run(ctx, spec)
	p.add("argv: git %s <the executor's forced options> %s -- %d path(s)", sub, strings.Join(opts, " "), len(paths))
	p.add("exit code: %d", res.ExitCode)
	p.add("run error: %v", err)
	var ee *gitexec.ExitError
	if errors.As(err, &ee) {
		p.add("exit error: code=%d signal=%q detail=%q", ee.Code, ee.Signal, ee.Detail)
	}
	p.add("stdout: %q", res.Stdout)
	p.add("stderr: %q", res.Stderr)
}
