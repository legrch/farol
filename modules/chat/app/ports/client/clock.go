package client

import "time"

// Alarm is one pending call of Clock.After. Stop answers true when the function
// will certainly not run.
type Alarm interface{ Stop() bool }

// Clock is the time of the owner of the Route B turns, monotonic. After runs run
// on its own goroutine once d has passed.
type Clock interface {
	Now() time.Time
	After(d time.Duration, run func()) Alarm
}
