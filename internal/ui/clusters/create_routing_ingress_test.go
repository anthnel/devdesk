package clusters

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-1079: the Ingress value of the Routing field, on a backend that offers both modes.

// bothBackend is the backend of routingBackend with Ingress added after Gateway API.
func bothBackend() *clustertest.Fake {
	f := formBackend()
	c := formCaps()
	c.Routings = clustertest.New().WithRouting(cluster.RoutingGatewayAPI, cluster.RoutingIngress).Caps.Routings
	f.Caps = c
	return f
}

func bothModel(t *testing.T, cfg *config.Config, host cluster.HostFacts, rows ...ClusterRow) (Model, *clustertest.Fake) {
	t.Helper()
	fake := bothBackend()
	prereq := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion}, Host: host,
	})
	m := readyWith(t, cfg, fake, prereq, rows...)
	return resized(t, m, 120, 100), fake
}

func bothForm(t *testing.T, cfg *config.Config, rows ...ClusterRow) (Model, *clustertest.Fake) {
	t.Helper()
	m, fake := bothModel(t, cfg, cluster.HostFacts{}, rows...)
	return openedChecked(t, m), fake
}

func routingValue(t *testing.T, m Model) string {
	t.Helper()
	return valueOf(t, m, "Routing")
}

// withIngress chooses Ingress from whatever the field holds.
func withIngress(t *testing.T, m Model) Model {
	t.Helper()
	m = focusOn(t, m, "Routing")
	for range 3 {
		if strings.HasPrefix(routingValue(t, m), "Ingress") {
			return m
		}
		m, _ = press(t, m, "right")
	}
	t.Fatalf("→ never reaches Ingress, the field holds %q", routingValue(t, m))
	return m
}

func TestTheArrowsCycleTheThreeRoutings(t *testing.T) {
	m, _ := bothForm(t, config.Default())
	m = focusOn(t, m, "Routing")

	for _, step := range []struct{ key, want string }{
		{"right", "Gateway API  (2 of 3)"},
		{"right", "Ingress  (3 of 3)"},
		{"right", "None  (1 of 3)"},
		{"left", "Ingress  (3 of 3)"},
		{"left", "Gateway API  (2 of 3)"},
		{"left", "None  (1 of 3)"},
	} {
		m, _ = press(t, m, step.key)
		if got := routingValue(t, m); got != step.want {
			t.Fatalf("%q: Routing = %q, want %q", step.key, got, step.want)
		}
		if strings.HasPrefix(step.want, "None") {
			wantNoLine(t, m, "HTTP port")
			continue
		}
		if got := valueOf(t, m, "HTTP port"); got != "8081" {
			t.Errorf("%s: HTTP port = %q, want 8081", step.want, got)
		}
		if got := valueOf(t, m, "HTTPS port"); got != "8443" {
			t.Errorf("%s: HTTPS port = %q, want 8443", step.want, got)
		}
	}
}

func TestABackendWithGatewayAPIOnlyKeepsTwoValues(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = focusOn(t, m, "Routing")
	for _, want := range []string{"Gateway API  (2 of 2)", "None  (1 of 2)"} {
		m, _ = press(t, m, "right")
		if got := routingValue(t, m); got != want {
			t.Fatalf("Routing = %q, want %q", got, want)
		}
	}
}

func TestSwitchingBetweenTheRoutedModesKeepsTheTypedPorts(t *testing.T) {
	m, _ := bothForm(t, config.Default())
	m = setPort(t, withGateway(t, m), "HTTP port", "18080")
	m = setPort(t, m, "HTTPS port", "18443")
	for _, key := range []string{"right", "left"} {
		m, _ = press(t, focusOn(t, m, "Routing"), key)
		if got := valueOf(t, m, "HTTP port"); got != "18080" {
			t.Errorf("after %q: HTTP port = %q, want 18080", key, got)
		}
		if got := valueOf(t, m, "HTTPS port"); got != "18443" {
			t.Errorf("after %q: HTTPS port = %q, want 18443", key, got)
		}
	}
}

