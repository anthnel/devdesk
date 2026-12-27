package cluster

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Validation and warnings of a Profile (OC-60a, DEVDESK-875).
//
// A profile is checked before any backend sees it: Validate refuses what cannot be handed over
// (a refusal is a fixed sentence, never the written value, Rule 140), Warnings lists what a
// creation should say without refusing it (the digest of a node image, a port open to the
// network, a sensitive mount). Request.Validate applies ValidateContent, the one choke point every
// backend calls.

// ErrInvalidProfile is matched by every *ProfileError.
var ErrInvalidProfile = errors.New("invalid cluster profile")

// Reasons (UI text, US English, fixed: never built from what was written, Rule 140).
const (
	ReasonProfileNodeRole       = "Role must be control-plane or worker"
	ReasonProfileImage          = "Image may only hold letters, digits and . _ - / : @, and cannot start with a dash"
	ReasonProfilePort           = "Port must be between 1 and 65535"
	ReasonProfileProtocol       = "Protocol must be TCP, UDP or SCTP"
	ReasonProfileListenAddress  = "Listen address must be an IP address"
	ReasonProfileAPIAddress     = "API address must be a loopback address (127.0.0.0/8 or ::1)"
	ReasonProfileHostPath       = "Host path must be an absolute path without control characters"
	ReasonProfileNodePath       = "Node path must be an absolute path without control characters"
	ReasonProfileNameUsed       = "Name is already used by another profile"
	ReasonProfileNoControlPlane = "At least one node must be a control-plane"
)

// maxImageBytes bounds a node image reference.
const maxImageBytes = 512

// Reasons of a registry (same rule as above), and of a registry directory or node path a backend
// refuses at creation.
const (
	ReasonProfileRegistryHost      = "Registry host must be a lowercase host name or IPv4 address, with an optional port"
	ReasonProfileConfigDir         = "Configuration directory must be an absolute path without control characters"
	ReasonProfileConfigDirColon    = "Configuration directory cannot contain ':'"
	ReasonProfileRegistryDuplicate = "Registry host is listed twice"
	ReasonProfileTooManyRegistries = "A profile lists at most 16 registries"
	ReasonRegistryDirMissing       = "Configuration directory of a registry does not exist"
	ReasonRegistryDirNotDir        = "Configuration directory of a registry is not a directory"
	ReasonRegistryNodePathTaken    = "A mount of the profile already uses the node path of this registry"
)

// ProfileError says which field of a profile was refused and why. Field is the path of the
// field ("name", "nodes[0].image", "ports[1].listen_address", "mounts[0].host_path",
// "api_address"), prefixed by ValidateAt. Reason is one of the fixed sentences above (or a
// NameError's); neither carries the refused value.
type ProfileError struct {
	Field  string
	Reason string
	Err    error // the cause when there is a typed one (a *NameError for the name)
}

func (e *ProfileError) Error() string { return e.Field + ": " + e.Reason }

// Unwrap returns the typed cause, if any.
func (e *ProfileError) Unwrap() error { return e.Err }

// Is matches ErrInvalidProfile.
func (e *ProfileError) Is(target error) bool { return target == ErrInvalidProfile }

// Validate refuses a profile that cannot be handed to a backend: the name (ParseNewName), then
// the content (ValidateContent). It returns the first fault in document order, as a
// *ProfileError.
func (p Profile) Validate() error { return p.ValidateAt("") }

// ValidateAt is Validate with prefix put before the field of the error
// ("kubernetes.profiles[2]" gives "kubernetes.profiles[2].nodes[0].image").
func (p Profile) ValidateAt(prefix string) error {
	if _, err := ParseNewName(p.Name); err != nil {
		var nerr *NameError
		reason := ""
		if errors.As(err, &nerr) {
			reason = nerr.Reason
		}
		return &ProfileError{Field: FieldAt(prefix, "name"), Reason: reason, Err: err}
	}
	return p.validateContent(prefix)
}

// ValidateContent is Validate without the name: Request.Validate calls it, a request names a
// cluster, not a profile.
func (p Profile) ValidateContent() error { return p.validateContent("") }

// FieldAt joins a prefix and a field path ("a" and "b" give "a.b", an empty prefix gives "b").
func FieldAt(prefix, field string) string {
	if prefix == "" {
		return field
	}
	return prefix + "." + field
}

