package clustertest_test

import (
	"context"
	"fmt"
	"path/filepath"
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
	detect func(context.Context) (cluster.Tool, error)
	list   func(context.Context) ([]cluster.Cluster, error)
	create func(context.Context, cluster.Request, func(cluster.Step)) error
	del    func(context.Context, cluster.Name, string) error
	owns   func(map[string]string) (string, bool)
}

func (l lying) Detect(ctx context.Context) (cluster.Tool, error) {
	if l.detect != nil {
		return l.detect(ctx)
	}
	return l.Backend.Detect(ctx)
}

func (l lying) List(ctx context.Context) ([]cluster.Cluster, error) {
	if l.list != nil {
		return l.list(ctx)
	}
	return l.Backend.List(ctx)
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
		{"Delete accepts a kubeconfig that is not the dedicated one", func(testing.TB) cluster.Backend {
			honest := clustertest.New()
			return lying{Backend: honest, del: func(ctx context.Context, n cluster.Name, kubeconfig string) error {
				if n.IsZero() || ctx.Err() != nil || filepath.Base(filepath.Dir(kubeconfig)) == ".kube" {
					return honest.Delete(ctx, n, kubeconfig)
				}
				return nil
			}}
		}},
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
	tests = append(tests, endedContextLiars()...)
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

// endedContextLiars are backends that answer a context that has already ended wrongly, one
// method at a time: the suite checks Detect, List, Create and Delete alike.
func endedContextLiars() []struct {
	name string
	open func(testing.TB) cluster.Backend
} {
	type liar = struct {
		name string
		open func(testing.TB) cluster.Backend
	}
	wrongCancel := func(err error) error {
		return cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "cancelled", err)
	}
	var out []liar
	add := func(name string, mk func(honest *clustertest.Fake) cluster.Backend) {
		out = append(out, liar{name, func(testing.TB) cluster.Backend { return mk(clustertest.New()) }})
	}

	// Detect
	add("Detect ignores a cancelled context", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, detect: func(ctx context.Context) (cluster.Tool, error) {
			return cluster.Tool{}, nil
		}}
	})
	add("Detect answers a cancellation with a *cluster.Error", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, detect: func(ctx context.Context) (cluster.Tool, error) {
			if ctx.Err() != nil {
				return cluster.Tool{}, wrongCancel(ctx.Err())
			}
			return h.Detect(ctx)
		}}
	})
	add("Detect answers a deadline with a bare context.DeadlineExceeded", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, detect: func(ctx context.Context) (cluster.Tool, error) {
			if ctx.Err() != nil {
				return cluster.Tool{}, ctx.Err()
			}
			return h.Detect(ctx)
		}}
	})

	// List
	add("List ignores a cancelled context", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, list: func(ctx context.Context) ([]cluster.Cluster, error) { return nil, nil }}
	})
	add("List answers a cancellation with a *cluster.Error", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, list: func(ctx context.Context) ([]cluster.Cluster, error) {
			if ctx.Err() != nil {
				return nil, wrongCancel(ctx.Err())
			}
			return h.List(ctx)
		}}
	})
	add("List answers a deadline with a bare context.DeadlineExceeded", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, list: func(ctx context.Context) ([]cluster.Cluster, error) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return h.List(ctx)
		}}
	})

	// Create (a cancellation is covered by the existing cases; the deadline is new)
	add("Create answers a deadline with a bare context.DeadlineExceeded", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, create: func(ctx context.Context, req cluster.Request, p func(cluster.Step)) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return h.Create(ctx, req, p)
		}}
	})

	// Delete
	add("Delete ignores a cancelled context", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, del: func(ctx context.Context, n cluster.Name, kubeconfig string) error {
			if n.IsZero() || filepath.Base(filepath.Dir(kubeconfig)) != ".kube" {
				return h.Delete(ctx, n, kubeconfig)
			}
			return nil
		}}
	})
	add("Delete answers a cancellation with a *cluster.Error", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, del: func(ctx context.Context, n cluster.Name, kubeconfig string) error {
			if ctx.Err() != nil && !n.IsZero() {
				return wrongCancel(ctx.Err())
			}
			return h.Delete(ctx, n, kubeconfig)
		}}
	})
	add("Delete answers a deadline with a bare context.DeadlineExceeded", func(h *clustertest.Fake) cluster.Backend {
		return lying{Backend: h, del: func(ctx context.Context, n cluster.Name, kubeconfig string) error {
			if ctx.Err() != nil && !n.IsZero() {
				return ctx.Err()
			}
			return h.Delete(ctx, n, kubeconfig)
		}}
	})
	return out
}
