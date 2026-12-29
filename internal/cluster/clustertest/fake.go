// Package clustertest holds an in-memory cluster.Backend for tests and the
// conformance suite every backend runs. Imported by _test.go files only
// (guard TestOnlyTestsImportClusterTest).
package clustertest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// NodeLabel is the label key the fake reads.
const NodeLabel = "devdesk.test/cluster"

// startedBuffer is how many creations CreateStarted holds for a test that reads late.
const startedBuffer = 64

// Fake is an in-memory Backend. Safe for concurrent use; the exported fields are
// set before the fake is shared.
type Fake struct {
	ToolResult  cluster.Tool
	DetectErr   error
	Caps        cluster.Capabilities // default: linux and wsl2; detect, list, create, delete
	ListErr     error
	CreateErr   error // returned after the request is validated and recorded
	DeleteErr   error
	RoutingErr  error // returned after a successful creation that asked for a routing; the cluster stays listed
	BlockCreate bool  // Create waits for its context to end: cancellation tests
	// HoldCreate, when non-nil, makes Create wait after it recorded the request, for a receive on the
	// channel or for its context to end: a test holds a creation to prove the cluster lane.
	HoldCreate chan struct{}
	// HoldDelete, when non-nil, makes Delete wait after it recorded the call, for a receive on the
	// channel or for its context to end: a test holds a deletion to prove the cluster lane (OC-65a).
	HoldDelete chan struct{}
	// InterruptLeaves makes a Create whose context is cancelled after the request was recorded
	// (while HoldCreate or BlockCreate waits) behave like a tool killed halfway: the cluster is
	// listed with one stopped node and the call returns cluster.NewInterrupted. A call cut before
	// it was recorded, and a deadline, answer as without the option (OC-64).
	InterruptLeaves bool
	// ReappearAfterDelete is the number of successful Delete calls, counted from the first, after each
	// of which the named cluster is listed again with ONE stopped control-plane node, whether or not it
	// was listed before: the late node of a creation killed halfway is made by a process the delete
	// never saw (OC-64b). A Delete that fails does not count. Zero is a fake that removes for good.
	ReappearAfterDelete int

	mu         sync.Mutex
	clusters   []cluster.Cluster
	calls      []Call
	detects    int
	lists      int
	creates    int
	deletes    int
	reappeared int
	requests   []cluster.Request
	started    chan cluster.Request
	// deleteStarted is the counterpart of started for deletions.
	deleteStarted chan cluster.Name
}

// Call is one entry of the journal: a creation or a deletion, in order.
type Call struct {
	Op         cluster.Operation
	Name       string
	Kubeconfig string
}

// New returns a fake that lists clusters.
func New(clusters ...cluster.Cluster) *Fake {
	f := &Fake{
		Caps: cluster.Capabilities{
			Platforms:  []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2},
			Operations: []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete},
		},
		started:       make(chan cluster.Request, startedBuffer),
		deleteStarted: make(chan cluster.Name, startedBuffer),
	}
	f.SetClusters(clusters...)
	return f
}

// WithRouting declares the modes, Gateway API when none is given, with dummy data.
func (f *Fake) WithRouting(modes ...cluster.RoutingMode) *Fake {
	if len(modes) == 0 {
		modes = []cluster.RoutingMode{cluster.RoutingGatewayAPI}
	}
	for _, mode := range modes {
		f.Caps.Routings = append(f.Caps.Routings, cluster.RoutingSpec{
			Mode: mode, API: "v0.0.0 (Fake)", Controller: "Fake v0.0.0",
			Images: []string{"registry.example/fake:v0.0.0"}, AddedTime: "a few seconds more",
		})
	}
	return f
}

// SetClusters replaces the clusters the fake lists.
func (f *Fake) SetClusters(clusters ...cluster.Cluster) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clusters = cloneClusters(clusters)
}

// Calls returns a copy of the journal, in order.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// CreateStarted receives each request when Create starts, after it is validated and
// recorded. Requests beyond the buffer are dropped.
func (f *Fake) CreateStarted() <-chan cluster.Request { return f.started }

func cloneClusters(in []cluster.Cluster) []cluster.Cluster {
	out := slices.Clone(in)
	for i := range out {
		out[i].Nodes = slices.Clone(out[i].Nodes)
	}
	return out
}