func (p Profile) validateContent(prefix string) error {
	refuse := func(field, reason string) error {
		return &ProfileError{Field: FieldAt(prefix, field), Reason: reason}
	}
	for i, n := range p.Nodes {
		field := "nodes[" + strconv.Itoa(i) + "]."
		if n.Role != RoleControlPlane && n.Role != RoleWorker {
			return refuse(field+"role", ReasonProfileNodeRole)
		}
		if !validImage(n.Image) {
			return refuse(field+"image", ReasonProfileImage)
		}
	}
	// A profile that lists nodes needs a control plane (an API server to create); one that lists
	// none is valid, the backend then creates its default control plane. A role that is not one was
	// reported above, in document order.
	if len(p.Nodes) > 0 && !slices.ContainsFunc(p.Nodes, func(n NodeSpec) bool { return n.Role == RoleControlPlane }) {
		return refuse("nodes", ReasonProfileNoControlPlane)
	}
	for i, port := range p.Ports {
		field := "ports[" + strconv.Itoa(i) + "]."
		switch {
		case port.HostPort == 0:
			return refuse(field+"host_port", ReasonProfilePort)
		case port.NodePort == 0:
			return refuse(field+"node_port", ReasonProfilePort)
		case !validProtocol(port.Protocol):
			return refuse(field+"protocol", ReasonProfileProtocol)
		case port.ListenAddress.IsValid() && port.ListenAddress.Zone() != "":
			return refuse(field+"listen_address", ReasonProfileListenAddress)
		}
	}
	for i, m := range p.Mounts {
		field := "mounts[" + strconv.Itoa(i) + "]."
		if reason, ok := validHostPath(m.HostPath, ReasonProfileHostPath); !ok {
			return refuse(field+"host_path", reason)
		}
		if !validPath(m.NodePath, func(s string) bool { return strings.HasPrefix(s, "/") }) {
			return refuse(field+"node_path", ReasonProfileNodePath)
		}
	}
	if len(p.Registries) > MaxRegistries {
		return refuse("registries", ReasonProfileTooManyRegistries)
	}
	hosts := map[string]bool{}
	for i, r := range p.Registries {
		field := "registries[" + strconv.Itoa(i) + "]."
		if !ValidRegistryHost(r.Host) {
			return refuse(field+"host", ReasonProfileRegistryHost)
		}
		if hosts[r.Host] {
			return refuse(field+"host", ReasonProfileRegistryDuplicate)
		}
		hosts[r.Host] = true
		if reason, ok := validConfigDir(r.ConfigDir); !ok {
			return refuse(field+"config_dir", reason)
		}
	}
	// Loopback is all of 127.0.0.0/8 and ::1, the IPv4-mapped form included; a zone is free text.
	if addr := p.APIAddress; addr.IsValid() && (addr.Zone() != "" || !addr.Unmap().IsLoopback()) {
		return refuse("api_address", ReasonProfileAPIAddress)
	}
	return nil
}

// imageChars is what a node image reference may hold: no space, no quote, no shell or YAML
// metacharacter, so the reference is never an option and never leaves a scalar of a file a
// backend writes.
var imageChars = regexp.MustCompile(`^[A-Za-z0-9._/:@-]*$`)

func validImage(s string) bool {
	return len(s) <= maxImageBytes && !strings.HasPrefix(s, "-") && imageChars.MatchString(s)
}

func validProtocol(s string) bool {
	switch strings.ToUpper(s) {
	case "", "TCP", "UDP", "SCTP":
		return true
	}
	return false
}

// validHostPath judges a path of this machine by the rules of the platform. invalid is the reason
// of a path that is not absolute or holds a character refused by validPath.
func validHostPath(path, invalid string) (reason string, ok bool) {
	abs := filepath.IsAbs
	if profileGOOS == "windows" {
		// OC-87g: a drive letter is read as written; \\?\, \\.\ and UNC paths are refused here, before
		// the tool, because the engine refuses them after it started.
		if notLocalWindowsPath(path) {
			return ReasonHostPathNotLocal, false
		}
		abs = windowsAbs
	}
	if !validPath(path, abs) {
		return invalid, false
	}
	return "", true
}

// validPath reports whether s is an absolute path (by abs) that holds no control, line
// separator, format (bidi override, zero width) or invalid character.
func validPath(s string, abs func(string) bool) bool {
	if s == "" || !abs(s) || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return false
		}
	}
	return true
}

