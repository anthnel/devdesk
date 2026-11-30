package kind

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b3b (DEVDESK-970), step B1 (plan E44 to E46, section 5.2): the steps of a creation, read from
// what the tool prints on stderr. What the code is expected to offer (steps.go), all PURE functions
// tested on text:
//
//	type stepLine struct {
//		Text string // between the mark and " (" or the first non-ASCII rune, trimmed
//		Mark rune   // '•' started, '✓' done, '✗' failed
//	}
//	func parseStepLine(line string) (stepLine, bool)
//	func stepOf(text string) (cluster.Step, bool)
//	func stepsIn(stderr []byte) []cluster.Step
//
// A step line starts, once trimmed, with one of the three marks followed by a space. The text is cut at
// the first " (" (the image of the first step) or at the first non-ASCII rune (the emoji, which changes
// between 0.32 and 0.33, and the `≤` of the wait): never the emoji is read. A text the table does not
// know is ignored. NOTHING calls the progress callback of Create until OC-76a delivers a streamed
// reading of stderr (plan E12): stepsIn exists, is tested, and has no caller in production (see
// TestCreateNeverCallsProgress).

func TestParseStepLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		text string
		mark rune
		ok   bool
	}{
		// The measured lines (section 1 of the measurement, with the trailing spaces the tool prints).
		{"start of the image step, 0.33", " " + bullet + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "  ...", "Ensuring node image", '•', true},
		{"end of the image step, 0.33", " " + tick + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage, "Ensuring node image", '✓', true},
		{"start of the image step, 0.32 (no selector)", " " + bullet + " Ensuring node image (kindest/node:v1.36.1) \U0001f5bc  ...", "Ensuring node image", '•', true},
		{"start of the nodes step, three spaces", " " + bullet + " Preparing nodes " + emojiNodes + "   ...", "Preparing nodes", '•', true},
		{"end of the nodes step, a trailing space", " " + tick + " Preparing nodes " + emojiNodes + " ", "Preparing nodes", '✓', true},
		{"writing configuration", " " + bullet + " Writing configuration " + emojiConfig + "  ...", "Writing configuration", '•', true},
		{"starting the control plane", " " + bullet + " Starting control-plane " + emojiStart + "  ...", "Starting control-plane", '•', true},
		{"CNI", " " + tick + " Installing CNI " + emojiCNI, "Installing CNI", '✓', true},
		{"storage class", " " + bullet + " Installing StorageClass " + emojiStorage + "  ...", "Installing StorageClass", '•', true},
		// Probe section 5: the text before `≤` is `Waiting`.
		{"the wait, started", " " + bullet + " Waiting ≤ 5s for control-plane = Ready " + emojiWait + "  ...", "Waiting", '•', true},
		{"the wait, failed", " " + cross + " Waiting ≤ 5s for control-plane = Ready " + emojiWait, "Waiting", '✗', true},
		// Probe section 10.
		{"the balancer, started", " " + bullet + " Configuring the external load balancer " + emojiBalancer + "  ...", "Configuring the external load balancer", '•', true},
		{"the balancer, done", " " + tick + " Configuring the external load balancer " + emojiBalancer, "Configuring the external load balancer", '✓', true},
		{"the failed nodes step with three emoji", " " + cross + " Preparing nodes " + emojiNodes + " " + emojiNodes + " " + emojiNodes, "Preparing nodes", '✗', true},
		// The warning of an expired wait is a step line to the parser (it starts with the bullet) and
		// not a step to the table.
		{"the warning of the wait, 0.33", " " + bullet + " WARNING: Timed out waiting for Ready " + emojiWarning, "WARNING: Timed out waiting for Ready", '•', true},
		{"the warning of the wait, 0.32", " " + bullet + " WARNING: Timed out waiting for Ready ⚠", "WARNING: Timed out waiting for Ready", '•', true},
		// The line is trimmed first.
		{"no indentation", bullet + " Installing CNI", "Installing CNI", '•', true},
		{"a tab and spaces around", "\t " + tick + " Installing CNI \t", "Installing CNI", '✓', true},
		{"a carriage return", " " + tick + " Installing CNI\r", "Installing CNI", '✓', true},

		// What is not a step line.
		{"the opening line", strings.TrimSuffix(measuredCreating, "\n"), "", 0, false},
		{"deleted nodes", "Deleted nodes: [\"dev-control-plane\"]", "", 0, false},
		{"an error", "ERROR: failed to create cluster: boom", "", 0, false},
		{"the output of the engine", "Command Output: boom", "", 0, false},
		{"a provider line", strings.TrimSuffix(measuredDockerProviderLine, "\n"), "", 0, false},
		{"the footer", "Thanks for using kind! \U0001f60a", "", 0, false},
		{"the empty line", "", "", 0, false},
		{"blanks", "   \t ", "", 0, false},
		{"a mark with no space after it", " " + bullet + "Installing CNI", "", 0, false},
		{"a mark alone", " " + bullet, "", 0, false},
		{"another mark", " - Installing CNI", "", 0, false},
		{"a mark in the middle of the line", "Installing " + bullet + " CNI", "", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseStepLine(tt.line)
			if ok != tt.ok {
				t.Fatalf("parseStepLine(%q) ok = %v, want %v (got %+v)", tt.line, ok, tt.ok, got)
			}
			if ok && (got.Text != tt.text || got.Mark != tt.mark) {
				t.Errorf("parseStepLine(%q) = {Text: %q, Mark: %q}, want {Text: %q, Mark: %q}", tt.line, got.Text, got.Mark, tt.text, tt.mark)
			}
		})
	}
}

