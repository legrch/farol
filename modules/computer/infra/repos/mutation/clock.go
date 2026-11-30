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
// fresh start. The format is new in this release; no earlier build wrote it, and
// a file in any earlier or non-canonical format is treated as absent, which
// restarts the two-start rule. Trusted time advances only by wall time above the high-water
// mark, at most one day per start, so a clock that jumps forward by J days
// moves it by one day, never by J, and a clock that runs backwards and forwards
// credits nothing twice. Trusted time never exceeds the wall clock of the start
// that wrote it, so a record written under a clock that is behind cannot look
// older than the trusted time that has really passed since. Pruning and expiry
// are driven by Trusted only.
type retentionClock struct {
	// Wall is the high-water mark: the highest wall clock any start has seen.
	// It is never lowered.
	Wall time.Time `json:"wall"`
	// Trusted is the time every age is measured against. Trusted <= Wall.
	Trusted time.Time `json:"trusted"`
	// First is the trusted time of the first recorded start, or of the last
	// start that found the clock rolled back (two starts are needed again).
	First time.Time `json:"first"`
	// Open is false from a start that found the wall clock below the mark until
	// a start whose wall clock is strictly above it. A state written without
	// the field is not canonical and restarts the rule from the wall clock.
	Open bool `json:"open"`
}

// valid also rejects a closed state whose First differs from Trusted: every
// closed start resets First, so a corrupted First cannot skip the renewed wait.
func (c retentionClock) valid() bool {
	if c.Wall.IsZero() || c.Trusted.IsZero() || c.First.IsZero() || c.First.After(c.Trusted) || c.Trusted.After(c.Wall) {
		return false
	}
	return c.Open || c.First.Equal(c.Trusted)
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
// state restarts the two-start rule from the wall clock. Only the part of the
// wall clock above the high-water mark is credited, capped at one day. A wall
// clock below the mark credits nothing, keeps the mark, closes the gate, pulls
// trusted time down to the wall clock if it is below it, and resets the
// first-start anchor to trusted time, so two starts a day apart are needed
// again. The gate then stays closed, at every start with the wall clock at or
// below the mark, until a start whose wall clock is strictly above it: equality
// never reopens it. Records written under that clock are then never older than
// the trusted time that follows.
func advanceRetentionClock(prev *retentionClock, wall, born time.Time) (retentionClock, retentionTrust) {
	wall, born = wall.UTC().Round(0), born.UTC().Round(0)
	next := retentionClock{Wall: wall, Trusted: wall, First: wall, Open: true}
	closed := false
	if prev != nil && prev.valid() {
		above := wall.After(prev.Wall)
		closed = wall.Before(prev.Wall) || !prev.Open && !above
		next.Wall = prev.Wall
		if above {
			next.Wall = wall
		}
		next.Trusted = prev.Trusted
		if !closed {
			next.Trusted = prev.Trusted.Add(min(wall.Sub(prev.Wall), retentionStep))
		}
		if next.Trusted.After(wall) {
			next.Trusted = wall
		}
		next.First, next.Open = prev.First, !closed
		if closed || next.First.After(next.Trusted) {
			next.First = next.Trusted
		}
	}
	gate := retentionOpen
	switch {
	case closed:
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
