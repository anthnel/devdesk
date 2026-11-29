package ociresources

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/trust"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-48 (DEVDESK-859), the view's half of `:pull <image>`. The router parses the line, refuses a
// reference the rule of internal/imagepull refuses (its own tests), and hands this view the
// request that already exists for an agent: ImagePullRequestedMsg (image_pull_start). There is no
// second path: the request becomes the run the registry browser's pull is (pullRun, same kind,
// same origin, same messages), whose work is pullOneImageCmd, so imagepull.Pull is the only thing
// that pulls and trust.yaml is read by it (guard G8). What these tests add to that path:
//
//   - the request is checked with the reference rule BEFORE any run or argv: a request that holds
//     an option, a space or a control character starts nothing (an agent's included: today only
//     the empty name is refused), says why in the footer (a keypress) or to the caller (a tool
//     call), and never repeats the value;
//   - the journal of the engine, on Docker and Podman, is the one of the verified pull as it is
//     today: `pull <ref>` unverified, `pull <repo>@<digest>` then `tag <repo>@<digest> <ref>`
//     verified, nothing at the request itself (Rule 110);
//   - `K` can stop it (the Cancel of the run's item), and stopping it cancels the context the
//     pull runs under;
//   - a pull already in flight for the reference starts no second one and says so (a keypress:
//     the browser's sentence; a tool call: the sentence it has today);
//   - a pull refused by the signature check says what the browser's pull says, and a pull the
//     engine could not even be asked for says the fixed sentence of docker.UnavailableMessage
//     like the other paths of the view (OC-24), not "Pull failed - check logs".

func pullRequestOn(t *testing.T, m Model, ref, invocation string) (Model, tea.Cmd) {
	t.Helper()
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	return step(t, m, ImagePullRequestedMsg{Image: ref, Invocation: invocation})
}

// workOf runs the work of the run a request started and feeds the messages back.
func workOf(t *testing.T, m Model, cmd tea.Cmd) (Model, RegistryPullStartingMsg, RegistryPullCompleteMsg) {
	t.Helper()
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("the request produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	var starting RegistryPullStartingMsg
	var done RegistryPullCompleteMsg
	for _, msg := range testutil.Msgs(start.Work("")) {
		switch typed := msg.(type) {
		case RegistryPullStartingMsg:
			starting = typed
		case RegistryPullCompleteMsg:
			done = typed
		}
	}
	return feed(t, m, starting, done), starting, done
}

func journalOf(fake *fakecli.Fake) [][]string {
	var out [][]string
	for _, inv := range fake.Invocations() {
		out = append(out, inv.Args)
	}
	return out
}

func startsOfCmd(cmd tea.Cmd) []jobs.StartMsg {
	var out []jobs.StartMsg
	for _, msg := range testutil.Msgs(cmd) {
		if s, ok := msg.(jobs.StartMsg); ok {
			out = append(out, s)
		}
	}
	return out
}

func refusalsOf(cmd tea.Cmd) []jobs.RefusedMsg {
	var out []jobs.RefusedMsg
	for _, msg := range testutil.Msgs(cmd) {
		if r, ok := msg.(jobs.RefusedMsg); ok {
			out = append(out, r)
		}
	}
	return out
}

// ── The run ──────────────────────────────────────────────────────────────────

func TestAPullRequestIsTheRunOfAPullAndAsksTheEngineNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, fakeUsers{})
		m, cmd := pullRequestOn(t, newTestModel(t), "nginx:1.27", "")

		starts := startsOfCmd(cmd)
		if len(starts) != 1 {
			t.Fatalf("the request started %d runs, want 1", len(starts))
		}
		run := starts[0].Run
		if run.Kind != jobs.KindPull || run.Origin != command.ViewOCIResources {
			t.Errorf("run = %s from %q, want a pull from the OCI view: `:jobs` sends the user back where pulls live", run.Kind, run.Origin)
		}
		if len(run.Items) != 1 || run.Items[0].Target != "nginx:1.27" {
			t.Errorf("run.Items = %+v, want the one reference typed as the target", run.Items)
		}
		if starts[0].Work == nil {
			t.Error("the run has no work")
		}
		if got := journalOf(fake); len(got) != 0 {
			t.Errorf("the request itself called the engine: %q (the work is a Cmd of the run, Rule 110)", got)
		}
		if m.footer.Text() != "" {
			t.Errorf("footer = %q, want nothing to say about a pull that starts", m.footer.Text())
		}
	})
}

