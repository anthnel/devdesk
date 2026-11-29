package ociresources

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// LaunchFormSubmitMsg is sent when the launch form is submitted
type LaunchFormSubmitMsg struct {
	Opts docker.ContainerLaunchOptions
}

// LaunchFormCancelMsg is sent when the launch form is cancelled
type LaunchFormCancelMsg struct{}

// EntrypointVerifyFinishedMsg is sent when the background entrypoint verification completes.
// Seq guards against stale results from previous verification runs.
type EntrypointVerifyFinishedMsg struct {
	Seq int
	OK  bool
}

// portEntry represents a port declared by EXPOSE in the image, with an editable host mapping.
type portEntry struct {
	containerPort string          // e.g. "80/tcp" — fixed, from image EXPOSE
	hostPortInput textinput.Model // editable host port number, defaults to the container port number
	enabled       bool
}

// containerPortNum returns the numeric part of containerPort (strips "/protocol" suffix).
func (p *portEntry) containerPortNum() string {
	if idx := strings.Index(p.containerPort, "/"); idx > 0 {
		return p.containerPort[:idx]
	}
	return p.containerPort
}

// mappingArg returns the "-p host:container" argument value for docker run.
// Falls back to the container port number when the host input is empty.
func (p *portEntry) mappingArg() string {
	host, ok := normalizeHostPort(p.hostPortInput.Value())
	if !ok {
		host = strings.TrimSpace(p.hostPortInput.Value()) // refused by validate() before it gets here
	}
	container := p.containerPortNum()
	if host == "" {
		host = container
	}
	return host + ":" + container
}

// verifyState represents the entrypoint verification status
type verifyState int

const (
	verifyIdle     verifyState = iota // no entrypoint typed
	verifyChecking                    // docker check in progress
	verifyOK                          // binary found in image
	verifyWarning                     // binary not found
)

// commonShells lists base names that trigger auto-selection of Interactive/TTY mode
var commonShells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true,
	"dash": true, "ksh": true, "csh": true, "tcsh": true,
	"ash": true, "python": true, "python3": true, "busybox": true,
}

// LaunchForm is a viewport form for launching a container from an image
type LaunchForm struct {
	image                string
	nameInput            textinput.Model
	ports                []portEntry     // one row per image EXPOSE port
	extraPortsInput      textinput.Model // free-form extra port mappings (comma-separated host:container)
	entrypointInput      textinput.Model
	envInput             textinput.Model
	envRestored          bool // the field was filled from the cache, which keeps names only (OC-17)
	volInput             textinput.Model
	userInput            textinput.Model // --user UID:GID or username (optional)
	memoryInput          textinput.Model // --memory (OC-47)
	cpusInput            textinput.Model // --cpus (OC-47)
	workdirInput         textinput.Model // --workdir (OC-47)
	restartIdx           int             // index into restartPolicies; 0 is "no", which asks the engine for nothing
	optionReadOnly       bool            // --read-only
	optionDropCaps       bool            // --cap-drop ALL
	optionNoNewPrivs     bool            // --security-opt no-new-privileges
	networks             []string        // available Docker network names
	networkIdx           int             // index into networks
	optionRemove         bool            // --rm: remove container on exit
	optionDetach         bool            // -d: run in background
	optionInteractiveTTY bool            // -it: interactive + TTY
	verify               verifyState
	verifySeq            int    // incremented on each new verification to discard stale results
	lastEntrypoint       string // tracks previous entrypoint value for change detection
	focusedField         int
	validation           sharedcomponents.Validation // host port errors, live after a refused submit (DEVDESK-292)
	marks                sharedcomponents.InvalidMarks
	checking             bool             // the submit waits for the check of the name and the host ports (OC-26)
	checkSeq             int              // the answer of the check this sequence number started is the one that counts
	occupancy            *launchOccupancy // the reading the last answer carried; nil before a submit and after the next one starts
	width                int              // viewport content width for two-column layout
	height               int              // lines the router leaves the form; 0 draws the whole form
	top                  int              // first form line shown when the form is taller than height
}

// restartPolicies is the closed list the Restart field cycles through, `no` first.
var restartPolicies = docker.RestartPolicies()

