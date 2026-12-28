package cluster

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Prerequisites of a cluster creation (OC-61a): can this machine create a cluster, and if not,
// what stands in the way. Assess is the pure judgement, CheckPrerequisites adds the one call to
// the tool, and CreateAvailability is the one computation of `N` that the header and the handler
// of a view read (Rule 130). No sentence here names the tool (guard G10): the Clusters page of
// the documentation does.

// Problem is what stands between this machine and a cluster: the first one in Assess's order.
type Problem int

const (
	ProblemNone               Problem = iota
	ProblemBackend                    // kubernetes.backend is not a known value
	ProblemNotLinked                  // the build carries no backend (or it could not be opened)
	ProblemEngineNotSupported         // the configured engine cannot be used for clusters
	ProblemPlatform                   // the platform is not one the backend runs on
	ProblemToolNotFound               // no tool on PATH
	ProblemToolUnanswered             // Detect failed otherwise: it blocks nothing
)

// String is the log words of the problem, never the tool's name.
func (p Problem) String() string {
	switch p {
	case ProblemBackend:
		return "backend"
	case ProblemNotLinked:
		return "not linked"
	case ProblemEngineNotSupported:
		return "engine not supported"
	case ProblemPlatform:
		return "platform"
	case ProblemToolNotFound:
		return "tool not found"
	case ProblemToolUnanswered:
		return "tool unanswered"
	}
	return "none"
}

// UI text, US English, fixed, never a word of the tool. The sentence of a missing tool is
// MsgToolNotFound.
const (
	// ReasonPlatform is tied to the platforms the backend declares by a test of the backend.
	ReasonPlatform = "Clusters are supported on Linux, WSL2 and Windows for now"
	// ReasonWindowsContainers is the sentence of a Docker engine that runs Windows containers: the nodes
	// are Linux containers (OC-87h).
	ReasonWindowsContainers = "Docker is in Windows containers mode — switch Docker Desktop to Linux containers"
	ReasonNotLinked         = "This build of DevDesk has no cluster backend"
	ReasonCreateNotOffered  = "Creating a cluster is not available yet"
	// ReasonDeleteNotOffered greys `D` for a backend that does not declare OpDelete (OC-65a).
	ReasonDeleteNotOffered = "Deleting a cluster is not available yet"
	NoticeVersionUntested  = "The cluster tool version is not among the tested versions — everything stays available"
	NoticeToolUnanswered   = "The cluster tool did not answer when asked for its version — check logs"

	// ToolHeaderKey is the key of the header entry that shows ToolVersionWordings.
	ToolHeaderKey = "Tool"
)

// NoticeLevel is the level of a Notice; a view maps it to its footer level.
type NoticeLevel int

const (
	NoticeNone NoticeLevel = iota
	NoticeInfo
	NoticeError
)

// Notice is the status line a view derives from the prerequisites. It has no timer (Rule 128):
// it is a state, drawn on every frame.
type Notice struct {
	Text  string
	Level NoticeLevel
}

// Facts is what Assess judges; CheckPrerequisites gathers it.
type Facts struct {
	Platform  Platform
	Engine    string       // the engine in use ("docker", "podman"); "" when it is not known
	OpenErr   error        // from Open; Caps is ignored when it is set
	Caps      Capabilities // of the backend that opened
	Detected  bool         // Detect was called
	Tool      Tool
	DetectErr error
	Host      HostFacts // what the engine said of this machine; the zero value when it was not read
}

// Prerequisites is the verdict. It is computed once, in a Cmd, and kept in shared.State. The zero
// value blocks nothing.
type Prerequisites struct {
	Platform Platform
	Caps     Capabilities
	Tool     Tool
	Host     HostFacts // kept even when the tool is mute: the engine answered on its own
	Problem  Problem

	// create is what stands in the way of a creation on a rootless Podman (OC-61b1). It is not a Problem:
	// the list is still read and `D` and `Y` stay lit. See CreateReason.
	create createBlock

	reason  string // the sentence, set for a problem that blocks
	logText string // LogText of the error that decided, when it is worth a log line
}

