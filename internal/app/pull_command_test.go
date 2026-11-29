package app

import (
	"reflect"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/components"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-48 (DEVDESK-859), the router's half of `:pull <image>` typed in ctrl+p.
//
// What the router has to do, and the tests hold:
//
//   - the line is parsed (command.CommandPull) and judged by imagepull.ValidateReference BEFORE
//     anything else: an empty, spaced, option-like or control-character argument, or more than
//     one argument, starts nothing, builds no request, and says why in the footer at level Error
//     (components.PostFooter, like the other refusals of the command line) with the sentence of
//     the rule and never the value; the command line closes, as it does for `:context`;
//   - a valid reference reaches the OCI view as the request an agent's image_pull_start already
//     is (ociresources.ImagePullRequestedMsg, no invocation): the view is built if it does not
//     exist (createView, like OC-46's scan), handed the request wherever the user is, and the
//     user STAYS on the view they were on. A view that already exists gets it too, so a request
//     made while the user is elsewhere is not lost;
//   - what comes back (jobs.StartMsg) is admitted by the registry like any other pull: it is in
//     `:jobs`, the Starting message carries the Cancel `K` calls;
//   - parsing and typing run nothing (Rule 110): no engine is installed in the tests that do not
//     run the work, and the engine guard panics on any real engine in a test binary;
//   - the pull itself is the verified one that exists (imagepull.Pull via pullOneImageCmd): the
//     journal of the engine, on Docker and Podman, is `pull <ref>` when verification is off.
//
// A router test cannot swap the OCI view's verification seam (newPullDeps is unexported), so the
// verified journal and the signature messages are the view's own tests (oci_resources).

// submit opens the command line, puts line in it and presses enter. The line is set rather than
// typed so it may hold a character a keypress cannot (an escape sequence, a bidi mark).
func submit(t *testing.T, a *App, line string) tea.Cmd {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	testutil.FastTimers(t, &animationBlinkInterval)
	a.enterCommandMode()
	a.commandInput.SetValue(line)
	a.refreshSuggestions()
	return feedKey(t, a, testutil.Key("enter"))
}

// outcome is what a command line produced, once its messages went through Update.
type outcome struct {
	starts   []jobs.StartMsg
	posts    []components.PostFooterMsg
	requests []ociresources.ImagePullRequestedMsg
}

// settle runs cmd and feeds what it yields back through Update, as the runtime would, until
// nothing is left. A jobs.StartMsg is recorded and NOT fed back (the caller decides whether the
// work runs); a footer post is recorded and fed, so it lands in the view on screen.
func settle(t *testing.T, a *App, cmd tea.Cmd) outcome {
	t.Helper()
	var out outcome
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0 && steps < 40; steps++ {
		next := queue[0]
		queue = queue[1:]
		for _, msg := range testutil.Msgs(next) {
			switch typed := msg.(type) {
			case jobs.StartMsg:
				out.starts = append(out.starts, typed)
				continue
			case components.ClearFooterMsg, tea.QuitMsg:
				continue
			case components.PostFooterMsg:
				out.posts = append(out.posts, typed)
			case ociresources.ImagePullRequestedMsg:
				out.requests = append(out.requests, typed)
			}
			_, c := a.Update(msg)
			queue = append(queue, c)
		}
	}
	return out
}

func plain(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func pullOnDashboard(t *testing.T) (*App, *fakeView) {
	t.Helper()
	dashboard := &fakeView{}
	return router(t, dashboard), dashboard
}

// ── A valid reference ────────────────────────────────────────────────────────

// Typing runs nothing; enter builds the OCI view, starts one pull run for the reference, and the
// user stays where they were.
func TestPullCommandStartsAPullRunInTheOCIViewAndStaysWhereTheUserIs(t *testing.T) {
	a, _ := pullOnDashboard(t)
	a.enterCommandMode()
	typeCommand(t, a, "pull nginx:1.27")
	if _, built := a.views[command.ViewOCIResources]; built || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("typing the command built a view or started a run: the line is parsed on enter only")
	}

	cmd := feedKey(t, a, testutil.Key("enter"))
	out := settle(t, a, cmd)

	if a.commandMode {
		t.Error("the command line stayed open after the command ran")
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("currentView = %q, want the user to stay where they were", a.currentView)
	}
	if _, built := a.views[command.ViewOCIResources].(ociresources.Model); !built {
		t.Fatalf("the OCI view was not built for the pull: %T", a.views[command.ViewOCIResources])
	}
	if len(out.starts) != 1 {
		t.Fatalf("the command started %d runs, want 1 (posts %+v)", len(out.starts), out.posts)
	}
	run := out.starts[0].Run
	if run.Kind != jobs.KindPull || run.Origin != command.ViewOCIResources || len(run.Items) != 1 || run.Items[0].Target != "nginx:1.27" {
		t.Errorf("the run is %+v, want a pull of nginx:1.27 that `:jobs` can send back to the OCI view", run)
	}
	for _, post := range out.posts {
		if post.Level == components.LevelError {
			t.Errorf("an Error was posted for a valid reference: %q", post.Text)
		}
	}

	// The registry admits it like any pull: it is in `:jobs`.
	a.Update(out.starts[0])
	unfinished := jobs.Unfinished(a.changedMsg().Runs)
	if len(unfinished) != 1 || unfinished[0].Kind != jobs.KindPull {
		t.Fatalf("the registry holds %+v, want the pull of the command", unfinished)
	}
}

// The OCI view exists, off screen: it is handed the request, the user is not moved, and the
// request is the one an agent's tool makes (no invocation).
func TestPullCommandReachesTheExistingOCIViewWhereverTheUserIs(t *testing.T) {
	for _, onScreen := range []command.ViewType{command.ViewDashboard, command.ViewContainers, command.ViewOCIResources} {
		t.Run(string(onScreen), func(t *testing.T) {
			a, _ := pullOnDashboard(t)
			oci, other := &fakeView{}, &fakeView{}
			a.views[command.ViewOCIResources] = oci
			a.views[command.ViewContainers] = other
			a.currentView = onScreen

			settle(t, a, submit(t, a, "pull nginx:1.27"))

			request, ok := receivedOf[ociresources.ImagePullRequestedMsg](oci)
			if !ok {
				t.Fatalf("the OCI view did not receive the request: %v", oci.received)
			}
			if request.Image != "nginx:1.27" || request.Invocation != "" {
				t.Errorf("request = %+v, want the reference typed and no invocation (nobody waits for a run id)", request)
			}
			if a.currentView != onScreen {
				t.Errorf("currentView = %q, want the user to stay on %q", a.currentView, onScreen)
			}
			if onScreen != command.ViewOCIResources {
				if _, ok := receivedOf[ociresources.ImagePullRequestedMsg](other); ok {
					t.Error("the request was also delivered to another view")
				}
			}
		})
	}
}

// The reference is handed over as typed: this is the one place the case could be altered.
func TestPullCommandKeepsTheCaseOfTheReference(t *testing.T) {
	a, _ := pullOnDashboard(t)
	oci := &fakeView{}
	a.views[command.ViewOCIResources] = oci

	settle(t, a, submit(t, a, "PULL ghcr.io/Org/App:V1"))

	if request, ok := receivedOf[ociresources.ImagePullRequestedMsg](oci); !ok || request.Image != "ghcr.io/Org/App:V1" {
		t.Errorf("request = %+v (received %v), want the reference exactly as typed", request, ok)
	}
}

// ── A refused reference ──────────────────────────────────────────────────────

func TestPullCommandRefusesWhatTheRuleRefusesAndSaysWhyInTheFooter(t *testing.T) {
	tests := []struct {
		name string
		line string
		// ref is the argument the rule is asked about: the sentence of the footer holds its answer.
		// "" for lines with several arguments, which are refused with a sentence of their own.
		ref string
	}{
		{"no argument", "pull", ""},
		{"only a space after it", "pull ", ""},
		{"an option", "pull -x", "-x"},
		{"a long option", "pull --all-tags", "--all-tags"},
		{"an option and a name", "pull --all-tags nginx", ""},
		{"two arguments", "pull nginx 1.27", ""},
		// No escape-sequence case here: the textinput of the palette drops control characters at
		// SetValue, on a paste and on a keypress, so a real command line cannot carry an ESC and the
		// router would only ever see the sanitised text. The ESC is covered where it can arrive:
		// reference_test.go (the rule) and the OCI view's tests (an agent's request).
		{"a bidi override", "pull nginx\u202e:1.27", "nginx\u202e:1.27"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := pullOnDashboard(t)
			oci := &fakeView{}
			a.views[command.ViewOCIResources] = oci

			out := settle(t, a, submit(t, a, tt.line))

			if len(out.starts) != 0 || len(out.requests) != 0 {
				t.Fatalf("something ran for %q: starts %+v requests %+v", tt.line, out.starts, out.requests)
			}
			if _, ok := receivedOf[ociresources.ImagePullRequestedMsg](oci); ok {
				t.Errorf("the OCI view was handed a request for %q", tt.line)
			}
			if len(a.jobs.Snapshot()) != 0 {
				t.Errorf("the registry holds %+v, want nothing", a.jobs.Snapshot())
			}
			if len(out.posts) != 1 {
				t.Fatalf("footer posts = %+v, want exactly one", out.posts)
			}
			post := out.posts[0]
			if post.Level != components.LevelError || strings.TrimSpace(post.Text) == "" {
				t.Errorf("footer = level %v %q, want an Error with a sentence", post.Level, post.Text)
			}
			if tt.ref != "" || tt.line == "pull" || tt.line == "pull " {
				why := imagepull.ValidateReference(tt.ref)
				if why == nil || !strings.Contains(post.Text, why.Error()) {
					t.Errorf("footer = %q, want the sentence of the rule: %v", post.Text, why)
				}
			}
			if !plain(post.Text) {
				t.Errorf("the footer holds a control or format character: %q", post.Text)
			}
			if tt.ref != "" && !plain(tt.ref) && strings.Contains(post.Text, tt.ref) {
				t.Errorf("the footer repeats the value: %q", post.Text)
			}
			if a.commandMode {
				t.Error("the command line stayed open: the footer is the answer, as for `:context`")
			}
			if a.currentView != command.ViewDashboard {
				t.Errorf("currentView = %q, want the user to stay", a.currentView)
			}
		})
	}
}

