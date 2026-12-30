package cluster

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/logredact"
)

// Class is the class of a failure of a backend.
type Class int

const (
	ClassUnknown            Class = iota
	ClassToolNotFound             // no cluster tool on PATH
	ClassEngineUnavailable        // the tool could not reach the container engine
	ClassRootlessDelegation       // rootless engine without CPU delegation
	ClassNameTaken
	ClassPortTaken
	ClassImagePull
	ClassTimeout // the cluster did not become ready, or the caller's deadline passed

	// ClassEngineNotSupported: the configured engine is a path the tool cannot be
	// pointed at (OC-59b1). New classes go after ClassTimeout: values are stable.
	ClassEngineNotSupported

	// ClassKubeconfigUnsafe: the dedicated kubeconfig of a cluster, or the directory it lives
	// in, is not a private file of the user (a link, a directory, another mode or owner), so
	// the backend left it untouched (OC-59b2).
	ClassKubeconfigUnsafe

	// ClassKubeconfigLeft: a dedicated kubeconfig of more than ResidueMaxBytes is on the machine
	// and no listed cluster explains it, so the backend left it as it was (OC-63a2). It is a
	// name taken that says what is really there; errors.Is answers ErrNameTaken too.
	ClassKubeconfigLeft

	// ClassUnsupportedCluster: the cluster is one the backend does not stop or start (a cluster of several
	// nodes, which the restart is not measured on): nothing was done (OC-70).
	ClassUnsupportedCluster

	// ClassKubeconfigInUse: the dedicated kubeconfig could not be removed because another program
	// holds it open (Windows, ERROR_SHARING_VIOLATION; OC-87c).
	ClassKubeconfigInUse

	// ClassRoutingFailed: the cluster is ready but its routing was not installed (DEVDESK-1076).
	// It is the last class: the values of the others do not move.
	ClassRoutingFailed
)

// String is the log words of the class, never the tool's name.
func (c Class) String() string {
	switch c {
	case ClassToolNotFound:
		return "tool not found"
	case ClassEngineUnavailable:
		return "engine unavailable"
	case ClassRootlessDelegation:
		return "rootless delegation"
	case ClassNameTaken:
		return "name taken"
	case ClassPortTaken:
		return "port taken"
	case ClassImagePull:
		return "image pull"
	case ClassTimeout:
		return "timeout"
	case ClassEngineNotSupported:
		return "engine not supported"
	case ClassKubeconfigUnsafe:
		return "kubeconfig unsafe"
	case ClassKubeconfigLeft:
		return "kubeconfig left"
	case ClassUnsupportedCluster:
		return "cluster not supported"
	case ClassKubeconfigInUse:
		return "kubeconfig in use"
	case ClassRoutingFailed:
		return "routing failed"
	}
	return "unknown"
}

// Sentinels matched by errors.Is, one per class but ClassUnknown.
var (
	ErrToolNotFound       = errors.New("cluster tool not found")
	ErrEngineUnavailable  = errors.New("cluster engine unavailable")
	ErrRootlessDelegation = errors.New("cluster rootless delegation missing")
	ErrNameTaken          = errors.New("cluster name taken")
	ErrPortTaken          = errors.New("cluster port taken")
	ErrImagePull          = errors.New("cluster node image pull failed")
	ErrTimeout            = errors.New("cluster not ready in time")

	ErrEngineNotSupported = errors.New("cluster engine not supported")
	ErrKubeconfigUnsafe   = errors.New("cluster kubeconfig is not a private file")
	ErrKubeconfigLeft     = errors.New("cluster kubeconfig left without a cluster")

	ErrClusterNotSupported = errors.New("cluster not supported for this operation")
	ErrKubeconfigInUse     = errors.New("cluster kubeconfig in use by another program")
	ErrRoutingFailed       = errors.New("cluster routing not installed")
)

// sentinels maps a class to its errors.Is target.
var sentinels = map[Class]error{
	ClassToolNotFound:       ErrToolNotFound,
	ClassEngineUnavailable:  ErrEngineUnavailable,
	ClassRootlessDelegation: ErrRootlessDelegation,
	ClassNameTaken:          ErrNameTaken,
	ClassPortTaken:          ErrPortTaken,
	ClassImagePull:          ErrImagePull,
	ClassTimeout:            ErrTimeout,
	ClassEngineNotSupported: ErrEngineNotSupported,
	ClassKubeconfigUnsafe:   ErrKubeconfigUnsafe,
	ClassKubeconfigLeft:     ErrKubeconfigLeft,
	ClassUnsupportedCluster: ErrClusterNotSupported,
	ClassKubeconfigInUse:    ErrKubeconfigInUse,
	ClassRoutingFailed:      ErrRoutingFailed,
}