// Assess judges the facts. One reason, in a fixed order: kubernetes.backend, backend not linked,
// engine refused at the opening, platform, an engine the platform does not run (Podman on Windows), an
// engine that runs Windows containers, engine refused by Detect, tool absent, tool mute, then
// an untested version (which is no problem). Detected is ignored on a platform that is refused.
func Assess(f Facts) Prerequisites {
	p := Prerequisites{Platform: f.Platform, Host: f.Host}
	// The verdict keeps its own copy of the list: the caller's slice is its to change.
	p.Host.Controllers = slices.Clone(f.Host.Controllers)
	if f.OpenErr != nil {
		return p.openFailed(f.OpenErr)
	}
	p.Caps = f.Caps
	// Judged whatever the tool says: the engine answered on its own, and a tool that is mute or untested
	// does not lift a limit of the machine.
	p.create = assessRootless(f.Caps, p.Host)
	if !f.Caps.RunsOn(f.Platform) {
		return p.blocked(ProblemPlatform, ReasonPlatform)
	}
	if !f.Caps.EngineAllowedOn(f.Platform, f.Engine) {
		return p.blocked(ProblemEngineNotSupported, EngineNotOnPlatformMessage(f.Engine, f.Platform, f.Caps.PlatformEngines[f.Platform]))
	}
	if f.Host.ContainerOS == ContainerOSWindows {
		return p.blocked(ProblemEngineNotSupported, ReasonWindowsContainers)
	}
	if !f.Detected {
		return p
	}
	if f.DetectErr != nil {
		return p.detectFailed(f.DetectErr)
	}
	p.Tool = f.Tool
	return p
}

func (p Prerequisites) blocked(problem Problem, reason string) Prerequisites {
	p.Problem, p.reason = problem, reason
	return p
}

// openFailed classifies the error of Open. An error that is none of the known ones is a backend
// that could not be opened: it blocks with the generic sentence, and the cause is logged.
func (p Prerequisites) openFailed(err error) Prerequisites {
	var backend *BackendError
	switch {
	case errors.As(err, &backend):
		return p.blocked(ProblemBackend, backend.Error())
	case errors.Is(err, ErrBackendNotLinked):
		return p.blocked(ProblemNotLinked, ReasonNotLinked)
	case errors.Is(err, ErrInvalidEngine), ClassOf(err) == ClassEngineNotSupported:
		return p.blocked(ProblemEngineNotSupported, MsgEngineNotSupported)
	}
	reason := UserMessage(err)
	if reason == "" { // a bare cancellation has no sentence: a blocking problem always has one
		reason = MsgFailed
	}
	p = p.blocked(ProblemNotLinked, reason)
	p.logText = LogText(err)
	return p
}

// detectFailed classifies the error of Detect: a missing tool and an engine the tool cannot use
// block; anything else is a tool that did not answer, which does not (not knowing is not
// knowing it is a no).
func (p Prerequisites) detectFailed(err error) Prerequisites {
	switch ClassOf(err) {
	case ClassToolNotFound:
		return p.blocked(ProblemToolNotFound, MsgToolNotFound)
	case ClassEngineNotSupported:
		return p.blocked(ProblemEngineNotSupported, MsgEngineNotSupported)
	}
	p.Problem = ProblemToolUnanswered
	p.logText = LogText(err)
	return p
}

