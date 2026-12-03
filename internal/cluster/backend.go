package cluster

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// Backend is a tool that runs local clusters.
//
// Cancellation contract of Create (OC-64): a context that ended before the backend began changing the
// machine is answered with the bare context.Canceled; one that ended after, while the tool the backend
// started was killed by it (or finished as it ended), is an *InterruptedError, which tells the caller nodes
// or a kubeconfig may exist. A tool that exited by itself with a failure is classified as that failure, never
// as an interruption, even when the context ended just after: the caller answers an interruption by deleting
// the cluster of that name, and that failure may be the sign somebody else made it.
type Backend interface {
	Capabilities() Capabilities
	Detect(ctx context.Context) (Tool, error)
	List(ctx context.Context) ([]Cluster, error)
	Create(ctx context.Context, req Request, progress func(Step)) error
	Delete(ctx context.Context, name Name, kubeconfig string) error
	NodeLabelKeys() []string
	OwnsContainer(labels map[string]string) (cluster string, ok bool)
}

// Stopper is implemented by a backend that can stop and start a cluster.
type Stopper interface {
	Stop(ctx context.Context, name Name) error
	Start(ctx context.Context, name Name) error
}

// Env is what a backend is opened with, per context.
type Env struct {
	// Engine is the engine in use, resolved: engine.Docker or engine.Podman.
	Engine string
	// Configured is app.container_engine as written: "", "auto", "docker", "podman"
	// or a path. It is data: a backend that cannot use a path says so in Open.
	Configured string
}

// Opener builds a backend.
type Opener func(Env) (Backend, error)

// DefaultBackend is the value of kubernetes.backend when the key is absent. It is
// data (D25), the one named exception of guard G10: the value a user writes in the
// configuration, never a word of a sentence.
const DefaultBackend = "kind"

// maxBackendValueBytes bounds the value a BackendError quotes.
const maxBackendValueBytes = 64

// backends is every accepted value of kubernetes.backend, sorted.
var backends = []string{DefaultBackend}

// Backends returns the accepted values of kubernetes.backend, sorted.
func Backends() []string { return slices.Clone(backends) }

// ValidateBackend accepts "" and every value of Backends; otherwise a *BackendError.
func ValidateBackend(value string) error {
	if value == "" || slices.Contains(backends, value) {
		return nil
	}
	return &BackendError{Value: cut(value, maxBackendValueBytes), Accepted: Backends()}
}

// ResolveBackend returns DefaultBackend for "".
func ResolveBackend(value string) string {
	if value == "" {
		return DefaultBackend
	}
	return value
}

var (
	registryMu sync.Mutex
	openers    = map[string]Opener{}
)

// Provide registers the opener of a known backend. It is called by main.go only;
// it panics on a name that is not in Backends() and on a second registration.
func Provide(name string, open Opener) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if !slices.Contains(backends, name) {
		panic("cluster: Provide of an unknown backend")
	}
	if _, dup := openers[name]; dup {
		panic("cluster: backend " + strconv.Quote(name) + " provided twice")
	}
	openers[name] = open
}

// ErrInvalidEngine is returned by Open for an engine that is not exactly docker or
// podman: the configured engine is never guessed or detected here.
var ErrInvalidEngine = errors.New("cluster engine must be docker or podman")

// Open resolves value and opens its backend. It returns a *BackendError
// (ErrUnknownBackend) for a value that is not accepted, ErrInvalidEngine for an
// engine other than docker or podman, and ErrBackendNotLinked for a known name
// nobody provided: a build without the backend, or a test without
// clustertest.Install.
func Open(value string, env Env) (Backend, error) {
	if err := ValidateBackend(value); err != nil {
		return nil, err
	}
	if env.Engine != engine.Docker && env.Engine != engine.Podman {
		return nil, ErrInvalidEngine
	}
	registryMu.Lock()
	open := openers[ResolveBackend(value)]
	registryMu.Unlock()
	if open == nil {
		return nil, ErrBackendNotLinked
	}
	return open(env)
}

// SwapOpenersForTest replaces the registered openers and returns the previous
// ones. It panics outside a test binary, like credentials.SwapHostStoreForTest;
// only internal/cluster/clustertest and the tests of this package call it.
func SwapOpenersForTest(replacement map[string]Opener) map[string]Opener {
	if !testing.Testing() {
		panic("cluster: SwapOpenersForTest is reserved for tests")
	}
	if replacement == nil {
		replacement = map[string]Opener{}
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	previous := openers
	openers = replacement
	return previous
}

var (
	ErrUnknownBackend   = errors.New("unknown cluster backend")
	ErrBackendNotLinked = errors.New("cluster backend not linked into this build")
)

// BackendError names the field and quotes what the user wrote: as written, URLs
// reduced, cut at 64 bytes, quoted by Error() so that control characters show as
// escapes.
type BackendError struct {
	Value    string
	Accepted []string
}

func (e *BackendError) Error() string {
	return "kubernetes.backend: unknown value " + strconv.Quote(e.Value) +
		" (accepted: " + strings.Join(e.Accepted, ", ") + ")"
}

// Is matches ErrUnknownBackend.
func (e *BackendError) Is(target error) bool { return target == ErrUnknownBackend }
