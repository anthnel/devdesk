package components

import (
	"testing"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/indicator"
)

// OC-64a1 (DEVDESK-882), step A2 (plan D14, D15): the footer sentence of a `:jobs` run row says a
// run that was asked to stop is stopping, and a cancelled creation whose clean-up failed says what is
// left and where to finish. What DescribeRun is expected to do (job_activity.go):
//
//	Running state with r.Cancelled()  ->  Lead "<Kind> of ", Tail " is stopping"       (every kind)
//	r.Leftover()                      ->  Lead "<Kind> of ", Tail " was cancelled" + causeSuffix(kind, detail of the failed item)
//
// State stays RunIndicator(r.State()): the glyph is the running dot while it stops, the cancelled
// glyph once it is over.

const leftoverCause = "May be partially deleted; delete it from :clusters"

// cancelledThrough builds a run the only way possible, through a registry: the flag is unexported.
// end is the state the item ends in after the cancel ("" leaves it running: the run is stopping).
func cancelledThrough(t *testing.T, kind jobs.Kind, label string, end jobs.ItemState, detail string) jobs.Run {
	t.Helper()
	reg := jobs.New()
	target := label + "/a"
	id := reg.Start(jobs.NewRun(kind, "", rowCtx, label, target))
	reg.Advance(id, target, jobs.ItemRunning, "")
	if !reg.Cancel(id) {
		t.Fatal("Cancel refused")
	}
	if end != "" {
		reg.Advance(id, target, end, detail)
	}
	return reg.Snapshot()[0]
}

func TestDescribeRunOfAStoppingRun(t *testing.T) {
	isolateRowHome(t)
	for _, tc := range []struct {
		name string
		run  jobs.Run
		want string
	}{
		{"a creation", cancelledThrough(t, jobs.KindProvision, "dev", "", ""), "● Provision of dev is stopping"},
		{"a scan (every kind says it)", cancelledThrough(t, jobs.KindScan, "/home/u/w/app", "", ""), "● Scan of ~/w/app is stopping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.run.Finished() || !tc.run.Cancelled() {
				t.Fatalf("fixture is not a run that is stopping: finished %v, cancelled %v", tc.run.Finished(), tc.run.Cancelled())
			}
			got := DescribeRun(tc.run)
			if got.State != indicator.Running {
				t.Errorf("State = %v, want the running indicator: the run has not settled", got.State)
			}
			if s := got.Detail.String(); s != tc.want {
				t.Errorf("Detail = %q, want %q", s, tc.want)
			}
		})
	}

	// A running run nobody asked to stop keeps its sentence.
	reg := jobs.New()
	id := reg.Start(jobs.NewRun(jobs.KindProvision, "", rowCtx, "dev", "cluster:dev"))
	reg.Advance(id, "cluster:dev", jobs.ItemRunning, "")
	if s := DescribeRun(reg.Snapshot()[0]).Detail.String(); s != "● Creating dev" {
		t.Errorf("Detail of a running creation = %q, want %q", s, "● Creating dev")
	}
}

func TestDescribeRunOfALeftover(t *testing.T) {
	isolateRowHome(t)
	leftover := cancelledThrough(t, jobs.KindProvision, "dev", jobs.ItemFailed, leftoverCause)
	clean := cancelledThrough(t, jobs.KindProvision, "dev", jobs.ItemSkipped, jobs.CancelledDetail)
	scan := cancelledThrough(t, jobs.KindScan, "/home/u/w/app", jobs.ItemFailed, "scan failed: db")

	for _, tc := range []struct {
		name string
		run  jobs.Run
		want string
	}{
		{"a creation whose clean-up failed", leftover, "⊘ Provision of dev was cancelled — " + leftoverCause},
		{"a creation cleanly cancelled", clean, "⊘ Provision of dev was cancelled"},
		{"a scan cancelled with a failed target is no leftover", scan, "⊘ Scan of ~/w/app was cancelled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DescribeRun(tc.run)
			if got.State != indicator.Cancelled {
				t.Errorf("State = %v, want the cancelled indicator", got.State)
			}
			if s := got.Detail.String(); s != tc.want {
				t.Errorf("Detail = %q, want %q", s, tc.want)
			}
		})
	}
}
