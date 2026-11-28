package docker

import (
	"errors"
	"strconv"
	"strings"
)

// LaunchRefusalReason says why the engine refused a launch, as far as DevDesk
// reads its words.
type LaunchRefusalReason int

const (
	LaunchRefusalUnknown LaunchRefusalReason = iota
	LaunchNameTaken
	LaunchPortTaken
)

// LaunchRefusal is the class of a refused launch and the value the launch asked for.
// The value is the one typed in the form, never one read from the engine's text:
// the text only confirms it.
type LaunchRefusal struct {
	Reason LaunchRefusalReason
	Name   string // the name the launch asked for (LaunchNameTaken)
	Port   uint16 // the host port the launch asked for (LaunchPortTaken)
}

// The wordings of the engine for each class, read from the versioned fixtures of the
// campaign `launch` (docker 29.10.1 and 28.5.2 rootful, podman 6.2.1 and 5.8.11
// rootless). Each is anchored at the start of a line; a text that moves with a
// version, or that nobody recorded (podman rootful, docker rootless, a port held by
// a process, IPv6, udp on docker, a range), stays the generic message.
const (
	// docker, exit 125: ... "/<name>" is already in use by container "<id>". ...
	dockerNameLead = `docker: Error response from daemon: Conflict. The container name "/`
	dockerNameTail = `" is already in use by container "`
	// podman, exit 125: ... "<name>" is already in use by <id>. ...
	podmanNameLead = `Error: creating container storage: the container name "`
	podmanNameTail = `" is already in use by `
	// docker, exit 125, on the line after the ID of the container it created: ... Bind for 127.0.0.1:<port> failed: port is already allocated
	dockerPortLead = "docker: Error response from daemon: failed to set up container networking: " +
		"driver failed programming external connectivity on endpoint "
	dockerPortBind = "Bind for "
	dockerPortTail = " failed: port is already allocated"
	// podman rootless (pasta), exit 126, on two consecutive lines.
	pastaFirstLine = "Error: pasta failed with exit code "
	pastaListen    = "Listen failed for HOST "
	pastaPortWord  = " port "
	pastaTail      = ": Address in use"

	engineRefusalExit = 125 // docker and podman, a name or a docker port
	pastaRefusalExit  = 126 // podman, a port held by the host
	maxRefusalLines   = 4   // the decisive line is among the first four non-empty ones
)

// ClassifyLaunch reads the refusal of a launch. It reads only the output of the
// engine kept in a *LaunchError (never DevDesk's label), only for the exit codes
// 125 and 126, on the first four non-empty lines, each anchored at its start, and
// confirms the value the launch asked for (its name, the host ports of its -p
// specs). Anything else is LaunchRefusalUnknown, including a launch that ended
// without the engine's output (the interactive path) or without an exit code.
func ClassifyLaunch(err error) LaunchRefusal {
	var le *LaunchError
	if !errors.As(err, &le) {
		return LaunchRefusal{}
	}
	var coder interface{ ExitCode() int }
	if !errors.As(le.err, &coder) {
		return LaunchRefusal{}
	}
	code := coder.ExitCode()
	if code != engineRefusalExit && code != pastaRefusalExit {
		return LaunchRefusal{}
	}
	lines := refusalLines(le.output)
	if code == engineRefusalExit {
		if nameTakenIn(lines, le.name) {
			return LaunchRefusal{Reason: LaunchNameTaken, Name: le.name}
		}
		if port, ok := dockerPortIn(lines, le.bindings); ok {
			return LaunchRefusal{Reason: LaunchPortTaken, Port: port}
		}
		return LaunchRefusal{}
	}
	if port, ok := pastaPortIn(lines, le.bindings); ok {
		return LaunchRefusal{Reason: LaunchPortTaken, Port: port}
	}
	return LaunchRefusal{}
}

// UserMessage is the fixed sentence of the refusal, false for an unknown one. A
// refusal built with a value that is not a name or a port says nothing, so no
// control character can reach a screen through it.
func (r LaunchRefusal) UserMessage() (string, bool) {
	switch r.Reason {
	case LaunchNameTaken:
		if IsContainerName(r.Name) {
			return NameTakenMessage(r.Name), true
		}
	case LaunchPortTaken:
		if r.Port != 0 {
			return PortTakenMessage(r.Port), true
		}
	}
	return "", false
}