// Checks is what Warnings needs from the backend and the host. The zero value checks nothing
// beyond the digest.
type Checks struct {
	// DefaultImage and DefaultImagePinned come from Capabilities (ProfileChecks): the repository
	// of the default node image, as data ("docker.io/acme/node", empty: no registry comparison),
	// and whether the tool pins it by digest itself (then a node with no image is no warning,
	// criterion 7).
	DefaultImage       string
	DefaultImagePinned bool
	// SensitiveMount says why a host path is sensitive (S4); nil checks no mount.
	SensitiveMount func(hostPath string) (reason string, sensitive bool)
	// ProxyCredentials is a fact of the host: the proxy handed to the tool carries credentials
	// (netproxy.Forward.HasCredentials). Set by the caller, never by ProfileChecks.
	ProxyCredentials bool
	// ProxyLoopback is a fact of the host too: the proxy handed to the tool is on this machine's
	// loopback (netproxy.Forward.Loopback). Set by the caller, never by ProfileChecks.
	ProxyLoopback LoopbackProxy
	// PortHolder says who already holds a host port the profile publishes; nil checks no port. It is a
	// fact of this machine (the socket table, the clusters listed), set by the caller and never by
	// ProfileChecks. It is asked once per port, in order, with the mapping as written: an unset listen
	// address stays unset, since the default is the backend's (Capabilities.DefaultListenAddress).
	PortHolder func(PortMapping) (PortHolder, bool)
	// Running is the number of clusters listed as running, Pending the creations of other names queued
	// or under way, and MemTotal the memory the engine reports (0: unknown). Facts of this machine, set
	// by the caller and never by ProfileChecks (OC-61b3).
	Running, Pending int
	MemTotal         int64
	// RunningNodes is the number of nodes of the clusters listed as running; below Running it is read as
	// Running.
	RunningNodes int
	// RegistryDir says what is at the configuration directory of a registry (ReadRegistryDir); nil
	// checks no directory. A fact of this machine, set by the caller and never by ProfileChecks.
	RegistryDir func(path string) RegistryDirState
	// CheckedImages are the node images the registry directories were checked with: every image of
	// Capabilities.KubernetesImages (ProfileChecks).
	CheckedImages []string
}

// LoopbackProxy says which proxy variable points at this machine's loopback, which a node (a
// container with a network namespace of its own) cannot reach. Variable is the name the value was
// read from and Display its scheme://host:port form (netproxy.Display: never a credential). The zero
// value, or one missing either field, is "no such proxy".
type LoopbackProxy struct {
	Variable string
	Display  string
}

// ProxyLoopbackWarning is the sentence of a proxy on this machine's loopback. The creation still
// succeeds (the node image carries the images of the control plane), the pulls made inside the
// cluster afterwards may not, hence "may fail". Both values go through printable.
func ProxyLoopbackWarning(variable, display string) string {
	return fmt.Sprintf("%s points at this machine (%s), which the cluster nodes cannot reach — images pulled inside the cluster may fail",
		printable(variable), printable(display))
}

// WarnProxyCredentials is the warning of a proxy with credentials: the tool copies the proxy
// variables of the user into the node, and the engine's own `run` shows them in its argv for the
// length of the call (probe of OC-58, section 12, both engines). It is said before the action,
// hence "will be".
const WarnProxyCredentials = "Your proxy credentials will be copied into the cluster node — anyone who can inspect the node, or list this machine's processes while it is created, can read them"

// Warning is something worth saying before a creation that is not a refusal.
type Warning struct {
	Field string // as in ProfileError
	Text  string // one sentence, US English, never the word of the tool
}

