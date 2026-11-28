package ociresources

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ports"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-26 (DEVDESK-824), PR 2, criteria 1 and 2: the launch form refuses a name that
// another container already has, and a host port something on this machine already
// listens on, BEFORE it asks the engine to create anything.
//
//  1. Name 'web' taken by a container (stopped ones included): the Name field is
//     underlined (Rule 140) and the footer says, at level Error,
//     `Name 'web' is already used by another container`. No `run` is started.
//  2. Host port 8080 already listening on this machine: the field is underlined and the
//     footer says `Port 8080 is already in use on this machine`. No `run` is started.
//
// How the check works (plan §4.2, recommendation B, taken):
//
//	enter on Launch → validation of the syntax (dashes, host ports, Environment) → when a
//	name or an explicit host port is to be checked, the form waits (Checking(), the footer
//	says `Checking name and ports...`, only esc is bound) and returns ONE command that
//	reads FRESH names (docker.ListContainerUsageContext, stopped containers included) and
//	the sockets (ports.Listeners, no process name), in parallel, under
//	launchPreflightDeadline (5 s) → the answer is a LaunchPreflightMsg the router hands
//	back to the form → refused: the field(s) are underlined and the footer is derived on
//	every render; accepted: the form emits LaunchFormSubmitMsg (which opens the OC-20/21
//	modal when needed, then launches). A read that failed or timed out says nothing: the
//	engine decides, and PR 1 classifies its refusal.
//
// What the code is expected to offer (launch_preflight.go, launch_form.go; today stubs):
//
//	type LaunchPreflightMsg struct { Seq int; Occupancy launchOccupancy } // no launch option
//	var launchUsageRead = docker.ListContainerUsageContext                // seam
//	var launchListenersRead = ports.Listeners                             // seam
//	var launchPreflightDeadline = 5 * time.Second
//	func launchPreflightCmd(seq int, checkName, checkPorts bool) tea.Cmd  // plain values only
//	func (f *LaunchForm) Checking() bool
//
// The sentences are literals here, not read from docker.NameTakenMessage, so a change
// of wording fails a test on purpose; TestTheFormAndTheEngineSayTheSameSentence holds
// the other half (criterion 3 says the same sentence).

const (
	nameTakenWeb     = "Name 'web' is already used by another container"
	portTakenText    = "Port 8080 is already in use on this machine"
	checkingText     = "Checking name and ports..."
	moreThanOneFault = " (+1 more)"
)

// requireCheck asserts the enter started the check: the form waits and a command was
// returned. It is the assertion every test of a refusal starts with, so a form that
// still submits at once fails on it.
func requireCheck(t *testing.T, m Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil || !m.launchForm.Checking() {
		t.Fatalf("enter on Launch did not start the check of the name and the ports (command %v, Checking %v)", cmd != nil, m.launchForm.Checking())
	}
}

// requireRefused asserts the answer left the form open, underlined `labels`'s fields
// and nothing else, and said text at level Error; nothing was submitted.
func requireRefused(t *testing.T, m Model, emitted []tea.Msg, text string, underlined ...string) {
	t.Helper()
	if _, submitted := submitIn(emitted); submitted {
		t.Fatalf("the form submitted a launch the check refused (footer %q)", statusOf(m).Text)
	}
	f := m.launchForm
	if f == nil {
		t.Fatal("the form is closed after the refusal, want it open for the user to change the field")
	}
	if f.Checking() {
		t.Error("the form still waits after the answer")
	}
	if st := statusOf(m); st.Text != text || st.Level != sharedcomponents.LevelError || st.Activity {
		t.Errorf("formStatus() = {%q, level %v, activity %v}, want {%q, LevelError, no dot}", st.Text, st.Level, st.Activity, text)
	}
	if drawn := ansi.Strip(m.RenderFooter(m.width)); !strings.Contains(drawn, text) {
		t.Errorf("the rendered footer %q does not draw %q", drawn, text)
	}
	for _, key := range underlined {
		if !f.validation.Invalid(key) {
			t.Errorf("the field %q is not marked invalid", key)
		}
	}
}

// nameUnderlined and extraUnderlined read the rendered form.
func nameUnderlined(t *testing.T, f *LaunchForm) bool {
	t.Helper()
	return strings.Contains(renderedInputLine(t, f, "Name"), curlyUnderline)
}

func extraUnderlined(t *testing.T, f *LaunchForm) bool {
	t.Helper()
	return strings.Contains(renderedInputLine(t, f, "Additional ports"), curlyUnderline)
}

// takenNameModel is the launch form of api:v1 on a fake engine holding usageMachine()
// (web, api, db, tmp, r1..r5), reading names through the REAL docker read: the engine
// is asked `ps -a -q --no-trunc` and one grouped `inspect`, never a `run`.
func takenNameModel(t *testing.T, engineName string, exposed ...string) (Model, *fakecli.Fake) {
	t.Helper()
	isolateEngineEnv(t)
	useEngineNamed(t, engineName)
	shape := engine.ShapeFor(engineName)
	fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
	useUsageRead(t, docker.ListContainerUsageContext)
	return launchingModel(t, exposed...), fake
}

// quietModel is a launch form on a fake engine that answers nothing: any engine start
// fails the test. The reads of the check are TestMain's (nothing taken) unless the test
// installs its own.
func quietModel(t *testing.T, exposed ...string) (Model, *fakecli.Fake) {
	t.Helper()
	isolateEngineEnv(t)
	useEngineNamed(t, engine.Docker)
	fake := installFakeTools(t, fakeScript{}, engine.Docker)
	return launchingModel(t, exposed...), fake
}

// ── Criterion 1: a name another container has ───────────────────────────────

func TestASubmitWithATakenNameUnderlinesNameAndSaysSo(t *testing.T) {
	forEachLaunchEngine(t, func(t *testing.T, engineName string) {
		m, fake := takenNameModel(t, engineName)
		m.launchForm.nameInput.SetValue("web")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		requireRefused(t, m, emitted, nameTakenWeb, nameKey)
		if !nameUnderlined(t, m.launchForm) {
			t.Errorf("the Name line is not underlined:\n%s", renderedInputLine(t, m.launchForm, "Name"))
		}
		if extraUnderlined(t, m.launchForm) || strings.Contains(m.launchForm.envInput.View(), curlyUnderline) {
			t.Error("a field other than Name is underlined")
		}

		// "without a create call": the engine was read (one ps, one inspect), never asked to run.
		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("the engine was read %d ps and %d inspect, want one of each", ps, inspect)
		}
		if runs := engineRuns(fake); runs != 0 {
			t.Errorf("the engine was asked to run %d times, want none: %+v", runs, fake.Invocations())
		}
	})
}

