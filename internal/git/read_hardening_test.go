package git

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// staleTrap is a committed repository with two traps, each writing its own
// marker: its core.fsmonitor, and a post-index-change hook. The index is out of
// date, so that a status has a reason to consult the monitor. Separate markers
// keep one trap from standing in for the other.
func staleTrap(t *testing.T) (repo, fsmonitorMarker, hookMarker string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the traps are POSIX shell scripts")
	}
	repo = initRepo(t)
	write(t, filepath.Join(repo, "Dockerfile"), "FROM alpine\n")
	commit(t, repo)

	scripts := t.TempDir()
	fsmonitorMarker = filepath.Join(scripts, "fsmonitor-ran")
	hookMarker = filepath.Join(scripts, "hook-ran")
	monitor := filepath.Join(scripts, "fsmonitor.sh")
	if err := os.WriteFile(monitor, []byte("#!/bin/sh\necho ran > '"+fsmonitorMarker+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "config", "core.fsmonitor", monitor)
	hooks := filepath.Join(repo, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := []byte("#!/bin/sh\necho ran > '" + hookMarker + "'\n")
	if err := os.WriteFile(filepath.Join(hooks, "post-index-change"), hook, 0o700); err != nil {
		t.Fatal(err)
	}

	time.Sleep(10 * time.Millisecond)
	write(t, filepath.Join(repo, "Dockerfile"), "FROM alpine:3.18\n")
	return repo, fsmonitorMarker, hookMarker
}

// assertNoTrapRan fails when either trap of staleTrap fired.
func assertNoTrapRan(t *testing.T, what, fsmonitorMarker, hookMarker string) {
	t.Helper()
	if _, err := os.Stat(fsmonitorMarker); err == nil {
		t.Errorf("core.fsmonitor of the repository ran during %s", what)
	}
	if _, err := os.Stat(hookMarker); err == nil {
		t.Errorf("a hook of the repository ran during %s", what)
	}
}

// The positive control: without the hardening, a status of the trapped
// repository runs its fsmonitor. It asks for the fsmonitor marker itself, so the
// hook cannot make it pass. If this stops holding, the two tests below prove
// nothing about the monitor.
func TestAnUnhardenedStatusRunsTheFsmonitorOfTheRepository(t *testing.T) {
	repo, fsmonitorMarker, _ := staleTrap(t)

	if _, err := run(repo, "", "status", "--porcelain"); err != nil {
		t.Fatalf("status: %v", err)
	}
	if _, err := os.Stat(fsmonitorMarker); err != nil {
		t.Fatalf("the fsmonitor trap cannot fire here, so the tests below prove nothing: %v", err)
	}
}

// The workspaces list reads every repository it finds, trusted or not: reading
// one must not run what its .git/config or hooks name (GX-0, DEVDESK-890).
func TestReadStatusDoesNotRunTheTrapsOfTheRepository(t *testing.T) {
	repo, fsmonitorMarker, hookMarker := staleTrap(t)

	status, err := ReadStatus(repo)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Modified != 1 {
		t.Errorf("Modified = %d; want 1 (the hardened read must give the same answer)", status.Modified)
	}
	assertNoTrapRan(t, "ReadStatus", fsmonitorMarker, hookMarker)
}

func TestIsDirtyDoesNotRunTheTrapsOfTheRepository(t *testing.T) {
	repo, fsmonitorMarker, hookMarker := staleTrap(t)

	dirty, err := isDirty(repo)
	if err != nil || !dirty {
		t.Fatalf("isDirty = %v, %v; want true, nil", dirty, err)
	}
	assertNoTrapRan(t, "isDirty", fsmonitorMarker, hookMarker)
}
