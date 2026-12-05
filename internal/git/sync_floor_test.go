package git

import (
	"errors"
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
)

// F of ws runs on the executor, which does not start a command on a git older than the minimum
// or whose version it cannot read: the sync says so in a fixed sentence (D216), never as a
// failure whose cause only the log holds.
func TestSyncRefusalSaysWhyTheExecutorRefusedTheGit(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
		ok   bool
	}{
		{"a git below the minimum", gitexec.ErrGitTooOld{Have: gitversion.Version{Major: 2, Minor: 30, Patch: 2}},
			"Git 2.30.2 is too old to sync: DevDesk needs 2.32 or later", true},
		{"wrapped", fmt.Errorf("sync: %w", gitexec.ErrGitTooOld{Have: gitversion.Version{Major: 2, Minor: 17}}),
			"Git 2.17.0 is too old to sync: DevDesk needs 2.32 or later", true},
		{"an unreadable version", gitexec.ErrGitVersionUnreadable,
			"Cannot read the git version — DevDesk needs 2.32 or later to sync", true},
		{"another failure", errors.New("fatal: could not read from remote"), "", false},
		{"a form this git lacks is not the floor", gitexec.ErrUnsupportedByGit{Form: "worktree list -z"}, "", false},
		{"nothing", nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SyncRefusal(tc.err)
			if ok != tc.ok || got != tc.want {
				t.Errorf("SyncRefusal = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