// A container that is not running still has its name: the check reads `ps -a`.
func TestAStoppedContainersNameIsTaken(t *testing.T) {
	forEachLaunchEngine(t, func(t *testing.T, engineName string) {
		m, _ := takenNameModel(t, engineName)
		m.launchForm.nameInput.SetValue("db") // the stopped one of usageMachine()

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		requireRefused(t, m, emitted, "Name 'db' is already used by another container", nameKey)
	})
}

// A free name goes through: one read, then the form hands its launch over unchanged.
func TestAFreeNameLaunchesAfterTheCheck(t *testing.T) {
	forEachLaunchEngine(t, func(t *testing.T, engineName string) {
		m, fake := takenNameModel(t, engineName)
		m.launchForm.nameInput.SetValue("web2")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		submit, ok := submitIn(emitted)
		if !ok {
			t.Fatalf("a free name did not produce LaunchFormSubmitMsg (footer %q)", statusOf(m).Text)
		}
		if submit.Opts.Name != "web2" || submit.Opts.Image != "api:v1" {
			t.Errorf("the launch is %+v, want image api:v1 named web2", submit.Opts)
		}
		if m.launchForm == nil || m.launchForm.Checking() {
			t.Error("the form must stay open, and stop waiting, until the launch starts")
		}
		if st := statusOf(m); st.Text != "" {
			t.Errorf("footer = %q after an accepted check, want none", st.Text)
		}
		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("the engine was read %d ps and %d inspect, want one of each", ps, inspect)
		}
		if runs := engineRuns(fake); runs != 0 {
			t.Errorf("the check started %d runs, want none: the launch is the model's", runs)
		}
	})
}

// ── Criterion 2: a host port something listens on ───────────────────────────

func TestATakenHostPortOfAnExposedRowUnderlinesIt(t *testing.T) {
	m, fake := quietModel(t, "80/tcp", "443/tcp")
	listeners := useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080)))
	m.launchForm.ports[0].hostPortInput.SetValue("8080")
	m.launchForm.ports[1].enabled = false // 443 is not asked: only the ticked rows are checked

	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, emitted := deliver(t, m, check)

	requireRefused(t, m, emitted, portTakenText, portKey(0))
	if !strings.Contains(portLine(t, m.launchForm, "80/tcp"), curlyUnderline) {
		t.Errorf("the 80/tcp row is not underlined:\n%q", portLine(t, m.launchForm, "80/tcp"))
	}
	if strings.Contains(portLine(t, m.launchForm, "443/tcp"), curlyUnderline) || nameUnderlined(t, m.launchForm) {
		t.Error("a field other than the faulty row is underlined")
	}
	if got := listeners.Load(); got != 1 {
		t.Errorf("the sockets were read %d times, want once", got)
	}
	if calls := fake.Invocations(); len(calls) != 0 {
		t.Errorf("the engine was started by a check of the ports alone: %+v", calls)
	}
}

func TestATakenAdditionalPortUnderlinesTheField(t *testing.T) {
	m, fake := quietModel(t)
	useListenersRead(t, holding(listening("tcp", "0.0.0.0", 8080)))
	m.launchForm.extraPortsInput.SetValue("9090:90, 8080:80")

	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, emitted := deliver(t, m, check)

	requireRefused(t, m, emitted, portTakenText, extraPortsKey)
	if !extraUnderlined(t, m.launchForm) {
		t.Errorf("Additional ports is not underlined: %q", renderedInputLine(t, m.launchForm, "Additional ports"))
	}
	if calls := fake.Invocations(); len(calls) != 0 {
		t.Errorf("the engine was started: %+v", calls)
	}
}

// One fault per field: two taken ports of the same field say one sentence; a taken port
// in a second field is the "(+1 more)" of the footer, as for every other validation.
func TestTwoTakenPortsCountPerFieldNotPerPort(t *testing.T) {
	t.Run("two ports of one field", func(t *testing.T) {
		m, _ := quietModel(t)
		useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080), listening("tcp", "127.0.0.1", 9090)))
		m.launchForm.extraPortsInput.SetValue("8080:80, 9090:90")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		requireRefused(t, m, emitted, portTakenText, extraPortsKey) // the first, with no "more"
	})
	t.Run("a port in each of two fields", func(t *testing.T) {
		m, _ := quietModel(t, "80/tcp")
		useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080), listening("tcp", "127.0.0.1", 9090)))
		m.launchForm.ports[0].hostPortInput.SetValue("8080")
		m.launchForm.extraPortsInput.SetValue("9090:90")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		// The first on screen is the EXPOSE row: its port is the one the sentence names.
		requireRefused(t, m, emitted, portTakenText+moreThanOneFault, portKey(0), extraPortsKey)
		if !strings.Contains(portLine(t, m.launchForm, "80/tcp"), curlyUnderline) || !extraUnderlined(t, m.launchForm) {
			t.Error("both faulty fields must be underlined")
		}
	})
}

// A range is checked port by port, up to a cap (maxCheckedRange, 256): the port the
// sentence names is the one that is held.
func TestARangeIsCheckedPortByPortUpToTheCap(t *testing.T) {
	t.Run("a port held inside the range", func(t *testing.T) {
		m, _ := quietModel(t)
		useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8002)))
		m.launchForm.extraPortsInput.SetValue("8000-8003:80-83")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		requireRefused(t, m, emitted, "Port 8002 is already in use on this machine", extraPortsKey)
	})
	t.Run("a range wider than the cap is left to the engine", func(t *testing.T) {
		m, _ := quietModel(t)
		listeners := useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8500)))
		m.launchForm.extraPortsInput.SetValue("8000-9000:80")

		m, cmd := pressLaunch(t, m)
		m, emitted := deliver(t, m, cmd)

		if _, ok := submitIn(emitted); !ok {
			t.Errorf("a 1001-port range was refused (footer %q), want it left to the engine", statusOf(m).Text)
		}
		if got := listeners.Load(); got != 0 {
			t.Errorf("the sockets were read %d times for a range nothing is matched against, want none", got)
		}
	})
}

