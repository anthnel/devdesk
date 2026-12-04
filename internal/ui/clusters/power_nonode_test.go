package clusters

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// A cluster the tool lists with no node cannot be stopped or started, and the reason is not a paused node: there
// is none. The choice says so, and offers `Delete cluster` where `D` is lit.
func TestTheChoiceOfAClusterWithNoNodeSaysItHasNone(t *testing.T) {
	for _, max := range []int{1, 5} {
		m, fake := gestureBase(t, max, rowOf(clusterOf("dev", 0, 0), cluster.OriginDevDesk))
		m = kOpens(t, m, "dev")

		text := joined(m.Render())
		if !strings.Contains(text, "Cluster 'dev' — partial") || strings.Contains(text, "0 of 0") {
			t.Errorf("limit %d: the title is not the state alone:\n%s", max, stripped(m.Render()))
		}
		lines := choiceLines(m.Render())
		if !slices.Contains(lines, "This cluster has no node.") {
			t.Errorf("limit %d: the choice does not say the cluster has no node:\n%s", max, strings.Join(lines, "\n"))
		}
		for _, wrong := range []string{"paused node", "several nodes", "Stop keeps", "Start brings"} {
			if strings.Contains(text, wrong) {
				t.Errorf("limit %d: the choice of a cluster with no node says %q:\n%s", max, wrong, stripped(m.Render()))
			}
		}
		if got := actionsOf(t, m); !slices.Equal(got, []string{btnDelete}) {
			t.Errorf("limit %d: the buttons are %q, want only %q", max, got, btnDelete)
		}
		nothingRan(t, fake, "opening the choice")
	}
}

// The origin still comes second after that sentence.
func TestTheChoiceOfAClusterWithNoNodeKeepsTheOriginSecond(t *testing.T) {
	m, _ := gestureBase(t, 1, withOrigin(rowOf(clusterOf("dev", 0, 0), cluster.OriginDevDesk), cluster.OriginOther))
	m = kOpens(t, m, "dev")
	lines := choiceLines(m.Render())
	i := slices.Index(lines, "This cluster has no node.")
	j := slices.Index(lines, wantOriginOther)
	if i < 0 || j != i+1 {
		t.Errorf("lines %d and %d, want the origin right after the sentence:\n%s", i, j, strings.Join(lines, "\n"))
	}
}
