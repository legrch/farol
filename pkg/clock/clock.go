// Package clock holds the production wall clock and the spelling of a time in
// the files that JavaScript also reads. Consumers declare their own Clock port;
// tests use pkg/fake instead of System.
package clock

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// System reads the operating system's wall clock.
type System struct{}

// Now returns the current local time.
func (System) Now() time.Time {
	return time.Now()
}

// NowMillis returns the current time as Unix milliseconds, the form the closed
// wire shapes carry. The wall clock is never before the epoch.
func (System) NowMillis() uint64 {
	return uint64(time.Now().UnixMilli())
}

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

// Wait returns nil after d, and the cause of ctx's end where that comes first.
func (s System) Wait(ctx context.Context, d time.Duration) error {
	due, stop := s.Timer(d)
	defer stop()
	select {
	case <-due:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

const (
	stampLayout = "-01-02T15:04:05.000Z"
	// stampRange is the largest distance from 1970 that a JavaScript Date holds,
	// in milliseconds.
	stampRange = 8_640_000_000_000_000
)

// Stamp is JavaScript's Date.prototype.toISOString of at, truncated to the
// millisecond. A time that no Date holds has none.
func Stamp(at time.Time) (string, bool) {
	millis := at.UnixMilli()
	if millis < -stampRange || millis > stampRange {
		return "", false
	}
	at = time.UnixMilli(millis).UTC()
	year := strconv.Itoa(at.Year())
	digits, sign, width := strings.TrimPrefix(year, "-"), "", 4
	if at.Year() < 0 || at.Year() > 9999 {
		sign, width = "+", 6
		if at.Year() < 0 {
			sign = "-"
		}
	}
	return sign + strings.Repeat("0", max(0, width-len(digits))) + digits + at.Format(stampLayout), true
}

// Unstamp is the time a string names, only in the one spelling Stamp gives it.
func Unstamp(value string) (time.Time, bool) {
	width := 4
	if strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") {
		width = 7
	}
	if len(value) < width {
		return time.Time{}, false
	}
	year, yearErr := strconv.Atoi(value[:width])
	rest, restErr := time.Parse(stampLayout, value[width:])
	if yearErr != nil || restErr != nil {
		return time.Time{}, false
	}
	// A day the month does not have moves into the next one, and then differs.
	at := time.Date(year, rest.Month(), rest.Day(), rest.Hour(), rest.Minute(), rest.Second(), rest.Nanosecond(), time.UTC)
	if text, ok := Stamp(at); !ok || text != value {
		return time.Time{}, false
	}
	return at, true
}