// ended answers a context that has already ended: a cancellation is the bare
// context.Canceled (not a failure), a deadline is a *cluster.Error of ClassTimeout
// that wraps context.DeadlineExceeded. It is nil while the context lives.
func ended(ctx context.Context, op cluster.Operation, name cluster.Name) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return cluster.NewError(cluster.ClassTimeout, op, name, "", err)
	}
	return err
}

// Capabilities returns the Caps field.
func (f *Fake) Capabilities() cluster.Capabilities { return f.Caps }

// DetectCalls returns how many times Detect was called, cancelled calls included. It is not in
// the journal of Calls, which holds creations and deletions only: a test proves the router starts
// the tool once by counting here.
func (f *Fake) DetectCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.detects
}

// Detect returns DetectErr, else ToolResult.
func (f *Fake) Detect(ctx context.Context) (cluster.Tool, error) {
	f.mu.Lock()
	f.detects++
	f.mu.Unlock()
	if err := ended(ctx, cluster.OpDetect, cluster.Name{}); err != nil {
		return cluster.Tool{}, err
	}
	if f.DetectErr != nil {
		return cluster.Tool{}, f.DetectErr
	}
	return f.ToolResult, nil
}

// ListCalls returns how many times List was called, cancelled calls included. Like DetectCalls it
// is outside the journal of Calls: a view test proves a read happens in a Cmd and not in Update by
// counting here.
func (f *Fake) ListCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lists
}

// List returns ListErr, else a copy of the clusters.
func (f *Fake) List(ctx context.Context) ([]cluster.Cluster, error) {
	f.mu.Lock()
	f.lists++
	f.mu.Unlock()
	if err := ended(ctx, cluster.OpList, cluster.Name{}); err != nil {
		return nil, err
	}
	if f.ListErr != nil {
		return nil, f.ListErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneClusters(f.clusters), nil
}

// CreateCalls returns how many times Create was called, cancelled and refused calls included,
// counted on entry. It is outside the journal of Calls, like ListCalls.
func (f *Fake) CreateCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates
}

// Requests returns the requests Create recorded, in order, as a copy: a call that ended before
// validation or was refused by it has none.
func (f *Fake) Requests() []cluster.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]cluster.Request, len(f.requests))
	for i, r := range f.requests {
		r.Profile = r.Profile.Clone()
		out[i] = r
	}
	return out
}

// Create checks its context, validates the request, refuses a routing Caps does not declare,
// records it, then either waits
// for the context (BlockCreate) or for HoldCreate, fails (CreateErr) or adds a running
// one-node cluster, after which a request with a routing answers RoutingErr. A context that already ended answers before anything is validated,
// journaled or announced (see ended). A cancellation that comes after, with InterruptLeaves,
// leaves a stopped node behind and answers cluster.NewInterrupted.
func (f *Fake) Create(ctx context.Context, req cluster.Request, progress func(cluster.Step)) error {
	f.mu.Lock()
	f.creates++
	f.mu.Unlock()
	if err := ended(ctx, cluster.OpCreate, req.Name); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	routed := req.Routing.Mode != cluster.RoutingNone
	if _, offered := f.Caps.RoutingSpecFor(req.Routing.Mode); routed && !offered {
		return &cluster.RoutingError{Field: "routing", Reason: cluster.RoutingNotOfferedReason(req.Routing.Mode)}
	}
	f.mu.Lock()
	f.calls = append(f.calls, Call{Op: cluster.OpCreate, Name: req.Name.String(), Kubeconfig: req.Kubeconfig})
	kept := req
	kept.Profile = req.Profile.Clone()
	f.requests = append(f.requests, kept)
	f.mu.Unlock()
	select {
	case f.started <- req:
	default:
	}

	if f.HoldCreate != nil {
		select {
		case <-f.HoldCreate:
		case <-ctx.Done():
		}
	}

	if f.BlockCreate {
		<-ctx.Done()
	}
	if err := ended(ctx, cluster.OpCreate, req.Name); err != nil {
		if f.InterruptLeaves && errors.Is(err, context.Canceled) {
			f.addPartial(req.Name)
			return cluster.NewInterrupted(cluster.OpCreate, req.Name)
		}
		return err
	}
	if f.CreateErr != nil {
		return f.CreateErr
	}
	if progress != nil {
		for _, s := range cluster.Steps() {
			progress(s)
		}
	}
	f.add(req.Name)
	if routed {
		return f.RoutingErr
	}
	return nil
}