// NewLaunchForm creates a launch form pre-filled with exposed ports and available networks.
// exposedPorts is a slice of "port/protocol" strings, e.g. ["80/tcp", "443/tcp"].
func NewLaunchForm(imageName string, exposedPorts []string, networks []docker.Network, width int) *LaunchForm {
	newInput := func(placeholder string) textinput.Model {
		ti := textinput.New()
		ti.CharLimit = 512
		theme.StyleTextInput(&ti)
		ti.Placeholder = placeholder
		return ti
	}

	nameInput := newInput("container-name (optional)")
	entrypointInput := newInput("/bin/sh (optional override)")
	envInput := newInput("APP_PORT=8080")
	volInput := newInput("myvolume:/app/data")
	userInput := newInput("1000:1000 or username (optional)")
	extraPortsInput := newInput("8080:8080, 9090:9090")
	memoryInput := newInput("512m (optional)")
	cpusInput := newInput("1.5 (optional)")
	workdirInput := newInput("/app (optional)")

	// Build port entries from image EXPOSE specs — all enabled by default
	var ports []portEntry
	for _, spec := range exposedPorts {
		// spec = "80/tcp" or bare "80"
		portNum := spec
		if idx := strings.Index(spec, "/"); idx > 0 {
			portNum = spec[:idx]
		}
		hi := textinput.New()
		hi.CharLimit = 10
		hi.SetWidth(6)
		theme.StyleTextInput(&hi)
		hi.SetValue(portNum)
		ports = append(ports, portEntry{
			containerPort: spec,
			hostPortInput: hi,
			enabled:       true,
		})
	}

	// Build network list, always include bridge as fallback
	var netNames []string
	seen := map[string]bool{}
	for _, n := range networks {
		if !seen[n.Name] {
			netNames = append(netNames, n.Name)
			seen[n.Name] = true
		}
	}
	if len(netNames) == 0 {
		netNames = []string{"bridge"}
	}

	nameInput.Focus()

	f := &LaunchForm{
		image:           imageName,
		nameInput:       nameInput,
		ports:           ports,
		extraPortsInput: extraPortsInput,
		entrypointInput: entrypointInput,
		envInput:        envInput,
		volInput:        volInput,
		userInput:       userInput,
		memoryInput:     memoryInput,
		cpusInput:       cpusInput,
		workdirInput:    workdirInput,
		networks:        netNames,
		optionDetach:    true, // default: run in background
		width:           width,
	}
	f.resizeInputs()
	return f
}

// ToCacheEntry extracts the current form field values into a LaunchOptionsEntry for caching.
// The container name is intentionally excluded (must be unique per container).
// Environment variables go in by name: no value is cached (OC-17, S9).
func (f *LaunchForm) ToCacheEntry() cache.LaunchOptionsEntry {
	portMappings := make(map[string]cache.PortMappingEntry, len(f.ports))
	for _, p := range f.ports {
		portMappings[p.containerPort] = cache.PortMappingEntry{
			HostPort: p.hostPortInput.Value(),
			Enabled:  p.enabled,
		}
	}
	network := ""
	if len(f.networks) > 0 {
		network = f.networks[f.networkIdx]
	}
	return cache.LaunchOptionsEntry{
		Entrypoint:   f.entrypointInput.Value(),
		ExtraPorts:   f.extraPortsInput.Value(),
		EnvNames:     cache.EnvNames(f.envEntries()),
		Volumes:      f.volInput.Value(),
		User:         f.userInput.Value(),
		Network:      network,
		Remove:       f.optionRemove,
		Detach:       f.optionDetach,
		Interactive:  f.optionInteractiveTTY,
		PortMappings: portMappings,

		Restart:             f.cachedRestart(),
		Memory:              strings.TrimSpace(f.memoryInput.Value()),
		CPUs:                strings.TrimSpace(f.cpusInput.Value()),
		WorkDir:             strings.TrimSpace(f.workdirInput.Value()),
		ReadOnly:            f.optionReadOnly,
		DropAllCapabilities: f.optionDropCaps,
		NoNewPrivileges:     f.optionNoNewPrivs,
	}
}

// selectedRestart returns the restart policy the cycle field holds.
func (f *LaunchForm) selectedRestart() string { return restartPolicies[f.restartIdx] }

// cachedRestart is the policy the cache keeps: empty for `no`, the default.
func (f *LaunchForm) cachedRestart() string {
	if f.restartIdx == 0 {
		return ""
	}
	return f.selectedRestart()
}

// cachedValue returns v when it is in the grammar valid accepts, and "" otherwise.
// A value that starts with a dash is kept, as the other cached fields are: it is
// shown and refused at the submit with its own sentence (OC-21), and the input's
// sanitizer cannot make it valid.
func cachedValue(v string, valid func(string) bool) string {
	if valid(v) || startsWithDash(v) {
		return v
	}
	return ""
}