// A request that came from a tool call keeps its invocation on the run it starts: the same path
// as before, which an agent depends on.
func TestAnAgentsPullKeepsItsInvocationOnTheRun(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{})
		_, cmd := pullRequestOn(t, newTestModel(t), "nginx:1.27", "inv-7")

		starts := startsOfCmd(cmd)
		if len(starts) != 1 || starts[0].Invocation != "inv-7" {
			t.Fatalf("starts = %+v, want one run carrying invocation inv-7", starts)
		}
	})
}

// The journal of an unverified pull (scan.image_verification off, or no rule): the reference as
// typed, one `pull`, no flag, no `--`.
func TestAPullRequestPullsTheReferenceItWasGivenOnBothEngines(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, fakeUsers{}, exchange(fakecli.Reply{}, "pull", "nginx:1.27"))
		m, cmd := pullRequestOn(t, newTestModel(t), "nginx:1.27", "")

		_, starting, done := workOf(t, m, cmd)

		if want := [][]string{{"pull", "nginx:1.27"}}; !reflect.DeepEqual(journalOf(fake), want) {
			t.Errorf("journal = %q, want exactly %q", journalOf(fake), want)
		}
		if done.Err != nil || done.ImageName != "nginx:1.27" || done.Replaces != "" {
			t.Errorf("completion = %+v, want a plain pull of nginx:1.27 that worked", done)
		}
		if starting.ImageName != "nginx:1.27" || starting.Cancel == nil {
			t.Errorf("starting = %+v, want the reference and a Cancel for `K`", starting)
		}
	})
}

// The verified pull as it is today (§3.82): the digest is pulled, then named the way it was asked
// for. The signature check reads trust.yaml (here the rule the policy loader returns).
func TestAVerifiedPullRequestPullsTheDigestThenTagsItOnBothEngines(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		prev := newPullDeps
		newPullDeps = func(*config.Config, *scan.Report) imagepull.Deps {
			return imagepull.Deps{
				Enabled:  true,
				Policy:   func() (trust.Policy, error) { return trust.Policy{Rules: []trust.Rule{corpRule}}, nil },
				Verifier: answer{verdict: trust.Verified},
				Digest:   func(string) (string, error) { return "sha256:new", nil },
				Current:  func(string) string { return "" },
				Tag:      docker.TagImage,
			}
		}
		t.Cleanup(func() { newPullDeps = prev })
		fake := engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{}, "pull", "registry.example.com/api@sha256:new"),
			exchange(fakecli.Reply{}, "tag", "registry.example.com/api@sha256:new", "registry.example.com/api:v1"),
		)
		m, cmd := pullRequestOn(t, newTestModel(t), "registry.example.com/api:v1", "")

		_, _, done := workOf(t, m, cmd)

		want := [][]string{
			{"pull", "registry.example.com/api@sha256:new"},
			{"tag", "registry.example.com/api@sha256:new", "registry.example.com/api:v1"},
		}
		if !reflect.DeepEqual(journalOf(fake), want) {
			t.Errorf("journal = %q, want exactly %q", journalOf(fake), want)
		}
		if done.Err != nil {
			t.Errorf("Err = %v", done.Err)
		}
	})
}

// ── K ────────────────────────────────────────────────────────────────────────

// inSequence unpacks what tea.Sequence returns, so a test can run its steps one by one and act
// between them (testutil.Msgs runs them back to back).
func inSequence(t *testing.T, cmd tea.Cmd) []tea.Cmd {
	t.Helper()
	value := reflect.ValueOf(cmd())
	if value.Kind() != reflect.Slice || value.Type().Elem() != reflect.TypeFor[tea.Cmd]() {
		t.Fatalf("the work of a pull is %T, want a tea.Sequence (the starting message, then the pull)", cmd())
	}
	out := make([]tea.Cmd, value.Len())
	for i := range out {
		out[i] = value.Index(i).Interface().(tea.Cmd)
	}
	return out
}