// CheckPrerequisites judges the backend and the platform, then asks the tool for its path and
// version only when nothing blocks before it. It does no other I/O than Detect and starts or
// changes nothing. A failure of Detect is a verdict, not an error: the one error returned is the
// bare cancellation of ctx, and the caller drops the answer. A deadline is a ClassTimeout of
// Detect, so ProblemToolUnanswered. b may be nil when openErr is set.
//
// engineName is the engine in use, "" when it is not known: a platform that limits its engines refuses
// the wrong one before anything is asked (OC-87h).
//
// readHost (nil: no read) asks the engine what it says of this machine (OC-61b3). It runs once, after
// Detect, with the same ctx and only when nothing blocks: a refused platform or an absent tool needs no
// facts. A failure of it, a deadline included, is no verdict: Host stays the zero value, nothing is
// blocked, and whatever it returned beside the error is dropped. Its bare cancellation is the one
// error, as for Detect.
func CheckPrerequisites(ctx context.Context, platform Platform, engineName string, b Backend, openErr error,
	readHost func(context.Context) (HostFacts, error)) (Prerequisites, error) {
	f := Facts{Platform: platform, Engine: engineName, OpenErr: openErr}
	if openErr == nil {
		if b == nil {
			f.OpenErr = ErrBackendNotLinked
		} else {
			f.Caps = b.Capabilities()
		}
	}
	if before := Assess(f); before.Blocks() {
		return before, nil
	}

	tool, err := b.Detect(ctx)
	if err != nil {
		var classified *Error
		if errors.Is(err, context.Canceled) && !errors.As(err, &classified) {
			return Prerequisites{}, err
		}
		f.DetectErr = err
	}
	f.Detected, f.Tool = true, tool
	if readHost != nil && !Assess(f).Blocks() {
		host, err := readHost(ctx)
		var classified *Error
		if errors.Is(err, context.Canceled) && !errors.As(err, &classified) {
			return Prerequisites{}, err
		}
		if err == nil {
			f.Host = host
		}
	}
	return Assess(f), nil
}

// Blocks reports whether something stands in the way of a creation. A tool that did not answer
// does not.
func (p Prerequisites) Blocks() bool {
	return p.Problem != ProblemNone && p.Problem != ProblemToolUnanswered
}

// Reason is the sentence that says why a creation is not possible; empty when nothing blocks.
func (p Prerequisites) Reason() string {
	if !p.Blocks() {
		return ""
	}
	return p.reason
}

// Notice is the status line of the view: an Error for a problem that blocks or a tool that did
// not answer, an Info for a version that was not tested, nothing otherwise.
func (p Prerequisites) Notice() Notice {
	switch {
	case p.Blocks():
		return Notice{Text: p.reason, Level: NoticeError}
	case p.Problem == ProblemToolUnanswered:
		return Notice{Text: NoticeToolUnanswered, Level: NoticeError}
	case p.Tool.Path != "" && !p.Tool.Tested(p.Caps):
		return Notice{Text: NoticeVersionUntested, Level: NoticeInfo}
	}
	return Notice{}
}

// ToolLine is the tool as the creation form says it: "<path> <version>", "<path> (version
// unknown)", or "" when no tool was found. The path is data: a view draws it as untrusted text.
func (p Prerequisites) ToolLine() string {
	switch {
	case p.Tool.Path == "":
		return ""
	case p.Tool.Version == "":
		return p.Tool.Path + " (version unknown)"
	}
	return p.Tool.Path + " " + p.Tool.Version
}

// ToolVersionWordings are the values of the ToolHeaderKey entry, longest first, for the header to
// take the first that fits its column; nil when no tool was found. It holds the version alone, so that
// a long path cannot push it off, and no wording cuts it. The version is data: a view draws it as
// untrusted text.
func (p Prerequisites) ToolVersionWordings() []string {
	v := p.Tool.Version
	switch {
	case p.Tool.Path == "":
		return nil
	case v == "":
		return []string{"version unknown", "unknown"}
	case !p.Tool.Tested(p.Caps):
		return []string{v + " (untested)", v + " untested", v + " !", v}
	}
	return []string{v}
}

// LogText is the text to log for the error that decided, redacted; empty when there is nothing
// to look into (a plain refusal such as a missing tool is not a failure).
func (p Prerequisites) LogText() string { return p.logText }

