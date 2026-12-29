package clusters

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// DEVDESK-1081: what the view says when the cluster is there and the install failed.

func routingOutcome(t *testing.T, m Model, name string, why cluster.RoutingFailure) ClusterCreatedMsg {
	t.Helper()
	n := mustParse(name)
	return ClusterCreatedMsg{
		Name: n, Context: m.jobsContext, Started: true,
		Err: cluster.NewRoutingError(n, cluster.RoutingGatewayAPI, why, "boom", nil),
	}
}

func TestAFailedInstallNeverAnnouncesSuccess(t *testing.T) {
	for _, tc := range []struct {
		why  cluster.RoutingFailure
		tail string
	}{
		{cluster.RoutingFailureImagePull, "its image could not be pulled"},
		{cluster.RoutingFailureNotReady, "it did not become ready in time"},
		{cluster.RoutingFailureEngine, "the engine is unreachable"},
		{cluster.RoutingFailureUnknown, "check logs"},
	} {
		t.Run(tc.tail, func(t *testing.T) {
			m := loaded(t)
			m, cmd := step(t, m, routingOutcome(t, m, "dev", tc.why))

			want := "'dev' is ready, Gateway API not installed: " + tc.tail
			if got := m.footer.Text(); got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelError {
				t.Errorf("level = %v, want Error", m.footer.Level())
			}
			if strings.Contains(m.footer.Text(), "copies the KUBECONFIG") {
				t.Errorf("success announced: %q", m.footer.Text())
			}
			if m.selectAfterList != "dev" {
				t.Errorf("selectAfterList = %q, want the cursor on the cluster that is there", m.selectAfterList)
			}
			if cmd == nil {
				t.Error("the list is not read again")
			}
		})
	}
}

func TestAnInstallWithNoAnswerIsNotSaidMissing(t *testing.T) {
	m := loaded(t)
	m, _ = step(t, m, routingOutcome(t, m, "dev", cluster.RoutingFailureNoAnswer))

	got := m.footer.Text()
	if !strings.Contains(got, "installed") || !strings.Contains(got, "HTTP port did not answer") {
		t.Errorf("footer = %q, want installed, but the HTTP port did not answer", got)
	}
	if strings.Contains(got, "not installed") || strings.Contains(got, "copies the KUBECONFIG") {
		t.Errorf("footer = %q", got)
	}
}

func TestTheFailedInstallKeepsItsReasonAt80Columns(t *testing.T) {
	name := strings.Repeat("a", 40)
	for _, tc := range []struct {
		why  cluster.RoutingFailure
		tail string
	}{
		{cluster.RoutingFailureImagePull, "Gateway API not installed: its image could not be pulled"},
		{cluster.RoutingFailureNotReady, "Gateway API not installed: it did not become ready in time"},
		{cluster.RoutingFailureEngine, "Gateway API not installed: the engine is unreachable"},
		{cluster.RoutingFailureUnknown, "Gateway API not installed: check logs"},
		{cluster.RoutingFailureNoAnswer, "but the HTTP port did not answer"},
	} {
		t.Run(tc.tail, func(t *testing.T) {
			m := resized(t, loaded(t), 80, 24)
			m, _ = step(t, m, routingOutcome(t, m, name, tc.why))

			lines := strings.Split(ansi.Strip(m.RenderFooter(80)), "\n")
			if got := lines[len(lines)-1]; !strings.Contains(got, tc.tail) {
				t.Errorf("footer at 80 = %q, want %q kept", got, tc.tail)
			}
		})
	}
}

func TestTheJobOfAFailedInstallIsFailedWithItsSentence(t *testing.T) {
	m := loaded(t)
	msg := routingOutcome(t, m, "dev", cluster.RoutingFailureNotReady)
	tr := msg.Transition()
	if tr.State != jobs.ItemFailed || tr.Detail != cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, cluster.RoutingFailureNotReady) {
		t.Errorf("Transition = %+v", tr)
	}
}

