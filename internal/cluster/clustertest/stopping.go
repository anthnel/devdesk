package clustertest

import (
	"context"
	"slices"

	"github.com/anthnel/devdesk/internal/cluster"
)

// PowerCall is one entry of the journal of the stops and the starts (OC-70).
type PowerCall struct {
	Op   cluster.Operation
	Name string
}

// Stopping is a Fake that is also a cluster.Stopper. The plain Fake stays no Stopper, so a test of a backend
// that cannot stop keeps its fake. Safe for concurrent use; the exported fields are set before the fake is
// shared.
type Stopping struct {
	*Fake
	// StopErr and StartErr are returned after the call is validated and recorded; the nodes do not change.
	StopErr, StartErr error
	// HoldStop and HoldStart, when non-nil, make the call wait after it recorded itself, for a receive on the
	// channel or for its context to end: a test holds a stop or a start to prove the cluster lane.
	HoldStop, HoldStart chan struct{}

	power []PowerCall // guarded by Fake.mu
}

// NewStopping returns a fake that lists clusters and stops and starts them: the operations of New plus OpStop
// and OpStart.
func NewStopping(clusters ...cluster.Cluster) *Stopping {
	f := New(clusters...)
	f.Caps.Operations = append(slices.Clone(f.Caps.Operations), cluster.OpStop, cluster.OpStart)
	return &Stopping{Fake: f}
}

// PowerCalls returns a copy of the journal of the calls that were valid, in order. A call cut by its context,
// refused for its name, its cluster or its node limit is not in it, like a refused Create or Delete.
func (s *Stopping) PowerCalls() []PowerCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.power)
}

// Stop sets every node of the named cluster to not running.
func (s *Stopping) Stop(ctx context.Context, name cluster.Name) error {
	return s.apply(ctx, cluster.OpStop, name, false, s.StopErr, s.HoldStop)
}

// Start sets every node of the named cluster to running.
func (s *Stopping) Start(ctx context.Context, name cluster.Name) error {
	return s.apply(ctx, cluster.OpStart, name, true, s.StartErr, s.HoldStart)
}

func (s *Stopping) apply(ctx context.Context, op cluster.Operation, name cluster.Name, running bool, fail error, hold chan struct{}) error {
	if err := ended(ctx, op, name); err != nil {
		return err
	}
	if _, err := cluster.ParseName(name.String()); err != nil {
		return err
	}

	s.mu.Lock()
	idx := slices.IndexFunc(s.clusters, func(c cluster.Cluster) bool { return c.Name == name.String() })
	switch {
	case idx < 0:
		s.mu.Unlock()
		return cluster.NewError(cluster.ClassUnknown, op, name, "no node of the cluster", nil)
	case s.Caps.PowerMaxNodes > 0 && len(s.clusters[idx].Nodes) > s.Caps.PowerMaxNodes:
		s.mu.Unlock()
		return cluster.NewError(cluster.ClassUnsupportedCluster, op, name, "node limit", nil)
	}
	s.power = append(s.power, PowerCall{Op: op, Name: name.String()})
	s.mu.Unlock()

	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		if err := ended(ctx, op, name); err != nil {
			return err
		}
	}
	if fail != nil {
		return fail
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := slices.IndexFunc(s.clusters, func(c cluster.Cluster) bool { return c.Name == name.String() }); idx >= 0 {
		for i := range s.clusters[idx].Nodes {
			s.clusters[idx].Nodes[i].Running = running
		}
	}
	return nil
}