// Availability mirrors shortcut.Availability, which this package cannot import: an empty Reason
// means available, so the boolean and the reason cannot diverge.
type Availability struct{ Reason string }

// Enabled reports whether the action is available.
func (a Availability) Enabled() bool { return a.Reason == "" }

// CreateAvailability is the one computation of `N` (Rule 130): the header reads it to grey the
// key and the handler reads it to refuse, with the reason at level Warn. p is nil while the
// prerequisites are not known yet, and not knowing is not knowing it is a no. engineDown is the
// sentence of components.EngineDown of the view: an engine that is missing, stopped or refusing
// access is a state of the view, not a prerequisite, so it is a parameter. Order: what blocks,
// the engine, what the machine cannot create as a regular user (CreateReason, OC-61b1), then a backend that
// does not declare creation.
func CreateAvailability(p *Prerequisites, engineDown string) Availability {
	switch {
	case p != nil && p.Blocks():
		return Availability{Reason: p.Reason()}
	case engineDown != "":
		return Availability{Reason: engineDown}
	case p != nil && p.CreateReason() != "":
		return Availability{Reason: p.CreateReason()}
	case p != nil && !p.Caps.Supports(OpCreate):
		return Availability{Reason: ReasonCreateNotOffered}
	}
	return Availability{}
}

// DeleteAvailability is the part of `D` that does not depend on the row: what blocks, the engine, then a
// backend that does not declare deletion. Same order and contract as CreateAvailability (OC-65a).
func DeleteAvailability(p *Prerequisites, engineDown string) Availability {
	switch {
	case p != nil && p.Blocks():
		return Availability{Reason: p.Reason()}
	case engineDown != "":
		return Availability{Reason: engineDown}
	case p != nil && !p.Caps.Supports(OpDelete):
		return Availability{Reason: ReasonDeleteNotOffered}
	}
	return Availability{}
}

// ReasonStopNotOffered greys the stop and start key for a backend that does not declare OpStop and OpStart.
const ReasonStopNotOffered = "Stopping a cluster is not available yet"

// PowerAvailability is the part of `K` for a stop or a start that does not depend on the row: what blocks, the
// engine, then a backend that does not declare both OpStop and OpStart. Same order and contract as
// DeleteAvailability (OC-70).
func PowerAvailability(p *Prerequisites, engineDown string) Availability {
	switch {
	case p != nil && p.Blocks():
		return Availability{Reason: p.Reason()}
	case engineDown != "":
		return Availability{Reason: engineDown}
	case p != nil && (!p.Caps.Supports(OpStop) || !p.Caps.Supports(OpStart)):
		return Availability{Reason: ReasonStopNotOffered}
	}
	return Availability{}
}

// EngineNotOnPlatformMessage is the sentence of an engine the platform does not run: "Podman is not
// supported for clusters on Windows — use Docker". allowed are the engines it does run. Fixed words
// and the names of the engine and the platform, never the tool's (G10).
func EngineNotOnPlatformMessage(engine string, p Platform, allowed []string) string {
	labels := make([]string, len(allowed))
	for i, name := range allowed {
		labels[i] = engineLabel(name)
	}
	text := engineLabel(engine) + " is not supported for clusters on " + platformLabel(p)
	if len(labels) > 0 {
		text += " — use " + strings.Join(labels, " or ")
	}
	return text
}

func engineLabel(name string) string {
	switch name {
	case "docker":
		return "Docker"
	case "podman":
		return "Podman"
	}
	return "This engine"
}

func platformLabel(p Platform) string {
	switch p {
	case PlatformLinux:
		return "Linux"
	case PlatformWSL2:
		return "WSL2"
	case PlatformWSL1:
		return "WSL1"
	case PlatformDarwin:
		return "macOS"
	case PlatformWindows:
		return "Windows"
	}
	return "this platform"
}