// UI sentences, US English, fixed.
const (
	// MsgToolNotFound points to the Clusters page of the documentation, which is the one place
	// that names the tool (OC-61a criterion 2); the sentence itself never does.
	MsgToolNotFound       = "No cluster tool found on this machine — see the Clusters page of the documentation"
	MsgRootlessDelegation = "The container engine cannot run a cluster as a regular user (CPU limits are not delegated)"
	MsgPortTaken          = "A port the cluster needs is already in use"
	MsgImagePull          = "The node image could not be pulled"
	MsgTimeout            = "The cluster did not become ready in time"
	// MsgTimeoutLeft is the sentence of a creation whose wait expired with the cluster in place
	// (Error.ClusterLeft): the other timeouts leave nothing, or may leave nodes, and keep MsgTimeout.
	MsgTimeoutLeft = "The cluster did not become ready in time; it was left in place"
	MsgFailed      = "The cluster operation failed — check logs"

	// MsgDeleteTimeout is the sentence of a ClassTimeout whose operation is a deletion (OC-65a): the tool
	// was stopped at the deadline, the cluster may be half deleted, and deleting it again finishes it. It
	// names no key: it is read in :jobs and in the log too, where D is not the deletion of a cluster. It
	// fits an 80-column footer behind "Failed to delete cluster 'dev' — ".
	MsgDeleteTimeout = "Not fully deleted in time; delete it again"

	// MsgStopTimeout is the sentence of a ClassTimeout whose operation is a stop (OC-70): some nodes may
	// still run, and stopping again finishes it. MsgStartTimeout is the one of a start whose wait for the API
	// server expired (Error.WaitingForAPI): the nodes run, only the proof that the API answers is missing.
	MsgStopTimeout  = "Not fully stopped in time; stop it again"
	MsgStartTimeout = "The API server did not answer in time"

	// MsgPowerUnsupported is the sentence of ClassUnsupportedCluster for a stop or a start (OC-70, OC-95).
	MsgPowerUnsupported = "Stopping and starting a cluster of this size or layout is not supported"

	// MsgCancelLeftover is the detail of a cancelled creation whose compensating delete failed
	// (OC-64): what the creation made may still be there, and the user finishes the deletion. Like
	// MsgDeleteTimeout it is read in :jobs and in the log, so it names no key.
	MsgCancelLeftover = "May be partially deleted; delete it from :clusters"

	// MsgEngineNotSupported names the engines on purpose (it tells the user what to
	// write) and never the cluster tool.
	MsgEngineNotSupported = "Clusters can only use the docker or podman found on PATH — set app.container_engine to docker or podman"

	// MsgEngineUnavailable is the sentence of ClassEngineUnavailable when the chain holds
	// no sentence of the engine layer to relay: DevDesk read the engine, the tool could not
	// (OC-59b3a). No word of the tool, none of the engine.
	MsgEngineUnavailable = "The cluster tool could not reach the container engine — check logs"

	// The sentences of ClassKubeconfigInUse, one per operation (OC-87c): a deletion has already removed
	// the cluster when it meets the open file, a creation refuses before the tool starts and creates
	// nothing, and any other operation gets the neutral one. None names a path.
	MsgKubeconfigInUseDelete = "The cluster is deleted, but its kubeconfig is in use by another program — delete it again later to remove it"
	MsgKubeconfigInUseCreate = "The kubeconfig of this cluster name is in use by another program — nothing was created; try again later"
	MsgKubeconfigInUse       = "The kubeconfig of the cluster is in use by another program — nothing was changed"

	// msgNameTakenAnonymous says the same as NameTakenMessage for an error that
	// carries no name.
	msgNameTakenAnonymous = "A cluster with this name already exists"

	// msgKubeconfigUnsafeAnonymous says the same as KubeconfigUnsafeMessage for an error
	// that carries no name.
	msgKubeconfigUnsafeAnonymous = "The kubeconfig of the cluster is not private to you — DevDesk left it as it was"
)

// msgKubeconfigLeftAnonymous says the same as KubeconfigLeftMessage for an error that carries
// no name.
const msgKubeconfigLeftAnonymous = "A kubeconfig of this cluster name is still on this machine — DevDesk left it as it was; choose another name"

