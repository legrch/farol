package client

import (
	"time"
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
