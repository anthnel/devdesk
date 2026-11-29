package docker

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ContainerLaunchOptions holds parameters for running a container
type ContainerLaunchOptions struct {
	Name        string   // container name (optional)
	Image       string   // image to run
	Entrypoint  string   // override default entrypoint (optional)
	Ports       []string // "hostPort:containerPort", "ip:hostPort:containerPort" or "containerPort", each with an optional "/proto"; LoopbackPort is applied to each
	Env         []string // "NAME=VALUE"; the value reaches the child's environment, never argv (OC-14)
	Volumes     []string // "name:/path" or "/host/path:/path[:ro]", each passed as -v
	Mounts      []string // the value of each --mount: "type=bind,source=/host/path,target=/path[,readonly]"
	Network     string   // network name
	User        string   // user to run as (--user UID:GID or username, optional)
	Detach      bool     // run in background (-d)
	Remove      bool     // automatically remove the container when it exits (--rm)
	Interactive bool     // keep STDIN open even if not attached (-i)
	TTY         bool     // allocate a pseudo-TTY (-t)

	// OC-47 (DEVDESK-858): a restart policy, two limits, a working directory and three
	// hardening switches. Each is validated by validateLaunchOptions (a closed list or
	// a strict grammar) and passed as its own argv elements.
	Restart             string // "", "no", "on-failure", "unless-stopped" or "always" (--restart); "" and "no" ask for nothing
	Memory              string // <number>[b|k|m|g] (--memory)
	CPUs                string // a decimal number > 0 (--cpus)
	WorkDir             string // an absolute path (--workdir)
	ReadOnly            bool   // --read-only
	DropAllCapabilities bool   // --cap-drop ALL
	NoNewPrivileges     bool   // --security-opt no-new-privileges
}

// noImplicitPull keeps `run` from fetching an image it does not have. Without
// it, launching a missing image is a pull no signature check saw (§3.82): an
// image reaches this machine through imagepull.Pull, or not at all. Measured on
// Docker and Podman: a missing image exits 125 with the engine's own message.
const noImplicitPull = "--pull=never"

// loopbackAddr is the host address a published port gets when its spec names none.
const loopbackAddr = "127.0.0.1"

// portAddress returns the host address a -p spec names, and whether the spec has
// an address field at all. The forms are [ip:]hostPort:containerPort[/proto] and
// containerPort[/proto]; an IPv6 address is in brackets, so a spec has an
// address field when it starts with "[" or holds two colons (the host port may be
// empty: "127.0.0.1::80"). The address itself is empty for ":8080:80".
func portAddress(spec string) (addr string, ok bool) {
	if strings.HasPrefix(spec, "[") {
		end := strings.Index(spec, "]")
		if end < 0 {
			return "", false // malformed: left to the engine to refuse
		}
		return spec[:end+1], true
	}
	if strings.Count(spec, ":") >= 2 {
		return spec[:strings.Index(spec, ":")], true
	}
	return "", false
}

// LoopbackPort returns spec with 127.0.0.1 as its host address when it names
// none, so a port DevDesk publishes is reachable from this machine only (OC-19).
// An address the user wrote is never rewritten, and applying it twice changes
// nothing. A spec the engine would refuse is left for the engine to refuse.
func LoopbackPort(spec string) string {
	if spec == "" {
		return spec
	}
	addr, ok := portAddress(spec)
	switch {
	case ok && addr != "":
		return spec
	case ok: // ":8080:80" or "::80": an empty address binds every interface
		return loopbackAddr + spec
	case strings.Contains(spec, ":"): // "8080:80"
		return loopbackAddr + ":" + spec
	default: // "80": the engine picks the host port
		return loopbackAddr + "::" + spec
	}
}

// PortExposedOnAllInterfaces reports whether spec itself names 0.0.0.0 or [::],
// that is, the user asked for the port to be reachable from the network. A spec
// with no address is not: LoopbackPort gives it 127.0.0.1.
func PortExposedOnAllInterfaces(spec string) bool {
	addr, ok := portAddress(spec)
	return ok && (addr == "0.0.0.0" || addr == "[::]")
}

