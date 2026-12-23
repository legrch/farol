package admission

import (
	"sync"
	"sync/atomic"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
)

// Slot is the connector's one task slot: whoever claims it excludes every other
// start, check and verification of this backend until it releases. The zero
// value is free.
type Slot struct{ held atomic.Bool }

var _ capability.StartSlot = (*Slot)(nil)

// Claim takes the slot without waiting. Its release frees this claim alone,
// once.
func (s *Slot) Claim() (release func(), ok bool) {
	if !s.held.CompareAndSwap(false, true) {
		return nil, false
	}
	return sync.OnceFunc(func() { s.held.Store(false) }), true
}

// Busy reports that somebody holds the slot now.
func (s *Slot) Busy() bool { return s.held.Load() }