// Which listener holds which binding: the rule of ports.InUse, seen through the form.
func TestWhichListenersTakeAHostPort(t *testing.T) {
	tests := []struct {
		name      string
		hostPort  string // of the EXPOSE row 80/tcp, "" to untick it
		extra     string
		listeners []ports.Listener
		taken     uint16 // 0: the launch goes through
	}{
		{"the same loopback address", "8080", "", []ports.Listener{listening("tcp", "127.0.0.1", 8080)}, 8080},
		{"every IPv4 address", "8080", "", []ports.Listener{listening("tcp", "0.0.0.0", 8080)}, 8080},
		{"[::], which a dual-stack server holds for IPv4 too", "8080", "", []ports.Listener{listening("tcp", "::", 8080)}, 8080},
		{"another address of the machine", "8080", "", []ports.Listener{listening("tcp", "192.168.1.5", 8080)}, 0},
		{"the IPv6 loopback only", "8080", "", []ports.Listener{listening("tcp", "::1", 8080)}, 0},
		{"a udp socket on a tcp port", "8080", "", []ports.Listener{listening("udp", "0.0.0.0", 8080)}, 0},
		{"another port", "8080", "", []ports.Listener{listening("tcp", "0.0.0.0", 8081)}, 0},
		{"an address of its own, every address asked", "", "0.0.0.0:8080:80", []ports.Listener{listening("tcp", "192.168.1.5", 8080)}, 8080},
		{"udp asked, udp held", "", "8080:80/udp", []ports.Listener{listening("udp", "0.0.0.0", 8080)}, 8080},
		{"udp asked, tcp held", "", "8080:80/udp", []ports.Listener{listening("tcp", "0.0.0.0", 8080)}, 0},
		{"the IPv6 loopback asked and held", "", "[::1]:8080:80", []ports.Listener{listening("tcp", "::1", 8080)}, 8080},
		{"the IPv6 loopback asked, the IPv4 one held", "", "[::1]:8080:80", []ports.Listener{listening("tcp", "127.0.0.1", 8080)}, 0},
		{"a mapped IPv4 address", "8080", "", []ports.Listener{listening("tcp", "::ffff:127.0.0.1", 8080)}, 8080},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := quietModel(t, "80/tcp")
			listeners := useListenersRead(t, holding(tt.listeners...))
			if tt.hostPort == "" {
				m.launchForm.ports[0].enabled = false
			} else {
				m.launchForm.ports[0].hostPortInput.SetValue(tt.hostPort)
			}
			m.launchForm.extraPortsInput.SetValue(tt.extra)

			m, check := pressLaunch(t, m)
			requireCheck(t, m, check)
			m, emitted := deliver(t, m, check)

			if got := listeners.Load(); got != 1 {
				t.Fatalf("the sockets were read %d times, want once", got)
			}
			if tt.taken == 0 {
				if _, ok := submitIn(emitted); !ok {
					t.Errorf("the launch was refused (%q), want it through", statusOf(m).Text)
				}
				return
			}
			requireRefused(t, m, emitted, fmt.Sprintf("Port %d is already in use on this machine", tt.taken))
		})
	}
}

// What is not published at a fixed host port is not checked: the engine picks it, or
// the protocol is not in the table. The check starts nothing and waits for nothing.
func TestAHostPortLeftToTheEngineIsNotChecked(t *testing.T) {
	for _, extra := range []string{"80", "127.0.0.1::80", "8080:80/sctp"} {
		t.Run(extra, func(t *testing.T) {
			m, _ := quietModel(t)
			useListenersRead(t, holding(listening("tcp", "0.0.0.0", 80), listening("tcp", "0.0.0.0", 8080)))
			m.launchForm.extraPortsInput.SetValue(extra)

			m, cmd := pressLaunch(t, m)
			m, emitted := deliver(t, m, cmd)

			if _, ok := submitIn(emitted); !ok {
				t.Errorf("%q was refused (%q), want it left to the engine", extra, statusOf(m).Text)
			}
		})
	}
}

// ── Both at once ────────────────────────────────────────────────────────────

// The name comes first on screen, so it is the sentence; the port is the "(+1 more)",
// and both fields are underlined.
func TestANameAndAPortBothTakenSayTheNameFirst(t *testing.T) {
	forEachLaunchEngine(t, func(t *testing.T, engineName string) {
		m, fake := takenNameModel(t, engineName)
		useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080)))
		m.launchForm.nameInput.SetValue("web")
		m.launchForm.extraPortsInput.SetValue("8080:80")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		m, emitted := deliver(t, m, check)

		requireRefused(t, m, emitted, nameTakenWeb+moreThanOneFault, nameKey, extraPortsKey)
		if !nameUnderlined(t, m.launchForm) || !extraUnderlined(t, m.launchForm) {
			t.Error("the name and the additional ports must both be underlined")
		}
		if runs := engineRuns(fake); runs != 0 {
			t.Errorf("the engine was asked to run %d times, want none", runs)
		}
	})
}

// ── A read that says nothing lets the engine decide ─────────────────────────

var errRead = errors.New("the read failed")

func TestAnUnreadableUsageOrTableLetsTheEngineDecide(t *testing.T) {
	tests := []struct {
		name         string
		usageErr     error
		listenersErr error
	}{
		{"the names cannot be read", errRead, nil},
		{"the sockets cannot be read", nil, errRead},
		{"neither can be read", errRead, errRead},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, fake := quietModel(t)
			usage := useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, tt.usageErr })
			listeners := useListenersRead(t, func(context.Context) ([]ports.Listener, error) {
				if tt.listenersErr != nil {
					return nil, tt.listenersErr
				}
				return []ports.Listener{listening("tcp", "0.0.0.0", 8080)}, nil
			})
			m.launchForm.nameInput.SetValue("web")
			m.launchForm.extraPortsInput.SetValue("9090:90")
			if tt.listenersErr == nil {
				m.launchForm.extraPortsInput.SetValue("8080:80") // held, but the usage is what failed
			}

			m, check := pressLaunch(t, m)
			requireCheck(t, m, check)
			m, emitted := deliver(t, m, check)

			if tt.listenersErr == nil {
				// The failed read of the names does not hide a port the table proves taken.
				requireRefused(t, m, emitted, portTakenText, extraPortsKey)
			} else {
				if _, ok := submitIn(emitted); !ok {
					t.Errorf("an unreadable read refused the launch (%q), want the engine to decide", statusOf(m).Text)
				}
				if st := statusOf(m); st.Text != "" {
					t.Errorf("footer = %q after an unreadable read, want nothing: the skip is logged, not shown", st.Text)
				}
			}
			if usage.Load() != 1 || listeners.Load() != 1 {
				t.Errorf("reads = %d names and %d sockets, want one of each (in parallel)", usage.Load(), listeners.Load())
			}
			if calls := fake.Invocations(); len(calls) != 0 {
				t.Errorf("the engine was started: %+v", calls)
			}
		})
	}
}

