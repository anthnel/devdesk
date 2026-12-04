package kind

import (
	"bytes"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b3b (DEVDESK-970), step B2 (plan E34 to E43, table 5.1): the classification of a failed
// creation, a PURE function of the request and of what the tool printed. What the code is expected
// to offer (classify.go):
//
//	type verdict struct {
//		Class          cluster.Class
//		Cause          string // the decisive line, one line, redacted by the proxy redactor
//		NodesMayRemain bool
//	}
//	func classifyCreate(req cluster.Request, defaultImage string, out outcome) (verdict, bool) // false: success
//
// Rules the tests pin (each marker is a substring of a MEASURED text, never a guess, and a class that
// needs the value the creation asked for confirms it):
//
//	exit 0                                   : success, but a line holding `WARNING: Timed out waiting for Ready`
//	                                           is ClassTimeout (K1, probe section 5)
//	K3 name taken                            : the line is exactly `ERROR: failed to create cluster: node(s)
//	                                           already exist for a cluster with the name "<n>"` and <n> is the
//	                                           name asked for
//	K4 engine unreachable seen by the tool   : ClassEngineUnavailable; the cause is the line of the engine, never the
//	                                           very long JSON line of `docker info`
//	K5 image absent                          : `ERROR: failed to create cluster: failed to pull image "<ref>"` and the
//	                                           REPOSITORY of <ref> is one of the images asked for (or the default image
//	                                           of the tool for a node with none)
//	K6 port taken                            : Docker `Bind for <a>:<p> failed: port is already allocated`, Podman
//	                                           `rootlessport listen tcp|tcp4 <a>:<p>: bind: address already in use`,
//	                                           and <p> is one of the host ports asked for
//	K7 kubeadm                               : the init line AND a line `error execution phase wait-control-plane`
//	K8 kubeadm, first line only, stderr cut  : ClassUnknown, cause `stderr truncated: ...`
//	K9 Podman network race                   : ClassUnknown, cause `shared network race: ...`
//	K10 everything else                      : ClassUnknown, the decisive line
//	NodesMayRemain                           : a failure with a `✗ Preparing nodes` line and no line `Deleted nodes:`

func tableEntry(t testing.TB, id string) measuredText {
	t.Helper()
	for _, m := range measured {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no measured text called %q", id)
	return measuredText{}
}

// classifyEntry is a measured text as an outcome.
func classifyEntry(t testing.TB, id string) outcome {
	t.Helper()
	for _, m := range measured {
		if m.ID == id {
			return outcome{Stderr: []byte(m.Stderr), ExitCode: m.Exit}
		}
	}
	t.Fatalf("no measured text called %q", id)
	return outcome{}
}

// requestFor builds the request a classification reads: a name, nodes and host ports.
func requestFor(t testing.TB, name string, nodes []cluster.NodeSpec, hostPorts ...uint16) cluster.Request {
	t.Helper()
	req := cluster.Request{Name: mustNewName(t, name), Profile: cluster.Profile{Nodes: nodes}}
	for _, p := range hostPorts {
		req.Profile.Ports = append(req.Profile.Ports, cluster.PortMapping{HostPort: p, NodePort: 30080, Protocol: "TCP"})
	}
	return req
}

func controlPlane(image string) cluster.NodeSpec {
	return cluster.NodeSpec{Role: cluster.RoleControlPlane, Image: image}
}

func worker(image string) cluster.NodeSpec {
	return cluster.NodeSpec{Role: cluster.RoleWorker, Image: image}
}

// classifyDefault is the default image the backend declares.
const classifyDefault = "docker.io/kindest/node"

func mustClassify(t testing.TB, req cluster.Request, out outcome) verdict {
	t.Helper()
	v, failed := classifyCreate(req, classifyDefault, out)
	if !failed {
		t.Fatalf("classifyCreate = success, want a failure; stderr:\n%s", out.Stderr)
	}
	if strings.Contains(v.Cause, "\n") {
		t.Errorf("Cause = %q holds a line break: it is ONE line", v.Cause)
	}
	return v
}

func TestClassifyASuccessIsNoFailure(t *testing.T) {
	for _, id := range []string{"success 0.33, docker", "success 0.32, docker", "success, podman"} {
		t.Run(id, func(t *testing.T) {
			v, failed := classifyCreate(requestFor(t, "dev", nil), classifyDefault, classifyEntry(t, id))
			if failed {
				t.Errorf("classifyCreate = %+v, want a success", v)
			}
		})
	}
	t.Run("an exit 0 with no output at all", func(t *testing.T) {
		if v, failed := classifyCreate(requestFor(t, "dev", nil), classifyDefault, outcome{}); failed {
			t.Errorf("classifyCreate = %+v, want a success", v)
		}
	})
}

// K1: the wait expired is an exit 0 with a warning line, the cluster is there: it is a timeout.
func TestClassifyAWaitThatExpiredIsATimeout(t *testing.T) {
	for _, id := range []string{"wait expired, 0.33, docker", "wait expired, 0.32, docker", "wait expired, 0.33, podman"} {
		t.Run(id, func(t *testing.T) {
			v := mustClassify(t, requestFor(t, "w5", nil), classifyEntry(t, id))
			if v.Class != cluster.ClassTimeout {
				t.Errorf("Class = %v, want ClassTimeout", v.Class)
			}
			if v.NodesMayRemain {
				t.Error("NodesMayRemain is set for a cluster that exists and is only slow")
			}
		})
	}
	t.Run("the warning on the line of another text is still the warning", func(t *testing.T) {
		out := outcome{Stderr: []byte(" " + bullet + " WARNING: Timed out waiting for Ready " + emojiWarning + "\n")}
		if v := mustClassify(t, requestFor(t, "dev", nil), out); v.Class != cluster.ClassTimeout {
			t.Errorf("Class = %v, want ClassTimeout", v.Class)
		}
	})
	t.Run("the warning of a failed run is not the warning of an expired wait", func(t *testing.T) {
		// The warning is the sign of an exit 0 (probe section 5); with another exit code the table of
		// the failures applies, and nothing in it matches this text.
		out := classifyEntry(t, "wait expired, 0.33, docker")
		out.ExitCode = 1
		if v := mustClassify(t, requestFor(t, "w5", nil), out); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", v.Class)
		}
	})
}

// K3: the name the tool refuses is CONFIRMED by the name asked for.
func TestClassifyANameTaken(t *testing.T) {
	for _, id := range []string{"name taken, docker", "name taken, podman"} {
		t.Run(id, func(t *testing.T) {
			out := classifyEntry(t, id)
			if v := mustClassify(t, requestFor(t, "pr", nil), out); v.Class != cluster.ClassNameTaken {
				t.Errorf("asked for pr: Class = %v, want ClassNameTaken", v.Class)
			}
			// Another name, or a name the quoted one merely contains or starts: not confirmed.
			for _, other := range []string{"qq", "p", "r", "pro", "prx", "dev"} {
				if v := mustClassify(t, requestFor(t, other, nil), out); v.Class != cluster.ClassUnknown {
					t.Errorf("asked for %s: Class = %v, want ClassUnknown (the tool refused another name)", other, v.Class)
				}
			}
		})
	}
	t.Run("the line must be exactly the measured one", func(t *testing.T) {
		out := outcome{Stderr: []byte("ERROR: failed to create cluster: node(s) already exist for a cluster with the name \"pr\" and more\n"), ExitCode: 1}
		if v := mustClassify(t, requestFor(t, "pr", nil), out); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown for a line that is not the measured one", v.Class)
		}
	})
}