// `K` on the run in `:jobs` is Registry.CancelItem on the target: it calls the Cancel the
// starting message handed over, and that is the context imagepull.Pull runs under.
func TestKStopsAPullStartedByTheCommand(t *testing.T) {
	var seen context.Context
	prev := pullImageContext
	pullImageContext = func(ctx context.Context, _ string) error { seen = ctx; return ctx.Err() }
	t.Cleanup(func() { pullImageContext = prev })

	m, cmd := pullRequestOn(t, newTestModel(t), "nginx:1.27", "")
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("the request produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	_ = m

	registry := jobs.New()
	id := registry.Start(start.Run)
	steps := inSequence(t, start.Work(""))
	if len(steps) != 2 {
		t.Fatalf("the work has %d steps, want 2: starting, then the pull", len(steps))
	}

	starting, ok := steps[0]().(RegistryPullStartingMsg)
	if !ok || starting.Cancel == nil {
		t.Fatalf("first step = %#v, want RegistryPullStartingMsg with a Cancel", steps[0]())
	}
	if !registry.Apply(starting.Transition()) {
		t.Fatal("the registry refused the starting transition of the run")
	}
	if !registry.CancelItem(id, "nginx:1.27") {
		t.Fatal("K (CancelItem) on the running pull answered false: the pull cannot be stopped")
	}
	done, ok := steps[1]().(RegistryPullCompleteMsg)
	if !ok {
		t.Fatalf("second step = %#v, want RegistryPullCompleteMsg", steps[1]())
	}
	if seen == nil || seen.Err() == nil {
		t.Errorf("the pull ran under %v, want the context that K cancelled", seen)
	}
	if !errors.Is(done.Err, context.Canceled) {
		t.Errorf("Err = %v, want the cancellation of the context", done.Err)
	}
}

// ── A reference the rule refuses ─────────────────────────────────────────────

var refusedByTheRule = map[string]string{
	"empty":              "",
	"a space":            "nginx 1.27",
	"only blanks":        "   ",
	"an option":          "--all-tags",
	"an option and name": "--all-tags nginx",
	"a leading dash":     "-nginx:1.27",
	"a control sequence": "nginx\x1b[2J:1.27",
	"a bidi override":    "nginx\u202e:1.27",
	"a newline":          "nginx:1.27\n",
}

func isPlainText(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return !strings.Contains(s, "\n")
}

// A keypress's request (no invocation): nothing starts, the engine is not asked, the footer is an
// Error that says why with the sentence of the rule, and the value is not in it.
func TestARefusedReferenceStartsNothingAndTheFooterSaysWhy(t *testing.T) {
	for name, ref := range refusedByTheRule {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, fakeUsers{})
				m, cmd := pullRequestOn(t, newTestModel(t), ref, "")

				if starts := startsOfCmd(cmd); len(starts) != 0 {
					t.Fatalf("a run started for %q: %+v", ref, starts[0].Run)
				}
				if got := journalOf(fake); len(got) != 0 {
					t.Errorf("the engine was asked: %q", got)
				}
				why := imagepull.ValidateReference(ref)
				if why == nil {
					t.Fatalf("setup: the rule accepts %q", ref)
				}
				if m.footer.Level() != sharedcomponents.LevelError || !strings.Contains(m.footer.Text(), why.Error()) {
					t.Errorf("footer = %q (level %v), want an Error holding %q", m.footer.Text(), m.footer.Level(), why.Error())
				}
				if !isPlainText(m.footer.Text()) {
					t.Errorf("the footer holds a control or format character: %q", m.footer.Text())
				}
				if ref != "" && strings.TrimSpace(ref) != "" && !isPlainText(ref) && strings.Contains(m.footer.Text(), ref) {
					t.Errorf("the footer repeats the value: %q", m.footer.Text())
				}
			})
		})
	}
}