// A refusal builds nothing: the OCI view was not needed to say no.
func TestPullCommandRefusalDoesNotBuildTheOCIView(t *testing.T) {
	a, _ := pullOnDashboard(t)

	settle(t, a, submit(t, a, "pull --all-tags"))

	if _, built := a.views[command.ViewOCIResources]; built {
		t.Error("the OCI view was built to refuse a reference")
	}
}

// ── A pull already in flight ─────────────────────────────────────────────────

// Same behaviour as the pull that exists: the same reference is not started twice and the
// footer says so at level Warning; another reference is another pull.
func TestPullCommandOfAReferenceAlreadyBeingPulledStartsNothingAndSaysSo(t *testing.T) {
	a, _ := pullOnDashboard(t)
	first := settle(t, a, submit(t, a, "pull nginx:1.27"))
	if len(first.starts) != 1 {
		t.Fatalf("setup: the first pull started %d runs", len(first.starts))
	}
	a.Update(first.starts[0])

	again := settle(t, a, submit(t, a, "pull nginx:1.27"))

	if len(again.starts) != 0 {
		t.Fatalf("a second pull of the same reference started: %+v", again.starts[0].Run)
	}
	if len(again.posts) != 1 || again.posts[0].Level != components.LevelWarning || strings.TrimSpace(again.posts[0].Text) == "" {
		t.Errorf("footer posts = %+v, want one Warning that says it is already being pulled", again.posts)
	}

	other := settle(t, a, submit(t, a, "pull redis:7"))
	if len(other.starts) != 1 || other.starts[0].Run.Items[0].Target != "redis:7" {
		t.Errorf("a pull of another reference started %+v, want redis:7", other.starts)
	}
}