func TestTheSetOfKeysDoesNotChangeWithIngress(t *testing.T) {
	m, _ := bothForm(t, config.Default())
	on := focusOn(t, m, "Routing")
	want := testutil.ShortcutKeys(on.GetShortcuts())
	ing := withIngress(t, m)
	for where, at := range map[string]Model{
		"Routing": ing, "HTTP port": focusOn(t, ing, "HTTP port"), "HTTPS port": focusOn(t, ing, "HTTPS port"),
	} {
		if got := testutil.ShortcutKeys(at.GetShortcuts()); !slices.Equal(got, want) {
			t.Errorf("%s: keys %v, want %v", where, got, want)
		}
	}
}

func TestARefusedProfileGreysIngressWithItsOwnReason(t *testing.T) {
	node80 := pinnedProfile("web")
	node80.Ports = []config.ProfilePort{{HostPort: 9000, NodePort: 80}}
	node443 := pinnedProfile("tls")
	node443.Ports = []config.ProfilePort{{HostPort: 9000, NodePort: 443}}
	planes := profileNamed("ha", "control-plane", "control-plane")

	for _, tc := range []struct {
		name    string
		profile config.ClusterProfile
		reason  func(cluster.RoutingMode) string
	}{
		{"node port 80", node80, cluster.RoutingNodePortsReason},
		{"node port 443", node443, cluster.RoutingNodePortsReason},
		{"two control planes", planes, cluster.RoutingControlPlanesReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := bothForm(t, configWith(tc.profile))
			m, _ = press(t, focusOn(t, m, "Profile"), "right")
			m = focusOn(t, m, "Routing")
			if s := changeShortcut(t, m); !s.Disabled {
				t.Fatalf("shortcut = %+v, want greyed", s)
			}
			// ← from None is Ingress, the last value.
			m, _ = press(t, m, "left")
			if got, want := m.footer.Text(), tc.reason(cluster.RoutingIngress); got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelWarning {
				t.Errorf("level = %v, want Warning", m.footer.Level())
			}
			if got := routingValue(t, m); !strings.HasPrefix(got, "None") {
				t.Errorf("the greyed value changed to %q", got)
			}
		})
	}
}

func TestAnInvalidPortGreysCreateUnderIngress(t *testing.T) {
	published := pinnedProfile("ports")
	published.Ports = []config.ProfilePort{{HostPort: 9000, NodePort: 30000}}

	for _, tc := range []struct{ name, label, value, reason string }{
		{"same ports", "HTTPS port", "8081", cluster.ReasonRoutingSamePorts},
		{"zero", "HTTP port", "0", "HTTP port: " + cluster.ReasonRoutingPort},
		{"too high", "HTTP port", "99999", "HTTP port: " + cluster.ReasonRoutingPort},
		{"not a number", "HTTP port", "abc", "HTTP port: " + cluster.ReasonRoutingPort},
		{"published by the profile", "HTTP port", "9000", "HTTP port: " + cluster.ReasonRoutingPortInProfile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := bothForm(t, configWith(published))
			m, _ = press(t, focusOn(t, m, "Profile"), "right")
			m = setPort(t, withIngress(t, m), tc.label, tc.value)
			wantRefused(t, m, tc.label, tc.reason)
		})
	}
}

func TestTheWarningsOfAnIngressCreation(t *testing.T) {
	t.Run("held port, read in the Cmd only", func(t *testing.T) {
		calls := useTable(t, listener("tcp", "127.0.0.1", 8081))
		m, _ := bothModel(t, config.Default(), cluster.HostFacts{})
		m, cmd := formOpened(t, m)
		if n := calls.Load(); n != 0 {
			t.Fatalf("%d socket table reads in Update, want 0 (Rule 110)", n)
		}
		m = withIngress(t, feed(t, m, checksOf(t, cmd)))
		if want := heldSentence(t)[0].Text; !strings.Contains(flat(m), want) || !strings.Contains(flat(m), "Warnings (1)") {
			t.Errorf("want one warning %q:\n%s", want, bodyText(m))
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("%d socket table reads, want 1", n)
		}
	})
	t.Run("low port on a rootless engine", func(t *testing.T) {
		m, _ := bothModel(t, config.Default(), cluster.HostFacts{Engine: "docker", Rootless: cluster.KnownYes})
		m = setPort(t, withIngress(t, openedChecked(t, m)), "HTTP port", "80")
		if want := cluster.RoutingPrivilegedPortWarning(80); !strings.Contains(flat(m), want) {
			t.Errorf("want %q:\n%s", want, bodyText(m))
		}
	})
	t.Run("registries without docker.io", func(t *testing.T) {
		useRegistryDirs(t, nil)
		m, _ := bothForm(t, configWith(registryProfile("mirror", corp(corpDir))))
		m, _ = press(t, focusOn(t, m, "Profile"), "right")
		m = withIngress(t, m)
		if want := cluster.RoutingImageNotMirroredWarning(cluster.RoutingIngress); !strings.Contains(flat(m), want) {
			t.Errorf("want %q:\n%s", want, bodyText(m))
		}
	})
}

