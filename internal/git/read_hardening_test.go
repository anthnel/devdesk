package git

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The workspaces list reads every repository it finds, trusted or not: reading one must not
// run what its .git/config, its hooks or its attributes name (GX-0, DEVDESK-890; GX-5,
// DEVDESK-906). Each vector is armed on two identical repositories: the raw status fires the
// trap on the first (the control: without it a silent sentinel could mean a dead trap), and
// the read under test must leave the second one silent while giving the answer a status gives.
func TestReadStatusRunsNothingTheRepositoryNames(t *testing.T) {
	for _, v := range []gitrepo.Vector{gitrepo.FSMonitor, gitrepo.HookPostIndexChange, gitrepo.FilterClean, gitrepo.FilterProcess} {
		t.Run(string(v), func(t *testing.T) {
			control := gitrepo.New(t).Arm(v)
			control.Fire()
			control.SentinelExists(t)

			r := gitrepo.New(t)
			tr := r.Arm(v)
			r.WriteFile("README.md", "edited\n")

			status, err := ReadStatus(r.Root)
			if err != nil {
				t.Fatalf("ReadStatus: %v", err)
			}
			if status.Modified != 1 {
				t.Errorf("Modified = %d; want 1 (the hardened read must give the same answer)", status.Modified)
			}
			tr.NoSentinel(t)
		})
	}
}

func TestIsDirtyRunsNothingTheRepositoryNames(t *testing.T) {
	for _, v := range []gitrepo.Vector{gitrepo.FSMonitor, gitrepo.HookPostIndexChange, gitrepo.FilterClean} {
		t.Run(string(v), func(t *testing.T) {
			control := gitrepo.New(t).Arm(v)
			control.Fire()
			control.SentinelExists(t)

			r := gitrepo.New(t)
			tr := r.Arm(v)
			r.WriteFile("README.md", "edited\n")

			dirty, err := isDirty(t.Context(), r.Root)
			if err != nil || !dirty {
				t.Fatalf("isDirty = %v, %v; want true, nil", dirty, err)
			}
			tr.NoSentinel(t)
		})
	}
}