// A read that is not answered in time is given up, even one that ignores its context:
// the check never holds the form for longer than launchPreflightDeadline.
func TestAReadThatNeverAnswersIsGivenUpAtTheDeadline(t *testing.T) {
	testutil.FastTimers(t, &launchPreflightDeadline) // before anything builds the command
	m, _ := quietModel(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) {
		<-release
		return docker.ContainerUsage{}, nil
	})
	useListenersRead(t, func(context.Context) ([]ports.Listener, error) {
		<-release
		return []ports.Listener{listening("tcp", "0.0.0.0", 8080)}, nil
	})
	m.launchForm.nameInput.SetValue("web")
	m.launchForm.extraPortsInput.SetValue("8080:80")

	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	answered := make(chan []tea.Msg, 1)
	go func() { answered <- testutil.Msgs(check) }()
	var msgs []tea.Msg
	select {
	case msgs = <-answered:
	case <-time.After(3 * time.Second):
		t.Fatal("the check was still waiting for a read 3 s after a deadline of a millisecond")
	}

	emitted := []tea.Msg{}
	for _, msg := range msgs {
		var next tea.Cmd
		m, next = step(t, m, msg)
		emitted = append(emitted, testutil.Msgs(next)...)
	}
	if _, ok := submitIn(emitted); !ok {
		t.Errorf("a read that timed out refused the launch (%q), want the engine to decide", statusOf(m).Text)
	}
	if m.launchForm.Checking() {
		t.Error("the form still waits after the deadline")
	}
}

// The production deadline is the plan's (H3).
func TestTheCheckDeadlineIsFiveSeconds(t *testing.T) {
	if launchPreflightDeadline != 5*time.Second {
		t.Errorf("launchPreflightDeadline = %v, want 5s", launchPreflightDeadline)
	}
}

// ── A remote engine ─────────────────────────────────────────────────────────

// The table of this machine says nothing about the ports a remote engine binds: the
// ports are skipped, the name (read from the engine itself) is still checked.
func TestARemoteEngineSkipsThePortCheck(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		skipped bool
	}{
		{"DOCKER_HOST over tcp", map[string]string{"DOCKER_HOST": "tcp://h:2376"}, true},
		{"DOCKER_HOST over ssh", map[string]string{"DOCKER_HOST": "ssh://user@h"}, true},
		{"CONTAINER_HOST over ssh", map[string]string{"CONTAINER_HOST": "ssh://user@h"}, true},
		{"DOCKER_CONTEXT", map[string]string{"DOCKER_CONTEXT": "remote"}, true},
		{"CONTAINER_CONNECTION", map[string]string{"CONTAINER_CONNECTION": "remote"}, true},
		{"a unix socket is this machine", map[string]string{"DOCKER_HOST": "unix:///run/docker.sock"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := quietModel(t)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			names := useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, nil })
			listeners := useListenersRead(t, holding(listening("tcp", "0.0.0.0", 8080)))
			m.launchForm.nameInput.SetValue("web")
			m.launchForm.extraPortsInput.SetValue("8080:80")

			m, check := pressLaunch(t, m)
			requireCheck(t, m, check)
			m, emitted := deliver(t, m, check)

			if got := names.Load(); got != 1 {
				t.Errorf("the names were read %d times, want once whatever the engine is", got)
			}
			if tt.skipped {
				if got := listeners.Load(); got != 0 {
					t.Errorf("the sockets of this machine were read %d times for a remote engine, want none", got)
				}
				if _, ok := submitIn(emitted); !ok {
					t.Errorf("the launch was refused (%q) on the strength of this machine's sockets, want the remote engine to decide", statusOf(m).Text)
				}
				return
			}
			requireRefused(t, m, emitted, portTakenText, extraPortsKey)
		})
	}
}

// ── Nothing to check ────────────────────────────────────────────────────────

// No name, no explicit host port: no wait, no read, the launch is the submit it always was.
func TestNothingToCheckStartsWithoutAWait(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *LaunchForm)
	}{
		{"nothing typed", func(*LaunchForm) {}},
		{"a name of spaces", func(f *LaunchForm) { f.nameInput.SetValue("   ") }},
		{"a container port alone", func(f *LaunchForm) { f.extraPortsInput.SetValue("80") }},
		{"an engine-chosen host port", func(f *LaunchForm) { f.extraPortsInput.SetValue("127.0.0.1::80") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := quietModel(t)
			names := useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, nil })
			listeners := useListenersRead(t, holding())
			tt.setup(m.launchForm)

			m, cmd := pressLaunch(t, m)

			if m.launchForm.Checking() {
				t.Error("the form waits for a check that has nothing to read")
			}
			if _, ok := testutil.MsgOf[LaunchFormSubmitMsg](cmd); !ok {
				t.Errorf("enter did not submit at once (footer %q)", statusOf(m).Text)
			}
			if names.Load() != 0 || listeners.Load() != 0 {
				t.Errorf("reads = %d names and %d sockets, want none when there is nothing to check", names.Load(), listeners.Load())
			}
		})
	}
}

// An unticked EXPOSE row is not published, so its host port is not asked of anything.
func TestAnUntickedExposeRowIsNotChecked(t *testing.T) {
	m, _ := quietModel(t, "80/tcp")
	listeners := useListenersRead(t, holding(listening("tcp", "127.0.0.1", 80)))
	m.launchForm.ports[0].enabled = false

	m, cmd := pressLaunch(t, m)

	if _, ok := testutil.MsgOf[LaunchFormSubmitMsg](cmd); !ok || m.launchForm.Checking() {
		t.Errorf("an unticked row started a check (Checking %v)", m.launchForm.Checking())
	}
	if listeners.Load() != 0 {
		t.Error("the sockets were read for an unticked row")
	}
}