// ApplyCached pre-fills the form fields from a cached launch options entry.
// The cache holds Environment names only: each comes back as `NAME=` with an
// empty value, and envRestored makes the field say the values are to be typed
// again. Nothing is validated here (OC-14 criterion 7); the submit refuses an
// empty value, a reserved name or an invalid one.
func (f *LaunchForm) ApplyCached(entry cache.LaunchOptionsEntry) {
	f.entrypointInput.SetValue(entry.Entrypoint)
	f.lastEntrypoint = entry.Entrypoint
	f.extraPortsInput.SetValue(entry.ExtraPorts)
	f.restoreEnvNames(entry.EnvNames)
	f.volInput.SetValue(entry.Volumes)
	f.userInput.SetValue(entry.User)
	f.optionRemove = entry.Remove
	f.optionDetach = entry.Detach
	f.optionInteractiveTTY = entry.Interactive
	// The input's sanitizer would quietly turn an escape or a newline of a hand-edited
	// file into something valid, so the raw value is judged first: a value outside
	// its grammar leaves the field empty (a dash is kept, see cachedValue).
	f.memoryInput.SetValue(cachedValue(entry.Memory, docker.ValidMemory))
	f.cpusInput.SetValue(cachedValue(entry.CPUs, docker.ValidCPUs))
	f.workdirInput.SetValue(cachedValue(entry.WorkDir, docker.ValidWorkDir))
	f.optionReadOnly = entry.ReadOnly
	f.optionDropCaps = entry.DropAllCapabilities
	f.optionNoNewPrivs = entry.NoNewPrivileges
	// The file is the user's to edit: a policy outside the closed list is dropped.
	f.restartIdx = 0
	if docker.ValidRestartPolicy(entry.Restart) {
		f.restartIdx = max(slices.Index(restartPolicies, entry.Restart), 0)
	}

	// Apply cached network selection by name
	if entry.Network != "" {
		for i, n := range f.networks {
			if n == entry.Network {
				f.networkIdx = i
				break
			}
		}
	}

	// Apply cached port mappings by container port key; unmatched ports keep defaults
	for i := range f.ports {
		if pm, ok := entry.PortMappings[f.ports[i].containerPort]; ok {
			f.ports[i].hostPortInput.SetValue(pm.HostPort)
			f.ports[i].hostPortInput.CursorEnd() // SetValue while blurred leaves a stale cursor
			f.ports[i].enabled = pm.Enabled
		}
	}
}

// GetTitle returns the form title for use in the viewport breadcrumb
func (f *LaunchForm) GetTitle() string { return "Launch Container" }

// SetWidth updates the form width for responsive two-column rendering
func (f *LaunchForm) SetWidth(w int) {
	f.width = w
	f.resizeInputs()
}

// SetHeight tells the form how many lines the router leaves it. A form taller than
// that shows a window that follows the focus; 0 draws it whole.
func (f *LaunchForm) SetHeight(h int) {
	f.height = h
	f.followFocus()
}

func (f *LaunchForm) resizeInputs() {
	// In two-column mode the left column is 55% of width; inputs sit below their label with 2-char indent.
	inputWidth := f.width - 4
	if f.width >= 100 {
		inputWidth = f.width*55/100 - 4
	}
	inputWidth = max(inputWidth, 20)
	f.nameInput.SetWidth(inputWidth)
	f.entrypointInput.SetWidth(inputWidth)
	f.envInput.SetWidth(inputWidth)
	f.volInput.SetWidth(inputWidth)
	f.userInput.SetWidth(inputWidth)
	f.extraPortsInput.SetWidth(inputWidth)
	f.memoryInput.SetWidth(inputWidth)
	f.cpusInput.SetWidth(inputWidth)
	f.workdirInput.SetWidth(inputWidth)
}

// Field indices follow the visual render order:
// 0:name  1:entrypoint  2:env  3:volumes  4:user  5:network  6..6+n-1:ports  6+n:extraPorts  6+n+1..+3:options
// 6+n+4:restart  6+n+5:memory  6+n+6:cpus  6+n+7:working dir  6+n+8..+10:hardening  6+n+11:submit
const firstPortFieldOffset = 6

func (f *LaunchForm) fieldEntrypoint() int        { return 1 }
func (f *LaunchForm) fieldEnv() int               { return 2 }
func (f *LaunchForm) fieldVolumes() int           { return 3 }
func (f *LaunchForm) fieldUser() int              { return 4 }
func (f *LaunchForm) fieldNetwork() int           { return 5 }
func (f *LaunchForm) firstPortField() int         { return firstPortFieldOffset }
func (f *LaunchForm) fieldExtraPorts() int        { return firstPortFieldOffset + len(f.ports) }
func (f *LaunchForm) fieldOptionRemove() int      { return firstPortFieldOffset + len(f.ports) + 1 }
func (f *LaunchForm) fieldOptionDetach() int      { return firstPortFieldOffset + len(f.ports) + 2 }
func (f *LaunchForm) fieldOptionInteractive() int { return firstPortFieldOffset + len(f.ports) + 3 }
func (f *LaunchForm) fieldRestart() int           { return firstPortFieldOffset + len(f.ports) + 4 }
func (f *LaunchForm) fieldMemory() int            { return firstPortFieldOffset + len(f.ports) + 5 }
func (f *LaunchForm) fieldCPUs() int              { return firstPortFieldOffset + len(f.ports) + 6 }
func (f *LaunchForm) fieldWorkdir() int           { return firstPortFieldOffset + len(f.ports) + 7 }
func (f *LaunchForm) fieldReadOnly() int          { return firstPortFieldOffset + len(f.ports) + 8 }
func (f *LaunchForm) fieldDropCaps() int          { return firstPortFieldOffset + len(f.ports) + 9 }
func (f *LaunchForm) fieldNoNewPrivs() int        { return firstPortFieldOffset + len(f.ports) + 10 }
func (f *LaunchForm) fieldSubmit() int            { return firstPortFieldOffset + len(f.ports) + 11 }