// Warnings lists what a creation should say next to the path and the version of the tool,
// in document order: node images (not pinned by digest, a registry or repository other than
// the default's, no image while the tool does not pin its own), an even number of
// control-planes (OC-91), a listen address that is not
// loopback (the network can reach the port) and then who already holds the port (OC-61b2: a
// Warn and never a refusal, a held port is a snapshot), sensitive mounts, then for each registry its
// sensitive directory and what is at it, and a node image the directories were not checked with; last, with no field (it is a
// warning of the host, not of a field of the profile), the credentials of the proxy, a proxy
// on this machine's loopback, the clusters already running and the memory (OC-61b3). NO_PROXY is
// never read: the tool completes it for the node itself.
func (p Profile) Warnings(c Checks) []Warning {
	var out []Warning
	warn := func(field, format string, args ...any) {
		out = append(out, Warning{Field: field, Text: fmt.Sprintf(format, args...)})
	}
	defRegistry, defRepo, haveDefault := ImageRepository(c.DefaultImage)
	for i, n := range p.Nodes {
		field := "nodes[" + strconv.Itoa(i) + "].image"
		if n.Image == "" {
			if !c.DefaultImagePinned {
				warn(field, "A node has no image: the cluster tool picks its own default, which it does not pin by digest")
			}
			continue
		}
		ref := printable(n.Image)
		if !pinnedByDigest(n.Image) {
			warn(field, "Node image '%s' is not pinned by a digest", ref)
		}
		if registry, repo, ok := ImageRepository(n.Image); ok && haveDefault && (registry != defRegistry || repo != defRepo) {
			warn(field, "Node image comes from the registry '%s', outside the default node image repository", printable(registry))
		}
	}
	controlPlanes, workers := p.Topology()
	if controlPlanes >= 2 && controlPlanes%2 == 0 {
		warn("nodes", "%s", EvenControlPlanesWarning(controlPlanes))
	}
	held := map[string]bool{} // a sentence of a holder is said once per profile, at the first port
	for i, port := range p.Ports {
		field := "ports[" + strconv.Itoa(i) + "]"
		if addr := port.ListenAddress; addr.IsValid() && !addr.Unmap().IsLoopback() {
			warn(field+".listen_address",
				"Port %d is published on %s: other machines on the network can reach it", port.HostPort, addr)
		}
		if c.PortHolder == nil {
			continue
		}
		if holder, ok := c.PortHolder(port); ok {
			if text := holderWarning(port.HostPort, holder); text != "" && !held[text] {
				held[text] = true
				warn(field+".host_port", "%s", text)
			}
		}
	}
	if c.SensitiveMount != nil {
		for i, m := range p.Mounts {
			if reason, sensitive := c.SensitiveMount(m.HostPath); sensitive {
				warn("mounts["+strconv.Itoa(i)+"].host_path", "%s", reason)
			}
		}
	}
	for i, r := range p.Registries {
		field := "registries[" + strconv.Itoa(i) + "].config_dir"
		if c.SensitiveMount != nil {
			if reason, sensitive := c.SensitiveMount(r.ConfigDir); sensitive {
				warn(field, "%s", reason)
			}
		}
		if c.RegistryDir != nil {
			if text := RegistryDirWarning(r.Host, c.RegistryDir(r.ConfigDir)); text != "" {
				warn(field, "%s", text)
			}
		}
	}
	unchecked := func(n NodeSpec) bool { return !slices.Contains(c.CheckedImages, n.Image) }
	if len(p.Registries) > 0 && (len(p.Nodes) == 0 || slices.ContainsFunc(p.Nodes, unchecked)) {
		warn("registries", "%s", warnRegistryImageUnchecked)
	}
	if c.ProxyCredentials {
		warn("", "%s", WarnProxyCredentials)
	}
	if c.ProxyLoopback.Variable != "" && c.ProxyLoopback.Display != "" {
		warn("", "%s", ProxyLoopbackWarning(c.ProxyLoopback.Variable, c.ProxyLoopback.Display))
	}
	// Pending creations count toward the memory only: they will hold it before the new one, but they do
	// not run yet.
	if c.Running >= RunningClustersWarnAt {
		warn("", "%s", RunningClustersWarning(c.Running))
	}
	others, newNodes := c.Running+c.Pending, controlPlanes+workers
	otherNodes := max(c.RunningNodes, c.Running) + c.Pending
	if memoryShort(c.MemTotal, others, otherNodes, newNodes) {
		warn("", "%s", LowMemoryWarning(c.MemTotal, others, newNodes, otherNodes-others))
	}
	return out
}

var digestRef = regexp.MustCompile(`@(sha256:[0-9a-f]{64}|sha512:[0-9a-f]{128})$`)

func pinnedByDigest(image string) bool { return digestRef.MatchString(image) }

// ImageRepository reads an image reference the way the engines do: the first component is a
// registry when it holds a "." or a ":" or is "localhost", else the registry is docker.io; a
// single-component name of docker.io lives under library/. The tag and the digest are dropped.
// ok is false for an empty reference. A backend compares the repository of an image the tool
// names with those a request asked for, since the form the tool prints for the same image
// differs between engines (Podman adds docker.io/).
func ImageRepository(ref string) (registry, repo string, ok bool) {
	if ref == "" {
		return "", "", false
	}
	name, _, _ := strings.Cut(ref, "@")
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	first, rest, hasRest := strings.Cut(name, "/")
	switch {
	case hasRest && (strings.ContainsAny(first, ".:") || first == "localhost"):
		return first, rest, true
	case hasRest && (first == "docker.io" || first == "index.docker.io"):
		name = rest
	}
	if !strings.Contains(name, "/") {
		name = "library/" + name
	}
	return "docker.io", name, true
}

// printable drops what could break a line of text: the reference was validated, but Warnings
// may be given a profile that was not.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}

// ProfileChecks builds the Checks of a creation from what the backend declares and a reader of
// sensitive host paths (nil: no mount is checked).
func (c Capabilities) ProfileChecks(sensitive func(hostPath string) (string, bool)) Checks {
	var checked []string
	for _, images := range c.KubernetesImages {
		for _, i := range images {
			checked = append(checked, i.Image)
		}
	}
	return Checks{DefaultImage: c.DefaultImage, DefaultImagePinned: c.DefaultImagePinned, SensitiveMount: sensitive, CheckedImages: checked}
}