// K4: the tool could not reach an engine DevDesk had just read: ClassEngineUnavailable with the line
// of the engine as the cause, never the JSON line of `docker info`.
func TestClassifyAnEngineTheToolCannotReach(t *testing.T) {
	tests := []struct {
		id   string
		want string // a piece of the cause
	}{
		{"engine down, create, docker", "Cannot connect to the Docker daemon at "},
		{"engine down, create, podman", "Cannot connect to Podman."},
		{"engine binary absent, docker", "executable file not found in $PATH"},
		{"engine binary absent, podman", "executable file not found in $PATH"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			v := mustClassify(t, requestFor(t, "dev", nil), classifyEntry(t, tt.id))
			if v.Class != cluster.ClassEngineUnavailable {
				t.Fatalf("Class = %v, want ClassEngineUnavailable", v.Class)
			}
			if !strings.Contains(v.Cause, tt.want) {
				t.Errorf("Cause = %q, want the line of the engine (%q)", v.Cause, tt.want)
			}
			if strings.Contains(v.Cause, `"ID":""`) || strings.Contains(v.Cause, `"Containers"`) || strings.Contains(v.Cause, "filler") {
				t.Errorf("Cause holds the JSON line of the engine information")
			}
			if len(v.Cause) > 600 {
				t.Errorf("Cause is %d bytes: the very long line of the engine was taken for it", len(v.Cause))
			}
		})
	}
	t.Run("a binary that is not an engine is no engine problem", func(t *testing.T) {
		out := outcome{Stderr: []byte("ERROR: failed to create cluster: exec: \"kubectl\": executable file not found in $PATH\n"), ExitCode: 1}
		if v := mustClassify(t, requestFor(t, "dev", nil), out); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", v.Class)
		}
	})
	t.Run("an engine word without the missing binary is nothing", func(t *testing.T) {
		out := outcome{Stderr: []byte("ERROR: failed to create cluster: exec: \"docker\": permission denied\n"), ExitCode: 1}
		if v := mustClassify(t, requestFor(t, "dev", nil), out); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", v.Class)
		}
	})
}

