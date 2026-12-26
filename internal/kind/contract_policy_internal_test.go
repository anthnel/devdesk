package kind

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// What a contract keeps and what it enforces, as pure decisions.

// Only a scenario that is about a failure keeps the `create` run of a failed creation; an unexpected failure of
// the creation of the lifecycle is not recorded as a fixture.
func TestOnlyAFailureScenarioKeepsAFailedCreation(t *testing.T) {
	failure := errors.New("boom")
	tests := []struct {
		scenario string
		err      error
		want     bool
	}{
		{"create-one-node", nil, true},
		{"create-one-node", failure, false},
		{"create-port-taken", failure, true},
		{"create-port-taken", nil, true},
		{"create-name-taken", failure, true},
		{"a-scenario-nobody-declared", failure, false},
	}
	for _, tt := range tests {
		if got := mayKeepCreate(tt.scenario, tt.err); got != tt.want {
			t.Errorf("mayKeepCreate(%q, %v) = %v, want %v", tt.scenario, tt.err, got, tt.want)
		}
	}
}

// The volumes a node leaves behind are asserted on Docker only: Podman was never measured.
func TestVolumesLeftBehindFailOnDockerOnly(t *testing.T) {
	tests := []struct {
		tool             enginefixture.Tool
		before, after    int
		wantMsg, enforce bool
	}{
		{enginefixture.Docker, 0, 0, false, false},
		{enginefixture.Docker, 0, 1, true, true},
		{enginefixture.Podman, 0, 0, false, false},
		{enginefixture.Podman, 0, 1, true, false},
	}
	for _, tt := range tests {
		msg, enforced := volumesLeftBehind(tt.tool, tt.before, tt.after)
		if (msg != "") != tt.wantMsg || enforced != tt.enforce {
			t.Errorf("volumesLeftBehind(%s, %d, %d) = %q, %v, want a message %v and enforced %v", tt.tool, tt.before, tt.after, msg, enforced, tt.wantMsg, tt.enforce)
		}
	}
}

// A rule built on a run id that is not one names no cluster: it refuses everything, the deletion of what looks like a
// cluster of that run included.
func TestClusterArgvRuleWithAnInvalidRunIDRefusesEverything(t *testing.T) {
	for _, run := range []string{"", "-", "a", "RUN-UPPER-1", "../../x", "ddc", "20261204/a1b2c3d4"} {
		rule := clusterArgvRule(run, ruleHome, roleStdin)
		for _, argv := range [][]string{{"version"}, {"get", "clusters"}, ruleDelete(run, "a"), ruleCreate(run, "a")} {
			if err := rule(argv, nil); err == nil {
				t.Errorf("run id %q: %q was accepted", run, argv)
			}
		}
	}
}

// A deletion of several nodes is compared without the order of their names, and nothing else is forgiven.
func TestSameDeletedNodesForgivesTheOrderOnly(t *testing.T) {
	of := func(stderr string) enginefixture.Exchange { return enginefixture.Exchange{Stderr: []byte(stderr)} }
	recorded := of("Deleting cluster \"c\" ...\nDeleted nodes: [\"c-worker\" \"c-control-plane\"]\n")
	if err := sameDeletedNodes(recorded, of("Deleting cluster \"c\" ...\nDeleted nodes: [\"c-control-plane\" \"c-worker\"]\n")); err != nil {
		t.Errorf("another order = %v, want the same deletion", err)
	}
	for _, other := range []string{
		"Deleting cluster \"c\" ...\nDeleted nodes: [\"c-control-plane\"]\n",
		"Deleting cluster \"d\" ...\nDeleted nodes: [\"c-worker\" \"c-control-plane\"]\n",
	} {
		if sameDeletedNodes(recorded, of(other)) == nil {
			t.Errorf("%q was taken for the recorded deletion", other)
		}
	}
}