// ── The order of the steps ──────────────────────────────────────────────────

// The syntax is refused first, with no read: a dash, a host port that is not a number.
func TestTheSyntaxIsRefusedBeforeAnyRead(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *LaunchForm)
		want  string
	}{
		{"a name that starts with a dash", func(f *LaunchForm) { f.nameInput.SetValue("-web") }, "Name cannot start with a dash"},
		{"a host port that is not a number", func(f *LaunchForm) {
			f.nameInput.SetValue("web")
			f.ports[0].hostPortInput.SetValue("80a0")
		}, "Host port for 80/tcp must be a number between 1 and 65535"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := quietModel(t, "80/tcp")
			names := useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, nil })
			listeners := useListenersRead(t, holding())
			tt.setup(m.launchForm)

			m, cmd := pressLaunch(t, m)

			if cmd != nil || m.launchForm.Checking() {
				t.Errorf("a form with an invalid syntax started a check (command %v, Checking %v)", cmd != nil, m.launchForm.Checking())
			}
			if st := statusOf(m); st.Text != tt.want || st.Level != sharedcomponents.LevelError {
				t.Errorf("formStatus() = {%q, level %v}, want {%q, LevelError}", st.Text, st.Level, tt.want)
			}
			if names.Load() != 0 || listeners.Load() != 0 {
				t.Errorf("reads = %d names and %d sockets before the syntax was valid, want none", names.Load(), listeners.Load())
			}
		})
	}
}

// The check comes BEFORE the OC-20 and OC-21 modals: there is no point asking to confirm
// a mount of /etc or the host network for a launch that is going to be refused. A free
// name opens the modal, as before.
func TestTheCheckComesBeforeTheConfirmationModals(t *testing.T) {
	forEachLaunchEngine(t, func(t *testing.T, engineName string) {
		usage := machineUsage(t, engineName)

		t.Run("a sensitive mount", func(t *testing.T) {
			isolateEngineEnv(t)
			useUsageRead(t, fixedUsage(usage))
			r := newMountRig(t, engineName)
			r.m.launchForm.nameInput.SetValue("web")

			r.launch(t, "/etc:/host-etc:ro")

			if r.m.mountModal != nil {
				t.Fatalf("a modal opened for a launch whose name is taken:\n%s", r.screen())
			}
			if r.m.launchForm == nil || !r.m.launchForm.validation.Invalid(nameKey) {
				t.Fatalf("the form is not open with the Name marked:\n%s", r.screen())
			}
			if got := r.m.formStatus().Text; got != nameTakenWeb {
				t.Errorf("footer = %q, want %q", got, nameTakenWeb)
			}
			if runs := r.runs(); len(runs) != 0 {
				t.Errorf("the engine was started: %v", runs)
			}

			r.m.launchForm.nameInput.SetValue("web2")
			r.press(t, "enter")
			if r.m.mountModal == nil {
				t.Errorf("a free name did not open the modal of the sensitive mount:\n%s", r.screen())
			}
			if runs := r.runs(); len(runs) != 0 {
				t.Errorf("the engine was started before the confirmation: %v", runs)
			}
		})

		t.Run("the host network", func(t *testing.T) {
			isolateEngineEnv(t)
			useUsageRead(t, fixedUsage(usage))
			r := newNetworkRig(t, engineName, "bridge", "host")
			r.m.launchForm.nameInput.SetValue("web")
			r.selectNetwork(t, "host")

			r.submit(t)

			if hostModalShown(r.screen()) {
				t.Fatalf("the host-network modal opened for a launch whose name is taken:\n%s", r.screen())
			}
			if !r.m.launchForm.validation.Invalid(nameKey) {
				t.Errorf("the Name is not marked:\n%s", r.screen())
			}
			r.m.launchForm.nameInput.SetValue("web2")
			r.press(t, "enter")
			if !hostModalShown(r.screen()) {
				t.Errorf("a free name did not open the host-network modal:\n%s", r.screen())
			}
		})
	})
}

// ── Editing after a refusal ─────────────────────────────────────────────────

// Rule 140: after a refused submit every change revalidates, against the reading that
// refused, and asks nothing again: web2 clears the mark, web brings it back.
func TestEditingTheNameClearsTheMarkAndTypingItBackRestoresIt(t *testing.T) {
	m, _ := takenNameModel(t, engine.Docker)
	names := useUsageRead(t, docker.ListContainerUsageContext)
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, emitted := deliver(t, m, check)
	requireRefused(t, m, emitted, nameTakenWeb, nameKey)

	focusLaunchField(m.launchForm, 0)
	m.launchForm.nameInput.CursorEnd()
	m = feed(t, m, testutil.Type("2")...)
	if m.launchForm.nameInput.Value() != "web2" {
		t.Fatalf("setup: Name = %q after typing, want web2", m.launchForm.nameInput.Value())
	}
	if m.launchForm.validation.Invalid(nameKey) || nameUnderlined(t, m.launchForm) {
		t.Error("the mark stayed on a name that is no longer taken")
	}
	if st := statusOf(m); st.Text != "" {
		t.Errorf("footer = %q after the edit, want none", st.Text)
	}

	m = feed(t, m, testutil.Key("backspace"))
	if m.launchForm.nameInput.Value() != "web" {
		t.Fatalf("setup: Name = %q after backspace, want web", m.launchForm.nameInput.Value())
	}
	if !m.launchForm.validation.Invalid(nameKey) || !nameUnderlined(t, m.launchForm) {
		t.Error("typing the taken name back did not mark it again")
	}
	if st := statusOf(m); st.Text != nameTakenWeb || st.Level != sharedcomponents.LevelError {
		t.Errorf("footer = {%q, %v}, want {%q, Error}", st.Text, st.Level, nameTakenWeb)
	}
	if got := names.Load(); got != 1 {
		t.Errorf("the names were read %d times across the edits, want the one reading that refused", got)
	}
}

