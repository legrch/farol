package port

import "time"

// Timers creates timers and tickers without reading the ambient clock. The
// returned funcs stop the timer or ticker; a timer's stop reports whether it
// stopped before firing.
type Timers interface {
	Timer(time.Duration) (<-chan time.Time, func() bool)
	Ticker(time.Duration) (<-chan time.Time, func())
}
