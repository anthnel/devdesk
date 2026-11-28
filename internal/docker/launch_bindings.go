package docker

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HostBinding is one host port a -p spec publishes, after LoopbackPort.
type HostBinding struct {
	Addr     netip.Addr
	Port     uint16
	Protocol string // "tcp" or "udp"
}

// maxCheckedRange is the widest host port range HostBindings expands (H4): a
// wider one is left to the engine, nothing is matched against it.
const maxCheckedRange = 256

// HostBindings parses spec as the engine reads -p, after LoopbackPort (applying it
// twice changes nothing, so the launcher may pass what it put in argv). ok is false
// for a spec it cannot read: the engine decides. A spec with no host port, an sctp
// spec or a range wider than maxCheckedRange returns nil, true: nothing to match.
// Only numbers and the protocol leave it, never a word of the spec.
func HostBindings(spec string) (bindings []HostBinding, ok bool) {
	looped := LoopbackPort(spec)
	addrText, hasAddr := portAddress(looped)
	if !hasAddr {
		return nil, false
	}
	addr, valid := parseBindingAddr(addrText)
	if !valid {
		return nil, false
	}
	rest := strings.TrimPrefix(looped, addrText)
	rest, found := strings.CutPrefix(rest, ":")
	if !found || strings.Count(rest, ":") != 1 {
		return nil, false
	}
	hostPart, containerPart, _ := strings.Cut(rest, ":")
	containerPart, protocol, _ := strings.Cut(containerPart, "/")
	switch strings.ToLower(protocol) {
	case "", "tcp":
		protocol = "tcp"
	case "udp":
		protocol = "udp"
	case "sctp":
		protocol = "sctp"
	default:
		return nil, false
	}
	if _, _, valid := parsePortRange(containerPart); !valid {
		return nil, false
	}
	if hostPart == "" {
		return nil, true // the engine picks the host port
	}
	first, last, valid := parsePortRange(hostPart)
	if !valid {
		return nil, false
	}
	if protocol == "sctp" || first == 0 || int(last)-int(first)+1 > maxCheckedRange {
		return nil, true
	}
	for p := int(first); p <= int(last); p++ {
		bindings = append(bindings, HostBinding{Addr: addr, Port: uint16(p), Protocol: protocol})
	}
	return bindings, true
}

// parseBindingAddr reads the address field of a -p spec: an IPv4 address, or an
// IPv6 one in brackets.
func parseBindingAddr(text string) (netip.Addr, bool) {
	if inner, bracketed := strings.CutPrefix(text, "["); bracketed {
		inner, closed := strings.CutSuffix(inner, "]")
		if !closed {
			return netip.Addr{}, false
		}
		text = inner
	}
	addr, err := netip.ParseAddr(text)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr, true
}

// parsePortRange reads "80" or "8080-8082" as an ascending range of ports.
func parsePortRange(text string) (first, last uint16, ok bool) {
	lo, hi, isRange := strings.Cut(text, "-")
	a, err := strconv.ParseUint(lo, 10, 16)
	if err != nil {
		return 0, 0, false
	}
	if !isRange {
		return uint16(a), uint16(a), true
	}
	b, err := strconv.ParseUint(hi, 10, 16)
	if err != nil || b < a {
		return 0, 0, false
	}
	return uint16(a), uint16(b), true
}

// engineHostVars and engineRemoteVars are the variables that point an engine client
// somewhere else: the four of enginecontract.EngineEnvVars, kept here because
// production code does not import a test package.
var (
	engineHostVars   = []string{"DOCKER_HOST", "CONTAINER_HOST"}
	engineRemoteVars = []string{"DOCKER_CONTEXT", "CONTAINER_CONNECTION"}
)

// maxDockerConfigSize bounds the read of the docker client configuration: the file
// is a few hundred bytes, a larger one is not read (and so not trusted to say remote).
const maxDockerConfigSize = 1 << 20

// readDockerConfig reads the docker client configuration at path. It is a seam: a
// test replaces it, or isolates HOME and DOCKER_CONFIG.
var readDockerConfig = func(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only
	data, err := io.ReadAll(io.LimitReader(f, maxDockerConfigSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDockerConfigSize {
		return nil, errors.New("docker config too large")
	}
	return data, nil
}

// EnginePortsAreLocal reports whether the engine binds published ports on this
// machine as far as the environment and the docker client configuration say (OC-26,
// DEVDESK-824): false when DOCKER_HOST or CONTAINER_HOST names an endpoint that is
// not unix://, when DOCKER_CONTEXT or CONTAINER_CONNECTION is set (any value, so
// `default` and `desktop-linux` count as remote and the check of the ports is
// skipped, fail-open), or when `currentContext` of `$DOCKER_CONFIG/config.json`
// (`~/.docker/config.json`) names a context other than the empty one or `default`.
// A missing, unreadable or oversized file says nothing: the ports are checked. The
// table of sockets of this machine says nothing of the ports another one binds.
// A default podman connection is not seen: a declared limit, as netdiag's.
func EnginePortsAreLocal() bool {
	for _, name := range engineHostVars {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" && !strings.HasPrefix(strings.ToLower(v), "unix://") {
			return false
		}
	}
	for _, name := range engineRemoteVars {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return false
		}
	}
	ctx := currentDockerContext()
	return ctx == "" || ctx == "default"
}

// currentDockerContext returns `currentContext` of the docker client configuration,
// "" when there is none or the file cannot be read. Nothing of the file is logged.
func currentDockerContext() string {
	dir := strings.TrimSpace(os.Getenv("DOCKER_CONFIG"))
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".docker")
	}
	data, err := readDockerConfig(filepath.Join(dir, "config.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		CurrentContext string `json:"currentContext"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return ""
	}
	return strings.TrimSpace(cfg.CurrentContext)
}
