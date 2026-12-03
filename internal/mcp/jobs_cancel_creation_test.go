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
