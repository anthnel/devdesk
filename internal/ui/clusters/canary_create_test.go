package clusters

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/jobsview"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a2 (DEVDESK-880) and rule S9: the proxy of the machine may carry credentials,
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

// OC-64a1 (DEVDESK-882), security review: the road a creation takes when the user stops it. `K` in :jobs cuts
// the tool, then ONE compensating delete runs, and what the tool said when it failed (a proxy URL with its
// credentials is exactly what a failing pull prints) must not travel with it: not into the journal
// (logCompensation), not into the footer of :jobs where the user pressed K, not into the Detail the registry
// keeps (a fixed sentence, cluster.MsgCancelLeftover), not into the outcome, the registry, the failure
// memory, the files, the calls the backend received (the fake's journal and requests stand for the argv
// the real backend runs: the dedicated path and the name, never a value; the argv of `delete cluster` is
// asserted with fakecli in internal/kind) and not into the view of :clusters.
//
// Both ends of the compensation are walked: the one that removes everything and the one that fails with a
// cause that carries the canary. canary.AssertPresent first proves the test can see the value, on the proxy
// the seam gives and on the raw cause of the failure, before the redaction of cluster.NewError.
func TestAProxyCredentialNeverReachesASurfaceWhenACreationIsCancelled(t *testing.T) {
	rawCause := "the node image could not be pulled through http://user:" + canary.Value + "@proxy.example.com:3128/"
	for _, tc := range []struct {
		name      string
		deleteErr error
		// OC-64b: the verification that follows a compensation that worked.
		listErr  error // the read after the settle fails with a cause that carries the canary
		reappear int   // the late node: ReappearAfterDelete of the fake
		// wantLog is what the journal must say of the ending ("" = nothing is required of it).
		wantLog string
	}{
		{name: "the compensation removes everything"},
		{name: "the compensation fails with a cause that carries the canary",
			deleteErr: cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustParse("dev"), rawCause, nil)},
		{name: "the verification read fails with a cause that carries the canary",
			listErr: cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, rawCause, nil), wantLog: "could not verify"},
		{name: "the late node comes back after both deletes", reappear: 9, wantLog: "nodes appeared after the compensation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			home, files := canary.Home(t)
			useHome(t, home, nil)
			logs := canary.CaptureLog(t, "DevDesk log")
			start := modelAtHome(t) // building a model neutralises the proxy seam: set it after
			useProxy(t, proxyWithCredentials(canary.Value))
			canary.AssertPresent(t, canary.Lines("the proxy the seam gives", func() []string { return proxyForward().Environ(nil) }))
			canary.AssertPresent(t, canary.Text("the raw cause of the failing delete", func() string { return rawCause }))

			spy := newSpy()
			spy.InterruptLeaves = true
			spy.HoldCreate = make(chan struct{})
			spy.DeleteErr = tc.deleteErr
			spy.ReappearAfterDelete = tc.reappear
			spy.ListErr = tc.listErr

			// :jobs, where the user presses K, fed by a registry that follows the run.
			reg := newRegistryAt(startAt)
			id := reg.provision(ctxName, "dev")
			reg.start(id, "dev")
			var jobsModel tea.Model = jobsview.New(config.Default(), ctxName)
			jobsStep := func(msg tea.Msg) tea.Cmd {
				var cmd tea.Cmd
				jobsModel, cmd = jobsModel.Update(msg)
				return cmd
			}
			jobsStep(testutil.Resize(160, 24))
			jobsStep(jobs.ChangedMsg{Runs: reg.Snapshot(), Failures: reg.Failures(), Context: ctxName})
			jobsFooter := func() string {
				return ansi.Strip(jobsModel.(interface{ RenderFooter(int) string }).RenderFooter(160))
			}
			jobsBody := func() string { return ansi.Strip(jobsModel.(interface{ Render() string }).Render()) }

			var recorded []string
			look := func(v any) { recorded = append(recorded, fmt.Sprintf("%+v %#v", v, v)) }
			var cur Model
			var surfaces canary.Surfaces
			surfaces.Add(
				logs, files, canary.Environ("DevDesk process environment"),
				canary.Text("footer of :jobs", jobsFooter),
				canary.Text("body of :jobs", jobsBody),
				canary.Text("body of :clusters", func() string { return stripped(cur.Render()) }),
				canary.Text("raw body of :clusters", func() string { return cur.Render() }),
				canary.Text("footer of :clusters", func() string { return stripped(cur.RenderFooter(160)) }),
				canary.Lines("status of :clusters", func() []string { return []string{cur.status().Text, cur.footer.Text()} }),
				canary.Lines("what the registry, the outcome and the backend saw", func() []string { return recorded }),
				canary.Lines("calls of the backend", func() []string {
					var out []string
					for _, c := range spy.Calls() {
						out = append(out, fmt.Sprintf("%+v", c))
					}
					for _, r := range spy.Requests() {
						out = append(out, fmt.Sprintf("%+v", r))
					}
					return out
				}),
			)

			live := beginCreationOn(t, start, spy, "dev")
			insideCreate(t, spy.Fake)

			// K in :jobs: the notice says what the key does, and the run is asked to stop.
			cmd := jobsStep(testutil.Key(keymap.Kill))
			if _, asked := testutil.MsgOf[jobs.CancelMsg](cmd); !asked {
				t.Fatal("K in :jobs asked the router for nothing")
			}
			if !strings.Contains(jobsFooter(), "removing anything it made") {
				t.Fatalf("the footer of :jobs does not carry the notice of K, so the test would prove nothing there:\n%s", jobsFooter())
			}
			surfaces.AssertAbsent(t)
			reg.Cancel(id)
			live.started.Transition().Cancel() // what Registry.Cancel does with the cancel it was given

			created := live.outcome(t)
			look(created)
			look(created.Transition())
			look(live.start.Run)
			for _, err := range []error{created.Err, created.UndoErr} {
				if err != nil {
					look([]string{err.Error(), cluster.UserMessage(err), cluster.LogText(err)})
				}
			}
			if !created.Undone {
				t.Fatalf("the creation was not compensated: %+v", created)
			}
			if tc.deleteErr != nil || tc.listErr != nil || tc.reappear > 0 {
				if got := created.Transition().Detail; got != cluster.MsgCancelLeftover {
					t.Errorf("Detail = %q, want the fixed sentence %q", got, cluster.MsgCancelLeftover)
				}
			}

			reg.Apply(created.Transition())
			look(reg.Snapshot())
			look(reg.Failures())
			jobsStep(jobs.ChangedMsg{Runs: reg.Snapshot(), Failures: reg.Failures(), Context: ctxName})
			cur, _ = deliver(t, modelAtHome(t), ctxName, created)
			cur = feed(t, cur, reg.changed(ctxName))
			look(cur.status())
			surfaces.AssertAbsent(t)

			if tc.wantLog != "" {
				parts, err := logs.Read()
				if err != nil {
					t.Fatal(err)
				}
				var journal strings.Builder
				for _, p := range parts {
					journal.WriteString(p.Text)
				}
				if got := journal.String(); !strings.Contains(got, "compensation: ") || !strings.Contains(got, tc.wantLog) {
					t.Errorf("the journal lacks the ending of the verification (%q):\n%s", tc.wantLog, got)
				}
			}
			if tc.deleteErr != nil {
				// What the journal says of a failure is the redacted cause: the host stays, the identifier goes.
				parts, err := logs.Read()
				if err != nil {
					t.Fatal(err)
				}
				var journal strings.Builder
				for _, p := range parts {
					journal.WriteString(p.Text)
				}
				if got := journal.String(); !strings.Contains(got, "compensation: ") || !strings.Contains(got, "proxy.example.com") {
					t.Errorf("the journal lacks the redacted cause of the failed compensation:\n%s", got)
				}
			}
		})
	}
}