// K5: an image that cannot be pulled is the image of the NODE only when its repository is one the
// request asked for (or the default of the tool for a node with none).
func TestClassifyAnImageThatCannotBePulled(t *testing.T) {
	asked := "kindest/node:v0.0.0-probe"
	tests := []struct {
		name  string
		nodes []cluster.NodeSpec
		want  cluster.Class
	}{
		{"the image asked for", []cluster.NodeSpec{controlPlane(asked)}, cluster.ClassImagePull},
		{"the same repository at another tag", []cluster.NodeSpec{controlPlane("kindest/node:v1.37.0")}, cluster.ClassImagePull},
		{"the same repository, pinned", []cluster.NodeSpec{controlPlane("docker.io/kindest/node:v1@sha256:" + strings.Repeat("a", 64))}, cluster.ClassImagePull},
		{"on the worker", []cluster.NodeSpec{controlPlane("ghcr.io/x/node:1"), worker(asked)}, cluster.ClassImagePull},
		{"a node with no image: the default of the tool", []cluster.NodeSpec{controlPlane("")}, cluster.ClassImagePull},
		{"no node at all: one control plane, the default of the tool", nil, cluster.ClassImagePull},
		{"a node with an image and one with none", []cluster.NodeSpec{controlPlane("ghcr.io/x/node:1"), worker("")}, cluster.ClassImagePull},
		{"another repository only", []cluster.NodeSpec{controlPlane("ghcr.io/x/node:1")}, cluster.ClassUnknown},
		{"another repository on the same registry", []cluster.NodeSpec{controlPlane("kindest/other:v1")}, cluster.ClassUnknown},
	}
	for _, id := range []string{"pull, docker", "pull, podman"} {
		for _, tt := range tests {
			t.Run(id+", "+tt.name, func(t *testing.T) {
				v := mustClassify(t, requestFor(t, "probe", tt.nodes), classifyEntry(t, id))
				if v.Class != tt.want {
					t.Errorf("Class = %v, want %v", v.Class, tt.want)
				}
				if v.NodesMayRemain {
					t.Error("NodesMayRemain is set: the failure is at `Ensuring node image`, no node exists yet")
				}
			})
		}
	}
	t.Run("the image of the balancer is not the node image", func(t *testing.T) {
		// ASSEMBLED from the measured text of the probe: the same lines with the image the tool pulls for
		// its balancer (probe section 2 names the shape; the balancer image is the tool's own).
		text := strings.ReplaceAll(measuredStderr(t, "pull, docker"), "kindest/node:v0.0.0-probe", "docker.io/envoyproxy/envoy:v1.36.2")
		out := outcome{Stderr: []byte(text), ExitCode: 1}
		if v := mustClassify(t, requestFor(t, "probe", []cluster.NodeSpec{controlPlane(asked)}), out); v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown: the sentence says `node image`", v.Class)
		}
	})
	t.Run("no default image to compare with and no image asked", func(t *testing.T) {
		out := classifyEntry(t, "pull, docker")
		v, failed := classifyCreate(requestFor(t, "probe", []cluster.NodeSpec{controlPlane("")}), "", out)
		if !failed || v.Class != cluster.ClassUnknown {
			t.Errorf("verdict = %+v, %v, want ClassUnknown: nothing confirms the image", v, failed)
		}
	})
}

// K6: a port that is taken is the port ASKED for.
func TestClassifyAPortThatIsTaken(t *testing.T) {
	for _, id := range []string{"port taken, docker", "port taken, podman, tcp", "port taken, podman, tcp4"} {
		t.Run(id, func(t *testing.T) {
			out := classifyEntry(t, id)
			if v := mustClassify(t, requestFor(t, "r", nil, 18081), out); v.Class != cluster.ClassPortTaken {
				t.Errorf("asked for 18081: Class = %v, want ClassPortTaken", v.Class)
			}
			if v := mustClassify(t, requestFor(t, "r", nil, 9999, 18081, 9998), out); v.Class != cluster.ClassPortTaken {
				t.Errorf("asked for 9999, 18081 and 9998: Class = %v, want ClassPortTaken", v.Class)
			}
			for _, other := range [][]uint16{{9999}, {1808}, {808}, {1}, nil} {
				if v := mustClassify(t, requestFor(t, "r", nil, other...), out); v.Class != cluster.ClassUnknown {
					t.Errorf("asked for %v: Class = %v, want ClassUnknown (the port of the tool's text is not one of them)", other, v.Class)
				}
			}
			if v := mustClassify(t, requestFor(t, "r", nil, 18081), out); v.NodesMayRemain {
				t.Error("NodesMayRemain is set though the tool says `Deleted nodes:`")
			}
		})
	}
}

// The creation whose host port is held, measured on the four configurations: the host port in the
// engine's words is the one the profile asked for, whatever the form of the words (Docker 29 and 28
// differ), and the words of Docker are on the line after the identifier it prints.
func TestClassifyAPortHeldOnTheFourConfigurations(t *testing.T) {
	for _, id := range []string{"port held, docker 29.10.1", "port held, docker 28.5.2", "port held, podman 6.2.1", "port held, podman 5.8.11"} {
		t.Run(id, func(t *testing.T) {
			out := classifyEntry(t, id)
			v := mustClassify(t, requestFor(t, "ddprobe-pt-1", []cluster.NodeSpec{controlPlane("")}, 18081), out)
			if v.Class != cluster.ClassPortTaken {
				t.Fatalf("asked for 18081: Class = %v (cause %q), want ClassPortTaken", v.Class, v.Cause)
			}
			if !strings.Contains(v.Cause, "18081") || strings.Contains(v.Cause, "\n") {
				t.Errorf("Cause = %q, want the engine's line with the port", v.Cause)
			}
			if v.NodesMayRemain {
				t.Error("NodesMayRemain is set though the tool says `Deleted nodes:`")
			}
			// A port the profile does not ask for is never a port taken: not another host port, not
			// the node port of Docker 28's words (30081), not a prefix or an extension of 18081.
			for _, other := range [][]uint16{{9999}, {30081}, {1808}, {8081}, {1}, nil} {
				if v := mustClassify(t, requestFor(t, "ddprobe-pt-1", []cluster.NodeSpec{controlPlane("")}, other...), out); v.Class != cluster.ClassUnknown {
					t.Errorf("asked for %v: Class = %v, want ClassUnknown", other, v.Class)
				}
			}
		})
	}
}