// ErrInvalidLaunchEnv is returned, wrapped or not, when an Env entry has no "="
// or a name ValidEnvName refuses. A bare `-e NAME` would make the engine copy
// the variable of DevDesk's own environment into the container, so nothing is
// started or built. The text never holds the entry, nor even an equals sign: the
// entry may be a secret typed without its name, and the error reaches the log.
var ErrInvalidLaunchEnv = errors.New("invalid environment variable for the launch: each entry needs a valid name and a value")

// ErrInvalidLaunchOption is returned, wrapped or not, when Image, Name, Entrypoint,
// User, Network or an entry of Ports, Volumes or Mounts starts with "-" (OC-21,
// S4). Every typed value is one argv element, and an element that starts with a
// dash can be read by the engine as an option of its own (`--privileged`,
// `--pid=host`, `--cap-add=SYS_ADMIN`), so nothing is started or built. The text
// holds neither the field nor the value: it may be a secret typed in the wrong
// field, and the error reaches the log.
var ErrInvalidLaunchOption = errors.New("invalid launch option: a value cannot start with a dash")

// ErrInvalidLaunchValue is returned, wrapped or not, when Restart, Memory, CPUs or
// WorkDir is not in its grammar (OC-47, DEVDESK-858) and does not start with a dash,
// which is ErrInvalidLaunchOption. Nothing is started or built. Like the other
// errors of the launch it never holds the value.
var ErrInvalidLaunchValue = errors.New("invalid launch option: a value is not in the expected format")

// validateLaunchOptions refuses the whole launch when a typed value reads as a
// flag (ErrInvalidLaunchOption, checked first, whatever the field) or when Restart,
// Memory, CPUs or WorkDir is outside its grammar (ErrInvalidLaunchValue). Blank entries of the lists are skipped, as buildLaunchArgs skips them. An
// Env value is not looked at: it travels in the environment of the child, never in
// argv (OC-14), and a name that starts with a dash is refused by ValidEnvName.
func validateLaunchOptions(opts ContainerLaunchOptions) error {
	for _, v := range []string{
		opts.Image, opts.Name, opts.Entrypoint, opts.User, opts.Network,
		opts.Restart, opts.Memory, opts.CPUs, opts.WorkDir,
	} {
		if strings.HasPrefix(v, "-") {
			return ErrInvalidLaunchOption
		}
	}
	for _, list := range [][]string{opts.Ports, opts.Volumes, opts.Mounts} {
		for _, v := range list {
			if strings.HasPrefix(v, "-") {
				return ErrInvalidLaunchOption
			}
		}
	}
	return validateLaunchValues(opts)
}

// launchRestartPolicies is the closed list of restart policies. `on-failure:N` is
// not in it: the form has no field for the count.
var launchRestartPolicies = []string{"no", "on-failure", "unless-stopped", "always"}

// RestartPolicies returns the restart policies a launch accepts, `no` first. The
// launch form cycles through them.
func RestartPolicies() []string { return slices.Clone(launchRestartPolicies) }

// validateLaunchValues checks the OC-47 fields against their grammar once none
// starts with a dash. Each grammar is stricter than the engines' own, which is safe:
// a value outside it is refused, never reinterpreted.
func validateLaunchValues(opts ContainerLaunchOptions) error {
	switch {
	case opts.Restart != "" && !slices.Contains(launchRestartPolicies, opts.Restart),
		opts.Memory != "" && !ValidMemory(opts.Memory),
		opts.CPUs != "" && !ValidCPUs(opts.CPUs),
		opts.WorkDir != "" && !ValidWorkDir(opts.WorkDir):
		return ErrInvalidLaunchValue
	}
	return nil
}