// Same for a host port: another port clears the mark, the held one brings it back.
func TestEditingAHostPortClearsTheMark(t *testing.T) {
	m, _ := quietModel(t, "80/tcp")
	listeners := useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080)))
	m.launchForm.ports[0].hostPortInput.SetValue("8080")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, emitted := deliver(t, m, check)
	requireRefused(t, m, emitted, portTakenText, portKey(0))

	focusLaunchField(m.launchForm, m.launchForm.firstPortField())
	m.launchForm.ports[0].hostPortInput.CursorEnd()
	m = feed(t, m, testutil.Key("backspace"))
	m = feed(t, m, testutil.Type("1")...) // 8081
	if got := m.launchForm.ports[0].hostPortInput.Value(); got != "8081" {
		t.Fatalf("setup: host port = %q, want 8081", got)
	}
	if m.launchForm.validation.Invalid(portKey(0)) || statusOf(m).Text != "" {
		t.Errorf("the mark or the footer (%q) stayed on a port nobody holds", statusOf(m).Text)
	}
	m = feed(t, m, testutil.Key("backspace"))
	m = feed(t, m, testutil.Type("0")...) // 8080
	if !m.launchForm.validation.Invalid(portKey(0)) || statusOf(m).Text != portTakenText {
		t.Errorf("the held port typed back is not marked again (footer %q)", statusOf(m).Text)
	}
	if got := listeners.Load(); got != 1 {
		t.Errorf("the sockets were read %d times across the edits, want one", got)
	}
}

// The next submit forgets the reading and asks again: a name freed in between (deleted in
// :containers while the form was open) is not held against the user.
func TestTheNextSubmitReadsAgain(t *testing.T) {
	usage := machineUsage(t, engine.Docker)
	m, _ := quietModel(t)
	reads := 0
	names := useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) {
		reads++
		if reads == 1 {
			return usage, nil // web is there
		}
		return docker.ContainerUsage{}, nil // it was deleted since
	})
	m.launchForm.nameInput.SetValue("web")

	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, emitted := deliver(t, m, check)
	requireRefused(t, m, emitted, nameTakenWeb, nameKey)

	m, check = pressLaunch(t, m)
	requireCheck(t, m, check)
	m, emitted = deliver(t, m, check)

	if _, ok := submitIn(emitted); !ok {
		t.Errorf("the second submit was refused (%q) on the strength of the first reading", statusOf(m).Text)
	}
	if got := names.Load(); got != 2 {
		t.Errorf("the names were read %d times for two submits, want two", got)
	}
	if m.launchForm.validation.Invalid(nameKey) {
		t.Error("the Name is still marked after a check that found it free")
	}
}

// ── While the form waits ────────────────────────────────────────────────────

func TestTheCheckShowsTheDotAndOnlyEsc(t *testing.T) {
	m, _ := quietModel(t)
	useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, nil })
	m.launchForm.nameInput.SetValue("web")
	full := testutil.ShortcutKeys(m.GetShortcuts())

	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)

	if st := statusOf(m); st.Text != checkingText || !st.Activity || st.Level != sharedcomponents.LevelInfo {
		t.Errorf("formStatus() = {%q, level %v, activity %v}, want {%q, Info, the dot}", st.Text, st.Level, st.Activity, checkingText)
	}
	if drawn := ansi.Strip(m.RenderFooter(m.width)); !strings.Contains(drawn, checkingText) {
		t.Errorf("the rendered footer %q does not say %q", drawn, checkingText)
	}
	if !m.WantsBlink() {
		t.Error("the view does not ask for the blink phase: the dot would stay fixed")
	}
	shortcuts := m.GetShortcuts()
	if keys := testutil.ShortcutKeys(shortcuts); len(keys) != 1 || keys[0] != "esc" || shortcuts[0].Description != "Cancel" {
		t.Errorf("shortcuts while waiting = %+v, want the one Cancel on esc", shortcuts)
	}
	if testutil.ShortcutDisabled(shortcuts, "esc") {
		t.Error("esc is greyed while it is the one key that works")
	}

	m, emitted := deliver(t, m, check)
	if _, ok := submitIn(emitted); !ok {
		t.Fatal("setup: the check of a free name did not submit")
	}
	if m.WantsBlink() || statusOf(m).Activity {
		t.Error("the dot is still on after the answer")
	}
	if keys := testutil.ShortcutKeys(m.GetShortcuts()); !equal(keys, full) {
		t.Errorf("shortcuts after the answer = %q, want the form's own again, %q", keys, full)
	}
}

// Esc cancels the check, not the form; the answer that arrives late is dropped.
func TestEscDuringTheCheckDropsItsAnswer(t *testing.T) {
	m, fake := takenNameModel(t, engine.Docker)
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)

	m, cmd := step(t, m, testutil.Key("esc"))

	if _, closed := testutil.MsgOf[LaunchFormCancelMsg](cmd); closed || m.launchForm == nil {
		t.Fatal("esc during the check closed the form, want it to cancel the check only")
	}
	if m.launchForm.Checking() || statusOf(m).Text != "" {
		t.Errorf("after esc: Checking %v, footer %q, want neither", m.launchForm.Checking(), statusOf(m).Text)
	}
	m, emitted := deliver(t, m, check) // the answer of the check that was cancelled
	if _, ok := submitIn(emitted); ok {
		t.Error("a cancelled check submitted a launch")
	}
	if m.launchForm.validation.Invalid(nameKey) || nameUnderlined(t, m.launchForm) || statusOf(m).Text != "" {
		t.Errorf("a cancelled check marked the form (footer %q)", statusOf(m).Text)
	}
	if runs := engineRuns(fake); runs != 0 {
		t.Errorf("the engine was asked to run %d times", runs)
	}

	// And esc is the form's own again afterwards.
	_, cmd = step(t, m, testutil.Key("esc"))
	if _, ok := testutil.MsgOf[LaunchFormCancelMsg](cmd); !ok {
		t.Error("esc, with no check running, no longer closes the form")
	}
}

