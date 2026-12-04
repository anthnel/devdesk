package kind

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// The class of a failed creation is read from what the tool printed on stderr, and from nothing
// else. Every marker is a piece of a text that was measured (measurement section 1, 6 and 7; probe
// sections 1, 2, 4 and 5), never a guess: what no marker matches is ClassUnknown with the decisive
// line in the log. A class that needs the value the creation ASKED for confirms it (the name, the
// image repository, the host port), so a text about another value is not taken for this one. The
// order of the checks is the order of the functions below, the first that applies wins.

const (
	// createError starts the line of the tool that says a creation failed.
	createError = "ERROR: failed to create cluster: "
	// commandOutput starts the first line of what a command the tool ran printed: the words of
	// the engine are behind it.
	commandOutput = "Command Output: "
	// engineRefusalPrefix starts the refusal Docker prints on the line after the identifier of the
	// container `run --detach` created (measurement 2026-12-04, port taken).
	engineRefusalPrefix = "docker: "
	// waitExpired is the warning of a wait that ran out: the exit code is 0, the cluster and its
	// kubeconfig stay (probe section 5). A `✗ Waiting` step line is the second trace of the same
	// event (waitFailedLine).
	waitExpired = "WARNING: Timed out waiting for Ready"
	// deletedNodes starts the line that says the tool removed the nodes of a failed creation.
	deletedNodes = "Deleted nodes:"
	// kubeadmFailed and kubeadmPhase are the two lines of a control plane that did not come up
	// (measurement section 1); either of them alone is not enough.
	kubeadmFailed = createError + "failed to init node with kubeadm"
	kubeadmPhase  = "error execution phase wait-control-plane"
	// pullFailed starts the line of an image that could not be pulled (probe section 2).
	pullFailed = createError + `failed to pull image "`
)

// verdict is what a failed creation turns into.
type verdict struct {
	Class cluster.Class
	// Cause is the decisive line, redacted by the proxy redactor; NewError redacts it again.
	Cause string
	// NodesMayRemain: the nodes the engine was still creating when the tool gave up may appear
	// after it returned (probe section 10).
	NodesMayRemain bool
}

// portTakenMarkers are the engine's words of a host port that is held, each with a group named
// `port` that holds the HOST port (the one the profile asked for).
//
// The host address is anchored: IPv4 (`[0-9.]+`) or an IPv6 address in brackets, so the port is the
// number after the closing bracket and never a group of the address (`[fd00::1:2]:18081`).
const hostAddressPattern = `(?:[0-9.]+|\[[^\]]*\])`

var portTakenMarkers = []*regexp.Regexp{
	// Docker 29 and 28, measured on Linux (2026-12-04 note): `failed to bind host port
	// 127.0.0.1:18081/tcp: address already in use` and, on 28, `failed to bind host port for
	// 127.0.0.1:18081:172.18.0.2:30081/tcp: address already in use` (the host address and port
	// first, then the node's address and port, which is NOT the port that is taken).
	regexp.MustCompile(`failed to bind host port (?:for )?` + hostAddressPattern + `:(?P<port>\d+)(?::\S+?)?/(?:tcp|udp|sctp): address already in use`),
	// Older Docker, and Docker Desktop on Windows: `Bind for 127.0.0.1:18081 failed: port is already
	// allocated` (measurement section 6).
	regexp.MustCompile(`Bind for ` + hostAddressPattern + `:(?P<port>\d+) failed: port is already allocated`),
	// Podman: `rootlessport listen tcp 127.0.0.1:18081: bind: address already in use`, and the tcp4
	// form (measurement section 6, Podman).
	regexp.MustCompile(`rootlessport listen tcp[46]? ` + hostAddressPattern + `:(?P<port>\d+): bind: address already in use`),
	// Docker Desktop on Windows, a host port held by a Windows process (OC-87h, measurement
	// 2026-12-02-cluster-windows.md): `ports are not available: exposing port TCP 127.0.0.1:18081 ->
	// 127.0.0.1:0: listen tcp4 ...: bind: <message of Windows>`. The port confirmed is the one BEFORE the
	// arrow, the one the profile asked for (the `0` after it is the engine's own); the end of the line is a
	// message of the system in its language and is never read.
	regexp.MustCompile(`ports are not available: exposing port TCP ` + hostAddressPattern + `:(?P<port>\d+) -> `),
}