// The host address of the engine's words is IPv4 or an IPv6 address in brackets, and the host port is the
// number after it, never a group of the address: `[fd00::1:2]:18081` asks for 18081, not for 1 or 2.
func TestClassifyAPortHeldOnAnyHostAddress(t *testing.T) {
	const head = " " + cross + " Preparing nodes " + emojiNodes + "\nDeleted nodes: [\"r-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"docker run --name r-control-plane ...\" failed with error: exit status 125\n\n"
	engineWords := func(rest string) string {
		return "docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (" +
			measuredPortHeldHex + "): " + rest
	}
	for _, tt := range []struct{ name, words string }{
		{"IPv4, Docker 29", "failed to bind host port 127.0.0.1:18081/tcp: address already in use"},
		{"IPv6 loopback, Docker 29", "failed to bind host port [::1]:18081/tcp: address already in use"},
		{"IPv6 with groups, Docker 29", "failed to bind host port [fd00::1:2]:18081/tcp: address already in use"},
		{"IPv4, Docker 28", "failed to bind host port for 127.0.0.1:18081:172.18.0.2:30081/tcp: address already in use"},
		{"IPv6, Docker 28", "failed to bind host port for [fd00::1:2]:18081:172.18.0.2:30081/tcp: address already in use"},
		{"IPv6 node address, Docker 28", "failed to bind host port for 127.0.0.1:18081:[fd00::2]:30081/tcp: address already in use"},
		{"older Docker, IPv4", "Bind for 127.0.0.1:18081 failed: port is already allocated"},
		{"older Docker, IPv6", "Bind for [fd00::1:2]:18081 failed: port is already allocated"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := head + "Command Output: " + measuredPortHeldHex + "\n" + engineWords(tt.words) + "\n"
			classify := func(ports ...uint16) cluster.Class {
				return mustClassify(t, requestFor(t, "r", nil, ports...), outcome{Stderr: []byte(text), ExitCode: 1}).Class
			}
			if got := classify(18081); got != cluster.ClassPortTaken {
				t.Errorf("asked for 18081: Class = %v, want ClassPortTaken", got)
			}
			for _, other := range []uint16{1, 2, 30081, 1808, 8081} {
				if got := classify(other); got != cluster.ClassUnknown {
					t.Errorf("asked for %d: Class = %v, want ClassUnknown", other, got)
				}
			}
		})
	}
}

// The words of Docker are read on the line after the identifier, and nowhere else after the first
// `Command Output:` line: a line that is not the one after a bare identifier is a node's.
func TestClassifyReadsOneLineAfterAnIdentifier(t *testing.T) {
	const head = " " + cross + " Preparing nodes " + emojiNodes + "\nDeleted nodes: [\"r-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"docker run --name r-control-plane ...\" failed with error: exit status 125\n\n"
	words := "docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (" +
		measuredPortHeldHex + "): failed to bind host port 127.0.0.1:18081/tcp: address already in use"
	classify := func(text string) cluster.Class {
		return mustClassify(t, requestFor(t, "r", nil, 18081), outcome{Stderr: []byte(text), ExitCode: 1}).Class
	}
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\n" + words + "\n"); got != cluster.ClassPortTaken {
		t.Errorf("the words after the identifier: Class = %v, want ClassPortTaken", got)
	}
	// The old form of the words (Windows, older engines) is read the same way.
	old := "docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (" +
		measuredPortHeldHex + "): Bind for 127.0.0.1:18081 failed: port is already allocated"
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\n" + old + "\n"); got != cluster.ClassPortTaken {
		t.Errorf("the old words after the identifier: Class = %v, want ClassPortTaken", got)
	}
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\nsomething else\n" + words + "\n"); got != cluster.ClassUnknown {
		t.Errorf("the words on the second line after the identifier: Class = %v, want ClassUnknown", got)
	}
	if got := classify(head + "Command Output: not an identifier\n" + words + "\n"); got != cluster.ClassUnknown {
		t.Errorf("the words after a line that is no identifier: Class = %v, want ClassUnknown", got)
	}
	if got := classify(head + "Command Output: " + strings.ToUpper(measuredPortHeldHex) + "\n" + words + "\n"); got != cluster.ClassUnknown {
		t.Errorf("the words after an upper-case identifier: Class = %v, want ClassUnknown", got)
	}
	// The line after an identifier is read only when it carries the measured prefix of the engine
	// (`docker: `): a node that prints an identifier and then the sentences of the tool or of the
	// engine, without that prefix, decides neither the name nor the port.
	fakeName := "ERROR: failed to create cluster: node(s) already exist for a cluster with the name \"r\""
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\n" + fakeName + "\n"); got != cluster.ClassUnknown {
		t.Errorf("a name-taken sentence after an identifier, no engine prefix: Class = %v, want ClassUnknown", got)
	}
	fakeBind := "failed to bind host port 127.0.0.1:18081/tcp: address already in use"
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\n" + fakeBind + "\n"); got != cluster.ClassUnknown {
		t.Errorf("a bind sentence after an identifier, no engine prefix: Class = %v, want ClassUnknown", got)
	}
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\nDocker: " + fakeBind + "\n"); got != cluster.ClassUnknown {
		t.Errorf("a prefix in another case: Class = %v, want ClassUnknown", got)
	}
	// Nothing after the identifier is no failure of the port.
	if got := classify(head + "Command Output: " + measuredPortHeldHex + "\n"); got != cluster.ClassUnknown {
		t.Errorf("an identifier alone: Class = %v, want ClassUnknown", got)
	}
}