func TestTheSummarySaysWhatIngressWillDo(t *testing.T) {
	m, _ := bothForm(t, config.Default())
	m = withIngress(t, m)
	entries := summaryOf(t, m)
	if hasEntry(entries, "Gateway API") {
		t.Error("the Ingress summary holds a Gateway API entry")
	}
	for label, wants := range map[string][]string{
		"Ingress": {"v0.0.0 (Fake)", "Fake v0.0.0"},
		"HTTP":    {"127.0.0.1:8081"},
		"HTTPS":   {"127.0.0.1:8443 (needs a certificate you configure)"},
		"Time":    {"Ingress: a few seconds more"},
	} {
		got := strings.Join(strings.Fields(entryNamed(t, entries, label).full(" ")), " ")
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s = %q, want %q", label, got, want)
			}
		}
	}
	if got := parseSummary(t, m).imageText(); got != pinnedRef+"registry.example/fake:v0.0.0" {
		t.Errorf("Images = %q, want the node image then the routing's", got)
	}
	m = resized(t, m, 80, 24)
	for _, l := range bodyOf(m) {
		if w := lineWidth(l); w > 78 {
			t.Errorf("a line is %d cells wide: %q", w, l)
		}
	}
}

func TestCreateSendsIngressForEveryWorkerCount(t *testing.T) {
	for workers := range cluster.MaxFormWorkers + 1 {
		m, fake := bothForm(t, config.Default())
		m = focusOn(t, m, "Workers")
		for range workers {
			m, _ = press(t, m, "right")
		}
		_, _, res := createdNow(t, withIngress(t, m))
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		wantRouting(t, fake, cluster.Routing{Mode: cluster.RoutingIngress, HTTPPort: 8081, HTTPSPort: 8443})
		if _, got := fake.Requests()[0].Profile.Topology(); got != workers {
			t.Errorf("workers = %d, want %d", got, workers)
		}
	}
}

func TestCancellingAnIngressCreationCompensates(t *testing.T) {
	m, fake := bothForm(t, config.Default())
	fake.HoldCreate = make(chan struct{})
	fake.InterruptLeaves = true
	m = withIngress(t, m)
	useLane(t)
	useHome(t, t.TempDir(), nil)
	m, _ = press(t, focusOn(t, m, "Name"), "down")
	_, start, started := submitted(t, m)
	if !started {
		t.Fatal("Create started nothing")
	}
	run := startedBy(t, start)
	done := make(chan ClusterCreatedMsg, 1)
	go func() {
		created, _ := testutil.Msg(run.Next()).(ClusterCreatedMsg)
		done <- created
	}()
	insideCreate(t, fake)
	start.Cancel()

	select {
	case res := <-done:
		if !res.Undone || res.UndoErr != nil {
			t.Errorf("Undone %v, UndoErr %v, want a compensated creation", res.Undone, res.UndoErr)
		}
	case <-time.After(liveBound):
		t.Fatal("the creation never ended")
	}
	wantRouting(t, fake, cluster.DefaultRouting(cluster.RoutingIngress))
}

