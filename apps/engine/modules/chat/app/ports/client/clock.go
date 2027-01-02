package client

import "time"

// Alarm is one pending call of Clock.After. Stop answers true when the function
// will certainly not run.
type Alarm interface {
	Stop() bool
}

// Each alarm calls Run on a separate goroutine after Delay.
type Clock interface {
	Now() time.Time
	After(AfterParams) Alarm
}

type AfterParams struct {
	Delay time.Duration
	Run   func()
}
