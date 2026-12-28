package templates

import (
	"errors"
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/jobs"
)

// DEVDESK-1031: a template fetched over git that the forge redirected while the token went with it fails with
// the fixed cause, which the footer's "Failed to sync <name> — ..." ends with; another failure keeps pointing
// at the log.
func TestATemplateTheForgeRedirectedSaysWhatToDo(t *testing.T) {
	redirected := fmt.Errorf("fetch: %w", git.ErrForgeRedirected)
	for name, tr := range map[string]jobs.Transition{
		"sync": SyncCompleteMsg{Slug: "s", Name: "S", Err: redirected}.Transition(),
		"scan": ScanCompleteMsg{Slug: "s", Name: "S", Path: "s", Err: redirected}.Transition(),
	} {
		if tr.State != jobs.ItemFailed || tr.Detail != git.RedirectedCause {
			t.Errorf("%s: %v %q, want failed with %q", name, tr.State, tr.Detail, git.RedirectedCause)
		}
	}
	if tr := (SyncCompleteMsg{Slug: "s", Err: errors.New("boom")}).Transition(); tr.Detail == git.RedirectedCause {
		t.Error("a failure that is not a redirect is said as one")
	}
}