// NameTakenMessage is the sentence for a name already in use.
func NameTakenMessage(n Name) string {
	return "A cluster named '" + n.String() + "' already exists"
}

// KubeconfigUnsafeMessage is the sentence for a dedicated kubeconfig that is not private to the
// user, or whose directory or one of its parents is not (the class covers all three). It names
// the cluster and never a path: the cause is in the log.
func KubeconfigUnsafeMessage(n Name) string {
	if n.IsZero() {
		return msgKubeconfigUnsafeAnonymous
	}
	return "The kubeconfig of cluster '" + n.String() + "' is not private to you — DevDesk left it as it was"
}

// KubeconfigLeftMessage is the sentence for a dedicated kubeconfig that holds more than a
// residue while no listed cluster has that name. It names the cluster and never a path.
func KubeconfigLeftMessage(n Name) string {
	if n.IsZero() {
		return msgKubeconfigLeftAnonymous
	}
	return "Cluster '" + n.String() + "' is not listed, but a kubeconfig of that name is still on this machine — DevDesk left it as it was; choose another name"
}

// NameBeingCreatedMessage is the sentence for a name that a creation, queued or running, holds.
func NameBeingCreatedMessage(n Name) string {
	return "A cluster named '" + n.String() + "' is already being created"
}

// Error is a classified failure of a backend. Error() is fixed ("cluster <op>
// failed: <class words>"); the words of the tool are in LogText() only.
type Error struct {
	Class Class
	Op    Operation
	Name  Name // zero when the operation names no cluster (detect, list)
	// NodesMayRemain is set by a backend when a failed creation may leave nodes that the engine
	// is still creating after the tool returned (measured on Docker, probe of OC-58 section 10):
	// the caller reads the list again after NodesMayAppearWithin. It is a fact for the caller,
	// never a compensation, and it changes nothing of what the user reads.
	NodesMayRemain bool
	// ClusterLeft is set by a backend when a creation ended with the cluster in place but not
	// ready (the wait of the tool expired, exit 0). Only a ClassTimeout reads it: UserMessage
	// then says so.
	ClusterLeft bool
	// RoutingSkipped is set by a backend when a creation that asked for a routing failed on a cluster
	// its tool had created, so the install was not run. It changes nothing of UserMessage.
	RoutingSkipped bool
	// WaitingForAPI is set by a backend when a start's deadline fell while it waited for the API server of
	// a cluster whose nodes it had started. Only a ClassTimeout of OpStart reads it: UserMessage then
	// says the API server did not answer. A deadline anywhere else in a start (the read of the nodes,
	// the start of a container) says nothing of the API server and keeps MsgTimeout.
	WaitingForAPI bool
	routingMode   RoutingMode    // ClassRoutingFailed only, set by NewRoutingError
	routing       RoutingFailure // ClassRoutingFailed only, set by NewRoutingError
	cause         string
	err           error
}

// NodesMayAppearWithin is how long after a failed creation the engine may still bring nodes up
// (measured: nothing at 3 s, created at 10 s, running at 30 s): the delay after which a caller
// reads the list again when NodesMayRemain says so.
const NodesMayAppearWithin = 30 * time.Second

// NodesMayRemain reports whether err holds a *Error flagged by its backend as possibly leaving
// nodes behind, or an *InterruptedError: the tool was killed while it created them.
func NodesMayRemain(err error) bool {
	var classified *Error
	return Interrupted(err) || (errors.As(err, &classified) && classified.NodesMayRemain)
}

// ClusterLeft reports whether err holds a *Error flagged by its backend as a creation that left
// its cluster in place.
func ClusterLeft(err error) bool {
	var classified *Error
	return errors.As(err, &classified) && classified.ClusterLeft
}

// NewError is how a backend builds one: cause is the text of the tool that decided
// the class (its first non-empty line is kept); NewError redacts it
// (logredact.Line), so a backend cannot forget. err is the error it wraps, reachable
// through Unwrap (an *exec.ExitError in production).
func NewError(class Class, op Operation, name Name, cause string, err error) *Error {
	return &Error{Class: class, Op: op, Name: name, cause: logredact.Line(firstLine(cause)), err: err}
}

// firstLine returns the first non-empty line of text, trimmed.
func firstLine(text string) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// Error is fixed: the operation and the class words, nothing of the tool's text.
func (e *Error) Error() string {
	if e.Op == "" { // a failure that belongs to no operation (a backend that cannot be opened)
		return "cluster failed: " + e.Class.String()
	}
	return "cluster " + string(e.Op) + " failed: " + e.Class.String()
}