// NameTakenMessage is the one sentence for a name already used.
func NameTakenMessage(name string) string {
	return "Name '" + name + "' is already used by another container"
}

// PortTakenMessage is the one sentence for a host port already in use.
func PortTakenMessage(port uint16) string {
	return "Port " + strconv.FormatUint(uint64(port), 10) + " is already in use on this machine"
}

// refusalLines returns the first non-empty lines of the engine's output, without
// their line ending and with their start untouched: the markers are anchored there.
func refusalLines(output string) []string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, strings.TrimRight(line, "\r"))
		if len(lines) == maxRefusalLines {
			break
		}
	}
	return lines
}

// nameTakenIn reports whether a line is the engine's refusal of exactly this name.
// The name is the requested one and must have the form of an engine name, so what
// is compared holds no control character and no quote.
func nameTakenIn(lines []string, name string) bool {
	if !IsContainerName(name) {
		return false
	}
	for _, line := range lines {
		if strings.HasPrefix(line, dockerNameLead+name+dockerNameTail) ||
			strings.HasPrefix(line, podmanNameLead+name+podmanNameTail) {
			return true
		}
	}
	return false
}

// dockerPortIn reads the port of docker's "Bind for <addr>:<port> failed: port is
// already allocated" and returns it when a -p spec of the launch asked for it.
func dockerPortIn(lines []string, bindings []HostBinding) (uint16, bool) {
	for i, line := range lines {
		// The line before it is the ID docker printed for the container it created
		// before it failed (the recorded exchange); any other text there is not it.
		if i == 0 || !IsContainerID(lines[i-1]) {
			continue
		}
		rest, ok := strings.CutPrefix(line, dockerPortLead)
		if !ok {
			continue
		}
		rest, ok = strings.CutSuffix(rest, dockerPortTail)
		if !ok {
			continue
		}
		bindAt := strings.LastIndex(rest, dockerPortBind)
		if bindAt < 0 {
			continue
		}
		_, portText, ok := cutLast(rest[bindAt+len(dockerPortBind):], ":")
		if !ok {
			continue
		}
		if port, ok := requestedPort(portText, "", bindings); ok {
			return port, true
		}
	}
	return 0, false
}

// pastaPortIn reads the port of pasta's "Listen failed for HOST TCP port
// <addr>/<port>: Address in use", on the line after "Error: pasta failed ...", and
// returns it when a -p spec of the launch asked for it with that protocol.
func pastaPortIn(lines []string, bindings []HostBinding) (uint16, bool) {
	for i := 0; i+1 < len(lines); i++ {
		if !strings.HasPrefix(lines[i], pastaFirstLine) {
			continue
		}
		rest, ok := strings.CutPrefix(lines[i+1], pastaListen)
		if !ok {
			continue
		}
		rest, ok = strings.CutSuffix(rest, pastaTail)
		if !ok {
			continue
		}
		protocol, rest, ok := strings.Cut(rest, pastaPortWord)
		if !ok {
			continue
		}
		_, portText, ok := cutLast(rest, "/")
		if !ok {
			continue
		}
		if port, ok := requestedPort(portText, strings.ToLower(protocol), bindings); ok {
			return port, true
		}
	}
	return 0, false
}

// requestedPort returns the port read in the engine's text when it is a number and
// one of the launch's host bindings asked for it (with this protocol when the text
// names one).
func requestedPort(text, protocol string, bindings []HostBinding) (uint16, bool) {
	n, err := strconv.ParseUint(text, 10, 16)
	if err != nil || n == 0 {
		return 0, false
	}
	for _, b := range bindings {
		if uint64(b.Port) == n && (protocol == "" || b.Protocol == protocol) {
			return b.Port, true
		}
	}
	return 0, false
}

// cutLast splits s around the last sep.
func cutLast(s, sep string) (before, after string, ok bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}