// A tool call's request (image_pull_start): the caller is told with the same sentence, through
// the refusal the router relays, and nothing starts. Today only the empty name is refused: a name
// that reads as an option would be started.
func TestARefusedReferenceFromAnAgentIsRefusedWithTheRulesSentence(t *testing.T) {
	for name, ref := range refusedByTheRule {
		t.Run(name, func(t *testing.T) {
			fake := engineWith(t, pinEngine(t, engine.Docker), fakeUsers{})
			_, cmd := pullRequestOn(t, newTestModel(t), ref, "inv-9")

			if starts := startsOfCmd(cmd); len(starts) != 0 {
				t.Fatalf("a run started for %q: %+v", ref, starts[0].Run)
			}
			refused := refusalsOf(cmd)
			if len(refused) != 1 || refused[0].Invocation != "inv-9" {
				t.Fatalf("refusals = %+v, want exactly one for inv-9", refused)
			}
			why := imagepull.ValidateReference(ref)
			if why == nil || !strings.Contains(refused[0].Reason, why.Error()) {
				t.Errorf("reason = %q, want it to hold the rule's %v", refused[0].Reason, why)
			}
			if !isPlainText(refused[0].Reason) {
				t.Errorf("the reason holds a control or format character: %q", refused[0].Reason)
			}
			if !isPlainText(ref) && strings.Contains(refused[0].Reason, ref) {
				t.Errorf("the reason repeats the value: %q", refused[0].Reason)
			}
			if got := journalOf(fake); len(got) != 0 {
				t.Errorf("the engine was asked: %q", got)
			}
		})
	}
}

// ── A pull already in flight ─────────────────────────────────────────────────

// What exists today, and what stays: the registry browser's pull says "Pull already in progress"
// in the footer and an agent's is refused with "This image is already being pulled". `:pull`
// reaches this view as a keypress's request, so it gets the footer one (a refusal to nobody is
// silent, Rule 130); the agent's sentence is not touched.
func TestASecondPullOfTheSameReferenceStartsNothingAndSaysSo(t *testing.T) {
	m := pulling(t, newTestModel(t), "nginx:1.27")

	m, cmd := pullRequestOn(t, m, "nginx:1.27", "")

	if starts := startsOfCmd(cmd); len(starts) != 0 {
		t.Fatalf("a second pull started: %+v", starts[0].Run)
	}
	if m.footer.Level() != sharedcomponents.LevelWarning || m.footer.Text() != "Pull already in progress" {
		t.Errorf("footer = %q (level %v), want the Warning the browser's pull gives", m.footer.Text(), m.footer.Level())
	}
}

func TestAnAgentsSecondPullIsStillRefusedWithItsSentence(t *testing.T) {
	m := pulling(t, newTestModel(t), "nginx:1.27")

	_, cmd := pullRequestOn(t, m, "nginx:1.27", "inv-2")

	refused := refusalsOf(cmd)
	if len(refused) != 1 || refused[0].Reason != "This image is already being pulled" {
		t.Errorf("refusals = %+v, want the sentence an agent reads today", refused)
	}
	if len(startsOfCmd(cmd)) != 0 {
		t.Error("a second pull started")
	}
}

// Another reference is another pull.
func TestAPullOfAnotherReferenceStartsWhileOneIsInFlight(t *testing.T) {
	m := pulling(t, newTestModel(t), "nginx:1.27")

	_, cmd := pullRequestOn(t, m, "redis:7", "")

	run, ok := startedPullRun(cmd)
	if !ok || len(run.Items) != 1 || run.Items[0].Target != "redis:7" {
		t.Errorf("run = %+v (started: %v), want a pull of redis:7", run, ok)
	}
}

// ── What the pull says when it fails ─────────────────────────────────────────