// ValidRestartPolicy reports whether policy is one the launch accepts: one of the
// closed list, or empty. The launch form shares it with the launcher.
func ValidRestartPolicy(policy string) bool {
	return policy == "" || slices.Contains(launchRestartPolicies, policy)
}

// ValidMemory reports whether s is `<digits>[b|k|m|g]` (lower case, a positive
// number): `0` is the engine's "no limit" and is refused, as are decimals, upper
// case and `kb`/`mb`. The launch form shares it with the launcher.
func ValidMemory(s string) bool {
	digits := strings.TrimRight(s, "bkmg")
	if len(s)-len(digits) > 1 || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return false
	}
	return strings.Trim(digits, "0") != ""
}

// ValidCPUs reports whether s is a plain decimal number above zero: digits with an
// optional fractional part, no sign, no exponent, no comma. The launch form shares
// it with the launcher.
func ValidCPUs(s string) bool {
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" || strings.Trim(whole, "0123456789") != "" {
		return false
	}
	if hasFrac && (frac == "" || strings.Trim(frac, "0123456789") != "") {
		return false
	}
	return strings.Trim(whole+frac, "0") != ""
}

// ValidWorkDir reports whether s is an absolute path without a control character
// (NUL, newline, tab, ESC, DEL, the C1 range) or an invisible one: a format
// character (zero-width space, bidirectional overrides and isolates) or a line or
// paragraph separator, which would reorder or hide part of the preview and of the
// copied command. It is the predicate of components.Printable, which docker cannot
// import. The launch form shares this function with the launcher.
func ValidWorkDir(s string) bool {
	return strings.HasPrefix(s, "/") && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
				unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
		})
}

// SharesHostNetwork reports whether network is the host network: "host", once
// trimmed and without regard to case. The launcher does not ask about it, as it
// does not for a sensitive mount: the launch form does, at the submit (OC-21).
// `container:<id>` and `none` are not classified.
func SharesHostNetwork(network string) bool {
	return strings.EqualFold(strings.TrimSpace(network), "host")
}

