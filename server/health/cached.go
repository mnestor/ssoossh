package health

import (
	"context"
	"sync"
	"time"
)

// Cached wraps a check that is expensive or can hang, such as one that
// signs with the CA key: its result is reused for ttl, and while a run is
// in flight every caller waits on that run instead of starting another.
// Probe frequency then never sets how often the key is used, and a hung
// HSM call strands one goroutine, not one per probe.
func Cached(ttl time.Duration, run CheckFunc) CheckFunc {
	return newCached(ttl, run, time.Now)
}

// cachedCheck is Cached's state.
type cachedCheck struct {
	ttl time.Duration
	run CheckFunc
	now func() time.Time

	mu       sync.Mutex
	at       time.Time
	err      error
	inflight chan struct{}
}

// newCached is Cached with the clock injected.
func newCached(ttl time.Duration, run CheckFunc, now func() time.Time) CheckFunc {
	c := &cachedCheck{ttl: ttl, run: run, now: now}
	return c.check
}

// check returns the cached result while it is fresh, otherwise waits for
// a run (starting one if none is in flight) or for ctx, whichever ends
// first.
func (c *cachedCheck) check(ctx context.Context) error {
	c.mu.Lock()
	if !c.at.IsZero() && c.now().Sub(c.at) < c.ttl {
		err := c.err
		c.mu.Unlock()
		return err
	}
	if c.inflight == nil {
		c.inflight = make(chan struct{})
		go c.refresh(c.inflight) //nolint:gosec // G118: detached on purpose; a probe that gives up must not cancel the run the next probe reads.
	}
	done := c.inflight
	c.mu.Unlock()

	select {
	case <-done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// refresh runs the check detached from any one caller, so a probe that
// gives up does not cancel the run the next probe will read. The run is
// still bounded by ttl for checks that honour their context.
func (c *cachedCheck) refresh(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), c.ttl)
	defer cancel()
	err := c.run(ctx)

	c.mu.Lock()
	c.err, c.at, c.inflight = err, c.now(), nil
	c.mu.Unlock()
	close(done)
}