// ── K ────────────────────────────────────────────────────────────────────────

func inSequence(t *testing.T, cmd tea.Cmd) []tea.Cmd {
	t.Helper()
	value := reflect.ValueOf(cmd())
	if value.Kind() != reflect.Slice || value.Type().Elem() != reflect.TypeFor[tea.Cmd]() {
		t.Fatalf("the work of a pull is not a tea.Sequence")
	}
	out := make([]tea.Cmd, value.Len())
	for i := range out {
		out[i] = value.Index(i).Interface().(tea.Cmd)
	}
	return out
}

// `K` in `:jobs` is a jobs.CancelItemMsg: the router accepts it for the run `:pull` started once
// the pull has announced itself (the Starting message carries the Cancel).
func TestAPullStartedByTheCommandCanBeStoppedWithK(t *testing.T) {
	a, _ := pullOnDashboard(t)
	out := settle(t, a, submit(t, a, "pull nginx:1.27"))
	if len(out.starts) != 1 {
		t.Fatalf("setup: %d runs", len(out.starts))
	}
	a.Update(out.starts[0])
	id := a.jobs.Snapshot()[0].ID

	starting, ok := inSequence(t, out.starts[0].Work(""))[0]().(ociresources.RegistryPullStartingMsg)
	if !ok || starting.Cancel == nil {
		t.Fatalf("the first step of the work is %#v, want the starting message with a Cancel", starting)
	}
	// The Cancel the work handed over, observed: K must reach it.
	stopped := false
	pullsContext := starting.Cancel
	starting.Cancel = func() { stopped = true; pullsContext() }
	a.Update(starting)
	if got := a.jobs.Snapshot()[0].Items[0].State; got != jobs.ItemRunning {
		t.Fatalf("the pull is %q after its starting message, want running", got)
	}

	a.Update(jobs.CancelItemMsg{ID: id, Target: "nginx:1.27"})

	if !stopped {
		t.Error("K did not reach the Cancel of the pull started by the command")
	}
}