// Cause is the cause as NewError stored it: the first non-empty line of what the backend gave,
// redacted, "" when there was none. It is for the log and for a caller that adds a note to the log
// of a failure it did not build; neither Error() nor UserMessage() ever holds it.
func (e *Error) Cause() string { return e.cause }

// LogText is Error() plus the redacted cause, when there is one.
func (e *Error) LogText() string {
	if e.cause == "" {
		return e.Error()
	}
	return e.Error() + ": " + e.cause
}

// UserMessage is the fixed sentence of the class. An unreachable engine relays the
// sentence of the engine layer when the wrapped chain carries one (a
// *docker.UnavailableError), without this package importing it.
func (e *Error) UserMessage() string {
	switch e.Class {
	case ClassToolNotFound:
		return MsgToolNotFound
	case ClassRootlessDelegation:
		return MsgRootlessDelegation
	case ClassNameTaken:
		if e.Name.IsZero() {
			return msgNameTakenAnonymous
		}
		return NameTakenMessage(e.Name)
	case ClassPortTaken:
		return MsgPortTaken
	case ClassImagePull:
		return MsgImagePull
	case ClassTimeout:
		switch e.Op {
		case OpDelete:
			return MsgDeleteTimeout
		case OpStop:
			return MsgStopTimeout
		case OpStart:
			if e.WaitingForAPI {
				return MsgStartTimeout
			}
		}
		if e.ClusterLeft {
			return MsgTimeoutLeft
		}
		return MsgTimeout
	case ClassEngineNotSupported:
		return MsgEngineNotSupported
	case ClassKubeconfigUnsafe:
		return KubeconfigUnsafeMessage(e.Name)
	case ClassKubeconfigLeft:
		return KubeconfigLeftMessage(e.Name)
	case ClassUnsupportedCluster:
		return MsgPowerUnsupported
	case ClassKubeconfigInUse:
		switch e.Op {
		case OpDelete:
			return MsgKubeconfigInUseDelete
		case OpCreate:
			return MsgKubeconfigInUseCreate
		}
		return MsgKubeconfigInUse
	case ClassEngineUnavailable:
		var relay interface{ UserMessage() string }
		if errors.As(e.err, &relay) {
			if msg := relay.UserMessage(); msg != "" {
				return msg
			}
		}
		return MsgEngineUnavailable
	case ClassRoutingFailed:
		return RoutingFailedMessage(e.routingMode, e.routing)
	}
	return MsgFailed
}

// Unwrap returns the error the backend wrapped.
func (e *Error) Unwrap() error { return e.err }

// Is matches the sentinel of the class.
func (e *Error) Is(target error) bool {
	sentinel, ok := sentinels[e.Class]
	if ok && target == sentinel {
		return true
	}
	return e.Class == ClassKubeconfigLeft && target == ErrNameTaken
}

// UserMessage is the sentence a view shows for err: the sentence of a *Error in the
// chain; the fixed reason of a refused name, profile or routing (never the written value); "" for a
// cancellation (the caller says "Cancelled"); the timeout sentence for a deadline; MsgFailed
// for anything else.
func UserMessage(err error) string {
	var (
		classified *Error
		name       *NameError
		profile    *ProfileError
		routing    *RoutingError
	)
	switch {
	case err == nil:
		return ""
	case errors.As(err, &classified):
		return classified.UserMessage()
	case errors.As(err, &name) && name.Reason != "":
		return name.Reason
	case errors.As(err, &profile) && profile.Reason != "":
		return profile.Reason
	case errors.As(err, &routing) && routing.Reason != "":
		return routing.Reason
	case errors.Is(err, context.Canceled):
		return ""
	case ClassOf(err) == ClassTimeout:
		return MsgTimeout
	}
	return MsgFailed
}

// LogText is the log text of err: LogText() of the first error in the chain that
// has one, else err.Error() with its URLs reduced.
func LogText(err error) string {
	if err == nil {
		return ""
	}
	var logged interface{ LogText() string }
	if errors.As(err, &logged) {
		return logged.LogText()
	}
	return logredact.URLs(err.Error())
}

// ClassOf returns the class of a *Error in the chain, ClassTimeout for a deadline
// of the caller, ClassUnknown otherwise (a cancellation is no failure).
func ClassOf(err error) Class {
	var classified *Error
	switch {
	case errors.As(err, &classified):
		return classified.Class
	case errors.Is(err, context.DeadlineExceeded):
		return ClassTimeout
	}
	return ClassUnknown
}
