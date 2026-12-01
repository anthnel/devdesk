package clusters

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-63a2 (DEVDESK-880), step 15 and the S9 rule of the plan: the proxy of the machine may carry credentials,
// the form SAYS so (a warning) and never SHOWS the value. A canary stands where a credential would be (the
// password of HTTPS_PROXY, read through the seam proxyForward) and a walk through the whole gesture, from N
// to the bilan, asserts it is on no surface: the body at each step, the footer, the header, the shortcuts and
// the help, the log, the registration of the run, the request the backend received, the messages of the
// view and the environment of the process. canary.AssertPresent first proves the test can see it.

func TestAProxyCredentialIsAnnouncedAndNeverReachesASurface(t *testing.T) {
	useLane(t)
	home, files := canary.Home(t)
	useHome(t, home, nil)
	logs := canary.CaptureLog(t, "DevDesk log")
	var recorded []string

	m := modelWithConfig(t, configWith(profileNamed("ci", "control-plane")))
	useProxy(t, proxyWithCredentials(canary.Value))
	canary.AssertPresent(t, canary.Lines("the proxy the seam gives", func() []string { return proxyForward().Environ(nil) }))

	fake := formBackend()
	var cur Model
	var surfaces canary.Surfaces
	surfaces.Add(
		logs, files, canary.Environ("DevDesk process environment"),
		canary.Text("body", func() string { return stripped(cur.Render()) }),
		canary.Text("raw body", func() string { return cur.Render() }),
		canary.Text("footer", func() string { return stripped(cur.RenderFooter(160)) }),
		canary.Lines("footer status", func() []string { return []string{cur.footerStatus().Text, cur.status().Text, cur.footer.Text()} }),
		canary.Lines("header", func() []string {
			var out []string
			for _, i := range cur.GetHeaderInfo("work") {
				out = append(out, i.Key, i.Value)
			}
			return out
		}),
		canary.Lines("shortcuts", func() []string {
			var out []string
			for _, s := range cur.GetShortcuts() {
				out = append(out, s.Key, s.Description)
			}
			return out
		}),
		canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
		canary.Lines("what the registry and the backend saw", func() []string { return recorded }),
		canary.Lines("requests of the backend", func() []string {
			var out []string
			for _, r := range fake.Requests() {
				out = append(out, fmt.Sprintf("%+v", r))
			}
			return out
		}),
	)
	check := func(step string) {
		t.Helper()
		t.Logf("canary check after: %s", step)
		surfaces.AssertAbsent(t)
	}
	look := func(v any) { recorded = append(recorded, fmt.Sprintf("%+v %#v", v, v)) }

	m, _ = step(t, m, answerOf(fake, formPrereq()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq})
	cur = m
	check("the list")

	m, cmd := formOpened(t, m)
	cur = m
	check("N")
	msg := checksOf(t, cmd)
	look(msg)
	m = feed(t, m, msg)
	cur = m
	check("the checks are back")

	// The fact is said, in words, and the value is not.
	if !strings.Contains(flat(m), cluster.WarnProxyCredentials) {
		t.Fatalf("the warning about the proxy credentials is not on screen:\n%s", bodyText(m))
	}

	for _, key := range []string{"right", "down"} {
		m, _ = press(t, m, key)
		cur = m
		check(key)
	}
	m = typeText(t, m, "-1")
	cur = m
	check("a name typed")
	m = atButton(t, m)
	cur = m
	check("the button")

	m, start, started := submitted(t, m)
	cur = m
	if !started {
		t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
	}
	look(start.Run)
	look(start)
	check("Create")

	startedMsg := startedBy(t, start)
	look(startedMsg.Transition())
	created := createdBy(t, startedMsg)
	look(created)
	if created.Err != nil {
		t.Fatalf("Create failed: %v", created.Err)
	}
	reg := newRegistryAt(startAt)
	cur = feed(t, m, reg.changed(ctxName), created)
	look(cur.status())
	check("the bilan")

	if len(fake.Requests()) != 1 {
		t.Fatalf("%d requests, want 1", len(fake.Requests()))
	}
}