// ── The whole route on both engines ──────────────────────────────────────────

// From the line to the engine: the run is admitted, its work asks the engine for the
// reference as typed and nothing else, and the registry settles it as done. Verification is off
// here (the verified journal is the view's test): the guard of the pull is the same path.
func TestPullCommandPullsOnBothEngines(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			previous := engine.Current()
			t.Cleanup(func() { engine.SetCurrent(previous) })
			engine.SetCurrent(engine.ShapeFor(name))
			tool := engine.Current().Binary

			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: tool, Args: []string{"pull", "nginx:1.27"}},
				{Tool: tool, Args: []string{"ps"}, Prefix: true},
				{Tool: tool, Args: []string{"inspect"}, Prefix: true},
				{Tool: tool, Args: []string{"image", "ls"}, Prefix: true},
				{Tool: tool, Args: []string{"image", "inspect"}, Prefix: true},
				{Tool: tool, Args: []string{"system", "df"}, Prefix: true},
			}, tool)

			a, _ := pullOnDashboard(t)
			a.config.Scan.ImageVerification = config.ImageVerificationOff
			out := settle(t, a, submit(t, a, "pull nginx:1.27"))
			if len(out.starts) != 1 {
				t.Fatalf("the command started %d runs, want 1 (posts %+v)", len(out.starts), out.posts)
			}
			if got := fake.Invocations(); len(got) != 0 {
				t.Fatalf("the command line asked the engine before the run was admitted: %+v", got)
			}

			_, work := a.Update(out.starts[0])
			settle(t, a, work)

			var pulls [][]string
			for _, inv := range fake.Invocations() {
				if len(inv.Args) > 0 && inv.Args[0] == "pull" {
					pulls = append(pulls, inv.Args)
				}
			}
			if want := [][]string{{"pull", "nginx:1.27"}}; !reflect.DeepEqual(pulls, want) {
				t.Errorf("pull journal = %q, want exactly %q", pulls, want)
			}
			runs := a.jobs.Snapshot()
			if len(runs) != 1 || runs[0].State() != jobs.RunDone {
				t.Errorf("the registry holds %+v, want the pull done", runs)
			}
			if a.currentView != command.ViewDashboard {
				t.Errorf("currentView = %q, the pull moved the user", a.currentView)
			}
		})
	}
}