// K7 and K8: kubeadm that did not come up is a timeout when both lines are there; with the second line
// lost to a cut stderr it is unknown, said so.
func TestClassifyKubeadm(t *testing.T) {
	for _, id := range []string{
		"kubeadm, deadline, docker", "kubeadm, deadline, podman",
		"kubeadm, rate limiter, docker", "kubeadm, rate limiter, podman",
		"kubeadm, connection refused, docker", "kubeadm, connection refused, podman",
	} {
		t.Run(id, func(t *testing.T) {
			v := mustClassify(t, requestFor(t, "dev", nil), classifyEntry(t, id))
			if v.Class != cluster.ClassTimeout {
				t.Fatalf("Class = %v, want ClassTimeout", v.Class)
			}
			if !strings.Contains(v.Cause, "wait-control-plane") {
				t.Errorf("Cause = %q, want the second line (`error execution phase wait-control-plane`)", v.Cause)
			}
			if v.NodesMayRemain {
				t.Error("NodesMayRemain is set though the tool says `Deleted nodes:`")
			}
		})
	}

	// The cut stderr of a real run: the runner keeps 64 KiB of head and 64 KiB of tail (headTailWriter);
	// the line `error execution phase wait-control-plane` sits in the middle and is lost. The text is
	// FILLER, NOT MEASURED, around the measured line shapes.
	cut := func(t *testing.T) outcome {
		t.Helper()
		w := &headTailWriter{}
		filler := strings.Repeat("I1130 12:00:00.000000     123 filler, not measured\n", 1000)
		_, _ = w.Write([]byte(measuredCreating + " " + cross + " Starting control-plane " + emojiStart + "\n" +
			"ERROR: failed to create cluster: failed to init node with kubeadm: command \"docker exec --privileged dev-control-plane kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6\" failed with error: exit status 1\n\n" +
			"Command Output: "))
		for range 2 {
			_, _ = w.Write([]byte(filler))
		}
		_, _ = w.Write([]byte("error: error execution phase wait-control-plane: filler, not measured\n"))
		for range 3 {
			_, _ = w.Write([]byte(filler))
		}
		out := outcome{Stderr: w.bytes(), Truncated: w.cut(), ExitCode: 1}
		if !out.Truncated || bytes.Contains(out.Stderr, []byte("wait-control-plane")) {
			t.Fatalf("the fixture is wrong: truncated = %v, line kept = %v", out.Truncated, bytes.Contains(out.Stderr, []byte("wait-control-plane")))
		}
		return out
	}
	t.Run("the second line lost to a cut", func(t *testing.T) {
		v := mustClassify(t, requestFor(t, "dev", nil), cut(t))
		if v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown: a timeout is not proven", v.Class)
		}
		if !strings.HasPrefix(v.Cause, "stderr truncated: ") {
			t.Errorf("Cause = %q, want it to start with `stderr truncated: `", v.Cause)
		}
	})
	t.Run("the first line alone, with nothing cut", func(t *testing.T) {
		out := cut(t)
		out.Truncated = false
		v := mustClassify(t, requestFor(t, "dev", nil), out)
		if v.Class != cluster.ClassUnknown || strings.HasPrefix(v.Cause, "stderr truncated") {
			t.Errorf("verdict = %+v, want ClassUnknown with the decisive line and no truncation note", v)
		}
	})
	t.Run("both lines and a cut stderr is still a timeout", func(t *testing.T) {
		out := classifyEntry(t, "kubeadm, deadline, docker")
		out.Truncated = true
		if v := mustClassify(t, requestFor(t, "dev", nil), out); v.Class != cluster.ClassTimeout {
			t.Errorf("Class = %v, want ClassTimeout", v.Class)
		}
	})
}

