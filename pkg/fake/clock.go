// Package fake holds test doubles for kernel and kit types. Only test files
// import it.
package fake

import (
	"sync"
	"time"
)

// Clock is a fixed wall clock: Now always returns At.
type Clock struct {
	At time.Time
}

// Now returns the fixed time.
func (c Clock) Now() time.Time { return c.At }

// Timers is a manual timer source for tests. It records every requested
// duration and delivers only when the test calls Fire. Safe for concurrent use.
type Timers struct {
	mu      sync.Mutex
	entries []*timerEntry
}

type timerEntry struct {
	d       time.Duration
	ch      chan time.Time
	once    bool // a Timer, not a Ticker
	fired   bool
	stopped bool
}

// Timer records d and returns a channel the test fires once, and a stop func
// that, like time.Timer.Stop, reports whether this call stopped a timer that
// had not fired, or had fired with the event still unread (the event is
// withdrawn). It reports false once the event was read or after an earlier
// Stop.
func (f *Timers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	e := f.add(d, true)
	return e.ch, func() bool { return f.stop(e) }
}

// Ticker records d and returns a channel the test fires, and a stop func that
// also withdraws an unread event. Like time.NewTicker it panics when d is not
// positive.
func (f *Timers) Ticker(d time.Duration) (<-chan time.Time, func()) {
	if d <= 0 {
		panic("fake: non-positive interval for Ticker")
	}
	e := f.add(d, false)
	return e.ch, func() { f.stop(e) }
}

func (f *Timers) add(d time.Duration, once bool) *timerEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := &timerEntry{
		d:    d,
		ch:   make(chan time.Time, 1),
		once: once,
	}
	f.entries = append(f.entries, e)
	return e
}

func (f *Timers) stop(e *timerEntry) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	active := !e.stopped
	e.stopped = true
	select {
	case <-e.ch: // withdraw an unread event, as Go 1.23+ timers do
	default:
		if e.fired {
			active = false
		}
	}
	return active
}

// Fire delivers at on the i-th requested timer or ticker. It reports whether
// the value was delivered: false when i is out of range, the entry was
// stopped, a Timer already fired, or an earlier value is still unread.
func (f *Timers) Fire(i int, at time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i < 0 || i >= len(f.entries) || f.entries[i].stopped || (f.entries[i].once && f.entries[i].fired) {
		return false
	}
	select {
	case f.entries[i].ch <- at:
		f.entries[i].fired = true
		return true
	default:
		return false
	}
}

// Durations returns the requested durations in request order.
func (f *Timers) Durations() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]time.Duration, len(f.entries))
	for i, e := range f.entries {
		out[i] = e.d
	}
	return out
}

// Stopped reports whether the i-th timer or ticker was stopped.
func (f *Timers) Stopped(i int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return i >= 0 && i < len(f.entries) && f.entries[i].stopped
}
