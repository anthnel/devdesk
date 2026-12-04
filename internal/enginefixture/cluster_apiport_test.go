package enginefixture_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The cluster tool picks a free host port for the API server at every run and prints it in the `run` command
// it reports when a node fails to start. The recorder fixes that one port and no other: the ports a profile
// asks for are part of the request.

const docker = "ERROR: failed to create cluster: command \"docker run --name n --detach --net kind --restart=on-failure:1 " +
	"--publish=127.0.0.1:18081:30081/TCP --publish=127.0.0.1:42349:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf img\" failed with error: exit status 125\n"

func TestFixedAPIPortReplacesOnlyTheHostPortOfTheAPIServer(t *testing.T) {
	tests := []struct {
		name, in, want, header string
	}{
		{"docker, upper-case protocol", docker, strings.Replace(docker, "127.0.0.1:42349:6443/TCP", "127.0.0.1:0:6443/TCP", 1), "api-port"},
		{"podman, lower-case protocol", "--publish=127.0.0.1:39769:6443/tcp -e K=1", "--publish=127.0.0.1:0:6443/tcp -e K=1", "api-port"},
		{"one command per line", "a --publish=127.0.0.1:111:6443/TCP\nb --publish=127.0.0.1:222:6443/TCP", "a --publish=127.0.0.1:0:6443/TCP\nb --publish=127.0.0.1:0:6443/TCP", "api-port"},
		// The tool gives the API server's publish last: a publish of the profile whose container port is 6443
		// is before it and keeps its host port.
		{"the profile publishes container port 6443", "--publish=127.0.0.1:18081:6443/TCP --publish=127.0.0.1:42349:6443/TCP -e K=1", "--publish=127.0.0.1:18081:6443/TCP --publish=127.0.0.1:0:6443/TCP -e K=1", "api-port"},
		{"two publishes of 6443, none of the API server", "--publish=127.0.0.1:18081:6443/TCP --publish=127.0.0.1:18082:30081/TCP", "--publish=127.0.0.1:18081:6443/TCP --publish=127.0.0.1:18082:30081/TCP", "none"},
		{"an IPv6 address", "--publish=[::1]:41234:6443/tcp", "--publish=[::1]:0:6443/tcp", "api-port"},
		{"another publish is left", "--publish=127.0.0.1:18081:30081/TCP", "--publish=127.0.0.1:18081:30081/TCP", "none"},
		{"a requested port that is 6443 in the container only", "--publish=127.0.0.1:18081:6443x", "--publish=127.0.0.1:18081:6443x", "none"},
		{"6443 with no address", "--publish=6443:6443/tcp and 6443", "--publish=6443:6443/tcp and 6443", "none"},
		{"a host port of 6443 asked by the profile", "--publish=127.0.0.1:6443:30080/TCP", "--publish=127.0.0.1:6443:30080/TCP", "none"},
		{"not a publish option", "listen 127.0.0.1:42349:6443/tcp", "listen 127.0.0.1:42349:6443/tcp", "none"},
		{"already fixed", "--publish=127.0.0.1:0:6443/TCP", "--publish=127.0.0.1:0:6443/TCP", "none"},
		{"nothing at all", "", "", "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, header := redactStderr(t, tt.in, enginefixture.Redaction{FixedAPIPort: true})
			if got != tt.want {
				t.Errorf("Redact =\n%q\nwant\n%q", got, tt.want)
			}
			if header != tt.header {
				t.Errorf("redacted header = %q, want %q", header, tt.header)
			}
		})
	}
}

func TestFixedAPIPortIsOffUnlessAskedAndNeverTouchesTheRequest(t *testing.T) {
	if got, header := redactStderr(t, docker, enginefixture.Redaction{}); got != docker || header != "none" {
		t.Errorf("with no switch Redact = %q, %q, want the text untouched", got, header)
	}

	argv := []string{"create", "cluster", "--publish=127.0.0.1:42349:6443/TCP"}
	stdin := "hostPort: 18081\n--publish=127.0.0.1:42349:6443/TCP\n"
	ex := enginefixture.Exchange{Argv: argv, Stdin: []byte(stdin), Exit: 1, Stdout: []byte(docker), Stderr: []byte(docker)}
	out, header := enginefixture.Redact(ex, enginefixture.Redaction{FixedAPIPort: true})
	if !slices.Equal(out.Argv, argv) {
		t.Errorf("Argv = %q, want it untouched", out.Argv)
	}
	if string(out.Stdin) != stdin {
		t.Errorf("Stdin = %q, want it untouched", out.Stdin)
	}
	if want := strings.Replace(docker, "42349", "0", 1); string(out.Stdout) != want || string(out.Stderr) != want {
		t.Errorf("Stdout/Stderr = %q / %q, want the port fixed on both", out.Stdout, out.Stderr)
	}
	if header != "api-port" || out.Exit != 1 {
		t.Errorf("header = %q, exit = %d", header, out.Exit)
	}
	if string(ex.Stderr) != docker {
		t.Errorf("Redact modified its input")
	}
}

