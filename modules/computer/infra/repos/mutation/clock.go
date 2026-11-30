package mutation

import (
	"bytes"
	"encoding/json"
	"time"
)

const (
	// retentionStep is the most trusted time one start may add.
	retentionStep = 24 * time.Hour
	// retentionFuture is how far past trusted now an mtime may sit.
	retentionFuture = 5 * time.Minute
)

// retentionGate says whether any age prune or expiry may run at this start.
type retentionGate uint8

const (
	// retentionOpen allows pruning and expiry.
	retentionOpen retentionGate = iota
	// retentionFirst means fewer than 24 h of trusted time have passed since
	// the first recorded start (two starts 24 h apart come first).
	retentionFirst
	// retentionBehind means the wall clock is behind the last recorded start.
	retentionBehind
	// retentionBirth means the profile's creation time could not be read.
	retentionBirth
)

// retentionClock is the content of retention/clock.json, written at every
// fresh start. Trusted time advances by the real time between starts, at most
// one day per start, so a clock that jumps forward by J days moves it by one
// day, never by J. Pruning and expiry are driven by Trusted only.
type retentionClock struct {
	// Wall is the wall clock seen at the last start.
	Wall time.Time `json:"wall"`
	// Trusted is the time every age is measured against.
	Trusted time.Time `json:"trusted"`
	// First is the trusted time of the first recorded start.
	First time.Time `json:"first"`
}

func (c retentionClock) valid() bool {
	return !c.Wall.IsZero() && !c.Trusted.IsZero() && !c.First.IsZero() && !c.First.After(c.Trusted)
}

// retentionTrust is what one start may rely on.
type retentionTrust struct {
	now  time.Time
	born time.Time
	gate retentionGate
}

// age measures a record's mtime against trusted now. An mtime in the future by
// more than five minutes, or older than the profile's creation, cannot be real:
// it counts as trusted now, so its record is kept. Anything newer than trusted
// now, within the allowance, is also age zero.
func (t retentionTrust) age(mtime time.Time) time.Duration {
	if mtime.Before(t.born) || mtime.After(t.now.Add(retentionFuture)) {
		return 0
	}
	return max(t.now.Sub(mtime), 0)
}

// advanceRetentionClock records one fresh start. A missing or invalid previous
// state restarts the two-start rule from the wall clock. A wall clock behind
// the previous start leaves trusted time unchanged and closes the gate for
// this start only, because the new wall value is recorded as seen.
func advanceRetentionClock(prev *retentionClock, wall, born time.Time) (retentionClock, retentionTrust) {
	wall, born = wall.UTC().Round(0), born.UTC().Round(0)
	next := retentionClock{Wall: wall, Trusted: wall, First: wall}
	behind := false
	if prev != nil && prev.valid() {
		elapsed := wall.Sub(prev.Wall)
		behind = elapsed < 0
		next.Trusted = prev.Trusted.Add(min(max(elapsed, 0), retentionStep))
		next.First = prev.First
	}
	gate := retentionOpen
	switch {
	case behind:
		gate = retentionBehind
	case born.IsZero():
		gate = retentionBirth
	case next.Trusted.Sub(next.First) < retentionStep:
		gate = retentionFirst
	}
	return next, retentionTrust{now: next.Trusted, born: born, gate: gate}
}

func encodeRetentionClock(c retentionClock) ([]byte, error) {
	raw, err := json.Marshal(c)
	return append(raw, '\n'), err
}

// decodeRetentionClock returns nil for anything but the exact canonical bytes
// encodeRetentionClock writes, so an unreadable file restarts the two-start rule.
func decodeRetentionClock(raw []byte) *retentionClock {
	var c retentionClock
	if decodeStrict(raw, &c) != nil || !c.valid() {
		return nil
	}
	if again, err := encodeRetentionClock(c); err != nil || !bytes.Equal(again, raw) {
		return nil
	}
	return &c
}
