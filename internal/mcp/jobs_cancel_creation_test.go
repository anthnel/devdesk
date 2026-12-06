package mcp

import (
	"strings"
	"testing"
)

// OC-64a1 (DEVDESK-882), step A6 (plan D11): `jobs_cancel` refuses a cluster creation that has started
// (the router's handleMCPCancelRequest, tested in internal/app) and accepts one that still waits. An agent
// reads the description to know which, before it tries: the description says both halves.
//
// Needs: the description of jobs_cancel in tools.go to say that a cluster creation that has started cannot
// be stopped by this tool and where it is stopped (the :jobs view of DevDesk), and that one still waiting
// can be.

func TestTheDescriptionOfJobsCancelSaysAStartedCreationIsNotStoppedFromHere(t *testing.T) {
	desc := toolDescription("jobs_cancel")
	if desc == "" {
		t.Fatal("jobs_cancel has no description")
	}
	for _, want := range []string{"cluster creation", "has started", ":jobs"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description of jobs_cancel lacks %q: %s", want, desc)
		}
	}
	if !strings.Contains(desc, "waiting") && !strings.Contains(desc, "queued") {
		t.Errorf("the description of jobs_cancel does not say a creation that still waits can be stopped: %s", desc)
	}
	// The sentences that were true before stay true.
	for _, want := range []string{"queue", "settled"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description of jobs_cancel lost %q: %s", want, desc)
		}
	}
}

// OC-70 (DEVDESK-888): a cluster stop or start that has started is not cut either (the engine call that went
// out is finished by the daemon whatever we cancel), and the description an agent reads says so before it
// tries; one that still waits for its turn can be stopped like a creation.
func TestTheDescriptionOfJobsCancelSaysAStartedStopOrStartIsNotStopped(t *testing.T) {
	desc := toolDescription("jobs_cancel")
	for _, want := range []string{"cluster stop or start", "has started"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description of jobs_cancel lacks %q: %s", want, desc)
		}
	}
}

// GG-11 (DEVDESK-915): a git write that has started is not cut from here either: only the git view,
// where esc ends it and the result says what it made, stops one. The description says so.
func TestTheDescriptionOfJobsCancelSaysAStartedGitWriteIsStoppedInTheGitView(t *testing.T) {
	desc := toolDescription("jobs_cancel")
	for _, want := range []string{"git write", "esc in the git view"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description of jobs_cancel lacks %q: %s", want, desc)
		}
	}
}