// The footer of a failed install, per mode. The Gateway API rows are the texts shipped before Ingress.
func TestTheFailedInstallNamesItsMode(t *testing.T) {
	for _, tc := range []struct {
		mode cluster.RoutingMode
		why  cluster.RoutingFailure
		want string
	}{
		{cluster.RoutingGatewayAPI, cluster.RoutingFailureImagePull, "'dev' is ready, Gateway API not installed: its image could not be pulled"},
		{cluster.RoutingGatewayAPI, cluster.RoutingFailureNotReady, "'dev' is ready, Gateway API not installed: it did not become ready in time"},
		{cluster.RoutingGatewayAPI, cluster.RoutingFailureEngine, "'dev' is ready, Gateway API not installed: the engine is unreachable"},
		{cluster.RoutingGatewayAPI, cluster.RoutingFailureUnknown, "'dev' is ready, Gateway API not installed: check logs"},
		{cluster.RoutingGatewayAPI, cluster.RoutingFailureNoAnswer, "'dev' is ready, Gateway API installed, but the HTTP port did not answer"},
		{cluster.RoutingIngress, cluster.RoutingFailureImagePull, "'dev' is ready, Ingress not installed: its image could not be pulled"},
		{cluster.RoutingIngress, cluster.RoutingFailureNotReady, "'dev' is ready, Ingress not installed: it did not become ready in time"},
		{cluster.RoutingIngress, cluster.RoutingFailureEngine, "'dev' is ready, Ingress not installed: the engine is unreachable"},
		{cluster.RoutingIngress, cluster.RoutingFailureUnknown, "'dev' is ready, Ingress not installed: check logs"},
		{cluster.RoutingIngress, cluster.RoutingFailureNoAnswer, "'dev' is ready, Ingress installed, but the HTTP port did not answer"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			n := mustParse("dev")
			// Fresh from the creation.
			m := resized(t, loaded(t), 80, 24)
			msg := ClusterCreatedMsg{Name: n, Context: m.jobsContext, Started: true, Err: cluster.NewRoutingError(n, tc.mode, tc.why, "boom", nil)}
			if tr := msg.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.RoutingFailedMessage(tc.mode, tc.why) {
				t.Errorf("Transition = %+v", tr)
			}
			m, _ = step(t, m, msg)
			if got := m.footer.Text(); got != tc.want || m.footer.Level() != components.LevelError {
				t.Errorf("footer = %q (%v), want %q at Error", got, m.footer.Level(), tc.want)
			}
			// Remembered by :jobs.
			failure := provisionFailure(7, "dev", ctxName)
			failure.Detail = cluster.RoutingFailedMessage(tc.mode, tc.why)
			later := feed(t, fed(t, loaded(t)), jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{failure}})
			for range 2 { // repeated until a key reads it
				if got := later.status(); got.Text != tc.want || got.Level != components.LevelError {
					t.Errorf("status() = %+v, want %q at Error", got, tc.want)
				}
			}
		})
	}
}

func TestAFailedIngressInstallKeepsItsReasonAt80Columns(t *testing.T) {
	name := strings.Repeat("a", 20)
	n := mustParse(name)
	for _, why := range []cluster.RoutingFailure{
		cluster.RoutingFailureImagePull, cluster.RoutingFailureNotReady, cluster.RoutingFailureEngine,
		cluster.RoutingFailureUnknown, cluster.RoutingFailureNoAnswer,
	} {
		m, fake := bothForm(t, config.Default())
		fake.RoutingErr = cluster.NewRoutingError(n, cluster.RoutingIngress, why, "boom", nil)
		m, _, res := createdNow(t, withIngress(t, m))
		useRelistAfter(t, 0)
		res.Context = m.jobsContext
		res.Name = n
		m, _ = step(t, resized(t, m, 80, 24), res)

		lines := strings.Split(ansi.Strip(m.RenderFooter(80)), "\n")
		got := lines[len(lines)-1]
		if !strings.Contains(got, "is ready") || !strings.Contains(got, "Ingress") {
			t.Errorf("why %v: footer at 80 = %q, want the Ingress sentence", why, got)
		}
		tail := map[cluster.RoutingFailure]string{
			cluster.RoutingFailureImagePull: "Ingress not installed: its image could not be pulled",
			cluster.RoutingFailureNotReady:  "Ingress not installed: it did not become ready in time",
			cluster.RoutingFailureEngine:    "Ingress not installed: the engine is unreachable",
			cluster.RoutingFailureUnknown:   "Ingress not installed: check logs",
			cluster.RoutingFailureNoAnswer:  "Ingress installed, but the HTTP port did not answer",
		}[why]
		if !strings.Contains(got, tail) {
			t.Errorf("why %v: footer at 80 = %q, want %q kept", why, got, tail)
		}
	}
}