// The three cluster switches are independent and sort with the other categories.
func TestFixedAPIPortSortsWithTheOtherCategories(t *testing.T) {
	r := enginefixture.Redaction{RunID: "20261204-ab12cd34", FixedClosingLine: true, FixedGoDurations: true, FixedAPIPort: true}
	_, header := enginefixture.Redact(enginefixture.Exchange{
		Argv:   []string{"create", "--name", "ddc-20261204-ab12cd34-a"},
		Stderr: []byte(" • Ready after 23s 💚\n" + footerOf("Thanks for using kind! 😊\n") + docker),
	}, r)
	if want := "api-port, closing-line, go-durations, run"; header != want {
		t.Errorf("redacted header = %q, want %q", header, want)
	}
}

// What a real refusal prints, with the ids the recorder announces: the same text recorded on two days reads the
// same, and what the profile asked for stays.
func TestTwoRefusalsOfAPortAreEqualOnceTheAPIPortIsFixed(t *testing.T) {
	text := func(apiPort string) string {
		return "ERROR: failed to create cluster: command \"podman run --name ddc-fixture-run-port-control-plane --volume " +
			enginefixture.PlaceholderID("anon-1") + ":/var:suid,exec,dev --publish=127.0.0.1:18081:30081/tcp --publish=127.0.0.1:" + apiPort +
			":6443/tcp -e KUBECONFIG=/etc/kubernetes/admin.conf docker.io/kindest/node@sha256:" + strings.Repeat("a", 64) + "\" failed with error: exit status 126\n"
	}
	a, _ := redactStderr(t, text("39769"), enginefixture.Redaction{FixedAPIPort: true})
	b, _ := redactStderr(t, text("40525"), enginefixture.Redaction{FixedAPIPort: true})
	if a != b {
		t.Errorf("two recordings differ:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, "--publish=127.0.0.1:18081:30081/tcp") || !strings.Contains(a, "127.0.0.1:0:6443/tcp") {
		t.Errorf("the profile's port was touched, or the API port was not fixed:\n%s", a)
	}
}

// A host port the profile asked for is never replaced, even when it is the last publish of the command (a
// command cut before the API server's publish) and its container port is 6443: the stdin says what was asked.
func TestFixedAPIPortLeavesTheHostPortsTheStdinAsksFor(t *testing.T) {
	stdin := "kind: Cluster\nnodes:\n    - role: control-plane\n      extraPortMappings:\n        - containerPort: 6443\n          hostPort: 18081\n"
	text := "command \"docker run --publish=127.0.0.1:18081:6443/TCP\"\n"
	ex := enginefixture.Exchange{Argv: []string{"create"}, Stdin: []byte(stdin), Exit: 1, Stderr: []byte(text)}

	out, header := enginefixture.Redact(ex, enginefixture.Redaction{FixedAPIPort: true})

	if string(out.Stderr) != text || header != "none" {
		t.Errorf("Stderr = %q, header = %q, want the requested port untouched", out.Stderr, header)
	}
}

// The recorded creations are already normalized: redacting their text again with the three cluster switches
// changes nothing, so a rule of the recorder that reads more or less than before shows here.
func TestRecordedCreationsAreStableUnderTheClusterSwitches(t *testing.T) {
	all, err := enginefixture.All()
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, f := range all {
		if f.Meta.Tool != enginefixture.Kind || len(f.Exchange.Argv) == 0 || f.Exchange.Argv[0] != "create" {
			continue
		}
		seen++
		out, _ := enginefixture.Redact(f.Exchange, enginefixture.Redaction{FixedGoDurations: true, FixedClosingLine: true, FixedAPIPort: true})
		if string(out.Stdout) != string(f.Exchange.Stdout) || string(out.Stderr) != string(f.Exchange.Stderr) || string(out.Stdin) != string(f.Exchange.Stdin) {
			t.Errorf("%s: redacting the recorded text again changed it", f.Name)
		}
	}
	if seen < 12 {
		t.Errorf("%d recorded creations seen, want at least 12 (4 configurations x 3 scenarios)", seen)
	}
}