// classifyCreate reads the outcome of `create cluster` for req: false is a creation that worked.
// An exit 0 is a success unless the wait ran out, which the tool shows by its warning line or by
// a `✗ Waiting` step line (ClassTimeout: the cluster exists, it is not ready); a `✗` on another
// step, or a wait that only started or ended well, is no timeout. Any other exit code is a
// failure, classified by the table above. defaultImage is the node image of the tool, the one a
// node with no image gets.
func classifyCreate(req cluster.Request, defaultImage string, out outcome) (verdict, bool) {
	lines := stderrLines(out.Stderr)
	redact := netproxy.ContainerForward().Redactor()
	if out.ExitCode == 0 {
		if line, ok := lineContaining(lines, waitExpired); ok {
			return verdict{Class: cluster.ClassTimeout, Cause: redact(line)}, true
		}
		if line, ok := waitFailedLine(lines); ok {
			return verdict{Class: cluster.ClassTimeout, Cause: redact(line)}, true
		}
		return verdict{}, false
	}
	class, cause := classifyFailure(req, defaultImage, out, lines)
	return verdict{Class: class, Cause: redact(cause), NodesMayRemain: nodesMayRemain(lines)}, true
}

// classifyFailure is the table of the failures: the class and the line that decided it.
func classifyFailure(req cluster.Request, defaultImage string, out outcome, lines []string) (cluster.Class, string) {
	own := toolLines(lines)
	if line, ok := nameTakenLine(own, req.Name); ok {
		return cluster.ClassNameTaken, line
	}
	if line, ok := engineUnreachableLine(lines); ok {
		return cluster.ClassEngineUnavailable, line
	}
	if line, ok := imagePullLine(lines, req.Profile, defaultImage); ok {
		return cluster.ClassImagePull, line
	}
	if line, ok := portTakenLine(own, req.Profile); ok {
		return cluster.ClassPortTaken, line
	}
	if first, ok := linePrefixed(lines, kubeadmFailed); ok {
		if line, ok := lineContaining(lines, kubeadmPhase); ok {
			return cluster.ClassTimeout, line
		}
		if out.Truncated {
			// The second line may be in the part of stderr that was cut: a timeout is not proven.
			return cluster.ClassUnknown, "stderr truncated: " + first
		}
	}
	if network, ok := lineContaining(lines, "failed to ensure podman network"); ok {
		if _, raced := lineContaining(lines, "network already exists"); raced {
			// Two creations started together and raced for the shared network. DevDesk cannot say
			// who the other one is (it may not be DevDesk): no sentence, no retry, the words in the log.
			return cluster.ClassUnknown, "shared network race: " + network
		}
	}
	return cluster.ClassUnknown, decisiveOf(lines, out.ExitCode)
}

// toolLines are the lines that the tool or the engine it ran wrote about the failure: up to and
// including the first `Command Output:` line, which holds the first words of the command the tool
// ran (Podman's words of a port taken are on that line). Docker prints the identifier of the
// container it created on that line (`run --detach`) and its refusal on the next one (measurement
// 2026-12-04, port taken), so when the line holds nothing but a 64-hex identifier the next line is
// the engine's too, but only when it starts with the prefix Docker puts on its refusals
// (`docker: `, engineRefusalPrefix; Podman prints no identifier there): a node that prints an
// identifier and then a sentence of the tool or of the engine is not the engine. What follows is the output of a node or a container, text another party
// writes: it must not choose the class of the name or of the port, so a node that copies the
// sentences of the tool is no failure of the name.
func toolLines(lines []string) []string {
	for i, line := range lines {
		if !strings.HasPrefix(line, commandOutput) {
			continue
		}
		end := i + 1
		if isFullContainerID(strings.TrimSpace(strings.TrimPrefix(line, commandOutput))) && end < len(lines) &&
			strings.HasPrefix(lines[end], engineRefusalPrefix) {
			end++
		}
		return lines[:end]
	}
	return lines
}

// isFullContainerID: exactly 64 lower-case hexadecimal characters, the identifier an engine prints.
func isFullContainerID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// waitFailedLine is the `✗ Waiting` step line of a wait that ran out (probe section 5): a `✗` on any
// other step is not one.
func waitFailedLine(lines []string) (string, bool) {
	for _, line := range lines {
		if step, ok := parseStepLine(line); ok && step.Mark == '✗' && step.Text == "Waiting" {
			return line, true
		}
	}
	return "", false
}