// Criterion 3: the footer of a pull the signature check refused is the one of the registry
// browser's pull of the same reference, word for word, and the run in `:jobs` says the same.
func TestARefusedSignatureSaysWhatTheBrowsersPullSays(t *testing.T) {
	calls := verifyingPull(t, trust.Unsigned, corpRule)
	const ref = "registry.example.com/api:v1"
	browser, _ := pullThroughTheView(t, ref)

	m, cmd := pullRequestOn(t, newTestModel(t), ref, "")
	m, _, done := workOf(t, m, cmd)

	if len(*calls) != 0 {
		t.Errorf("the engine was asked to pull: %q", *calls)
	}
	if m.footer.Level() != sharedcomponents.LevelError || !strings.Contains(m.footer.Text(), "trust.yaml:4") {
		t.Errorf("footer = %q (level %v), want the refusal naming the rule", m.footer.Text(), m.footer.Level())
	}
	if m.footer.Text() != browser.footer.Text() || m.footer.Level() != browser.footer.Level() {
		t.Errorf("footer = %q (%v), the browser's pull says %q (%v)", m.footer.Text(), m.footer.Level(), browser.footer.Text(), browser.footer.Level())
	}
	if tr := done.Transition(); tr.State != jobs.ItemFailed || !strings.Contains(tr.Detail, "trust.yaml:4") {
		t.Errorf("transition = %+v", tr)
	}
}

// OC-24: the engine could not be asked at all. The fixed sentence of the class and the engine,
// as the lists of this view say it, in place of the generic "Pull failed — check logs".
func TestAPullWithNoEngineSaysTheFixedSentence(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		other := engine.Docker
		if shape.Name == engine.Docker {
			other = engine.Podman
		}
		testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
		fakecli.Install(t, nil, other) // the binary of the configured engine is absent
		m, cmd := pullRequestOn(t, newTestModel(t), "nginx:1.27", "")

		m, _, done := workOf(t, m, cmd)

		want, ok := docker.UnavailableMessage(done.Err)
		if !ok {
			t.Fatalf("Err = %v, want an *UnavailableError", done.Err)
		}
		if m.footer.Level() != sharedcomponents.LevelError || m.footer.Text() != want {
			t.Errorf("footer = %q (level %v), want the Error %q", m.footer.Text(), m.footer.Level(), want)
		}
		if strings.Contains(m.footer.Text(), "check logs") {
			t.Errorf("footer = %q: the class is known, the generic sentence is for what is not", m.footer.Text())
		}
	})
}

// A daemon that does not answer: the engine's words are classified (probed text of OC-24), the
// sentence is fixed, and nothing the engine wrote reaches the footer.
func TestAPullToADaemonThatDoesNotAnswerSaysTheFixedSentence(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	engineWith(t, shape, fakeUsers{}, exchange(fakecli.Reply{Exit: 1, Stderr: "Cannot connect to the Docker daemon at " +
		"tcp://admin:s3cret@canary.example:2375. Is the docker daemon running?\n"}, "pull", "nginx:1.27"))
	m, cmd := pullRequestOn(t, newTestModel(t), "nginx:1.27", "")

	m, _, _ = workOf(t, m, cmd)

	if want := "Cannot reach the Docker daemon — is it running?"; m.footer.Level() != sharedcomponents.LevelError || m.footer.Text() != want {
		t.Errorf("footer = %q (level %v), want the Error %q", m.footer.Text(), m.footer.Level(), want)
	}
	for _, fragment := range []string{"canary", "s3cret", "admin", "tcp://", "2375"} {
		if strings.Contains(m.footer.Text(), fragment) {
			t.Errorf("the footer holds %q: %q", fragment, m.footer.Text())
		}
	}
}

// What is not classified keeps the generic sentence, and nothing of the engine's text.
func TestAPullTheEngineRefusesForAnotherReasonKeepsTheGenericSentence(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{}, exchange(fakecli.Reply{Exit: 1, Stderr: "manifest unknown: canary-text\n"}, "pull", "nginx:9.99"))
		m, cmd := pullRequestOn(t, newTestModel(t), "nginx:9.99", "")

		m, _, _ = workOf(t, m, cmd)

		if m.footer.Level() != sharedcomponents.LevelError || m.footer.Text() != "Pull failed — check logs" {
			t.Errorf("footer = %q (level %v), want the generic Error", m.footer.Text(), m.footer.Level())
		}
	})
}