// isPortField returns true if the given index corresponds to a port entry row
func (f *LaunchForm) isPortField(idx int) bool {
	return idx >= f.firstPortField() && idx < f.firstPortField()+len(f.ports)
}

// Update handles messages for the launch form, then keeps the focus on screen.
func (f *LaunchForm) Update(msg tea.Msg) (*LaunchForm, tea.Cmd) {
	f, cmd := f.update(msg)
	f.followFocus()
	return f, cmd
}

func (f *LaunchForm) update(msg tea.Msg) (*LaunchForm, tea.Cmd) {
	if msg, ok := msg.(LaunchPreflightMsg); ok {
		return f.handlePreflight(msg)
	}
	if f.checking {
		if f, cmd, swallowed := f.updateWhileChecking(msg); swallowed {
			return f, cmd
		}
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return f.handleKeyMsg(msg)
	case EntrypointVerifyFinishedMsg:
		return f.handleVerifyFinished(msg)
	}
	return f.updateActiveInput(msg)
}

func (f *LaunchForm) handleKeyMsg(msg tea.KeyPressMsg) (*LaunchForm, tea.Cmd) {
	maxField := f.fieldSubmit()

	switch msg.String() {
	case "ctrl+y":
		return f, copyToClipboardCmd(f.buildCommandString())

	case "esc":
		return f, func() tea.Msg { return LaunchFormCancelMsg{} }

	case "down":
		f.focusedField = (f.focusedField + 1) % (maxField + 1)
		f.updateFocus()
		return f, nil

	case "up":
		f.focusedField = (f.focusedField - 1 + maxField + 1) % (maxField + 1)
		f.updateFocus()
		return f, nil

	case "left":
		if f.cycle(-1) {
			return f, nil
		}
	case "right":
		if f.cycle(1) {
			return f, nil
		}

	case keymap.Space:
		// Space toggles checkboxes (Rule 135): port fields and option checkboxes
		if f.isPortField(f.focusedField) {
			f.ports[f.focusedField-f.firstPortField()].enabled = !f.ports[f.focusedField-f.firstPortField()].enabled
			f.revalidate()
			return f, nil
		}
		if f.isOptionField(f.focusedField) {
			return f.handleSpaceKey()
		}
		// A text field takes the space as a character (DEVDESK-266).
		return f.updateActiveInput(msg)

	case "enter":
		// Enter advances to next field or submits; never toggles (Rule 135)
		return f.handleEnterKey()
	}

	return f.updateActiveInput(msg)
}

// cycle moves the focused cycle field (Network, Restart) one step, wrapping, and
// reports whether the focus was on one (Rule 132).
func (f *LaunchForm) cycle(step int) bool {
	switch {
	case f.focusedField == f.fieldNetwork() && len(f.networks) > 0:
		f.networkIdx = (f.networkIdx + step + len(f.networks)) % len(f.networks)
	case f.focusedField == f.fieldRestart():
		f.restartIdx = (f.restartIdx + step + len(restartPolicies)) % len(restartPolicies)
	default:
		return false
	}
	f.revalidate()
	return true
}

// handleEnterKey processes Enter: advances to next field or submits (Rule 135 — never toggles).
func (f *LaunchForm) handleEnterKey() (*LaunchForm, tea.Cmd) {
	maxField := f.fieldSubmit()
	if f.focusedField == maxField {
		return f.submit()
	}
	f.focusedField = (f.focusedField + 1) % (maxField + 1)
	f.updateFocus()
	return f, nil
}

// isOptionField reports whether a field is one of the option checkboxes.
func (f *LaunchForm) isOptionField(field int) bool {
	return field == f.fieldOptionRemove() || field == f.fieldOptionDetach() ||
		field == f.fieldOptionInteractive() || f.isHardeningField(field)
}

// isHardeningField reports whether a field is one of the three hardening switches.
func (f *LaunchForm) isHardeningField(field int) bool {
	return field == f.fieldReadOnly() || field == f.fieldDropCaps() || field == f.fieldNoNewPrivs()
}

// handleSpaceKey processes Space: toggles option checkboxes (Rule 135).
func (f *LaunchForm) handleSpaceKey() (*LaunchForm, tea.Cmd) {
	if f.focusedField == f.fieldOptionRemove() {
		f.optionRemove = !f.optionRemove
		return f, nil
	}
	if f.focusedField == f.fieldOptionDetach() {
		f.optionDetach = !f.optionDetach
		if f.optionDetach {
			f.optionInteractiveTTY = false
		}
		return f, nil
	}
	if f.focusedField == f.fieldOptionInteractive() {
		f.optionInteractiveTTY = !f.optionInteractiveTTY
		if f.optionInteractiveTTY {
			f.optionDetach = false
		}
		return f, nil
	}
	switch f.focusedField {
	case f.fieldReadOnly():
		f.optionReadOnly = !f.optionReadOnly
	case f.fieldDropCaps():
		f.optionDropCaps = !f.optionDropCaps
	case f.fieldNoNewPrivs():
		f.optionNoNewPrivs = !f.optionNoNewPrivs
	}
	return f, nil
}

