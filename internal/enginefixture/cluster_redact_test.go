package enginefixture_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// What the recorder replaces in the output of a cluster tool: the line that ends a
// creation (a different sentence at every run, and one of them holds a URL), the
// durations in Go's own form (they move at every run), and the same ids, home and
// run id as for an engine, in the argv and now in the stdin too.

const (
	closingPlaceholder = "<closing line>"
	infoLine           = "kubectl cluster-info --context kind-x --kubeconfig /k.yaml\n"
)

// footerOf is the end of a creation: the context, the hint, a blank line, the
// kubectl line, a blank line, and the closing line the tool picked.
func footerOf(closing string) string {
	return "Set kubectl context to \"kind-x\"\nYou can now use your cluster with:\n\n" + infoLine + "\n" + closing
}

func redactStderr(t *testing.T, stderr string, r enginefixture.Redaction) (string, string) {
	t.Helper()
	out, header := enginefixture.Redact(enginefixture.Exchange{Argv: []string{"create", "cluster"}, Stderr: []byte(stderr)}, r)
	return string(out.Stderr), header
}

func TestFixedClosingLineReplacesOnlyTheLineAfterClusterInfo(t *testing.T) {
	tests := []struct {
		name   string
		stderr string
		want   string
		header string
	}{
		{"the usual closing line", footerOf("Thanks for using kind! 😊\n"), footerOf(closingPlaceholder + "\n"), "closing-line"},
		{"a closing line that holds a URL", footerOf("Have a question, bug, or feature request? Let us know! https://kind.sigs.k8s.io/#community 🙂\n"), footerOf(closingPlaceholder + "\n"), "closing-line"},
		{"a closing line with no final newline", footerOf("Have a nice day! 👋"), footerOf(closingPlaceholder), "closing-line"},
		{"a sentence nobody listed", footerOf("Some phrase of a later version\n"), footerOf(closingPlaceholder + "\n"), "closing-line"},
		{"the steps before are left alone", " ✓ Ready after 23s 💚\n" + footerOf("Thanks for using kind! 😊\n"), " ✓ Ready after 23s 💚\n" + footerOf(closingPlaceholder+"\n"), "closing-line"},
		{"a closing line already replaced", footerOf(closingPlaceholder + "\n"), footerOf(closingPlaceholder + "\n"), "none"},

		// Only the position counts: without the kubectl line and its blank line, nothing is replaced.
		{"the same sentence in a failure", "ERROR: failed to create cluster: x\n\nThanks for using kind! 😊\n", "ERROR: failed to create cluster: x\n\nThanks for using kind! 😊\n", "none"},
		{"a closing line before the kubectl line", "Thanks for using kind! 😊\n\n" + footerOf(closingPlaceholder+"\n"), "Thanks for using kind! 😊\n\n" + footerOf(closingPlaceholder+"\n"), "none"},
		{"the kubectl line is the last", "x\n\n" + infoLine, "x\n\n" + infoLine, "none"},
		{"the kubectl line, a blank line and nothing", "x\n\n" + infoLine + "\n", "x\n\n" + infoLine + "\n", "none"},
		{"no blank line after the kubectl line", "x\n\n" + infoLine + "Thanks for using kind! 😊\n", "x\n\n" + infoLine + "Thanks for using kind! 😊\n", "none"},
		{"a line that only mentions kubectl", "run kubectl get nodes\n\nThanks for using kind! 😊\n", "run kubectl get nodes\n\nThanks for using kind! 😊\n", "none"},
		{"nothing at all", "", "", "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, header := redactStderr(t, tt.stderr, enginefixture.Redaction{FixedClosingLine: true})
			if got != tt.want {
				t.Errorf("Redact =\n%q\nwant\n%q", got, tt.want)
			}
			if header != tt.header {
				t.Errorf("redacted header = %q, want %q", header, tt.header)
			}
		})
	}
}

func TestFixedClosingLineIsOffUnlessAskedAndNeverTouchesTheRequest(t *testing.T) {
	stderr := footerOf("Thanks for using kind! 😊\n")
	if got, header := redactStderr(t, stderr, enginefixture.Redaction{}); got != stderr || header != "none" {
		t.Errorf("with no switch Redact = %q, %q, want the text untouched", got, header)
	}

	// The argv, the stdin and the exit code are not output: they keep what they hold.
	argv := []string{"create", "cluster", footerOf("Thanks for using kind! 😊\n")}
	ex := enginefixture.Exchange{Argv: argv, Stdin: []byte(footerOf("Thanks for using kind! 😊\n")), Exit: 3, Stdout: []byte(stderr), Stderr: []byte(stderr)}
	out, _ := enginefixture.Redact(ex, enginefixture.Redaction{FixedClosingLine: true})
	if !slices.Equal(out.Argv, argv) {
		t.Errorf("Argv = %q, want it untouched", out.Argv)
	}
	if got := out.Stdin; string(got) != footerOf("Thanks for using kind! 😊\n") {
		t.Errorf("Stdin = %q, want it untouched", got)
	}
	if out.Exit != 3 {
		t.Errorf("Exit = %d, want 3", out.Exit)
	}
	// The footer may be on either stream.
	want := footerOf(closingPlaceholder + "\n")
	if string(out.Stdout) != want || string(out.Stderr) != want {
		t.Errorf("Stdout/Stderr = %q / %q, want the closing line replaced on both", out.Stdout, out.Stderr)
	}
	// Redact edits nothing in its input.
	if string(ex.Stderr) != stderr {
		t.Errorf("Redact modified its input")
	}
}

