package clusters

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-63b (DEVDESK-881) and rule S9: a loopback proxy is announced by its name and its address, and neither
// the credentials its value may carry nor a value of NO_PROXY (which can name internal hosts) reach any
// surface. The canary stands in the password of HTTPS_PROXY and in the NO_PROXY entries; a walk through the
// whole gesture, from N to the bilan of a creation that worked and of one that failed, asserts it is on no
// surface: the log, the files of the home, the body, the footer at two widths, the status, the header, the
// shortcuts, the help, the registration of the run and the requests the backend received (the argv of the
// tool is asserted with fakecli in internal/kind). canary.AssertPresent first proves the test can see it.

func TestALoopbackProxyAndItsNoProxyNeverReachASurface(t *testing.T) {
	rawCause := "the node image could not be pulled through http://user:" + canary.Value + "@127.0.0.1:3128/"
	for _, tc := range []struct {
		name      string
		createErr error
	}{
		{"a creation that worked", nil},
		{"a creation that failed with a cause that carries the canary",
			cluster.NewError(cluster.ClassImagePull, cluster.OpCreate, mustParse("dev"), rawCause, nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			home, files := canary.Home(t)
			useHome(t, home, nil)
			logs := canary.CaptureLog(t, "DevDesk log")
			var recorded []string

			m := modelWithConfig(t, configWith(profileNamed("ci", "control-plane")))
			useProxy(t, proxyOf(map[string]string{
				"HTTPS_PROXY": "http://user:" + canary.Value + "@127.0.0.1:3128",
				"NO_PROXY":    canary.Value + ".corp.example,10.0.0.0/8",
			}))
			canary.AssertPresent(t, canary.Lines("the proxy the seam gives", func() []string { return proxyForward().Environ(nil) }))
			canary.AssertPresent(t, canary.Text("the raw cause", func() string { return rawCause }))

			fake := formBackend()
			fake.CreateErr = tc.createErr
			var cur Model
			var surfaces canary.Surfaces
			surfaces.Add(
				logs, files, canary.Environ("DevDesk process environment"),
				canary.Text("body", func() string { return stripped(cur.Render()) }),
				canary.Text("raw body", func() string { return cur.Render() }),
				canary.Text("footer at 80", func() string { return stripped(cur.RenderFooter(80)) }),
				canary.Text("footer at 200", func() string { return stripped(cur.RenderFooter(200)) }),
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

			// The fact is said, by the name of the variable and the address with no credential, and
			// NO_PROXY is not cited.
			for _, want := range []string{cluster.WarnProxyCredentials, loopbackSentence("HTTPS_PROXY", loopbackHTTPS)} {
				if !strings.Contains(flat(m), want) {
					t.Fatalf("a warning is not on screen, so the test would prove nothing there: %q\n%s", want, bodyText(m))
				}
			}
			if strings.Contains(flat(m), "NO_PROXY") {
				t.Errorf("the form cites NO_PROXY:\n%s", bodyText(m))
			}

			for _, key := range []string{"right", "down", "down", "down", "down", "down"} {
				m, _ = press(t, m, key)
				cur = m
				check(key)
			}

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
			if tc.createErr == nil && created.Err != nil {
				t.Fatalf("Create failed: %v", created.Err)
			}
			if tc.createErr != nil && created.Err == nil {
				t.Fatal("the creation was meant to fail and did not")
			}
			if created.Err != nil {
				look([]string{created.Err.Error(), cluster.UserMessage(created.Err), cluster.LogText(created.Err)})
			}
			reg := newRegistryAt(startAt)
			cur = feed(t, m, reg.changed(ctxName), created)
			look(cur.status())
			look(reg.Snapshot())
			check("the bilan")

			if tc.createErr != nil && !strings.Contains(cur.footer.Text(), "Failed to provision cluster '") {
				t.Errorf("footer = %q, want the failure said, so the failing road was walked", cur.footer.Text())
			}
			if len(fake.Requests()) != 1 {
				t.Fatalf("%d requests, want 1", len(fake.Requests()))
			}
		})
	}
}