// handleVerifyFinished updates the verify state, discarding stale results
func (f *LaunchForm) handleVerifyFinished(msg EntrypointVerifyFinishedMsg) (*LaunchForm, tea.Cmd) {
	if msg.Seq != f.verifySeq {
		return f, nil // stale result from a previous entrypoint value
	}
	if msg.OK {
		f.verify = verifyOK
	} else {
		f.verify = verifyWarning
	}
	return f, nil
}

func (f *LaunchForm) updateFocus() {
	f.nameInput.Blur()
	f.extraPortsInput.Blur()
	f.entrypointInput.Blur()
	f.envInput.Blur()
	f.volInput.Blur()
	f.userInput.Blur()
	f.memoryInput.Blur()
	f.cpusInput.Blur()
	f.workdirInput.Blur()
	for i := range f.ports {
		f.ports[i].hostPortInput.Blur()
	}
	switch {
	case f.focusedField == 0:
		f.nameInput.Focus()
	case f.isPortField(f.focusedField):
		in := &f.ports[f.focusedField-f.firstPortField()].hostPortInput
		in.Focus()
	case f.focusedField == f.fieldExtraPorts():
		f.extraPortsInput.Focus()
	case f.focusedField == f.fieldEntrypoint():
		f.entrypointInput.Focus()
	case f.focusedField == f.fieldEnv():
		f.envInput.Focus()
	case f.focusedField == f.fieldVolumes():
		f.volInput.Focus()
	case f.focusedField == f.fieldUser():
		f.userInput.Focus()
	case f.focusedField == f.fieldMemory():
		f.memoryInput.Focus()
	case f.focusedField == f.fieldCPUs():
		f.cpusInput.Focus()
	case f.focusedField == f.fieldWorkdir():
		f.workdirInput.Focus()
	}
}

func (f *LaunchForm) updateActiveInput(msg tea.Msg) (*LaunchForm, tea.Cmd) {
	var cmd tea.Cmd
	switch {
	case f.focusedField == 0:
		f.nameInput, cmd = f.nameInput.Update(msg)
		f.revalidate()
	case f.isPortField(f.focusedField):
		portIdx := f.focusedField - f.firstPortField()
		f.ports[portIdx].hostPortInput, cmd = f.ports[portIdx].hostPortInput.Update(msg)
		f.revalidate()
	case f.focusedField == f.fieldExtraPorts():
		f.extraPortsInput, cmd = f.extraPortsInput.Update(msg)
		f.revalidate()
	case f.focusedField == f.fieldEntrypoint():
		prev := f.entrypointInput.Value()
		f.entrypointInput, cmd = f.entrypointInput.Update(msg)
		f.revalidate()
		if newVal := f.entrypointInput.Value(); newVal != prev {
			verifyCmd := f.onEntrypointChanged(newVal)
			cmd = tea.Batch(cmd, verifyCmd)
		}
	case f.focusedField == f.fieldEnv():
		f.envInput, cmd = f.envInput.Update(msg)
		f.releaseRestoredEnv()
		f.revalidate()
	case f.focusedField == f.fieldVolumes():
		f.volInput, cmd = f.volInput.Update(msg)
		f.revalidate()
	case f.focusedField == f.fieldUser():
		f.userInput, cmd = f.userInput.Update(msg)
		f.revalidate()
	case f.focusedField == f.fieldMemory():
		f.memoryInput, cmd = f.memoryInput.Update(msg)
		f.revalidate()
	case f.focusedField == f.fieldCPUs():
		f.cpusInput, cmd = f.cpusInput.Update(msg)
		f.revalidate()
	case f.focusedField == f.fieldWorkdir():
		f.workdirInput, cmd = f.workdirInput.Update(msg)
		f.revalidate()
	}
	return f, cmd
}

// onEntrypointChanged applies auto-selection logic and triggers a verification check.
func (f *LaunchForm) onEntrypointChanged(newVal string) tea.Cmd {
	f.lastEntrypoint = newVal

	if newVal == "" {
		f.verify = verifyIdle
		f.verifySeq++
		return nil
	}

	// Auto-select Interactive/TTY when the entrypoint looks like a shell
	baseName := strings.ToLower(filepath.Base(newVal))
	if commonShells[baseName] {
		f.optionInteractiveTTY = true
		f.optionDetach = false
	}

	// Start debounced verification
	f.verify = verifyChecking
	f.verifySeq++
	return verifyEntrypointCmd(f.verifySeq, f.image, newVal)
}

// portKey is the validation key of the host port at index i.
func portKey(i int) string { return fmt.Sprintf("port:%d", i) }

// normalizeHostPort trims s and returns the port it names without leading
// zeros ("0080" is "80"). Empty or blank is accepted and stays empty (the
// container port is used); anything else must be ASCII digits between 1 and
// 65535, so no sign and no "+80".
func normalizeHostPort(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	return strconv.Itoa(n), true
}

// validHostPort reports whether s is acceptable as a host port.
func validHostPort(s string) bool {
	_, ok := normalizeHostPort(s)
	return ok
}