func TestFixedGoDurationsReadsWholeGoDurations(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"seconds", "Ready after 23s", "Ready after 0s"},
		{"seconds and a sentence end", "Ready after 23s.", "Ready after 0s."},
		{"in parentheses", "took (23s) in all", "took (0s) in all"},
		{"a fraction", "Ready after 1.5s 💚", "Ready after 0s 💚"},
		{"minutes and seconds", "Ready after 1m12s", "Ready after 0s"},
		{"minutes, seconds and a fraction", "Ready after 1m12.5s", "Ready after 0s"},
		{"a round number of minutes", "Ready after 5m0s", "Ready after 0s"},
		{"minutes alone", "Ready after 5m", "Ready after 0s"},
		{"hours, minutes and seconds", "Ready after 2h3m4s", "Ready after 0s"},
		{"milliseconds", "Ready after 350ms", "Ready after 0s"},
		{"microseconds", "Ready after 12µs and 10us", "Ready after 0s and 0s"},
		{"nanoseconds", "Ready after 7ns", "Ready after 0s"},
		{"every duration of a line", "a 3s b 4m5s c", "a 0s b 0s c"},
		// The wait the tool is asked for is a duration too: the whole stream is read the same way.
		{"the wait line of the log", " ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳", " ✓ Waiting ≤ 0s for control-plane = Ready ⏳"},

		// Words that merely end like a duration are left alone.
		{"a version", "kindest/node:v1.37.0 and kind v0.33.0", "kindest/node:v1.37.0 and kind v0.33.0"},
		{"k8s", "the k8s cluster", "the k8s cluster"},
		{"a name that ends in a duration", "ddc-fixture-run-a5s", "ddc-fixture-run-a5s"},
		{"a name that starts with a duration", "12sx and 5mx", "12sx and 5mx"},
		{"an address", "127.0.0.1:41234 and 10.0.0.1", "127.0.0.1:41234 and 10.0.0.1"},
		{"a digest", "sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5", "sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"},
		{"a number alone", "exit 23 after 5 tries", "exit 23 after 5 tries"},
		{"the words of an engine", "Up 5 seconds, created 2 minutes ago", "Up 5 seconds, created 2 minutes ago"},
		{"a unit alone", "s and m and ms", "s and m and ms"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, header := redactStderr(t, tt.in+"\n", enginefixture.Redaction{FixedGoDurations: true})
			if got != tt.want+"\n" {
				t.Errorf("Redact(%q) = %q, want %q", tt.in, got, tt.want+"\n")
			}
			wantHeader := "none"
			if tt.in != tt.want {
				wantHeader = "go-durations"
			}
			if header != wantHeader {
				t.Errorf("redacted header = %q, want %q", header, wantHeader)
			}
		})
	}
}

func TestFixedGoDurationsLeaveTheArgvAlone(t *testing.T) {
	argv := []string{"create", "cluster", "--name", "ddc-x-a", "--config", "-", "--wait", "5m0s"}
	ex := enginefixture.Exchange{Argv: slices.Clone(argv), Stdin: []byte("wait: 5m0s\n"), Stdout: []byte("took 5m0s\n"), Stderr: []byte("Ready after 23s\n")}

	out, header := enginefixture.Redact(ex, enginefixture.Redaction{FixedGoDurations: true})

	if !slices.Equal(out.Argv, argv) {
		t.Errorf("Argv = %q, want it untouched (the wait the tool was asked for is part of the request)", out.Argv)
	}
	if got := out.Stdin; string(got) != "wait: 5m0s\n" {
		t.Errorf("Stdin = %q, want it untouched", got)
	}
	if string(out.Stdout) != "took 0s\n" || string(out.Stderr) != "Ready after 0s\n" {
		t.Errorf("Stdout/Stderr = %q / %q, want the durations fixed on both", out.Stdout, out.Stderr)
	}
	if header != "go-durations" {
		t.Errorf("redacted header = %q, want go-durations", header)
	}
}

