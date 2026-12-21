// Package jobstest drives a jobs.Runner with a fake clock in tests:
//
//	clk := jobstest.NewClock(t0)
//	r := jobs.NewRunner(db, clk.Now)
//	r.SetTimer(clk.Timer)
//	...
//	clk.WaitTimer(t) // the runner sleeps
//	clk.Advance(30 * time.Second)
package jobstest

import (
	"sync"
	"testing"
	"time"
)

// Clock is a fake clock: a timer fires when Advance moves the clock to or past its deadline.
type Clock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*timer]bool
}

type timer struct {
	at time.Time
	c  chan time.Time
}

// NewClock returns a clock at t.
func NewClock(t time.Time) *Clock { return &Clock{now: t, timers: map[*timer]bool{}} }

// Now is the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Timer is a jobs.TimerFunc on this clock.
func (c *Clock) Timer(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &timer{at: c.now.Add(d), c: make(chan time.Time, 1)}
	if d <= 0 {
		ft.c <- c.now
		return ft.c, func() {}
	}
	c.timers[ft] = true
	return ft.c, func() {
		c.mu.Lock()
		delete(c.timers, ft)
		c.mu.Unlock()
	}
}

// Advance moves the clock by d and fires the timers due by then.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for ft := range c.timers {
		if !ft.at.After(c.now) {
			ft.c <- c.now
			delete(c.timers, ft)
		}
	}
}

// WaitTimer waits until a timer is set: the runner sleeps, so the next Advance wakes it. The runner stops its timer
// before it reads the clock again, so while none is set an Advance cannot slip by unseen.
func (c *Clock) WaitTimer(t testing.TB) {
	t.Helper()
	c.wait(t, "a timer", func(*timer) bool { return true })
}

// WaitTimerAt waits until a timer for the instant at is set.
func (c *Clock) WaitTimerAt(t testing.TB, at time.Time) {
	t.Helper()
	c.wait(t, "a timer at "+at.String(), func(ft *timer) bool { return ft.at.Equal(at) })
}

func (c *Clock) wait(t testing.TB, what string, match func(*timer) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		for ft := range c.timers {
			if match(ft) {
				c.mu.Unlock()
				return
			}
		}
		c.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