func TestStepOf(t *testing.T) {
	tests := []struct {
		text string
		step cluster.Step
		ok   bool
	}{
		{"Ensuring node image", cluster.StepPreparingImage, true},
		{"Preparing nodes", cluster.StepPreparingImage, true},
		{"Configuring the external load balancer", cluster.StepPreparingImage, true},
		{"Writing configuration", cluster.StepPreparingImage, true},
		{"Starting control-plane", cluster.StepStartingControlPlane, true},
		{"Installing CNI", cluster.StepInstallingNetwork, true},
		{"Installing StorageClass", cluster.StepInstallingNetwork, true},
		{"Waiting", cluster.StepWaiting, true},

		// Not in the table: ignored, never guessed (plan section 5.2).
		{"WARNING: Timed out waiting for Ready", 0, false},
		{"Something new", 0, false},
		{"Joining worker nodes", 0, false}, // the worker step was never measured
		{"", 0, false},
		{"ensuring node image", 0, false}, // the table is exact
		{"Waiting for the cluster", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			step, ok := stepOf(tt.text)
			if ok != tt.ok || (ok && step != tt.step) {
				t.Errorf("stepOf(%q) = (%v, %v), want (%v, %v)", tt.text, step, ok, tt.step, tt.ok)
			}
		})
	}
}

// measuredStderr is the Stderr of an entry of the dated table (measured_test.go, measured_create_test.go).
func measuredStderr(t testing.TB, id string) string {
	t.Helper()
	for _, m := range measured {
		if m.ID == id {
			return m.Stderr
		}
	}
	t.Fatalf("no measured text called %q", id)
	return ""
}