// K9: two creations that start together on Podman race for the shared network. DevDesk cannot say who
// the other creator is (it may not be DevDesk): no class, no sentence, no retry, the words in the log.
func TestClassifyTheNetworkRaceOfPodman(t *testing.T) {
	for _, id := range []string{"network race, 6.2.1", "network race, 5.8.11"} {
		t.Run(id, func(t *testing.T) {
			v := mustClassify(t, requestFor(t, "dev", nil), classifyEntry(t, id))
			if v.Class != cluster.ClassUnknown {
				t.Errorf("Class = %v, want ClassUnknown", v.Class)
			}
			if !strings.HasPrefix(v.Cause, "shared network race: ") {
				t.Errorf("Cause = %q, want it to start with `shared network race: `", v.Cause)
			}
		})
	}
	t.Run("one of the two lines alone is not the race", func(t *testing.T) {
		out := outcome{Stderr: []byte("ERROR: failed to create cluster: failed to ensure podman network: boom\n"), ExitCode: 1}
		if v := mustClassify(t, requestFor(t, "dev", nil), out); strings.HasPrefix(v.Cause, "shared network race") {
			t.Errorf("Cause = %q", v.Cause)
		}
	})
}

// K10: what nobody measured stays unknown with the decisive line, and the Podman preamble is never the
// decisive line.
func TestClassifyWhatNobodyMeasuredIsUnknown(t *testing.T) {
	tests := []struct {
		name   string
		stderr string
		exit   int
		want   string
	}{
		{"an error nobody measured", "ERROR: failed to create cluster: something nobody measured\n", 1, "something nobody measured"},
		{"behind the Docker provider line", measuredDockerProviderLine + "ERROR: failed to create cluster: something nobody measured\n", 1, "something nobody measured"},
		{"behind the Podman preamble", measuredPodmanPreamble + "ERROR: failed to create cluster: something nobody measured\n", 1, "something nobody measured"},
		// Last on purpose: the line of the provider is never the decisive one, even when it is the last.
		{"an unknown provider value, last", "something the tool said\nignoring unknown value \"bogus\" for KIND_EXPERIMENTAL_PROVIDER\n", 1, "something the tool said"},
		{"no ERROR line: the last one", measuredPodmanPreamble + "first\nthe last line\n", 2, "the last line"},
		{"nothing printed", "", 3, "exit status 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := mustClassify(t, requestFor(t, "dev", nil), outcome{Stderr: []byte(tt.stderr), ExitCode: tt.exit})
			if v.Class != cluster.ClassUnknown {
				t.Errorf("Class = %v, want ClassUnknown", v.Class)
			}
			if !strings.Contains(v.Cause, tt.want) {
				t.Errorf("Cause = %q, want it to hold %q", v.Cause, tt.want)
			}
			if strings.Contains(v.Cause, "using ") || strings.Contains(v.Cause, "enabling experimental") || strings.Contains(v.Cause, "ignoring unknown value") {
				t.Errorf("Cause = %q is a line of the preamble", v.Cause)
			}
		})
	}
	t.Run("the balancer that the engine refused is unknown", func(t *testing.T) {
		v := mustClassify(t, requestFor(t, "dev", nil), classifyEntry(t, "balancer refused, docker"))
		if v.Class != cluster.ClassUnknown {
			t.Errorf("Class = %v, want ClassUnknown", v.Class)
		}
	})
}

// The nodes a failure may leave (plan E10): a `✗ Preparing nodes` and no `Deleted nodes:` line.
func TestClassifyFlagsTheNodesThatMayRemain(t *testing.T) {
	tests := []struct {
		id   string
		want bool
		why  string
	}{
		{"balancer refused, docker", true, "`✗ Preparing nodes` and no `Deleted nodes:` (probe section 10)"},
		{"port taken, docker", false, "the tool says `Deleted nodes:`"},
		{"port taken, podman, tcp", false, "the tool says `Deleted nodes:`"},
		{"kubeadm, deadline, docker", false, "the tool says `Deleted nodes:`"},
		{"pull, docker", false, "the failure is at `Ensuring node image`"},
		{"pull, podman", false, "the failure is at `Ensuring node image`"},
		{"name taken, docker", false, "no step was started"},
		{"engine down, create, docker", false, "no step was started"},
		{"network race, 6.2.1", false, "no step was started"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			v := mustClassify(t, requestFor(t, "pr", []cluster.NodeSpec{controlPlane("kindest/node:v0.0.0-probe")}, 18081), classifyEntry(t, tt.id))
			if v.NodesMayRemain != tt.want {
				t.Errorf("NodesMayRemain = %v, want %v: %s", v.NodesMayRemain, tt.want, tt.why)
			}
		})
	}
	t.Run("the flag does not depend on the class", func(t *testing.T) {
		// The same lines with an engine that is down: the tool still printed `✗ Preparing nodes` without
		// `Deleted nodes:`. ASSEMBLED.
		text := " " + cross + " Preparing nodes " + emojiNodes + "\n" + "ERROR: failed to create cluster: failed to get docker info\n" +
			"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n"
		v := mustClassify(t, requestFor(t, "dev", nil), outcome{Stderr: []byte(text), ExitCode: 1})
		if v.Class != cluster.ClassEngineUnavailable || !v.NodesMayRemain {
			t.Errorf("verdict = %+v, want ClassEngineUnavailable with NodesMayRemain", v)
		}
	})
	t.Run("a started step that did not fail is not enough", func(t *testing.T) {
		text := " " + bullet + " Preparing nodes " + emojiNodes + "   ...\n" + "ERROR: failed to create cluster: something nobody measured\n"
		if v := mustClassify(t, requestFor(t, "dev", nil), outcome{Stderr: []byte(text), ExitCode: 1}); v.NodesMayRemain {
			t.Error("NodesMayRemain is set for a step that was started and never reported failed")
		}
	})
}

