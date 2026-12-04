package components

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/jobs"
)

// OC-70 (DEVDESK-888): the sentences of a row and of the footer for the stop and the start of a cluster come
// from the kind, with no table of their own: `Stopping cluster 'dev'`, `Queued: start cluster 'dev'`,
// `last stop failed`, `Failed to start cluster 'dev' — <sentence>`. TestEveryKindHasPhrases walks Kinds() and
// catches a kind that was not declared; this one names the two and the exact sentences, so a verb that is
// declared and spelled wrong fails here and not on the screen of a user.

var (
	powerStop  = jobs.Kind("stop")  // jobs.KindStop
	powerStart = jobs.Kind("start") // jobs.KindStart
)

func TestTheStopAndStartOfAClusterHaveTheirSentences(t *testing.T) {
	isolateRowHome(t)
	for _, tc := range []struct {
		kind    jobs.Kind
		running string
		queued  string
		failed  string
		event   string
	}{
		{powerStop, "Stopping", "Queued: stop ", "last stop failed", "Failed to stop cluster 'dev' — Not fully stopped in time; stop it again"},
		{powerStart, "Starting", "Queued: start ", "last start failed", "Failed to start cluster 'dev' — The API server did not answer in time"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			detail := "The API server did not answer in time"
			if tc.kind == powerStop {
				detail = "Not fully stopped in time; stop it again"
			}
			target := "cluster:dev"
			running := DescribeRow(RowQuery{Context: rowCtx, Target: target,
				Runs: []jobs.Run{rowRun(1, tc.kind, target, jobs.ItemRunning)}}).Detail.String()
			if !strings.Contains(running, tc.running+" ") {
				t.Errorf("running sentence %q lacks %q", running, tc.running)
			}
			queued := DescribeRow(RowQuery{Context: rowCtx, Target: target,
				Runs: []jobs.Run{rowRun(1, tc.kind, target, jobs.ItemQueued)}}).Detail.String()
			if !strings.Contains(queued, tc.queued) {
				t.Errorf("queued sentence %q lacks %q", queued, tc.queued)
			}
			failed := DescribeRow(RowQuery{Context: rowCtx, Target: target,
				Failures: []jobs.Failure{rowFailure(tc.kind, target, detail, 1)}}).Detail.String()
			if !strings.Contains(failed, tc.failed) {
				t.Errorf("failed sentence %q lacks %q", failed, tc.failed)
			}
			if got := FailureEvent(tc.kind, "cluster 'dev'", detail); got != tc.event {
				t.Errorf("FailureEvent = %q, want %q", got, tc.event)
			}
		})
	}
}