// envKey is the validation key of the Environment field.
const envKey = "env"

// The footer sentences of the Environment field (Rule 140). Fixed, so the typed
// name and value are never echoed.
const (
	envInvalidText  = "Each environment variable needs a valid name and a value"
	envReservedText = "A reserved environment variable name cannot be set from this form"
)

// envEntryValid reports whether one Environment entry (trimmed, not blank) is
// NAME=VALUE with a name docker.ValidEnvName accepts and a value. Whether the
// name is reserved is envFault's question. An empty value
// is refused: a variable left empty is almost always one that was not filled in,
// and a bare `-e NAME` would make the engine copy DevDesk's own variable (OC-14).
// The launcher accepts `NAME=` itself (docker.LaunchContainer); only the form
// asks for a value. A value holding a comma cannot be typed: the field is split
// on commas.
func envEntryValid(entry string) bool {
	_, ok := envEntryName(entry)
	return ok
}

// envEntryName returns the name of a well-formed Environment entry: NAME=VALUE
// with a name docker.ValidEnvName accepts, as typed (no trimming of the name), and
// a value that is not empty and not only "=" characters (`abcdef==` is a base64
// token pasted into the field, not a variable whose value is "="). It is the
// one rule of the form's validation and of the preview, so the preview never
// names a variable the launch would refuse.
func envEntryName(entry string) (string, bool) {
	name, value, ok := strings.Cut(entry, "=")
	if !ok || strings.Trim(value, "=") == "" || !docker.ValidEnvName(name) {
		return "", false
	}
	return name, true
}

// envFault returns the sentence for the first faulty Environment entry: a
// reserved name (docker.ReservedEnvName, the launcher's rule) or an entry that
// is not NAME=VALUE. The reserved sentence is for a well-formed entry only (a
// "=" and a name ValidEnvName accepts, as the launcher checks them): `PATH` with
// no "=" or a name that is not ASCII is merely malformed. Neither sentence
// repeats the name or the value.
func envFault(entries []string) (string, bool) {
	for _, e := range entries {
		name, _, hasValue := strings.Cut(e, "=")
		switch {
		case hasValue && docker.ValidEnvName(name) && docker.ReservedEnvName(name):
			return envReservedText, true
		case !envEntryValid(e):
			return envInvalidText, true
		}
	}
	return "", false
}

// restoreEnvNames fills the Environment field with `NAME=` for each cached name.
func (f *LaunchForm) restoreEnvNames(names []string) {
	entries := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			entries = append(entries, n+"=")
		}
	}
	f.envInput.SetValue(strings.Join(entries, ", "))
	f.envRestored = len(entries) > 0
}

// releaseRestoredEnv ends the restored state once an edit leaves no entry
// without a value: from then on an empty value is the user's own, and the hint
// does not come back.
func (f *LaunchForm) releaseRestoredEnv() {
	if f.envRestored && !f.hasEmptyEnvValue() {
		f.envRestored = false
	}
}

// hasEmptyEnvValue reports whether an Environment entry has no value.
func (f *LaunchForm) hasEmptyEnvValue() bool {
	for _, e := range f.envEntries() {
		if _, value, _ := strings.Cut(e, "="); value == "" {
			return true
		}
	}
	return false
}

// envNeedsValues reports whether the field came back from the cache and still
// holds an entry with no value: the hint of the field, not an error (Rule 140).
func (f *LaunchForm) envNeedsValues() bool {
	return f.envRestored && f.hasEmptyEnvValue()
}

