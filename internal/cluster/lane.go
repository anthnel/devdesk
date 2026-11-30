package cluster

import (
	"context"
	"slices"
	"sync"
)

// Lane serializes the operations that change clusters: one at a time, first come first served.
// Listing never takes it. It is safe for concurrent use; create it with NewLane.
type Lane struct {
	mu      sync.Mutex
	held    bool
	waiters []*laneWaiter
}

// laneWaiter is one Acquire that has to wait. granted is read and written under Lane.mu only.
type laneWaiter struct {
	ready   chan struct{}
	granted bool
}

// NewLane returns a free lane.
func NewLane() *Lane { return &Lane{} }

// Acquire waits for the lane in arrival order until ctx ends. On success it returns release, which
// hands the lane to the next waiter; a second call of release does nothing. If ctx ends first it
// returns ctx.Err() and the queue is as if it had never asked; a grant that races the end is given
// back before returning.
func (l *Lane) Acquire(ctx context.Context) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	if !l.held {
		l.held = true
		l.mu.Unlock()
		return l.releaser(), nil
	}
	w := &laneWaiter{ready: make(chan struct{})}
	l.waiters = append(l.waiters, w)
	l.mu.Unlock()

	select {
	case <-w.ready:
		return l.releaser(), nil
	case <-ctx.Done():
	}

	l.mu.Lock()
	if w.granted {
		// The grant raced the end of ctx: the lane is ours, and nobody will use it.
		l.mu.Unlock()
		l.release()
		return nil, ctx.Err()
	}
	l.waiters = slices.DeleteFunc(l.waiters, func(o *laneWaiter) bool { return o == w })
	l.mu.Unlock()
	return nil, ctx.Err()
}

// releaser returns the release function of one grant: it acts once, so a stale second call cannot
// hand the lane away from whoever holds it by then.
func (l *Lane) releaser() func() {
	var once sync.Once
	return func() { once.Do(l.release) }
}

// release hands the lane to the oldest waiter, or frees it.
func (l *Lane) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.waiters) == 0 {
		l.held = false
		return
	}
	next := l.waiters[0]
	l.waiters = l.waiters[1:]
	next.granted = true
	close(next.ready)
}

// waiting returns how many Acquire calls are queued and not granted yet. Tests read it to put
// goroutines in a known arrival order without sleeping.
func (l *Lane) waiting() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.waiters)
}