// nameTakenLine: the line is exactly the one the tool prints for a name it knows, and the name
// it quotes is the one asked for.
func nameTakenLine(lines []string, name cluster.Name) (string, bool) {
	want := createError + `node(s) already exist for a cluster with the name "` + name.String() + `"`
	for _, line := range lines {
		if line == want {
			return line, true
		}
	}
	return "", false
}

// engineUnreachableLine: the tool could not reach the engine DevDesk had just read. Docker prints
// `Cannot connect to the Docker daemon at <endpoint>.`, Docker Desktop on Windows `failed to connect to
// the docker API at <endpoint>; ...` (read by its start only: the end is a message of Windows in the
// language of the system), Podman `Cannot connect to Podman.` (all after `Command Output: `, when
// they are there), and a binary that is gone is an `ERROR:` line with an `exec` error naming docker or
// podman, `$PATH` on Linux and `%PATH%` on Windows. The cause is the line of the engine, never the very
// long line of its information.
func engineUnreachableLine(lines []string) (string, bool) {
	for _, line := range lines {
		words := strings.TrimPrefix(line, commandOutput)
		switch {
		case strings.HasPrefix(words, "Cannot connect to the Docker daemon at "),
			strings.HasPrefix(words, "failed to connect to the docker API at "),
			strings.HasPrefix(words, "Cannot connect to Podman."):
			return words, true
		case strings.HasPrefix(line, "ERROR:") && (strings.Contains(line, "executable file not found in $PATH") ||
			strings.Contains(line, "executable file not found in %PATH%")) &&
			(strings.Contains(line, `exec: "docker"`) || strings.Contains(line, `exec: "podman"`)):
			return line, true
		}
	}
	return "", false
}

// imagePullLine: an image that cannot be pulled is the image of a NODE when its repository (the
// registry and the repository, no tag, no digest: the form the tool prints for an image pinned by
// digest is not measured, and Podman adds docker.io/) is one a node asked for, or the default
// image of the tool for a node with none. The image of the load balancer is the tool's own and
// is not a node image: the sentence says "node image".
func imagePullLine(lines []string, p cluster.Profile, defaultImage string) (string, bool) {
	line, ok := linePrefixed(lines, pullFailed)
	if !ok {
		return "", false
	}
	ref, _, _ := strings.Cut(strings.TrimPrefix(line, pullFailed), `"`)
	registry, repo, ok := cluster.ImageRepository(ref)
	if !ok {
		return "", false
	}
	images := make([]string, 0, len(p.Nodes)+1)
	for _, n := range p.Nodes {
		images = append(images, n.Image)
	}
	if len(images) == 0 {
		images = append(images, "") // no node at all is one control plane
	}
	for _, image := range images {
		if image == "" {
			image = defaultImage
		}
		if r, rp, ok := cluster.ImageRepository(image); ok && r == registry && rp == repo {
			return line, true
		}
	}
	return "", false
}

// portTakenLine: the host port of the engine's words is one of the host ports the profile asked for.
func portTakenLine(lines []string, p cluster.Profile) (string, bool) {
	for _, line := range lines {
		for _, pattern := range portTakenMarkers {
			m := pattern.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			port, err := strconv.ParseUint(m[pattern.SubexpIndex("port")], 10, 16)
			if err != nil {
				continue
			}
			for _, mapping := range p.Ports {
				if uint64(mapping.HostPort) == port {
					return line, true
				}
			}
		}
	}
	return "", false
}

// nodesMayRemain: the step that prepares the nodes failed and the tool did not say it deleted
// them. On Docker the engine may still bring up a node after the tool returned (probe section 10,
// end), so the caller reads the list again later; the backend itself neither waits nor deletes.
func nodesMayRemain(lines []string) bool {
	failed := false
	for _, line := range lines {
		if strings.HasPrefix(line, deletedNodes) {
			return false
		}
		if step, ok := parseStepLine(line); ok && step.Mark == '✗' && step.Text == "Preparing nodes" {
			failed = true
		}
	}
	return failed
}

// lineContaining is the first line that holds s.
func lineContaining(lines []string, s string) (string, bool) {
	for _, line := range lines {
		if strings.Contains(line, s) {
			return line, true
		}
	}
	return "", false
}

// linePrefixed is the first line that starts with prefix.
func linePrefixed(lines []string, prefix string) (string, bool) {
	for _, line := range lines {
		if strings.HasPrefix(line, prefix) {
			return line, true
		}
	}
	return "", false
}