// The wait expired, or the kubeconfig could not be secured: the install was skipped, and the mode is said.
func TestASkippedInstallNamesItsMode(t *testing.T) {
	timeout := func() *cluster.Error {
		e := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, mustParse("dev"), "", context.DeadlineExceeded)
		e.ClusterLeft = true
		return e
	}
	unsafe := func() *cluster.Error {
		e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, mustParse("dev"), "boom", nil)
		e.RoutingSkipped = true
		return e
	}
	for _, tc := range []struct {
		name    string
		err     func() *cluster.Error
		ingress bool
		label   string
		footer  string
	}{
		{"gateway timeout", timeout, false, "Gateway API", "'dev' left in place, not ready in time: Gateway API not installed"},
		{"gateway kubeconfig", unsafe, false, "Gateway API", "'dev': kubeconfig not secured, Gateway API not installed"},
		{"ingress timeout", timeout, true, "Ingress", "'dev' left in place, not ready in time: Ingress not installed"},
		{"ingress kubeconfig", unsafe, true, "Ingress", "'dev': kubeconfig not secured, Ingress not installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := bothForm(t, config.Default())
			fake.CreateErr = tc.err()
			if tc.ingress {
				m = withIngress(t, m)
			} else {
				m = withGateway(t, m)
			}
			m, _, res := createdNow(t, m)
			useRelistAfter(t, 0)
			res.Context = m.jobsContext
			res.Name = mustParse("dev")
			detail := res.Transition().Detail
			if want := tc.err().UserMessage() + "; " + tc.label + " was not installed"; detail != want {
				t.Errorf(":jobs detail = %q, want %q", detail, want)
			}
			m, _ = step(t, m, res)
			if got := m.footer.Text(); got != tc.footer {
				t.Errorf("footer = %q, want %q", got, tc.footer)
			}

			failure := provisionFailure(7, "dev", ctxName)
			failure.Detail = detail
			later := feed(t, fed(t, loaded(t)), jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{failure}})
			if got := later.status().Text; got != tc.footer {
				t.Errorf("remembered failure = %q, want %q", got, tc.footer)
			}
		})
	}
}

func TestTheHelpSaysWhatBothRoutingsDo(t *testing.T) {
	m, _ := bothForm(t, config.Default())
	var body string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Routing" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal(`the help has no "Routing" section`)
	}
	for _, want := range []string{
		"unless you choose Gateway API or Ingress", "IngressClass", "traefik", "default",
		"traefik.ingress.kubernetes.io/router.entrypoints: websecure",
		"404", "127.0.0.1", "8081", "8443", "no certificate",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the Routing section never says %q", want)
		}
	}
}

// A backend with Gateway API only: the help never describes a mode the form does not offer.
func TestTheHelpSaysNothingOfIngressWithoutIt(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	var titled bool
	for _, s := range m.GetHelpContent().Sections {
		titled = titled || s.Title == "Routing with Gateway API"
		if strings.Contains(s.Title+s.Body, "Ingress") {
			t.Errorf("the %q section says Ingress", s.Title)
		}
	}
	if !titled {
		t.Error(`the help has no "Routing with Gateway API" section`)
	}
}

// A backend with Ingress only: the help describes that mode and never names Gateway API.
func TestTheHelpSaysNothingOfGatewayAPIWithoutIt(t *testing.T) {
	fake := formBackend()
	c := formCaps()
	c.Routings = clustertest.New().WithRouting(cluster.RoutingIngress).Caps.Routings
	fake.Caps = c
	m := readyWith(t, config.Default(), fake, cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion},
	}))

	var body string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Routing with Ingress" {
			body = s.Body
		}
		if strings.Contains(s.Title+s.Body, "Gateway") {
			t.Errorf("the %q section says Gateway", s.Title)
		}
	}
	for _, want := range []string{"unless you choose Ingress", "IngressClass", "no certificate"} {
		if !strings.Contains(body, want) {
			t.Errorf("the Routing with Ingress section never says %q", want)
		}
	}
}