// The redaction of a credential of the proxy of the user is NOT asserted here: the proxy of the process is
// read once (netproxy.ContainerForward, a sync.OnceValue), so a test that sets HTTPS_PROXY cannot be sure
// the variable is the one read, whatever ran before it. The credential of a URL that a cause holds is
// removed when the error is built (cluster.NewError, logredact), and that is asserted where it is
// observable: TestCreateNeverLeaksACredential, on Error(), UserMessage(), LogText(), argv and stdin.

// classifyCreate reads; it does not keep or change what it is given.
func TestClassifyDoesNotModifyItsInput(t *testing.T) {
	out := classifyEntry(t, "kubeadm, deadline, docker")
	before := string(out.Stderr)
	req := requestFor(t, "dev", []cluster.NodeSpec{controlPlane("kindest/node:v1")}, 18081)
	_, _ = classifyCreate(req, classifyDefault, out)
	if string(out.Stderr) != before {
		t.Error("classifyCreate modified the stderr it was given")
	}
	if len(req.Profile.Nodes) != 1 || req.Profile.Nodes[0].Image != "kindest/node:v1" || len(req.Profile.Ports) != 1 {
		t.Errorf("classifyCreate modified the request: %+v", req.Profile)
	}
}

// withoutWarning is a measured stderr of an expired wait with the `WARNING: Timed out waiting for Ready`
// line taken out: what is left is the measured `• Waiting ≤ 5s ...` and `✗ Waiting ≤ 5s ...` lines (probe
// section 5), which are the trace the review finding I1 wants read on their own.
func withoutWarning(stderr string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if !strings.Contains(line, "WARNING: Timed out waiting for Ready") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// waitEndedWell is the wait step of a creation that was ready in time: the start line of the probe and
// the same step ended with the success mark. ASSEMBLED, NOT MEASURED: the probe saw the wait expire, never
// end well (the plan says so: "`--wait` de succès `✓` non mesuré"); the shape is the one of every other
// step of the tool, the start line and the line with the success mark.
const waitEndedWell = " " + bullet + " Waiting ≤ 5s for control-plane = Ready " + emojiWait + "  ...\n" +
	" " + tick + " Waiting ≤ 5s for control-plane = Ready " + emojiWait + "\n"

// Review finding I1: a `✗ Waiting` with an exit 0 is never a success, with or without the warning line.
func TestClassifyAFailedWaitWithoutItsWarningIsATimeout(t *testing.T) {
	for _, id := range []string{"wait expired, 0.33, docker", "wait expired, 0.32, docker", "wait expired, 0.33, podman"} {
		t.Run(id, func(t *testing.T) {
			out := classifyEntry(t, id)
			out.Stderr = []byte(withoutWarning(string(out.Stderr)))
			if !bytes.Contains(out.Stderr, []byte(cross+" Waiting ≤ 5s")) || bytes.Contains(out.Stderr, []byte("WARNING")) {
				t.Fatalf("the fixture is wrong:\n%s", out.Stderr)
			}
			v := mustClassify(t, requestFor(t, "w5", nil), out)
			if v.Class != cluster.ClassTimeout {
				t.Errorf("Class = %v, want ClassTimeout", v.Class)
			}
			if v.NodesMayRemain {
				t.Error("NodesMayRemain is set for a cluster that exists and is only slow")
			}
			if !strings.Contains(v.Cause, "Waiting") {
				t.Errorf("Cause = %q, want the line of the wait", v.Cause)
			}
		})
	}
	t.Run("the failed wait and the warning together are still one timeout", func(t *testing.T) {
		if v := mustClassify(t, requestFor(t, "w5", nil), classifyEntry(t, "wait expired, 0.33, docker")); v.Class != cluster.ClassTimeout {
			t.Errorf("Class = %v, want ClassTimeout", v.Class)
		}
	})
}

func TestClassifyAWaitThatEndedWellIsASuccess(t *testing.T) {
	for _, preamble := range []string{measuredDockerProviderLine, measuredPodmanPreamble} {
		text := preamble + measuredCreating + measuredSteps033 + waitEndedWell + measuredFooter
		if v, failed := classifyCreate(requestFor(t, "dev", nil), classifyDefault, outcome{Stderr: []byte(text)}); failed {
			t.Errorf("classifyCreate = %+v, want a success: the wait step ended with its success mark", v)
		}
	}
	t.Run("a started wait with no failure mark and no warning", func(t *testing.T) {
		text := measuredCreating + measuredSteps033 + " " + bullet + " Waiting ≤ 5s for control-plane = Ready " + emojiWait + "  ...\n" + measuredFooter
		if v, failed := classifyCreate(requestFor(t, "dev", nil), classifyDefault, outcome{Stderr: []byte(text)}); failed {
			t.Errorf("classifyCreate = %+v, want a success: only a `✗ Waiting` makes an exit 0 a timeout", v)
		}
	})
	t.Run("a failure mark on a step that is not the wait does not make a timeout of an exit 0", func(t *testing.T) {
		// Not the finding: pinned so the rule stays `Waiting` and does not widen to every `✗`.
		text := measuredCreating + " " + cross + " Installing CNI " + emojiCNI + "\n" + measuredFooter
		if v, failed := classifyCreate(requestFor(t, "dev", nil), classifyDefault, outcome{Stderr: []byte(text)}); failed && v.Class == cluster.ClassTimeout {
			t.Errorf("classifyCreate = %+v: a `✗` that is not the wait is not a timeout", v)
		}
	})
}

// Review finding F1 of the security review: the markers of a name taken and of a port taken are read on the
// lines of the tool itself, up to and including the FIRST `Command Output:` line (the first line of what
// the command the tool ran printed, which is where the measured engine words are). What comes after it is
// the output of a node, a container, a script: text another party writes, and it must not choose the
// class. A node that copies the tool's own sentences into its logs is hostile input, not a failure.
//
// The coordinator's wording was "the lines that PRECEDE the first `Command Output:` line"; the measured
// port texts have the engine's words ON that line (`Command Output: docker: Error response ... Bind for
// ...`, `Command Output: Error: rootlessport listen ...`), so the line itself has to count: this is the
// reading the tests pin (hypothesis, to be confirmed by the coder or the coordinator).
func TestClassifyReadsTheMarkersOnlyBeforeTheOutputOfANode(t *testing.T) {
	const errPrefix = "ERROR: failed to create cluster: "
	nameTaken := errPrefix + `node(s) already exist for a cluster with the name "pr"`
	const nodeNoise = "Command Output: I1130 12:00:00.000000     123 first line of the output of a node, filler, not measured\n"
	hostile := "filler, not measured: a node copies the sentences of the tool\n"

	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		prefix := providerPreamble(shape) + measuredCreating + " " + cross + " Preparing nodes " + emojiNodes + "\n"
		pr := requestFor(t, "pr", nil, 18081)

		t.Run("a name taken only after the output of a node", func(t *testing.T) {
			text := prefix + errPrefix + "something nobody measured\n\n" + nodeNoise + hostile + nameTaken + "\n"
			if v := mustClassify(t, pr, outcome{Stderr: []byte(text), ExitCode: 1}); v.Class != cluster.ClassUnknown {
				t.Errorf("Class = %v, want ClassUnknown: the sentence is in the output of a node", v.Class)
			}
		})
		t.Run("the same sentence before the output is the tool's own", func(t *testing.T) {
			text := prefix + nameTaken + "\n\n" + nodeNoise
			if v := mustClassify(t, pr, outcome{Stderr: []byte(text), ExitCode: 1}); v.Class != cluster.ClassNameTaken {
				t.Errorf("Class = %v, want ClassNameTaken", v.Class)
			}
		})
		t.Run("the measured name taken is still a name taken", func(t *testing.T) {
			m := tableEntry(t, "name taken, "+shape.Name)
			if v := mustClassify(t, pr, outcome{Stderr: []byte(m.Stderr), ExitCode: m.Exit}); v.Class != cluster.ClassNameTaken {
				t.Errorf("Class = %v, want ClassNameTaken", v.Class)
			}
		})
	})

	ports := []struct {
		name  string
		words string // what an engine prints, as the measurement gives it
	}{
		{"Docker", "docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (" + strings.Repeat("0123456789abcdef", 4) + "): Bind for 127.0.0.1:18081 failed: port is already allocated"},
		{"Podman, tcp", "Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use"},
		{"Podman, tcp4", "Error: rootlessport listen tcp4 0.0.0.0:18081: bind: address already in use"},
	}
	for _, p := range ports {
		t.Run("a port taken only after the output of a node, "+p.name, func(t *testing.T) {
			text := " " + cross + " Preparing nodes " + emojiNodes + "\nDeleted nodes: [\"r-control-plane\"]\n" +
				errPrefix + "command \"engine run --name r-control-plane ...\" failed with error: exit status 125\n\n" +
				nodeNoise + hostile + p.words + "\n"
			if v := mustClassify(t, requestFor(t, "r", nil, 18081), outcome{Stderr: []byte(text), ExitCode: 1}); v.Class != cluster.ClassUnknown {
				t.Errorf("Class = %v, want ClassUnknown: the words are in the output of a node", v.Class)
			}
		})
		t.Run("the words on the first line of the output are the engine's own, "+p.name, func(t *testing.T) {
			text := " " + cross + " Preparing nodes " + emojiNodes + "\nDeleted nodes: [\"r-control-plane\"]\n" +
				errPrefix + "command \"engine run --name r-control-plane ...\" failed with error: exit status 125\n\n" +
				"Command Output: " + p.words + "\n"
			if v := mustClassify(t, requestFor(t, "r", nil, 18081), outcome{Stderr: []byte(text), ExitCode: 1}); v.Class != cluster.ClassPortTaken {
				t.Errorf("Class = %v, want ClassPortTaken", v.Class)
			}
		})
	}
}