func TestARememberedFailedInstallIsSaidAgain(t *testing.T) {
	for _, tc := range []struct {
		why  cluster.RoutingFailure
		want []string
		not  string
	}{
		{cluster.RoutingFailureImagePull, []string{"'dev'", "is ready, Gateway API not installed", "its image could not be pulled"}, "Failed to provision"},
		{cluster.RoutingFailureNoAnswer, []string{"HTTP port did not answer"}, "not installed"},
	} {
		t.Run(tc.want[len(tc.want)-1], func(t *testing.T) {
			failure := provisionFailure(7, "dev", ctxName)
			failure.Detail = cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, tc.why)
			m := fed(t, loaded(t))
			m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{failure}})

			got := m.status()
			for _, want := range tc.want {
				if !strings.Contains(got.Text, want) {
					t.Errorf("status() = %q, want %q", got.Text, want)
				}
			}
			if strings.Contains(got.Text, tc.not) || got.Level != components.LevelError {
				t.Errorf("status() = %+v", got)
			}
		})
	}
}

// The tool's wait expires: the install is skipped, and the message says so.
func TestAToolWaitThatExpiresSaysGatewayAPIWasNotInstalled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		gateway bool
	}{{"gateway", true}, {"none", false}} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := routingForm(t, config.Default())
			expired := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, mustParse("dev"), "", context.DeadlineExceeded)
			expired.ClusterLeft = true
			fake.CreateErr = expired
			if tc.gateway {
				m = withGateway(t, m)
			}
			m, _, res := createdNow(t, m)
			if !errors.Is(res.Err, context.DeadlineExceeded) {
				t.Fatalf("setup: Err = %v", res.Err)
			}
			useRelistAfter(t, 0)
			res.Context = m.jobsContext
			detail := res.Transition().Detail
			if said := strings.Contains(detail, "Gateway API was not installed"); said != tc.gateway {
				t.Errorf(":jobs detail = %q, says it = %v, want %v", detail, said, tc.gateway)
			}
			m, _ = step(t, m, res)

			got := m.footer.Text()
			said := strings.Contains(got, "Gateway API") && strings.Contains(got, "not installed")
			if said != tc.gateway {
				t.Errorf("footer = %q, says Gateway API not installed = %v, want %v", got, said, tc.gateway)
			}

			failure := provisionFailure(7, "dev", ctxName)
			failure.Detail = detail
			later := feed(t, fed(t, loaded(t)), jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{failure}})
			remembered := later.status().Text
			if said := strings.Contains(remembered, "Gateway API not installed"); said != tc.gateway {
				t.Errorf("remembered failure = %q, says it = %v, want %v", remembered, said, tc.gateway)
			}
		})
	}
}

// The kubeconfig cannot be secured: the install is skipped too, and the message says so.
func TestAnUnsecuredKubeconfigSaysGatewayAPIWasNotInstalled(t *testing.T) {
	for _, gateway := range []bool{true, false} {
		m := resized(t, loaded(t), 80, 24)
		name := mustParse("dev")
		failed := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, name, "boom", nil)
		failed.RoutingSkipped = gateway
		mode := cluster.RoutingNone
		if gateway {
			mode = cluster.RoutingGatewayAPI
		}
		res := ClusterCreatedMsg{Name: name, Context: m.jobsContext, Started: true, Routing: mode, Err: failed}

		detail := res.Transition().Detail
		if said := strings.Contains(detail, "Gateway API was not installed"); said != gateway {
			t.Errorf("gateway %v: :jobs detail = %q", gateway, detail)
		}
		m, _ = step(t, m, res)
		lines := strings.Split(ansi.Strip(m.RenderFooter(80)), "\n")
		if said := strings.Contains(lines[len(lines)-1], "Gateway API not installed"); said != gateway {
			t.Errorf("gateway %v: footer at 80 = %q", gateway, lines[len(lines)-1])
		}
	}
}
