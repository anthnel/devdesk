package ociresources

import (
	"context"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ports"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-26 (DEVDESK-824), criteria 1 and 2: the form asks what is taken BEFORE it asks
// the engine to create anything. The submit validates the syntax, then (when there is a
// name or an explicit host port to look at) reads FRESH names and this machine's
// sockets in one command, and only the answer decides: a fault underlines the field
// (Rule 140), no fault emits LaunchFormSubmitMsg. A read that failed, timed out or
// does not apply (a remote engine has its own ports) says nothing, and the engine
// decides: its refusal is classified by docker.ClassifyLaunch.

// launchCheckingText is the footer line while the form waits for the answer.
const launchCheckingText = "Checking name and ports..."

// LaunchPreflightMsg is what the check of the name and the host ports read. It
// carries no launch option: no environment value travels on it.
type LaunchPreflightMsg struct {
	Seq       int
	Occupancy launchOccupancy
}

// launchOccupancy is what the engine and the socket table said, as read. A zero
// usage means the names are unknown, and portsKnown false means the table was not
// read: neither is ever "free".
type launchOccupancy struct {
	usage      docker.ContainerUsage
	listeners  []ports.Listener
	portsKnown bool
}

// The two reads of the check, and the time they have. Tests replace them (TestMain
// neutralises both).
var (
	launchUsageRead         = docker.ListContainerUsageContext
	launchListenersRead     = ports.Listeners
	launchPreflightDeadline = 5 * time.Second
)

// launchPreflightCmd reads the names and the listeners, in parallel, under
// launchPreflightDeadline. It takes plain values and never touches the form: only
// Update applies what it returns (Rule 110). A read that does not answer in time is
// given up, even one that ignores its context.
func launchPreflightCmd(seq int, checkName, checkPorts bool) tea.Cmd {
	readUsage, readListeners, deadline := launchUsageRead, launchListenersRead, launchPreflightDeadline
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), deadline)
		defer cancel()
		type usageAnswer struct {
			usage docker.ContainerUsage
			err   error
		}
		type listenersAnswer struct {
			listeners []ports.Listener
			err       error
		}
		usageCh := make(chan usageAnswer, 1)
		listenersCh := make(chan listenersAnswer, 1)
		if checkName {
			go func() {
				usage, err := readUsage(ctx)
				usageCh <- usageAnswer{usage, err}
			}()
		}
		if checkPorts {
			go func() {
				listeners, err := readListeners(ctx)
				listenersCh <- listenersAnswer{listeners, err}
			}()
		}

		var occ launchOccupancy
		if checkName {
			if a, ok := awaitRead(ctx, usageCh); !ok {
				log.Printf("INFO [oci_resources] launch check: names not read in %v, the engine decides", deadline)
			} else if a.err != nil {
				log.Printf("INFO [oci_resources] launch check: names not read, the engine decides: %s", docker.LogText(a.err))
			} else {
				occ.usage = a.usage
			}
		}
		if checkPorts {
			if a, ok := awaitRead(ctx, listenersCh); !ok {
				log.Printf("INFO [oci_resources] launch check: ports not read in %v, the engine decides", deadline)
			} else if a.err != nil {
				log.Printf("INFO [oci_resources] launch check: ports not read, the engine decides: %v", a.err)
			} else {
				occ.listeners, occ.portsKnown = a.listeners, true
			}
		}
		return LaunchPreflightMsg{Seq: seq, Occupancy: occ}
	}
}

// awaitRead waits for one read, or for ctx. When the deadline and the answer are ready
// together, select picks either at random: the answer is tried again without blocking
// so a read that did finish is never thrown away. ok is false for a read that did not.
func awaitRead[T any](ctx context.Context, ch <-chan T) (answer T, ok bool) {
	select {
	case answer = <-ch:
		return answer, true
	case <-ctx.Done():
		select {
		case answer = <-ch:
			return answer, true
		default:
			return answer, false
		}
	}
}

// checkSeqs numbers the checks of the whole package, not of one form: the answer of a
// check of a form that was closed can never carry the number of a check of the next one.
var checkSeqs atomic.Int64

// Checking reports whether the form waits for the answer of the check.
func (f *LaunchForm) Checking() bool { return f.checking }

