package admission

import (
	"sync"
	"sync/atomic"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
)

// Slot is the connector's one task slot. A start, a drain and a change of the
// authority or the key claim it alone. A check or a verification claims it as a
// check: checks do not refuse each other, for one runs inside another, and the
// desktop's own admissions keep two of the owner's apart. While either kind
// holds it the other is refused, and neither waits. The zero value is free.
type Slot struct {
	// held is the number of checks holding the slot, or alone.
	held atomic.Int64
}

const alone = -1

var (
	_ capability.StartSlot = (*Slot)(nil)
	_ capability.CheckSlot = (*Slot)(nil)
)

// Claim takes the slot alone, without waiting. Its release frees this claim,
// once.
func (s *Slot) Claim() (release func(), ok bool) {
	if !s.held.CompareAndSwap(0, alone) {
		return nil, false
	}
	return sync.OnceFunc(func() { s.held.Store(0) }), true
}

// Check takes the slot for one check, beside other checks and without waiting.
// Its release ends this check's claim, once.
func (s *Slot) Check() (release func(), ok bool) {
	for {
		checks := s.held.Load()
		if checks == alone {
			return nil, false
		}
		if s.held.CompareAndSwap(checks, checks+1) {
			return sync.OnceFunc(func() { s.held.Add(-1) }), true
		}
	}
}

// Busy reports that somebody holds the slot now.
func (s *Slot) Busy() bool { return s.held.Load() != 0 }

// Claimed reports that the slot is claimed alone now.
func (s *Slot) Claimed() bool { return s.held.Load() == alone }
