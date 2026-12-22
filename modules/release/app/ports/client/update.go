package client

import "time"

// UpdateClock is the host clock the installed updater reads once per input.
// ok is false when the read failed, which the rules treat as no time at all.
type UpdateClock interface {
	Milliseconds() (milliseconds int64, ok bool)
}

// UpdateTimers bounds one effect. The channel fires once after the duration;
// stop releases a timer that is no longer wanted and returns at once, as
// stopping a Go timer does. No goroutine of the implementation may outlive stop.
type UpdateTimers interface {
	Timer(time.Duration) (<-chan time.Time, func() bool)
}