// add lists a running one-node cluster named n, replacing one of the same name.
func (f *Fake) add(n cluster.Name) { f.put(n, true) }

// addPartial lists what a creation killed halfway leaves: one node that does not run.
func (f *Fake) addPartial(n cluster.Name) { f.put(n, false) }

// put lists a one-node cluster named n, replacing one of the same name.
func (f *Fake) put(n cluster.Name, running bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.putLocked(n, running)
}

// putLocked is put for a caller that holds f.mu.
func (f *Fake) putLocked(n cluster.Name, running bool) {
	created := cluster.Cluster{
		Name: n.String(),
		Ref:  n,
		Nodes: []cluster.Node{{
			Name: n.String() + "-control-plane", Role: cluster.RoleControlPlane, Running: running,
		}},
	}
	f.clusters = slices.DeleteFunc(f.clusters, func(c cluster.Cluster) bool { return c.Name == created.Name })
	f.clusters = append(f.clusters, created)
}

// Delete checks its context, refuses the zero Name and a kubeconfig that is not
// the dedicated one (cluster.CheckKubeconfig), records the call, announces it on
// DeleteStarted, waits for HoldDelete or its context, then returns DeleteErr or
// removes the cluster. A call that ended during the wait answers like a call that
// ended before it (see ended).
func (f *Fake) Delete(ctx context.Context, name cluster.Name, kubeconfig string) error {
	f.mu.Lock()
	f.deletes++
	f.mu.Unlock()
	if err := ended(ctx, cluster.OpDelete, name); err != nil {
		return err
	}
	if _, err := cluster.ParseName(name.String()); err != nil {
		return err
	}
	if err := cluster.CheckKubeconfig(name, kubeconfig); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, Call{Op: cluster.OpDelete, Name: name.String(), Kubeconfig: kubeconfig})
	f.mu.Unlock()
	select {
	case f.deleteStarted <- name:
	default:
	}

	if f.HoldDelete != nil {
		select {
		case <-f.HoldDelete:
		case <-ctx.Done():
		}
		if err := ended(ctx, cluster.OpDelete, name); err != nil {
			return err
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.DeleteErr != nil {
		return f.DeleteErr
	}
	f.clusters = slices.DeleteFunc(f.clusters, func(c cluster.Cluster) bool { return c.Name == name.String() })
	if f.reappeared < f.ReappearAfterDelete {
		f.reappeared++
		f.putLocked(name, false)
	}
	return nil
}

// DeleteCalls returns how many times Delete was called, refused and cancelled calls included, counted on
// entry. It is outside the journal of Calls, like CreateCalls.
func (f *Fake) DeleteCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deletes
}

// DeleteStarted receives the name of each deletion when Delete starts, after the call is recorded.
func (f *Fake) DeleteStarted() <-chan cluster.Name { return f.deleteStarted }

// NodeLabelKeys returns the one label key the fake reads.
func (f *Fake) NodeLabelKeys() []string { return []string{NodeLabel} }

// OwnsContainer reads NodeLabel: its value names the cluster.
func (f *Fake) OwnsContainer(labels map[string]string) (string, bool) {
	name := labels[NodeLabel]
	return name, name != ""
}

// NodeLabels builds the labels of a node of the named cluster.
func NodeLabels(clusterName string) map[string]string {
	return map[string]string{NodeLabel: clusterName}
}

// Install registers b under cluster.DefaultBackend for the test and restores the
// previous registry when it ends. b is any cluster.Backend: a *Fake, or a *Stopping that
// must stay a cluster.Stopper for the router to find it. It touches global state: no
// t.Parallel.
func Install(t testing.TB, b cluster.Backend) {
	t.Helper()
	previous := cluster.SwapOpenersForTest(map[string]cluster.Opener{
		cluster.DefaultBackend: func(cluster.Env) (cluster.Backend, error) { return b, nil },
	})
	t.Cleanup(func() { cluster.SwapOpenersForTest(previous) })
}
