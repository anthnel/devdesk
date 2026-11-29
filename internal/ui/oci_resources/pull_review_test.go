package ociresources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/trust"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-48 review: what the end of a pull says (cancelled, drawn, logged) and the reference rule
// on the paths that do not come from `:pull`.

// A pull `K` stopped is not a failure: an Info with a fixed sentence, not the red
// "Pull failed — check logs" (which the router relays on the user's view).
func TestAPullKStoppedEndsWithAnInfoNotAnError(t *testing.T) {
	for name, err := range map[string]error{
		"the context's error":   context.Canceled,
		"wrapped by the engine": fmt.Errorf("%w: docker pull failed: signal: killed", context.Canceled),
	} {
		t.Run(name, func(t *testing.T) {
			testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
			m := feed(t, newTestModel(t), RegistryPullCompleteMsg{ImageName: "nginx:1.27", Err: err})
			if m.footer.Level() != sharedcomponents.LevelInfo || m.footer.Text() != PullCancelledText {
				t.Errorf("footer = %q (level %v), want the Info %q", m.footer.Text(), m.footer.Level(), PullCancelledText)
			}
		})
	}
}

// The name of an image is drawn through Printable in every ending (Rule 128).
func TestTheEndOfAPullDrawsTheNameThroughPrintable(t *testing.T) {
	const name = "nginx\x1b[2J\u202e:1"
	blocked := &imagepull.BlockedError{Result: trust.Result{Verdict: trust.Unsigned, Decision: trust.Block}}
	for label, msg := range map[string]RegistryPullCompleteMsg{
		"refused": {ImageName: name, Err: blocked},
		"warned":  {ImageName: name, Check: trust.Result{Decision: trust.Warn, Verdict: trust.Unsigned}},
	} {
		t.Run(label, func(t *testing.T) {
			testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
			m := feed(t, newTestModel(t), msg)
			text := m.footer.Text()
			if text == "" || strings.ContainsAny(text, "\x1b\u202e") || !strings.Contains(text, "nginx") {
				t.Errorf("footer = %q, want the name drawn without its control characters", text)
			}
		})
	}
	// The success line takes the same path; it also starts a list read, so only the text is read.
	updated, _ := newTestModel(t).handleRegistryPullComplete(RegistryPullCompleteMsg{ImageName: name})
	footer := updated.(Model).footer
	if text := footer.Text(); strings.ContainsAny(text, "\x1b\u202e") {
		t.Errorf("success footer = %q", text)
	}
}

// A failed pull logs the first line of the engine's words, redacted: never the whole output,
// which may hold a registry URL with a credential (OC-48 review).
func TestAFailedPullLogsOnlyTheFirstLineOfTheEngine(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	engineWith(t, pinEngine(t, engine.Docker), fakeUsers{}, exchange(fakecli.Reply{Exit: 1,
		Stderr: "manifest unknown\nsecond-line-" + canary.Value + "\n"}, "pull", "nginx:9.99"))
	m, cmd := pullRequestOn(t, newTestModel(t), "nginx:9.99", "")

	workOf(t, m, cmd)

	if !strings.Contains(buf.String(), "pull nginx:9.99") {
		t.Fatalf("setup: the failure was not logged: %q", buf.String())
	}
	if strings.Contains(buf.String(), canary.Value) {
		t.Errorf("the log holds more than the first line of the engine's output: %q", buf.String())
	}
}

// A reference that is not the shape of one never starts a run from the paths an agent's request
// does not take either: the pull itself refuses it (imagepull.Pull), so the work the browser or
// `G` builds ends with the rule's sentence before any argv.
func TestThePullTheBrowserBuildsRefusesAMalformedReference(t *testing.T) {
	m := newTestModel(t)
	cmd := pullOneImageCmd("--all-tags", m.pullDeps())

	var done RegistryPullCompleteMsg
	for _, msg := range testutil.Msgs(cmd) {
		if typed, ok := msg.(RegistryPullCompleteMsg); ok {
			done = typed
		}
	}
	if !errors.Is(done.Err, imagepull.ErrInvalidReference) {
		t.Errorf("Err = %v, want ErrInvalidReference", done.Err)
	}
}