func TestStepsIn(t *testing.T) {
	all := []cluster.Step{cluster.StepPreparingImage, cluster.StepStartingControlPlane, cluster.StepInstallingNetwork}
	withWait := append(slices.Clone(all), cluster.StepWaiting)

	// Three nodes (a balancer): the balancer step sits between `Preparing nodes` and
	// `Writing configuration` (probe section 10). ASSEMBLED from measured lines.
	balancer := measuredCreating +
		" " + bullet + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "  ...\n" +
		" " + tick + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "\n" +
		" " + bullet + " Preparing nodes " + emojiNodes + " " + emojiNodes + " " + emojiNodes + "  ...\n" +
		" " + tick + " Preparing nodes " + emojiNodes + " " + emojiNodes + " " + emojiNodes + " \n" +
		" " + bullet + " Configuring the external load balancer " + emojiBalancer + "  ...\n" +
		" " + tick + " Configuring the external load balancer " + emojiBalancer + "\n" +
		measuredStepsAfterImage[strings.Index(measuredStepsAfterImage, " "+bullet+" Writing configuration"):]

	// A creation that fails while it starts the control plane: the first steps of a success, then
	// the measured failure block (which starts with the start line of the failing step).
	failedStarting := measuredCreating +
		" " + bullet + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "  ...\n" +
		" " + tick + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "\n" +
		" " + bullet + " Preparing nodes " + emojiNodes + "   ...\n" +
		" " + tick + " Preparing nodes " + emojiNodes + " \n" +
		" " + bullet + " Writing configuration " + emojiConfig + "  ...\n" +
		" " + tick + " Writing configuration " + emojiConfig + "\n" +
		measuredKubeadm("docker", measuredKubeadmCauseDeadline)

	tests := []struct {
		name   string
		stderr string
		want   []cluster.Step
	}{
		{"a success, 0.33, Docker", measuredStderr(t, "success 0.33, docker"), all},
		{"a success, 0.32, Docker", measuredStderr(t, "success 0.32, docker"), all},
		{"a success, Podman, behind the preamble", measuredStderr(t, "success, podman"), all},
		{"an expired wait, 0.33", measuredStderr(t, "wait expired, 0.33, docker"), withWait},
		{"an expired wait, 0.32", measuredStderr(t, "wait expired, 0.32, docker"), withWait},
		{"an expired wait, Podman", measuredStderr(t, "wait expired, 0.33, podman"), withWait},
		{"three nodes: the first phase once", balancer, all},
		{"a failure while the control plane starts", failedStarting, []cluster.Step{cluster.StepPreparingImage, cluster.StepStartingControlPlane}},
		{"an image that cannot be pulled", measuredStderr(t, "pull, docker"), []cluster.Step{cluster.StepPreparingImage}},
		{"an image that cannot be pulled, Podman", measuredStderr(t, "pull, podman"), []cluster.Step{cluster.StepPreparingImage}},
		{"a port that is taken", measuredStderr(t, "port taken, docker"), []cluster.Step{cluster.StepPreparingImage}},
		{"an engine that is down", measuredStderr(t, "engine down, create, docker"), nil},
		{"the Podman preamble alone", measuredPodmanPreamble, nil},
		{"nothing at all", "", nil},
		{"a line the table does not know is ignored", measuredCreating +
			" " + bullet + " Something new " + emojiNodes + "  ...\n" +
			" " + bullet + " Installing CNI " + emojiCNI + "  ...\n", []cluster.Step{cluster.StepInstallingNetwork}},
		// A step that comes back after another is reported again; only a REPEAT of the same step folds
		// (plan E46). Synthetic, not measured: the tool never printed it.
		{"a repeat that is not consecutive is kept", " " + bullet + " Installing CNI\n " + bullet + " Waiting ≤ 5s\n " + bullet + " Installing StorageClass\n",
			[]cluster.Step{cluster.StepInstallingNetwork, cluster.StepWaiting, cluster.StepInstallingNetwork}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stepsIn([]byte(tt.stderr))
			if !slices.Equal(got, tt.want) {
				t.Errorf("stepsIn = %v, want %v", got, tt.want)
			}
		})
	}
}

// The steps are the same on both engines: the preamble is the only difference (measurement section 1).
func TestTheStepsOfAnEngineAreThoseOfTheOther(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		got := stepsIn([]byte(providerPreamble(shape) + measuredCreating + measuredSteps033 + measuredFooter))
		want := []cluster.Step{cluster.StepPreparingImage, cluster.StepStartingControlPlane, cluster.StepInstallingNetwork}
		if !slices.Equal(got, want) {
			t.Errorf("stepsIn under %s = %v, want %v", shape.Name, got, want)
		}
	})
}

// stepsIn reads text and nothing else: a huge stderr is no problem and the input is not modified.
func TestStepsInDoesNotTouchItsInput(t *testing.T) {
	in := []byte(measuredCreating + measuredSteps033)
	before := string(in)
	_ = stepsIn(in)
	if string(in) != before {
		t.Error("stepsIn modified its input")
	}
}
