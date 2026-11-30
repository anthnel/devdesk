package clustertest_test

import (
	"context"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-62 (DEVDESK-878), step 62a.1: the view reads the list in a Cmd and never in Update (Rule 110),
// and a test proves it by counting the calls of List, as the router's tests count Detect. The count
// is outside the journal Calls(), which holds creations and deletions only.
//
// Needs, to compile: func (f *Fake) ListCalls() int

func TestFakeCountsListCalls(t *testing.T) {
	f := clustertest.New(cluster.Cluster{Name: "dev"})
	if got := f.ListCalls(); got != 0 {
		t.Fatalf("ListCalls() = %d before any call, want 0", got)
	}

	if _, err := f.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.List(cancelled); err == nil {
		t.Fatal("List on a cancelled context succeeded")
	}

	if got := f.ListCalls(); got != 2 {
		t.Errorf("ListCalls() = %d, want 2 (cancelled ones included)", got)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("Calls() = %v, want none: List is neither a creation nor a deletion", calls)
	}
}

func TestFakeCountsAFailingListToo(t *testing.T) {
	f := clustertest.New()
	f.ListErr = cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "", nil)
	if _, err := f.List(context.Background()); err == nil {
		t.Fatal("List returned no error")
	}
	if got := f.ListCalls(); got != 1 {
		t.Errorf("ListCalls() = %d, want 1", got)
	}
}

// Detect and List are counted apart: the router's test of "detect once, list twice" reads both.
func TestListCallsAndDetectCallsAreSeparate(t *testing.T) {
	f := clustertest.New()
	_, _ = f.Detect(context.Background())
	_, _ = f.List(context.Background())
	_, _ = f.List(context.Background())
	if f.DetectCalls() != 1 || f.ListCalls() != 2 {
		t.Errorf("DetectCalls() = %d and ListCalls() = %d, want 1 and 2", f.DetectCalls(), f.ListCalls())
	}
}

// The counter is read while List runs elsewhere: run with -race.
func TestListCallsIsSafeForConcurrentUse(t *testing.T) {
	f := clustertest.New()
	const workers = 32
	var wg sync.WaitGroup
	for range workers {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = f.List(context.Background())
		}()
		go func() {
			defer wg.Done()
			_ = f.ListCalls()
		}()
	}
	wg.Wait()
	if got := f.ListCalls(); got != workers {
		t.Errorf("ListCalls() = %d, want %d", got, workers)
	}
}