// The cluster switches are independent of each other and of the engine ones, and the
// header lists the categories that replaced something, sorted.
func TestTheClusterSwitchesAreIndependent(t *testing.T) {
	stderr := " • Ready after 23s 💚\n" + footerOf("Thanks for using kind! 😊\n")
	for _, tt := range []struct {
		name     string
		switches enginefixture.Redaction
		want     string
		header   string
	}{
		{"none", enginefixture.Redaction{}, stderr, "none"},
		{"the closing line", enginefixture.Redaction{FixedClosingLine: true}, " • Ready after 23s 💚\n" + footerOf(closingPlaceholder+"\n"), "closing-line"},
		{"the durations", enginefixture.Redaction{FixedGoDurations: true}, " • Ready after 0s 💚\n" + footerOf("Thanks for using kind! 😊\n"), "go-durations"},
		{"both", enginefixture.Redaction{FixedClosingLine: true, FixedGoDurations: true}, " • Ready after 0s 💚\n" + footerOf(closingPlaceholder+"\n"), "closing-line, go-durations"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, header := redactStderr(t, stderr, tt.switches)
			if got != tt.want || header != tt.header {
				t.Errorf("Redact = %q, %q\nwant %q, %q", got, header, tt.want, tt.header)
			}
		})
	}

	// With the ids, the home and the run id: the categories sort together.
	r := enginefixture.Redaction{RunID: "20261204-ab12cd34", Home: "/home/someone", FixedClosingLine: true, FixedGoDurations: true}
	_, header := enginefixture.Redact(enginefixture.Exchange{
		Argv:   []string{"create", "--name", "ddc-20261204-ab12cd34-a", "--kubeconfig", "/home/someone/.kube/x.yaml"},
		Stderr: []byte(" • Ready after 23s 💚\n" + footerOf("Thanks for using kind! 😊\n")),
	}, r)
	if want := "closing-line, go-durations, home, run"; header != want {
		t.Errorf("redacted header = %q, want %q", header, want)
	}
}

// The stdin is redacted like the argv: the home of the recording user and the id of
// the run are in the configuration the tool was given too.
func TestRedactCoversTheStdinLikeTheArgv(t *testing.T) {
	r := enginefixture.Redaction{RunID: "20261204-ab12cd34", Home: "/home/someone"}
	stdin := "kind: Cluster\nname: ddc-20261204-ab12cd34-a\nnodes:\n- extraMounts:\n  - hostPath: /home/someone/work\n"
	ex := enginefixture.Exchange{Argv: []string{"create", "cluster", "--name", "ddc-20261204-ab12cd34-a"}, Stdin: []byte(stdin)}

	out, header := enginefixture.Redact(ex, r)

	want := "kind: Cluster\nname: ddc-fixture-run-a\nnodes:\n- extraMounts:\n  - hostPath: /home/fixture-user/work\n"
	if got := out.Stdin; string(got) != want {
		t.Errorf("Stdin = %q, want %q", got, want)
	}
	if header != "home, run" {
		t.Errorf("redacted header = %q, want home, run", header)
	}
	if strings.Contains(string(ex.Stdin), "fixture") {
		t.Error("Redact modified the stdin of its input")
	}

	// A stdin with nothing to replace says nothing, and none is none.
	if _, header := enginefixture.Redact(enginefixture.Exchange{Argv: []string{"x"}, Stdin: []byte("a: b\n")}, r); header != "none" {
		t.Errorf("redacted header = %q, want none", header)
	}
	if got := mustRedact(enginefixture.Exchange{Argv: []string{"x"}}, r).Stdin; len(got) != 0 {
		t.Errorf("Redact invented a stdin: %q", got)
	}
}

func mustRedact(ex enginefixture.Exchange, r enginefixture.Redaction) enginefixture.Exchange {
	out, _ := enginefixture.Redact(ex, r)
	return out
}

// A duration is a whole word: what is glued to a name, a path or an address is not one.
func TestFixedGoDurationsLeaveWhatIsPartOfAnotherWord(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"a dash before", "node-2h is ready", "node-2h is ready"},
		{"a slash before", "path /2h/x and /5m0s", "path /2h/x and /5m0s"},
		{"a colon before", "tag:2h and port:5m", "tag:2h and port:5m"},
		{"a dot before", "v1.5s", "v1.5s"},
		{"a letter after", "5mm", "5mm"},
		{"a word before", "x5m0s", "x5m0s"},
		{"standing alone", "Ready after 5m0s.", "Ready after 0s."},
		{"between blanks and brackets", "took 23s (1.5s)", "took 0s (0s)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := redactStderr(t, tt.in+"\n", enginefixture.Redaction{FixedGoDurations: true})
			if got != tt.want+"\n" {
				t.Errorf("Redact = %q, want %q", got, tt.want+"\n")
			}
		})
	}
}
