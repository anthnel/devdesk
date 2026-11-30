package clustertest_test

import (
	"context"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-61a (DEVDESK-877), step 61a.3: the router starts the detection once per context, and a test
// proves it by counting the calls of Detect. Calls() stays the journal of creations and deletions only.

func TestFakeCountsDetect(t *testing.T) {
	f := clustertest.New()
	f.ToolResult = cluster.Tool{Path: "/opt/tool/bin/x", Version: "1.0.0"}
	if got := f.DetectCalls(); got != 0 {
		t.Fatalf("DetectCalls() = %d before any call, want 0", got)
	}

	if _, err := f.Detect(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Detect(cancelled); err == nil {
		t.Fatal("Detect on a cancelled context succeeded")
	}

	if got := f.DetectCalls(); got != 2 {
		t.Errorf("DetectCalls() = %d, want 2 (cancelled ones included)", got)
	}
}

func TestFakeCountsAFailingDetectToo(t *testing.T) {
	f := clustertest.New()
	f.DetectErr = cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil)
	_, _ = f.Detect(context.Background())
	if got := f.DetectCalls(); got != 1 {
		t.Errorf("DetectCalls() = %d, want 1", got)
	}
}

// Detect starts nothing: the journal holds creations and deletions and nothing else.
func TestDetectIsNotInTheJournal(t *testing.T) {
	f := clustertest.New()
	_, _ = f.Detect(context.Background())
	_, _ = f.List(context.Background())
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("Calls() = %v, want none: Detect and List are not creations or deletions", calls)
	}
}

// The counter is read while Detect runs elsewhere: run with -race.
func TestDetectCallsIsSafeForConcurrentUse(t *testing.T) {
	f := clustertest.New()
	const workers = 32
	var wg sync.WaitGroup
	for range workers {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = f.Detect(context.Background())
		}()
		go func() {
			defer wg.Done()
			_ = f.DetectCalls()
		}()
	}
	wg.Wait()
	if got := f.DetectCalls(); got != workers {
		t.Errorf("DetectCalls() = %d, want %d", got, workers)
	}
}
