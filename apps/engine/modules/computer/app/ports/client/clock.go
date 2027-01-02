package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
)

// Timers creates timers and tickers without reading the ambient clock. The
// returned funcs stop the timer or ticker and withdraw any unread event, so
// nothing is received after Stop returns. A timer's stop reports true only when
// the call stopped it before its event was read, and false after the event was
// read or after an earlier Stop; of concurrent stops, at most one reports true.
type Timers interface {
	Timer(time.Duration) (<-chan time.Time, func() bool)
	// Ticker requires a positive period; like time.NewTicker, implementations
	// may panic otherwise.
	Ticker(time.Duration) (<-chan time.Time, func())
}

type RootClock interface {
	CurrentClock() clock.Clock
}

// Waits pauses until a duration elapses or the context ends.
type Waits interface {
	Wait(context.Context, time.Duration) error
}

// TextMask projects one complete scalar before audit text can leave memory.
type TextMask interface {
	Mask(string) (string, error)
}

// HoldTimers ties the release of a slot to the connection that owns it.
type HoldTimers interface {
	AfterFunc(context.Context, AfterFuncParams) func() bool
}

type AfterFuncParams struct {
	// Release gives the slot back when the connection ends.
	Release func()
}