// ValidEnvName reports whether name is acceptable as the name of an environment
// variable of a launch: ASCII only, matching ^[A-Za-z0-9_][A-Za-z0-9_.-]*$. A dot
// or a dash inside the name and a leading digit pass; a leading dash does not, so
// a name can never read as an engine flag. A wildcard (`*`, `?`) is refused too:
// Podman expands `-e PREFIX*` to every variable of DevDesk's environment starting
// with PREFIX, which would copy host secrets into the container. Anything outside
// ASCII is refused (invisible and bidirectional characters, accents). The reserved
// names (`PATH`, `DOCKER_HOST`, ...) are a second rule, ReservedEnvName. The launch
// form calls both functions too, so the form and the launcher share one rule.
func ValidEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_':
		case (c == '.' || c == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// launchEnvName returns the name of an Env entry, and whether the entry is
// well formed: a valid name, then "=". An empty value is accepted (`EMPTY=`); it
// is the form that refuses it. Whether the name is reserved is a separate
// question (ReservedEnvName), asked by validateLaunchEnv.
func launchEnvName(entry string) (string, bool) {
	name, _, ok := strings.Cut(entry, "=")
	return name, ok && ValidEnvName(name)
}

// validateLaunchEnv refuses the whole launch when one entry is not launchable:
// ErrInvalidLaunchEnv for a malformed one, ErrReservedLaunchEnv for a reserved
// name. Blank entries are skipped, as buildLaunchArgs skips them.
func validateLaunchEnv(env []string) error {
	for _, e := range env {
		if e == "" {
			continue
		}
		name, ok := launchEnvName(e)
		if !ok {
			return ErrInvalidLaunchEnv
		}
		if ReservedEnvName(name) {
			return ErrReservedLaunchEnv
		}
	}
	return nil
}

// launchEnviron returns the environment of the child: DevDesk's own, then
// exactly the variables typed, so the last entry of a name wins (os/exec keeps
// the last). A reserved name is never appended, even though the callers refuse
// the launch first (validateLaunchEnv): the child is the engine CLI, which such
// a name would drive. It is nil when nothing was typed, which leaves the child with
// DevDesk's environment as before. The explicit slice is what lets `-e NAME`
// find its value without the value ever being in argv; the model is
// containerRun.cmd (internal/scan).
func launchEnviron(env []string) []string {
	var typed []string
	for _, e := range env {
		if name, _, _ := strings.Cut(e, "="); e != "" && !ReservedEnvName(name) {
			typed = append(typed, e)
		}
	}
	if typed == nil {
		return nil
	}
	return append(os.Environ(), typed...)
}

// buildLaunchArgs constructs the docker run argument list for the given options.
// An Env entry is passed as `-e NAME`: its value travels in the environment of the
// child (launchEnviron), never in argv, where the process list would show it. An
// entry that is not launchable, or whose name is reserved, is left out; the
// callers refuse the launch first (validateLaunchEnv).
func buildLaunchArgs(opts ContainerLaunchOptions) []string {
	args := []string{"run", noImplicitPull}
	if opts.Remove {
		args = append(args, "--rm")
	}
	if opts.Detach {
		args = append(args, "-d")
	}
	if opts.Interactive {
		args = append(args, "-i")
	}
	if opts.TTY {
		args = append(args, "-t")
	}
	if opts.Name != "" {
		args = append(args, "--name", opts.Name)
	}
	if opts.Entrypoint != "" {
		args = append(args, "--entrypoint", opts.Entrypoint)
	}
	for _, p := range opts.Ports {
		if p != "" {
			args = append(args, "-p", LoopbackPort(p))
		}
	}
	for _, e := range opts.Env {
		if name, ok := launchEnvName(e); ok && !ReservedEnvName(name) {
			args = append(args, "-e", name)
		}
	}
	for _, v := range opts.Volumes {
		if v != "" {
			args = append(args, "-v", v)
		}
	}
	for _, m := range opts.Mounts {
		if m != "" {
			args = append(args, "--mount", m)
		}
	}
	if opts.Network != "" {
		args = append(args, "--network", opts.Network)
	}
	if opts.User != "" {
		args = append(args, "--user", opts.User)
	}
	args = append(args, hardeningArgs(opts)...)
	args = append(args, opts.Image)
	return args
}

// hardeningArgs returns the OC-47 flags: limits, working directory, restart policy
// and the three hardening switches, each flag and its value as separate elements. A
// restart policy of "no" asks for nothing, as the engines' own default does, so a
// form the user did not touch builds the argv of before. The values are validated
// by the callers (validateLaunchOptions); the switches carry no value of their own.
func hardeningArgs(opts ContainerLaunchOptions) []string {
	var args []string
	if opts.Memory != "" {
		args = append(args, "--memory", opts.Memory)
	}
	if opts.CPUs != "" {
		args = append(args, "--cpus", opts.CPUs)
	}
	if opts.WorkDir != "" {
		args = append(args, "--workdir", opts.WorkDir)
	}
	if opts.Restart != "" && opts.Restart != "no" {
		args = append(args, "--restart", opts.Restart)
	}
	if opts.ReadOnly {
		args = append(args, "--read-only")
	}
	if opts.DropAllCapabilities {
		args = append(args, "--cap-drop", "ALL")
	}
	if opts.NoNewPrivileges {
		args = append(args, "--security-opt", "no-new-privileges")
	}
	return args
}

// BuildLaunchCmd returns a ready-to-run exec.Cmd for the given options without executing it.
// Use this when you need to hand off the process to a terminal (e.g. tea.ExecProcess for -it mode).
// Its Env is set as soon as a variable is typed (launchEnviron). A launch with an
// entry ValidEnvName or the "=" refuses returns ErrInvalidLaunchEnv, and one with a
// reserved name ErrReservedLaunchEnv, and no command either way. A typed value that
// starts with a dash returns ErrInvalidLaunchOption (OC-21), and one outside the
// grammar of Restart, Memory, CPUs or WorkDir ErrInvalidLaunchValue (OC-47), with no
// command either.
func BuildLaunchCmd(opts ContainerLaunchOptions) (*exec.Cmd, error) {
	if err := validateLaunchOptions(opts); err != nil {
		return nil, err
	}
	if err := validateLaunchEnv(opts.Env); err != nil {
		return nil, err
	}
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	cmd := runner.Build(buildLaunchArgs(opts)...)
	cmd.Env = launchEnviron(opts.Env)
	return cmd, nil
}

// LaunchError is a `run` the engine refused. Its text keeps the engine's own
// diagnostic for the caller that shows it, but that diagnostic can echo what was
// typed (an environment value), so a log line takes Summary instead.
type LaunchError struct {
	label  string
	output string
	err    error
	// name and bindings are what the launch asked for (the name and the host side of
	// its -p specs): ClassifyLaunch confirms a value of the engine's text against
	// them and never shows one read from the text. No environment entry is kept.
	name     string
	bindings []HostBinding
}

func (e *LaunchError) Error() string { return e.label + " failed: " + e.output }

func (e *LaunchError) Unwrap() error { return e.err }

// Summary is the part of the error that is safe to log: the engine and the exit
// code, none of its output. A process that did not start has no exit code; the
// summary says so with a fixed phrase rather than the error text, which may name
// an argument.
func (e *LaunchError) Summary() string {
	var exit *exec.ExitError
	if errors.As(e.err, &exit) {
		return e.label + " failed (exit code " + strconv.Itoa(exit.ExitCode()) + ")"
	}
	return e.label + " failed (could not start the process)"
}

// LaunchLogText returns what a log line may say about the error of a launch:
// the summary of a *LaunchError, the engine's own output left out, and any other
// error as it is (none of them holds an entry or its value).
func LaunchLogText(err error) string {
	var le *LaunchError
	if errors.As(err, &le) {
		return le.Summary()
	}
	return err.Error()
}

// LaunchContainer runs a new container with the given options and returns its ID/output.
// Do NOT use this for interactive (-it) containers — use BuildLaunchCmd + tea.ExecProcess instead.
func LaunchContainer(opts ContainerLaunchOptions) (string, error) {
	if err := validateLaunchOptions(opts); err != nil {
		return "", err
	}
	if err := validateLaunchEnv(opts.Env); err != nil {
		return "", err
	}
	if err := engineAvailable(); err != nil {
		return "", err
	}
	output, err := runner.Run(dockerCmd{Args: buildLaunchArgs(opts), Combined: true, Env: launchEnviron(opts.Env)})
	if err != nil {
		return "", &LaunchError{
			label: cmdLabel("run"), output: strings.TrimSpace(string(output)), err: err,
			name: opts.Name, bindings: requestedBindings(opts.Ports),
		}
	}
	return strings.TrimSpace(string(output)), nil
}

// requestedBindings is the host side of every -p spec of a launch, as the argv
// spells it (LoopbackPort). A spec HostBindings cannot read is left out.
func requestedBindings(specs []string) []HostBinding {
	var all []HostBinding
	for _, spec := range specs {
		if spec == "" {
			continue
		}
		if b, ok := HostBindings(spec); ok {
			all = append(all, b...)
		}
	}
	return all
}

// VerifyEntrypoint checks if the given binary is available inside an image
// by running a short-lived throwaway container with /bin/sh -c "command -v <binary>".
// Returns true if the binary is found, false otherwise.
func VerifyEntrypoint(image, entrypoint string) (bool, error) {
	if err := engineAvailable(); err != nil {
		return false, err
	}
	_, err := dockerCombined("run", noImplicitPull, "--rm", "--entrypoint", "/bin/sh",
		image, "-c", "command -v "+entrypoint)
	return err == nil, nil
}