// envEntries returns the non-blank, trimmed entries of the Environment field.
func (f *LaunchForm) envEntries() []string {
	var entries []string
	for e := range strings.SplitSeq(f.envInput.Value(), ",") {
		if e = strings.TrimSpace(e); e != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

// The validation keys of the fields that refuse a value starting with a dash
// (OC-21). The image is not editable and Network is a cycle field: their error
// is in the footer alone, there is nothing to underline.
const (
	nameKey       = "name"
	entrypointKey = "entrypoint"
	volumesKey    = "volumes"
	userKey       = "user"
	extraPortsKey = "extra-ports"
	networkKey    = "network"
	imageKey      = "image"
	memoryKey     = "memory"
	cpusKey       = "cpus"
	workdirKey    = "workdir"
)

// The footer sentences of a Memory, CPUs or Working dir value outside its grammar
// (OC-47, Rule 140). Fixed, so the typed value is never echoed.
const (
	memoryInvalidText  = "Memory must be a number with an optional b, k, m or g suffix"
	cpusInvalidText    = "CPUs must be a number greater than 0"
	workdirInvalidText = "Working dir must be an absolute path"
)

// dashFaultText is the footer sentence of a value that starts with a dash. It is
// fixed, so the typed value (it may be a secret, or an engine flag) is never echoed.
func dashFaultText(label string) string { return label + " cannot start with a dash" }

// startsWithDash reports whether s reads as an engine flag. The launcher refuses
// the same values (docker.ErrInvalidLaunchOption), after the trim the submit applies.
func startsWithDash(s string) bool { return strings.HasPrefix(s, "-") }

// anyStartsWithDash reports whether an entry of list starts with a dash.
func anyStartsWithDash(list []string) bool {
	return slices.ContainsFunc(list, startsWithDash)
}

// extraPortEntries returns the non-blank, trimmed entries of Additional ports.
func (f *LaunchForm) extraPortEntries() []string {
	var entries []string
	for p := range strings.SplitSeq(f.extraPortsInput.Value(), ",") {
		if p = strings.TrimSpace(p); p != "" {
			entries = append(entries, p)
		}
	}
	return entries
}

// selectedNetwork returns the network the cycle field holds, "" when none.
func (f *LaunchForm) selectedNetwork() string {
	if len(f.networks) == 0 {
		return ""
	}
	return f.networks[f.networkIdx]
}

// dashFaults returns the fields whose value starts with a dash, in display order.
// Name, Entrypoint and User are trimmed, as the submit trims them; an entry of
// Volumes or Additional ports is one of the trimmed entries the submit splits the
// field into. The footer names the first field only: it gets the sentence, the
// others are underlined and carry no text, so they do not read as "(+N more)".
func (f *LaunchForm) dashFaults() []sharedcomponents.FieldError {
	volumes, mounts := splitVolumeField(f.volInput.Value())
	checks := []struct {
		key, label string
		faulty     bool
	}{
		{imageKey, "Image", startsWithDash(f.image)},
		{nameKey, "Name", startsWithDash(strings.TrimSpace(f.nameInput.Value()))},
		{entrypointKey, "Entrypoint", startsWithDash(strings.TrimSpace(f.entrypointInput.Value()))},
		{volumesKey, "Volumes", anyStartsWithDash(volumes) || anyStartsWithDash(mounts)},
		{userKey, "User", startsWithDash(strings.TrimSpace(f.userInput.Value()))},
		{networkKey, "Network", startsWithDash(f.selectedNetwork())},
		{extraPortsKey, "Additional ports", anyStartsWithDash(f.extraPortEntries())},
		{memoryKey, "Memory", startsWithDash(strings.TrimSpace(f.memoryInput.Value()))},
		{cpusKey, "CPUs", startsWithDash(strings.TrimSpace(f.cpusInput.Value()))},
		{workdirKey, "Working dir", startsWithDash(strings.TrimSpace(f.workdirInput.Value()))},
	}
	var errs []sharedcomponents.FieldError
	for _, c := range checks {
		if !c.faulty {
			continue
		}
		e := sharedcomponents.FieldError{Key: c.key}
		if len(errs) == 0 {
			e.Text = dashFaultText(c.label)
		}
		errs = append(errs, e)
	}
	return errs
}

// limitFaults returns the Memory, CPUs and Working dir values that are not in the
// grammar the launcher accepts (docker.ValidMemory, ValidCPUs, ValidWorkDir). A value
// that starts with a dash is dashFaults' and is not repeated here.
func (f *LaunchForm) limitFaults() []sharedcomponents.FieldError {
	checks := []struct {
		key, text, value string
		valid            func(string) bool
	}{
		{memoryKey, memoryInvalidText, f.memoryInput.Value(), docker.ValidMemory},
		{cpusKey, cpusInvalidText, f.cpusInput.Value(), docker.ValidCPUs},
		{workdirKey, workdirInvalidText, f.workdirInput.Value(), docker.ValidWorkDir},
	}
	var errs []sharedcomponents.FieldError
	for _, c := range checks {
		if v := strings.TrimSpace(c.value); v != "" && !startsWithDash(v) && !c.valid(v) {
			errs = append(errs, sharedcomponents.FieldError{Key: c.key, Text: c.text})
		}
	}
	return errs
}

// validate returns what keeps the form from launching, in display order: a value
// that starts with a dash (OC-21), a name another container has (OC-26), the
// invalid or held host ports of the ticked EXPOSE ports, a held port of Additional
// ports, then the Environment field when an entry is not NAME=VALUE. The held ones
// come from the last reading of the check, none before it.
// Additional ports stay free-form beyond the dash. Nothing runs at opening or on
// ApplyCached: a name restored from the cache with no value is refused at the
// submit only. The text never repeats what was typed: a value may be a secret.
func (f *LaunchForm) validate() []sharedcomponents.FieldError {
	errs := f.dashFaults()
	taken := f.takenFaults()
	errs = appendTaken(errs, taken, nameKey)
	for i := range f.ports {
		if f.ports[i].enabled && !validHostPort(f.ports[i].hostPortInput.Value()) {
			errs = append(errs, sharedcomponents.FieldError{
				Key:  portKey(i),
				Text: "Host port for " + f.ports[i].containerPort + " must be a number between 1 and 65535",
			})
		}
		errs = appendTaken(errs, taken, portKey(i))
	}
	errs = appendTaken(errs, taken, extraPortsKey)
	if text, faulty := envFault(f.envEntries()); faulty {
		errs = append(errs, sharedcomponents.FieldError{Key: envKey, Text: text})
	}
	return append(errs, f.limitFaults()...)
}

// revalidate refreshes the errors after a change; it says nothing until a
// submit has been refused.
func (f *LaunchForm) revalidate() {
	f.validation.Revalidate(f.validate())
	f.applyInvalid()
}

// applyInvalid underlines the inputs that currently fail validation, restyling
// only those whose state changed.
func (f *LaunchForm) applyInvalid() {
	for key, in := range map[string]*textinput.Model{
		nameKey: &f.nameInput, entrypointKey: &f.entrypointInput, volumesKey: &f.volInput,
		userKey: &f.userInput, extraPortsKey: &f.extraPortsInput,
		memoryKey: &f.memoryInput, cpusKey: &f.cpusInput, workdirKey: &f.workdirInput,
	} {
		f.marks.Sync(key, in, f.validation.Invalid(key))
	}
	for i := range f.ports {
		f.marks.Sync(portKey(i), &f.ports[i].hostPortInput, f.validation.Invalid(portKey(i)))
	}
	f.marks.Sync(envKey, &f.envInput, f.validation.Invalid(envKey))
}

// ValidationStatus is the footer line for the form, derived on every call (no
// timer): the validation errors first, then a warning while the network is the
// host's (OC-21), then a warning when a port is published on all interfaces. The
// zero Status means nothing to say.
func (f *LaunchForm) ValidationStatus() sharedcomponents.Status {
	if f.checking {
		return sharedcomponents.Status{Text: launchCheckingText, Activity: true}
	}
	if st := f.validation.Status(); st.Text != "" {
		return st
	}
	if docker.SharesHostNetwork(f.selectedNetwork()) {
		return sharedcomponents.Status{Text: hostNetworkFooterText, Level: sharedcomponents.LevelWarning}
	}
	if spec, ok := f.allInterfacesPort(); ok {
		return sharedcomponents.Status{Text: "Port " + spec + " is published on all interfaces", Level: sharedcomponents.LevelWarning}
	}
	return sharedcomponents.Status{}
}

// allInterfacesPort returns the first launched port whose spec names 0.0.0.0 or
// [::] itself, typed or restored from the cache. Only the additional ports can
// carry an address: the host port of an EXPOSE row is digits only.
func (f *LaunchForm) allInterfacesPort() (string, bool) {
	for _, p := range f.extraPortEntries() {
		if docker.PortExposedOnAllInterfaces(p) {
			return p, true
		}
	}
	return "", false
}

// submit validates the syntax of the form and, when there is a name or an explicit
// host port to look at, starts the check of what is taken (OC-26): the launch is
// emitted by the answer. With nothing to look at it is emitted at once.
func (f *LaunchForm) submit() (*LaunchForm, tea.Cmd) {
	f.occupancy = nil // a reading belongs to one submit: the next one asks again
	ok := f.validation.Submit(f.validate())
	f.applyInvalid()
	if !ok {
		return f, nil
	}
	checkName, publishes := f.needsPreflight()
	if checkPorts := publishes && docker.EnginePortsAreLocal(); checkName || checkPorts {
		return f, f.startCheck(checkName, checkPorts)
	}
	return f, f.submitCmd()
}

// submitCmd returns the command that emits the launch the form describes.
func (f *LaunchForm) submitCmd() tea.Cmd {
	opts := docker.ContainerLaunchOptions{
		Image:       f.image,
		Name:        strings.TrimSpace(f.nameInput.Value()),
		Entrypoint:  strings.TrimSpace(f.entrypointInput.Value()),
		User:        strings.TrimSpace(f.userInput.Value()),
		Detach:      f.optionDetach,
		Remove:      f.optionRemove,
		Interactive: f.optionInteractiveTTY,
		TTY:         f.optionInteractiveTTY,

		Restart:             f.selectedRestart(),
		Memory:              strings.TrimSpace(f.memoryInput.Value()),
		CPUs:                strings.TrimSpace(f.cpusInput.Value()),
		WorkDir:             strings.TrimSpace(f.workdirInput.Value()),
		ReadOnly:            f.optionReadOnly,
		DropAllCapabilities: f.optionDropCaps,
		NoNewPrivileges:     f.optionNoNewPrivs,
	}
	// Collect enabled image ports with their (possibly customised) host mapping
	for i := range f.ports {
		if f.ports[i].enabled {
			opts.Ports = append(opts.Ports, f.ports[i].mappingArg())
		}
	}
	// Extra port mappings: comma-separated host:container pairs
	opts.Ports = append(opts.Ports, f.extraPortEntries()...)
	// Env vars: comma-separated NAME=VALUE entries, validated above
	opts.Env = f.envEntries()
	// Volume mounts: -v entries and --mount values, split by splitVolumeField
	opts.Volumes, opts.Mounts = splitVolumeField(f.volInput.Value())
	opts.Network = f.selectedNetwork()
	return func() tea.Msg { return LaunchFormSubmitMsg{Opts: opts} }
}
