package git

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// staleTrap is a trapRepo whose index is out of date, so that a status has a
// reason to consult the repository's own core.fsmonitor.
func staleTrap(t *testing.T) (repo, marker string) {
	t.Helper()
	repo, marker = trapRepo(t)
	time.Sleep(10 * time.Millisecond)
	write(t, filepath.Join(repo, "Dockerfile"), "FROM alpine:3.18\n")
	return repo, marker
}

// The positive control: without the hardening, a status of the trapped
// repository runs its fsmonitor. If this stops holding, the two tests below
// prove nothing.
func TestAnUnhardenedStatusRunsTheFsmonitorOfTheRepository(t *testing.T) {
	repo, marker := staleTrap(t)

	if _, err := run(repo, "", "status", "--porcelain"); err != nil {
		t.Fatalf("status: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the trap cannot fire here, so the tests below prove nothing: %v", err)
	}
}

// The workspaces list reads every repository it finds, trusted or not: reading
// one must not run what its .git/config names (GX-0, DEVDESK-890).
func TestReadStatusDoesNotRunTheFsmonitorOfTheRepository(t *testing.T) {
	repo, marker := staleTrap(t)

	status, err := ReadStatus(repo)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Modified != 1 {
		t.Errorf("Modified = %d; want 1 (the hardened read must give the same answer)", status.Modified)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("core.fsmonitor of the repository ran during ReadStatus")
	}
}

func TestIsDirtyDoesNotRunTheFsmonitorOfTheRepository(t *testing.T) {
	repo, marker := staleTrap(t)

	dirty, err := isDirty(repo)
	if err != nil || !dirty {
		t.Fatalf("isDirty = %v, %v; want true, nil", dirty, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("core.fsmonitor of the repository ran during isDirty")
	}
}