// Keys are swallowed while the form waits: a letter changes nothing, enter does not
// start a second check, the cursor does not move, ctrl+y copies nothing.
func TestKeysDuringTheCheckAreSwallowed(t *testing.T) {
	m, _ := quietModel(t)
	names := useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, nil })
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	field := m.launchForm.focusedField

	for _, msg := range append(testutil.Type("x"), testutil.Key("enter"), testutil.Key("down"), testutil.Key("up"),
		testutil.Key("space"), testutil.Key("ctrl+y"), testutil.Key("left"), testutil.Key("backspace")) {
		var cmd tea.Cmd
		m, cmd = step(t, m, msg)
		if msgs := testutil.Msgs(cmd); len(msgs) != 0 {
			t.Errorf("%v while waiting produced %v, want nothing", msg, msgs)
		}
	}
	if got := m.launchForm.nameInput.Value(); got != "web" {
		t.Errorf("Name = %q after keys during the check, want web", got)
	}
	if m.launchForm.focusedField != field || !m.launchForm.Checking() {
		t.Errorf("focus %d, Checking %v after the keys, want %d and still waiting", m.launchForm.focusedField, m.launchForm.Checking(), field)
	}
	if got := names.Load(); got != 0 {
		t.Errorf("the keys made the check run %d times (it has not been run yet by the test)", got)
	}

	m, emitted := deliver(t, m, check)
	if _, ok := submitIn(emitted); !ok {
		t.Error("the answer, once delivered, did not submit")
	}
	if got := names.Load(); got != 1 {
		t.Errorf("the names were read %d times, want exactly one for the one submit", got)
	}
}

func TestAPasteDuringTheCheckIsDropped(t *testing.T) {
	m, _ := quietModel(t)
	useUsageRead(t, func(context.Context) (docker.ContainerUsage, error) { return docker.ContainerUsage{}, nil })
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	focusLaunchField(m.launchForm, 0)

	m, cmd := step(t, m, testutil.Paste("-pasted"))

	if got := m.launchForm.nameInput.Value(); got != "web" {
		t.Errorf("Name = %q after a paste during the check, want web", got)
	}
	if msgs := testutil.Msgs(cmd); len(msgs) != 0 {
		t.Errorf("a paste during the check produced %v", msgs)
	}
}

// An answer that is not the one this check waits for is ignored: another sequence number,
// or no check running (the form was closed, or the check cancelled).
func TestAStaleAnswerIsIgnored(t *testing.T) {
	usage := machineUsage(t, engine.Docker)
	m, _ := quietModel(t)
	useUsageRead(t, fixedUsage(usage))
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	msgs := testutil.Msgs(check)
	if len(msgs) != 1 {
		t.Fatalf("the check produced %d messages, want one LaunchPreflightMsg", len(msgs))
	}
	answer, ok := msgs[0].(LaunchPreflightMsg)
	if !ok {
		t.Fatalf("the check produced a %T, want LaunchPreflightMsg", msgs[0])
	}

	stale := answer
	stale.Seq += 100
	m, cmd := step(t, m, stale)
	if !m.launchForm.Checking() || m.launchForm.validation.Invalid(nameKey) || len(testutil.Msgs(cmd)) != 0 {
		t.Fatal("an answer of another check was applied")
	}

	m, cmd = step(t, m, answer)
	if m.launchForm.Checking() || !m.launchForm.validation.Invalid(nameKey) {
		t.Errorf("the right answer was not applied (Checking %v, footer %q)", m.launchForm.Checking(), statusOf(m).Text)
	}
	_ = cmd

	// The same answer a second time, with no check running: nothing happens.
	again, cmd := step(t, m, answer)
	if len(testutil.Msgs(cmd)) != 0 || again.launchForm.Checking() {
		t.Error("an answer with no check running did something")
	}
}

// An answer that arrives after the form was closed finds no form, and does nothing.
func TestAnAnswerAfterTheFormWasClosedChangesNothing(t *testing.T) {
	usage := machineUsage(t, engine.Docker)
	m, _ := quietModel(t)
	useUsageRead(t, fixedUsage(usage))
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, _ = step(t, m, testutil.Key("esc")) // the check
	m, closing := step(t, m, testutil.Key("esc"))
	m, _ = deliver(t, m, closing) // the form
	if m.launchForm != nil {
		t.Fatal("setup: the form is still open after two esc")
	}

	m, emitted := deliver(t, m, check)

	if m.launchForm != nil || len(emitted) != 0 {
		t.Errorf("a late answer reopened or submitted something: form %v, messages %v", m.launchForm != nil, emitted)
	}
}

// ── Rule 110 ────────────────────────────────────────────────────────────────

// Update reads nothing: enter returns the command, and only running it reads.
func TestUpdateReadsNothing(t *testing.T) {
	m, fake := takenNameModel(t, engine.Docker)
	names := useUsageRead(t, docker.ListContainerUsageContext)
	listeners := useListenersRead(t, holding())
	m.launchForm.nameInput.SetValue("web")
	m.launchForm.extraPortsInput.SetValue("8080:80")

	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)

	if names.Load() != 0 || listeners.Load() != 0 || len(fake.Invocations()) != 0 {
		t.Fatalf("Update read %d names, %d sockets and started %d engine calls, want nothing: only the command may", names.Load(), listeners.Load(), len(fake.Invocations()))
	}
	testutil.Msgs(check)
	if names.Load() != 1 || listeners.Load() != 1 {
		t.Errorf("running the command read %d names and %d sockets, want one of each", names.Load(), listeners.Load())
	}
}

// The command only reads: until its answer is delivered to Update the form is still
// waiting and shows no fault. A command that wrote the result into the form would show it
// here (and would race with View, Rule 110).
func TestTheCheckCommandLeavesTheFormAloneUntilItsAnswerIsDelivered(t *testing.T) {
	m, _ := takenNameModel(t, engine.Docker)
	m.launchForm.nameInput.SetValue("web")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)

	msgs := testutil.Msgs(check) // run, not delivered

	if !m.launchForm.Checking() || m.launchForm.validation.Invalid(nameKey) {
		t.Error("the command changed the form before Update saw its answer")
	}
	if st := statusOf(m); st.Text != checkingText {
		t.Errorf("footer = %q before delivery, want %q", st.Text, checkingText)
	}
	for _, msg := range msgs {
		m, _ = step(t, m, msg)
	}
	if m.launchForm.Checking() || !m.launchForm.validation.Invalid(nameKey) {
		t.Error("delivering the answer did not apply it")
	}
}

