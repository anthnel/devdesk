package explorer

import (
	"errors"
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/jobs"
)

// DEVDESK-1031: a clone or a template the forge redirected while the token went with it fails with a cause the
// user can act on, in fixed words: the row's Detail, the footer of the run and the create's footer say it,
// never the URL. Another failure keeps its own words.
func TestACloneTheForgeRedirectedSaysWhatToDo(t *testing.T) {
	redirected := fmt.Errorf("clone: %w", git.ErrForgeRedirected)

	tr := CloneEventMsg{event: cloneEvent{kind: cloneEnded, path: "acme/shop", err: redirected}}.Transition()
	if tr.State != jobs.ItemFailed || tr.Detail != git.RedirectedCause {
		t.Errorf("clone transition %v %q, want failed with %q", tr.State, tr.Detail, git.RedirectedCause)
	}
	other := CloneEventMsg{event: cloneEvent{kind: cloneEnded, path: "acme/shop", err: errors.New("fatal: repository not found")}}.Transition()
	if other.Detail == git.RedirectedCause {
		t.Error("a failure that is not a redirect is said as one")
	}

	if got, want := failureSummary(nil, []string{"acme/shop"}), "Failed to clone acme/shop — "+git.RedirectedCause; got != want {
		t.Errorf("failureSummary = %q, want %q", got, want)
	}
	if got, want := failureSummary([]string{"acme/shop", "acme/api"}, nil), "Failed to clone acme/shop and 1 other — check logs"; got != want {
		t.Errorf("failureSummary without a redirect = %q, want %q", got, want)
	}
	// a repository that failed for another reason is not given the redirect's cause
	mixed := failureSummary([]string{"acme/api"}, []string{"acme/shop"})
	if want := "Failed to clone acme/shop — " + git.RedirectedCause + " · Failed to clone acme/api — check logs"; mixed != want {
		t.Errorf("mixed failureSummary = %q, want %q", mixed, want)
	}
	l := &cloneList{run: jobs.Run{Items: []jobs.Item{
		{Target: "acme/api", State: jobs.ItemFailed, Detail: "fatal: repository not found"},
		{Target: "acme/shop", State: jobs.ItemFailed, Detail: git.RedirectedCause},
		{Target: "acme/ok", State: jobs.ItemDone},
	}}}
	if others, redirected := l.failures(); len(others) != 1 || others[0] != "acme/api" || len(redirected) != 1 || redirected[0] != "acme/shop" {
		t.Errorf("failures() = %q, %q", others, redirected)
	}

	created := ProjectCreatedMsg{Target: "acme/new", TemplateUnavailable: true, Error: fmt.Errorf("template %q: %w", "x", redirected)}.Transition()
	if created.State != jobs.ItemFailed || created.Detail != templateRedirected {
		t.Errorf("create transition %v %q, want failed with %q", created.State, created.Detail, templateRedirected)
	}
}
