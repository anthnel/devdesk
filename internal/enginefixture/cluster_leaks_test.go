package enginefixture_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The leak check reads a cluster tool fixture by its parts like any other, the
// stdin included, and a finding is reported at the line it is on in the file.

// lineOf is the 1-based line of the first line of text that is exactly want.
func lineOf(t *testing.T, text, want string) int {
	t.Helper()
	i := slices.Index(strings.Split(text, "\n"), want)
	if i < 0 {
		t.Fatalf("test bug: the line %q is not in the text", want)
	}
	return i + 1
}

// leaksOfValid is leaksOf for a file that must parse: the check reads a valid file by
// its parts and an invalid one as raw lines, so a finding in a file that does not parse
// proves nothing about the parts.
func leaksOfValid(t *testing.T, c cl) []string {
	t.Helper()
	parseCluster(t, c)
	return leaksOf(c.text())
}

// leaksOf is the rules found at each line, as "line:rule".
func leaksOf(text string) []string {
	var out []string
	for _, l := range enginefixture.CheckLeaksAs("cluster-tool/x", []byte(text), nil, nil) {
		out = append(out, strconv.Itoa(l.Line)+":"+l.Rule)
	}
	return out
}

func TestACleanClusterFixtureHasNoLeak(t *testing.T) {
	for _, c := range []cl{defaultCl(), listCl()} {
		if got := leaksOfValid(t, c); len(got) != 0 {
			t.Errorf("%s: leaks %v, want none", c.name(), got)
		}
	}
}

// The variation selector that follows an emoji is valid text a reviewer sees as the
// emoji: it is kept, and is not one of the invisible characters the check refuses.
func TestAVariationSelectorIsNotAnInvisibleLeak(t *testing.T) {
	c := defaultCl()
	c.stderr = []byte(" \u2713 Starting control-plane \U0001f579\ufe0f \n \u2713 Waiting \u2264 0s for control-plane = Ready \u23f3\ufe0f\n")
	if got := leaksOfValid(t, c); len(got) != 0 {
		t.Errorf("leaks %v, want none", got)
	}
}

func TestALeakInTheStdinIsReportedAtItsLine(t *testing.T) {
	c := defaultCl()
	c.stdin = []byte("kind: Cluster\nnodes:\n- role: control-plane\n  extraMounts:\n  - hostPath: /home/someone/work\n")
	text := c.text()

	got := leaksOfValid(t, c)

	want := strconv.Itoa(lineOf(t, text, "  - hostPath: /home/someone/work")) + ":personal-path"
	if !slices.Equal(got, []string{want}) {
		t.Errorf("leaks = %v, want [%s]", got, want)
	}
}

// The sections that follow the stdin are still read at their own lines.
func TestTheLinesOfTheStreamsAfterAStdinAreRight(t *testing.T) {
	c := defaultCl()
	c.stdout = []byte("one\nstored in /home/someone/x\n")
	c.stderr = []byte("a\nb\nc\nsee /home/someone/.kube/y\n")
	text := c.text()

	got := leaksOfValid(t, c)

	want := []string{
		strconv.Itoa(lineOf(t, text, "stored in /home/someone/x")) + ":personal-path",
		strconv.Itoa(lineOf(t, text, "see /home/someone/.kube/y")) + ":personal-path",
	}
	if !slices.Equal(got, want) {
		t.Errorf("leaks = %v, want %v", got, want)
	}
}

// A leak in a base64 stdin is found, and reported at the line of its header.
func TestALeakInABase64StdinIsReportedAtItsHeader(t *testing.T) {
	c := defaultCl()
	c.stdin = []byte("\xff\x00 hostPath: /home/someone/work\n")
	text := c.text()
	header := lineOf(t, text, "# stdin: "+streamHeaderOf(c.stdin))

	got := leaksOfValid(t, c)

	if want := strconv.Itoa(header) + ":personal-path"; !slices.Equal(got, []string{want}) {
		t.Errorf("leaks = %v, want [%s]", got, want)
	}
}

func streamHeaderOf(data []byte) string {
	h, _ := streamOf(data)
	return h
}

// The path of a creation is checked in its stdin as in its argv.
func TestAStdinThatNamesAHostIsRefused(t *testing.T) {
	c := defaultCl()
	c.stdin = []byte("kind: Cluster\nnetworking:\n  apiServerAddress: 10.12.13.14\n")

	got := leaksOfValid(t, c)

	if len(got) != 1 || !strings.HasSuffix(got[0], ":private-or-link-local-address") {
		t.Errorf("leaks = %v, want one private-or-link-local-address", got)
	}
}

// The line the tool closes a creation with is a different sentence at every run and
// one of them holds a URL: left in a fixture it is a leak, and once the recorder has
// replaced it, with the home, the run id and the durations, the fixture is clean.
func TestRedactedClusterOutputPassesTheLeakCheck(t *testing.T) {
	raw := "Creating cluster \"ddc-20261204-ab12cd34-a\" ...\n" +
		" ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳ \n" +
		" • Ready after 23s 💚\n" +
		"Set kubectl context to \"kind-ddc-20261204-ab12cd34-a\"\n" +
		"You can now use your cluster with:\n\n" +
		"kubectl cluster-info --context kind-ddc-20261204-ab12cd34-a --kubeconfig /home/someone/.kube/devdesk-ddc-20261204-ab12cd34-a.yaml\n\n" +
		"Have a question, bug, or feature request? Let us know! https://kind.sigs.k8s.io/#community 🙂\n"

	unredacted := defaultCl()
	unredacted.stderr = []byte(raw)
	if got := leaksOf(unredacted.text()); len(got) == 0 {
		t.Fatalf("test bug: the raw output of the tool leaks nothing, so the redaction proves nothing")
	}

	r := enginefixture.Redaction{RunID: "20261204-ab12cd34", Home: "/home/someone", FixedClosingLine: true, FixedGoDurations: true}
	out, header := enginefixture.Redact(enginefixture.Exchange{Stderr: []byte(raw), Argv: []string{"create"}}, r)

	redacted := defaultCl()
	redacted.stderr = out.Stderr
	redacted.redacted = header
	if got := leaksOfValid(t, redacted); len(got) != 0 {
		t.Errorf("the redacted output still leaks: %v\n%s", got, out.Stderr)
	}
	if !strings.Contains(string(out.Stderr), "ddc-fixture-run-a") || !strings.Contains(string(out.Stderr), "/home/fixture-user/.kube/") {
		t.Errorf("the redacted output keeps the run id or the home:\n%s", out.Stderr)
	}
}