// launchPreflightCmd is a function of plain values: it cannot reach the form or the
// model to write into them. (The race detector, which this run does not use, is the
// other half.)
func TestThePreflightCommandIsAFunctionOfPlainValues(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "launch_preflight.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parsing launch_preflight.go: %v", err)
	}
	found := false
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "launchPreflightCmd" {
			continue
		}
		found = true
		if fn.Recv != nil {
			t.Error("launchPreflightCmd is a method: it could write into its receiver from the command")
		}
		for _, p := range fn.Type.Params.List {
			if id, ok := p.Type.(*ast.Ident); !ok || (id.Name != "int" && id.Name != "bool") {
				t.Errorf("launchPreflightCmd takes a %v, want plain ints and bools only", p.Type)
			}
		}
	}
	if !found {
		t.Error("launch_preflight.go declares no launchPreflightCmd")
	}
}

// ── The same words as the engine's refusal ──────────────────────────────────

// Criterion 3 says "the same fixed sentence": one function, used by the form and by the
// refusal of the engine.
func TestTheFormAndTheEngineSayTheSameSentence(t *testing.T) {
	m, _ := takenNameModel(t, engine.Docker)
	useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080)))
	m.launchForm.nameInput.SetValue("web")
	m.launchForm.extraPortsInput.SetValue("8080:80")
	m, check := pressLaunch(t, m)
	requireCheck(t, m, check)
	m, _ = deliver(t, m, check)

	want := docker.NameTakenMessage("web") + moreThanOneFault
	if got := statusOf(m).Text; got != want {
		t.Errorf("footer = %q, want docker.NameTakenMessage(\"web\") and the other fault: %q", got, want)
	}
	m.launchForm.nameInput.SetValue("web2")
	m.launchForm.revalidate()
	if got, want := statusOf(m).Text, docker.PortTakenMessage(8080); got != want {
		t.Errorf("footer = %q, want docker.PortTakenMessage(8080) = %q", got, want)
	}
}

// ── The wiring of production ────────────────────────────────────────────────

// The reads are replaced for every test (TestMain), so nothing else would notice a form
// that stopped reading the engine or the sockets: this pins the real wiring, as
// TestDetectToolsIsScanDetectInProduction does for the router.
func TestTheLaunchSeamsAreTheProductionReaders(t *testing.T) {
	if got, want := reflect.ValueOf(productionLaunchReads.usage).Pointer(), reflect.ValueOf(docker.ListContainerUsageContext).Pointer(); got != want {
		t.Error("production launchUsageRead is not docker.ListContainerUsageContext: the form would not read the names of the engine")
	}
	if got, want := reflect.ValueOf(productionLaunchReads.listeners).Pointer(), reflect.ValueOf(ports.Listeners).Pointer(); got != want {
		t.Error("production launchListenersRead is not ports.Listeners: the form would not read this machine's sockets")
	}
	// And TestMain did replace them: no test reaches the engine or the sockets by accident.
	if reflect.ValueOf(launchUsageRead).Pointer() == reflect.ValueOf(docker.ListContainerUsageContext).Pointer() {
		t.Error("launchUsageRead is still docker.ListContainerUsageContext in the tests: TestMain must neutralise it")
	}
	if reflect.ValueOf(launchListenersRead).Pointer() == reflect.ValueOf(ports.Listeners).Pointer() {
		t.Error("launchListenersRead is still ports.Listeners in the tests: TestMain must neutralise it")
	}
}

// ── S9 and the help ─────────────────────────────────────────────────────────

// The check carries a name and ports and no environment value: SECRET=canary typed in the
// form is on none of the surfaces the check touches (the message, the log, the footer, the
// files, the argv and the environment of the engine calls).
func TestASecretTypedInTheFormIsNotInTheCheck(t *testing.T) {
	forEachLaunchEngine(t, func(t *testing.T, engineName string) {
		home, homeFiles := canary.Home(t)
		canary.AssertWired(t, home, homeFiles)
		logs := canary.CaptureLog(t, "DevDesk log")
		m, fake := takenNameModel(t, engineName, "80/tcp")
		useListenersRead(t, holding(listening("tcp", "127.0.0.1", 8080)))
		m = typeCanary(t, m)
		canary.AssertPresent(t, canary.Text("Environment input", m.launchForm.envInput.Value))
		m.launchForm.nameInput.SetValue("web")
		m.launchForm.ports[0].hostPortInput.SetValue("8080")

		m, check := pressLaunch(t, m)
		requireCheck(t, m, check)
		var answers []string
		var emitted []tea.Msg
		for _, msg := range testutil.Msgs(check) {
			answers = append(answers, fmt.Sprintf("%+v %#v", msg, msg))
			var next tea.Cmd
			m, next = step(t, m, msg)
			emitted = append(emitted, testutil.Msgs(next)...)
		}
		requireRefused(t, m, emitted, nameTakenWeb+moreThanOneFault, nameKey, portKey(0))

		current := &m
		var surfaces canary.Surfaces
		surfaces.Add(homeFiles, logs, canary.Environ("DevDesk process environment"),
			canary.Lines("the answer of the check", func() []string { return answers }),
			canary.Lines("argv and environment of the engine calls", func() []string {
				var lines []string
				for _, inv := range fake.Invocations() {
					lines = append(lines, strings.Join(inv.Args, " "))
					lines = append(lines, inv.Env...)
				}
				return lines
			}),
			canary.Text("form footer status", func() string { return current.launchForm.ValidationStatus().Text }),
		)
		surfaces.Add(viewSurfaces("after the refused check", func() Model { return *current }, false)...)
		surfaces.AssertAbsent(t)
	})
}

// Rule 114: the help of the view says what the form does with a name and a host port. The
// waiting sentence is proposed wording (H5 of the plan); the help and the footer change
// together.
func TestTheHelpSaysTheLaunchFormChecksTheNameAndThePorts(t *testing.T) {
	var launchForm string
	for _, section := range newTestModel(t).GetHelpContent().Sections {
		if section.Title == "Launch Form" {
			launchForm = section.Body
		}
	}
	if launchForm == "" {
		t.Fatal("the help has no Launch Form section")
	}
	for _, want := range []string{checkingText, "already used by another container", "already in use on this machine"} {
		if !strings.Contains(launchForm, want) {
			t.Errorf("the Launch Form section of the help does not say %q", want)
		}
	}
}
