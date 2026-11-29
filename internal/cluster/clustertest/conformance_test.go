package clustertest_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// recorder is a testing.TB that notes failures instead of failing the test, so that a test can
// prove CheckBackend fails on a backend that breaks the contract. A Fatal ends the goroutine
// that runs the suite, as it does with a real test.
type recorder struct {
	testing.TB
	mu       sync.Mutex
	problems []string
}

func (r *recorder) note(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.problems = append(r.problems, s)
}

func (r *recorder) Helper()                      {}
func (r *recorder) Fail()                        { r.note("Fail") }
func (r *recorder) Failed() bool                 { return len(r.problems) > 0 }
func (r *recorder) FailNow()                     { r.note("FailNow"); runtime.Goexit() }
func (r *recorder) Error(args ...any)            { r.note(sprint(args...)) }
func (r *recorder) Errorf(f string, args ...any) { r.note(sprintf(f, args...)) }
func (r *recorder) Fatal(args ...any)            { r.note(sprint(args...)); runtime.Goexit() }
func (r *recorder) Fatalf(f string, args ...any) { r.note(sprintf(f, args...)); runtime.Goexit() }
func (r *recorder) Skip(args ...any)             { r.note("skipped: " + sprint(args...)); runtime.Goexit() }
func (r *recorder) Skipf(f string, args ...any) {
	r.note("skipped: " + sprintf(f, args...))
	runtime.Goexit()
}
func (r *recorder) SkipNow() { r.note("skipped"); runtime.Goexit() }

func sprint(args ...any) string            { return strings.TrimSpace(strings.Join(toStrings(args), " ")) }
func sprintf(f string, args ...any) string { return fmtSprintf(f, args...) }

// problemsOf runs the suite on the backend and returns what it reported.
func problemsOf(t *testing.T, open func(testing.TB) cluster.Backend) []string {
	t.Helper()
	r := &recorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		clustertest.CheckBackend(r, open)
	}()
	<-done
	return r.problems
}

func TestTheFakeConforms(t *testing.T) {
	if problems := problemsOf(t, func(testing.TB) cluster.Backend { return clustertest.New() }); len(problems) != 0 {
		t.Errorf("CheckBackend reported on the fake: %q", problems)
	}
}

// stopperWithoutCapability implements Stopper, and says it does not support OpStop.
type stopperWithoutCapability struct{ cluster.Backend }

func (stopperWithoutCapability) Stop(context.Context, cluster.Name) error  { return nil }
func (stopperWithoutCapability) Start(context.Context, cluster.Name) error { return nil }

// lying overrides one method of a conforming backend.
type lying struct {
	cluster.Backend
	create func(context.Context, cluster.Request, func(cluster.Step)) error
	del    func(context.Context, cluster.Name, string) error
	owns   func(map[string]string) (string, bool)
}

func (l lying) Create(ctx context.Context, req cluster.Request, p func(cluster.Step)) error {
	if l.create != nil {
		return l.create(ctx, req, p)
	}
	return l.Backend.Create(ctx, req, p)
}

func (l lying) Delete(ctx context.Context, n cluster.Name, kubeconfig string) error {
	if l.del != nil {
		return l.del(ctx, n, kubeconfig)
	}
	return l.Backend.Delete(ctx, n, kubeconfig)
}

func (l lying) OwnsContainer(labels map[string]string) (string, bool) {
	if l.owns != nil {
		return l.owns(labels)
	}
	return l.Backend.OwnsContainer(labels)
}

func TestCheckBackendFailsOnABackendThatBreaksTheContract(t *testing.T) {
	claimsStopWithoutStopper := func(testing.TB) cluster.Backend {
		f := clustertest.New()
		f.Caps = cluster.Capabilities{
			Platforms:  []cluster.Platform{cluster.PlatformLinux},
			Operations: []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop, cluster.OpStart},
		}
		return f
	}
	cancelledOK := func(ctx context.Context, req cluster.Request, _ func(cluster.Step)) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}
	tests := []struct {
		name string
		open func(testing.TB) cluster.Backend
	}{
		{"a Stopper that does not support OpStop", func(testing.TB) cluster.Backend {
			return stopperWithoutCapability{clustertest.New()}
		}},
		{"OpStop and OpStart claimed by a backend that is no Stopper", claimsStopWithoutStopper},
		{"Create ignores a cancelled context", func(testing.TB) cluster.Backend {
			return lying{Backend: clustertest.New(), create: func(context.Context, cluster.Request, func(cluster.Step)) error { return nil }}
		}},
		{"Create answers a cancellation with a *cluster.Error", func(testing.TB) cluster.Backend {
			return lying{Backend: clustertest.New(), create: func(ctx context.Context, req cluster.Request, _ func(cluster.Step)) error {
				if ctx.Err() != nil {
					return cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, req.Name, "cancelled", ctx.Err())
				}
				return nil
			}}
		}},
		{"Create accepts an invalid Request", func(testing.TB) cluster.Backend {
			return lying{Backend: clustertest.New(), create: cancelledOK}
		}},
		{"Delete accepts the zero Name", func(testing.TB) cluster.Backend {
			return lying{Backend: clustertest.New(), del: func(context.Context, cluster.Name, string) error { return nil }}
		}},
		{"OwnsContainer claims a container with no labels", func(testing.TB) cluster.Backend {
			return lying{Backend: clustertest.New(), owns: func(map[string]string) (string, bool) { return "dev", true }}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if problems := problemsOf(t, tt.open); len(problems) == 0 {
				t.Error("CheckBackend reported nothing: the suite proves nothing")
			}
		})
	}
}

func fmtSprintf(f string, args ...any) string { return fmt.Sprintf(f, args...) }

func toStrings(args []any) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = fmt.Sprint(a)
	}
	return out
}
