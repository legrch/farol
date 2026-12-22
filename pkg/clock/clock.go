// Package clock holds the production wall clock. Consumers declare their own
// Clock port; tests use pkg/fake instead of this package.
package clock

import (
	"sync"
	"time"
)

// System reads the operating system's wall clock.
type System struct{}

// Now returns the current local time.
func (System) Now() time.Time { return time.Now() }

// NowMillis returns the current time as Unix milliseconds, the form the closed
// wire shapes carry. The wall clock is never before the epoch.
func (System) NowMillis() uint64 { return uint64(time.Now().UnixMilli()) }

// Timer starts a timer that fires once after d. The returned func stops it and
// reports whether it stopped before its event was read. Go 1.23+ timers
// withdraw an unread value on Stop, so nothing is received afterward.
func (System) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	t := time.NewTimer(d)
	var once sync.Once
	return t.C, func() bool {
		stopped := false
		once.Do(func() { stopped = t.Stop() })
		return stopped
	}
}

// Ticker starts a ticker that fires every d. The returned func stops it.
func (System) Ticker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}