// hostBindingSpecs returns the -p specs the launch would publish: the ticked EXPOSE
// rows, then the Additional ports.
func (f *LaunchForm) hostBindingSpecs() []specField {
	var specs []specField
	for i := range f.ports {
		if f.ports[i].enabled {
			specs = append(specs, specField{key: portKey(i), spec: f.ports[i].mappingArg()})
		}
	}
	for _, p := range f.extraPortEntries() {
		specs = append(specs, specField{key: extraPortsKey, spec: p})
	}
	return specs
}

// specField is one -p spec and the field it was typed in.
type specField struct{ key, spec string }

// needsPreflight says what there is to look at: a name, and at least one explicit
// host port a table of sockets can answer for (none for a port the engine picks, an
// sctp one, a range wider than the cap, or a spec the engine will refuse itself).
func (f *LaunchForm) needsPreflight() (name, publishes bool) {
	name = strings.TrimSpace(f.nameInput.Value()) != ""
	for _, s := range f.hostBindingSpecs() {
		if bindings, ok := docker.HostBindings(s.spec); ok && len(bindings) > 0 {
			return name, true
		}
	}
	return name, false
}

// takenPort returns the first host port of spec that a listener of the reading holds.
func (o launchOccupancy) takenPort(spec string) (uint16, bool) {
	if !o.portsKnown {
		return 0, false
	}
	bindings, ok := docker.HostBindings(spec)
	if !ok {
		return 0, false
	}
	for _, b := range bindings {
		if ports.InUse(o.listeners, ports.Binding{Protocol: b.Protocol, Addr: b.Addr, Port: b.Port}) {
			return b.Port, true
		}
	}
	return 0, false
}

// takenFaults returns the faults of the last reading, in display order: the name,
// then one per field that publishes a held port (the first held port of the field
// is the one the sentence names). Without a reading it says nothing.
func (f *LaunchForm) takenFaults() []sharedcomponents.FieldError {
	if f.occupancy == nil {
		return nil
	}
	var errs []sharedcomponents.FieldError
	if name := strings.TrimSpace(f.nameInput.Value()); name != "" {
		if taken, known := f.occupancy.usage.NameTaken(name); taken && known {
			errs = append(errs, sharedcomponents.FieldError{Key: nameKey, Text: docker.NameTakenMessage(name)})
		}
	}
	seen := map[string]bool{}
	for _, s := range f.hostBindingSpecs() {
		if seen[s.key] {
			continue
		}
		if port, taken := f.occupancy.takenPort(s.spec); taken {
			seen[s.key] = true
			errs = append(errs, sharedcomponents.FieldError{Key: s.key, Text: docker.PortTakenMessage(port)})
		}
	}
	return errs
}

// startCheck begins the wait: Checking is true until the answer of this sequence
// number arrives, or esc cancels it.
func (f *LaunchForm) startCheck(checkName, checkPorts bool) tea.Cmd {
	f.checking = true
	f.checkSeq = int(checkSeqs.Add(1))
	return launchPreflightCmd(f.checkSeq, checkName, checkPorts)
}

// cancelCheck ends the wait; the answer of the check, when it comes, is dropped.
func (f *LaunchForm) cancelCheck() {
	f.checking = false
	f.checkSeq = int(checkSeqs.Add(1))
}

// handlePreflight applies the answer of the check: a fault underlines its field and
// the footer says it; none emits the launch. An answer of another check, or with no
// check running, is ignored.
func (f *LaunchForm) handlePreflight(msg LaunchPreflightMsg) (*LaunchForm, tea.Cmd) {
	if !f.checking || msg.Seq != f.checkSeq {
		return f, nil
	}
	f.checking = false
	f.occupancy = &msg.Occupancy
	ok := f.validation.Submit(f.validate())
	f.applyInvalid()
	if !ok {
		return f, nil
	}
	return f, f.submitCmd()
}

// updateWhileChecking swallows the keys and the paste while the form waits: esc
// cancels the check, nothing else does anything.
func (f *LaunchForm) updateWhileChecking(msg tea.Msg) (*LaunchForm, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if msg.String() == "esc" {
			f.cancelCheck()
		}
		return f, nil, true
	case tea.PasteMsg:
		return f, nil, true
	}
	return f, nil, false
}

// appendTaken adds the fault of the reading for key, unless the field already
// carries one (a dash, a host port that is not a number): one sentence per field.
func appendTaken(errs, taken []sharedcomponents.FieldError, key string) []sharedcomponents.FieldError {
	for _, t := range taken {
		if t.Key != key {
			continue
		}
		if !slices.ContainsFunc(errs, func(e sharedcomponents.FieldError) bool { return e.Key == key }) {
			errs = append(errs, t)
		}
	}
	return errs
}
