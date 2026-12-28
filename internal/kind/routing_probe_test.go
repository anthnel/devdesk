package kind

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/loopback"
)

// DEVDESK-1076, step 4: the probe of the HTTP port from this machine.

func quickProbe(t *testing.T, ceiling time.Duration) {
	t.Helper()
	interval, timeout := routingProbeInterval, routingProbeTimeout
	routingProbeInterval, routingProbeTimeout = time.Millisecond, ceiling
	t.Cleanup(func() { routingProbeInterval, routingProbeTimeout = interval, timeout })
}

// A request that hangs is given up on its own, well within the ceiling.
func TestTheProbeAsksAgainAfterARequestThatHangs(t *testing.T) {
	quickProbe(t, 5*time.Second)
	request := routingProbeRequestTimeout
	routingProbeRequestTimeout = 50 * time.Millisecond
	t.Cleanup(func() { routingProbeRequestTimeout = request })
	var asked atomic.Int32
	port := serverPort(t, func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 1 {
			<-r.Context().Done()
		}
	})
	if err := probeRoutingPort(context.Background(), port); err != nil {
		t.Errorf("probe = %v after %d requests, want nil", err, asked.Load())
	}
}

func serverPort(t *testing.T, h http.HandlerFunc) uint16 {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	return uint16(n)
}

// Any HTTP status answers, a redirect included, which is not followed.
func TestTheProbeTakesAnyHTTPAnswer(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusBadGateway, http.StatusFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			quickProbe(t, 5*time.Second)
			var asked atomic.Int32
			port := serverPort(t, func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/" {
					t.Errorf("request %s %s, want GET /", r.Method, r.URL.Path)
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(status)
			})
			if err := probeRoutingPort(context.Background(), port); err != nil {
				t.Errorf("probe = %v, want nil", err)
			}
			if n := asked.Load(); n != 1 {
				t.Errorf("%d requests, want one", n)
			}
		})
	}
}

func TestTheProbeAsksAgainUntilTheAnswer(t *testing.T) {
	quickProbe(t, 5*time.Second)
	var asked atomic.Int32
	port := serverPort(t, func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) < 3 {
			panic(http.ErrAbortHandler) // the connection is cut with no answer
		}
		w.WriteHeader(http.StatusNotFound)
	})
	if err := probeRoutingPort(context.Background(), port); err != nil {
		t.Errorf("probe = %v after %d requests, want nil", err, asked.Load())
	}
	if n := asked.Load(); n < 3 {
		t.Errorf("%d requests, want at least 3", n)
	}
}

func refusedPort(t *testing.T) uint16 {
	t.Helper()
	return uint16(loopback.ReservePort(t))
}

func TestTheProbeGivesUpAfterItsCeiling(t *testing.T) {
	quickProbe(t, 50*time.Millisecond)
	start := time.Now()
	err := probeRoutingPort(context.Background(), refusedPort(t))
	if err == nil {
		t.Fatal("probe of a closed port = nil")
	}
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond || elapsed > 3*time.Second {
		t.Errorf("the probe gave up after %v, want its ceiling of 50ms", elapsed)
	}
}

func TestTheProbeEndsWithItsContext(t *testing.T) {
	quickProbe(t, 30*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	defer cancel()
	start := time.Now()
	if err := probeRoutingPort(ctx, refusedPort(t)); !errors.Is(err, context.Canceled) {
		t.Errorf("probe = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("the probe answered a cancel after %v", elapsed)
	}
}
