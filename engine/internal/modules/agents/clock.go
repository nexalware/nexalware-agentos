package agents

import (
	"context"
	"errors"
	"sync"
	"time"
)

// errTimedOut ends a run that reached its timeout_seconds.
var errTimedOut = errors.New("the run reached its timeout_seconds")

// clock is a run's deadline; it stops while a person decides on an approval, so waiting for people
// never counts against the run's time.
type clock struct {
	mu       sync.Mutex
	deadline time.Time
	paused   int
	pausedAt time.Time
	moved    chan struct{}
}

// newClock starts a clock that runs out after d.
func newClock(d time.Duration) *clock {
	return &clock{deadline: time.Now().Add(d), moved: make(chan struct{}, 1)}
}

// left is the time the run has left; it does not shrink while paused.
func (c *clock) left() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.paused > 0 {
		return c.deadline.Sub(c.pausedAt)
	}
	return time.Until(c.deadline)
}

// pause stops the clock until resume.
func (c *clock) pause() {
	c.mu.Lock()
	if c.paused == 0 {
		c.pausedAt = time.Now()
	}
	c.paused++
	c.mu.Unlock()
	c.nudge()
}

// resume restarts the clock, moving the deadline by the time it was stopped.
func (c *clock) resume() {
	c.mu.Lock()
	c.paused--
	if c.paused == 0 {
		c.deadline = c.deadline.Add(time.Since(c.pausedAt))
	}
	c.mu.Unlock()
	c.nudge()
}

// nudge tells watch that the deadline moved.
func (c *clock) nudge() {
	select {
	case c.moved <- struct{}{}:
	default:
	}
}

// watch ends the run with errTimedOut when the clock runs out while running.
func (c *clock) watch(ctx context.Context, cancel context.CancelCauseFunc) {
	for {
		c.mu.Lock()
		paused := c.paused > 0
		left := time.Until(c.deadline)
		c.mu.Unlock()
		if !paused && left <= 0 {
			cancel(errTimedOut)
			return
		}
		var timer *time.Timer
		var fired <-chan time.Time
		if !paused {
			timer = time.NewTimer(left)
			fired = timer.C
		}
		select {
		case <-ctx.Done():
		case <-c.moved:
		case <-fired:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
	}
}
